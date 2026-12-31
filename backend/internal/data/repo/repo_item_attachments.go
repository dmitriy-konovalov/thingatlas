package repo

import (
	"bytes"
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/evanoberholster/imagemeta"
	"github.com/gen2brain/avif"
	"github.com/gen2brain/heic"
	"github.com/gen2brain/jpegxl"
	"github.com/gen2brain/webp"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/pkgs/utils"
	"github.com/zeebo/blake3"
	"go.opentelemetry.io/otel"

	entsql "entgo.io/ent/dialect/sql"
	"golang.org/x/image/draw"

	"gocloud.dev/blob"
	_ "gocloud.dev/blob/azureblob"
	_ "gocloud.dev/blob/fileblob"
	_ "gocloud.dev/blob/gcsblob"
	_ "gocloud.dev/blob/memblob"
	_ "gocloud.dev/blob/s3blob"
	"gocloud.dev/gcerrors"

	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"gocloud.dev/pubsub"
	_ "gocloud.dev/pubsub/awssnssqs"
	_ "gocloud.dev/pubsub/azuresb"
	_ "gocloud.dev/pubsub/gcppubsub"
	_ "gocloud.dev/pubsub/kafkapubsub"
	_ "gocloud.dev/pubsub/mempubsub"
	_ "gocloud.dev/pubsub/natspubsub"
	_ "gocloud.dev/pubsub/rabbitpubsub"
)

// AttachmentRepo is a repository for Attachments table that links Items to their
// associated files while also specifying the type of the attachment.
type AttachmentRepo struct {
	db         *ent.Client
	storage    config.Storage
	pubSubConn string
	thumbnail  config.Thumbnail
	// sizeLimit is the per-collection attachment ceiling in bytes. Zero means
	// unlimited: self-hosted installations keep accounting but never refuse an
	// upload because of it.
	sizeLimit int64
	// inTx marks a copy that runs inside a caller-owned transaction, such as
	// group deletion. Delete must not start or commit another transaction then.
	inTx bool
}

// ErrAttachmentQuotaExceeded is returned when an upload would push its
// collection over the configured attachment ceiling.
var ErrAttachmentQuotaExceeded = errors.New("collection attachment storage limit reached")

// SetSizeLimit sets the per-collection attachment ceiling. Call it once during
// startup, before the server begins serving requests.
func (r *AttachmentRepo) SetSizeLimit(limit int64) {
	r.sizeLimit = limit
}

// blobPathVariants returns the canonical key and the legacy Windows spelling
// so accounting sees rows written before path normalization too.
func blobPathVariants(path string) []string {
	return []string{path, strings.ReplaceAll(path, "/", "\\")}
}

// maxAttachmentSize returns the largest recorded size in rows. Using the
// maximum keeps rows written before size accounting (size 0) from lowering the
// amount released for a shared blob.
func maxAttachmentSize(rows []*ent.Attachment) int64 {
	var max int64
	for _, row := range rows {
		if row.SizeBytes > max {
			max = row.SizeBytes
		}
	}
	return max
}

// recordedPathBytes returns the largest recorded size among rows using any of
// paths and whether such rows exist.
func recordedPathBytes(ctx context.Context, q *ent.AttachmentQuery, paths []string) (int64, bool, error) {
	rows, err := q.Where(attachment.PathIn(paths...)).
		Select(attachment.FieldSizeBytes).
		All(ctx)
	if err != nil {
		return 0, false, err
	}
	return maxAttachmentSize(rows), len(rows) > 0, nil
}

// reserveBytes accounts a new blob against its collection before the blob is
// written. Identical content reuses the same storage key and is counted once.
// The group-row update is atomic, so parallel uploads cannot both pass the
// ceiling check.
func (r *AttachmentRepo) reserveBytes(ctx context.Context, tx *ent.Tx, gid uuid.UUID, path string, size int64) (int64, bool, error) {
	if size <= 0 {
		return size, false, nil
	}

	paths := blobPathVariants(path)
	existing, found, err := recordedPathBytes(ctx, tx.Attachment.Query(), paths)
	if err != nil {
		return 0, false, err
	}
	if found {
		return existing, true, nil
	}

	if r.sizeLimit > 0 {
		if size > r.sizeLimit {
			return 0, false, ErrAttachmentQuotaExceeded
		}
		n, err := tx.Group.Update().
			Where(
				group.ID(gid),
				group.AttachmentBytesLTE(r.sizeLimit-size),
			).
			AddAttachmentBytes(size).
			Save(ctx)
		if err != nil {
			return 0, false, err
		}
		if n == 0 {
			return 0, false, ErrAttachmentQuotaExceeded
		}
	} else if _, err := tx.Group.UpdateOneID(gid).AddAttachmentBytes(size).Save(ctx); err != nil {
		return 0, false, err
	}

	// A concurrent upload of the same content can commit between the existence
	// check and the counter update. Re-check while the group row is locked and
	// give that reservation back when the blob already exists.
	existing, found, err = recordedPathBytes(ctx, tx.Attachment.Query(), paths)
	if err != nil {
		return 0, false, err
	}
	if found {
		if _, err := tx.Group.UpdateOneID(gid).AddAttachmentBytes(-size).Save(ctx); err != nil {
			return 0, false, err
		}
		return existing, true, nil
	}

	return size, false, nil
}

// releaseBytes returns size bytes to a collection's usage. The guard keeps a
// legacy row (recorded as 0) from driving the counter negative.
func (r *AttachmentRepo) releaseBytes(ctx context.Context, gid uuid.UUID, size int64) error {
	if size <= 0 {
		return nil
	}
	_, err := r.db.Group.Update().
		Where(
			group.ID(gid),
			group.AttachmentBytesGTE(size),
		).
		AddAttachmentBytes(-size).
		Save(ctx)
	return err
}

// addBlobSize records size under path's normalized spelling, keeping the
// largest value when multiple rows share one blob. It is the shared shape for
// unique-path accounting so imports and uploads cannot drift.
func addBlobSize(blobs map[string]int64, path string, size int64) {
	if size <= 0 || path == "" {
		return
	}
	normalized := normalizePath(path)
	if size > blobs[normalized] {
		blobs[normalized] = size
	}
}

// RecordImportedAttachmentAccounting records the actual sizes of restored
// blobs on their attachment rows and recomputes groups.attachment_bytes from
// the imported rows. Rows without a restored blob keep size 0. The counter
// follows the same accounting rules as uploads: each distinct blob path is
// counted once (using the largest recorded row size for shared paths),
// together with thumbnails attached to the collection's rows. All updates run
// in one transaction so a write failure leaves the counter and rows unchanged.
func (r *AttachmentRepo) RecordImportedAttachmentAccounting(ctx context.Context, gid uuid.UUID, restored map[uuid.UUID]int64) error {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return fmt.Errorf("begin attachment accounting tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.Attachment.Query().
		Where(attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid)))).
		WithThumbnail().
		All(ctx)
	if err != nil {
		return fmt.Errorf("load collection attachments: %w", err)
	}
	scoped := make(map[uuid.UUID]*ent.Attachment)
	for _, row := range rows {
		scoped[row.ID] = row
		if thumb := row.Edges.Thumbnail; thumb != nil {
			scoped[thumb.ID] = thumb
		}
	}

	for id, size := range restored {
		row, ok := scoped[id]
		if !ok {
			return fmt.Errorf("attachment %s does not belong to collection %s", id, gid)
		}
		updated, err := tx.Attachment.Update().
			Where(attachment.ID(id)).
			SetSizeBytes(size).
			Save(ctx)
		if err != nil {
			return fmt.Errorf("record attachment %s size: %w", id, err)
		}
		if updated != 1 {
			return fmt.Errorf("attachment %s is not part of collection %s", id, gid)
		}
		row.SizeBytes = size
	}

	blobs := make(map[string]int64)
	for _, row := range scoped {
		if isExternalLink(row.MimeType) {
			continue
		}
		addBlobSize(blobs, row.Path, row.SizeBytes)
	}
	var total int64
	for _, size := range blobs {
		total += size
	}

	if _, err := tx.Group.UpdateOneID(gid).SetAttachmentBytes(total).Save(ctx); err != nil {
		return fmt.Errorf("update collection attachment bytes: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit attachment accounting: %w", err)
	}
	return nil
}

// ResetCollectionAttachmentBytes zeroes the collection's attachment counter.
// Import rollback calls it after wiping the collection's attachment rows so a
// retry starts from the pre-import state.
func (r *AttachmentRepo) ResetCollectionAttachmentBytes(ctx context.Context, gid uuid.UUID) error {
	return r.db.Group.UpdateOneID(gid).SetAttachmentBytes(0).Exec(ctx)
}

// deleteBlob removes a blob written by an upload that did not become a row.
func (r *AttachmentRepo) deleteBlob(ctx context.Context, relativePath string) {
	if err := r.DeleteBlob(ctx, relativePath); err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to remove orphaned attachment blob")
	}
}

type (
	ItemAttachment struct {
		ID        uuid.UUID       `json:"id"`
		CreatedAt time.Time       `json:"createdAt"`
		UpdatedAt time.Time       `json:"updatedAt"`
		Type      string          `json:"type"`
		Primary   bool            `json:"primary"`
		Path      string          `json:"path"`
		Title     string          `json:"title"`
		MimeType  string          `json:"mimeType,omitempty"`
		Thumbnail *ent.Attachment `json:"thumbnail,omitempty"`
	}

	ItemAttachmentUpdate struct {
		ID      uuid.UUID `json:"-"`
		Type    string    `json:"type"`
		Title   string    `json:"title"`
		Primary bool      `json:"primary"`
	}

	ItemCreateAttachment struct {
		Title   string    `json:"title"`
		Content io.Reader `json:"content"`
	}
)

const MimeTypeLinkURL = "link/url"

var externalLinkMimeTypes = []string{
	MimeTypeLinkURL,
}

func MimeTypeForSourceType(sourceType string) (string, bool) {
	switch sourceType {
	case "link":
		return MimeTypeLinkURL, true
	default:
		return "", false
	}
}

func isExternalLink(mimeType string) bool {
	for _, m := range externalLinkMimeTypes {
		if m == mimeType {
			return true
		}
	}
	return false
}

const attachmentDocumentsDir = "documents"

// collectionDocumentsPrefix is the canonical blob-key prefix that owns a
// collection's attachments.
func collectionDocumentsPrefix(gid uuid.UUID) string {
	return gid.String() + "/" + attachmentDocumentsDir + "/"
}

// canonicalCollectionPath normalizes a stored attachment key and verifies that
// it names a blob inside gid's documents namespace. It accepts the
// forward-slash form used by current versions and the backslash-separated form
// written by older Windows builds, so existing self-host rows stay readable.
func canonicalCollectionPath(gid uuid.UUID, raw string) (string, bool) {
	key := pathpkg.Clean(normalizePath(raw))
	if !strings.HasPrefix(key, collectionDocumentsPrefix(gid)) {
		return "", false
	}
	return key, true
}

// thumbnailBelongsToCollection reports whether child is a thumbnail whose blob
// lives in gid, the collection that owns the parent attachment's entity. The
// attachment_thumbnail FK carries no group component, so delivery and
// summaries must validate the key against the entity's collection rather than
// trusting a value stored on the parent attachment.
func thumbnailBelongsToCollection(gid uuid.UUID, child *ent.Attachment) bool {
	if gid == uuid.Nil || child == nil || child.Type != attachment.TypeThumbnail {
		return false
	}
	_, ok := canonicalCollectionPath(gid, child.Path)
	return ok
}

// attachmentPathInCollection returns the canonical blob key for an attachment
// in gid. External links keep their URL, which is not a blob key.
func attachmentPathInCollection(gid uuid.UUID, attachment *ent.Attachment) (string, bool) {
	if isExternalLink(attachment.MimeType) {
		return attachment.Path, true
	}
	return canonicalCollectionPath(gid, attachment.Path)
}

func ToItemAttachment(attachment *ent.Attachment, gid uuid.UUID) ItemAttachment {
	thumbnail := attachment.Edges.Thumbnail
	if thumbnail == nil {
		thumbnail = attachment.QueryThumbnail().FirstX(context.Background())
	}
	if thumbnail != nil && thumbnailBelongsToCollection(gid, thumbnail) {
		canonical, _ := canonicalCollectionPath(gid, thumbnail.Path)
		copied := *thumbnail
		copied.Path = canonical
		thumbnail = &copied
	} else {
		thumbnail = nil
	}

	path, ok := attachmentPathInCollection(gid, attachment)
	if !ok {
		log.Warn().Str("event", oplog.EventAttachmentLifecycle).
			Str("attachment_id", attachment.ID.String()).
			Str("group_id", gid.String()).
			Msg("hiding an attachment path outside the requested collection")
		path = ""
	}

	return ItemAttachment{
		ID:        attachment.ID,
		CreatedAt: attachment.CreatedAt,
		UpdatedAt: attachment.UpdatedAt,
		Type:      attachment.Type.String(),
		Primary:   attachment.Primary,
		Path:      path,
		Title:     attachment.Title,
		MimeType:  attachment.MimeType,
		Thumbnail: thumbnail,
	}
}

// normalizePath converts backslashes to forward slashes and trims slashes from both ends
// This ensures consistent path separators for blob storage which expects forward slashes
func normalizePath(path string) string {
	path = strings.ReplaceAll(path, "\\", "/")
	return strings.Trim(path, "/")
}

// legacyFlatPathToken is the gocloud fileblob escape sequence for a backslash
// (0x5c). On Windows, pre-v0.22.1 attachment keys built with filepath.Join used
// "\" as the path separator; fileblob escaped that to this token, so files were
// stored as flat names at the bucket root. v0.22.1+ uses "/" so files now live
// in real subdirectories.
const legacyFlatPathToken = "__0x5c__"

// bucketLocalDir returns the absolute on-disk directory backing the fileblob
// bucket, or "" if the storage backend is not a file:// URL.
func (r *AttachmentRepo) bucketLocalDir() (string, error) {
	cs := r.storage.ConnString
	if !strings.HasPrefix(cs, "file://") {
		return "", nil
	}
	// Homebox-specific shortcut for "relative to cwd".
	if strings.HasPrefix(cs, "file:///./") {
		return filepath.Abs(strings.TrimPrefix(cs, "file:///./"))
	}
	raw := strings.TrimPrefix(cs, "file://")
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	// On Windows a file URL looks like file:///C:/foo, so strip the empty-host
	// leading slash before treating the rest as a native path.
	if runtime.GOOS == "windows" && len(raw) >= 3 && raw[0] == '/' && raw[2] == ':' {
		raw = raw[1:]
	}
	return filepath.Abs(raw)
}

// MigrateLegacyFlatPaths renames attachment files written by older homebox
// versions on Windows from a flat-escaped layout into a real subdirectory
// layout. It is a no-op when the storage backend is not file:// or when no
// matching files are found, so it is safe to run on every startup. Callers
// should gate invocation on runtime.GOOS == "windows" since no other platform
// can produce these files.
func (r *AttachmentRepo) MigrateLegacyFlatPaths() error {
	root, err := r.bucketLocalDir()
	if err != nil {
		return err
	}
	if root == "" {
		return nil
	}
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return nil
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("read bucket root %s: %w", root, err)
	}

	moved, skipped := 0, 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.Contains(name, legacyFlatPathToken) {
			continue
		}

		decoded := strings.ReplaceAll(name, legacyFlatPathToken, string(filepath.Separator))
		oldPath := filepath.Join(root, name)
		newPath := filepath.Join(root, decoded)

		if _, statErr := os.Stat(newPath); statErr == nil {
			log.Warn().Str("event", oplog.EventAttachmentLifecycle).
				Msg("legacy attachment migration: target already exists, leaving source in place")
			skipped++
			continue
		} else if !os.IsNotExist(statErr) {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(statErr)).Msg("legacy attachment migration: failed to stat target")
			skipped++
			continue
		}

		if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("legacy attachment migration: failed to create parent directory")
			skipped++
			continue
		}
		if err := os.Rename(oldPath, newPath); err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("legacy attachment migration: failed to rename file")
			skipped++
			continue
		}
		moved++
	}

	if moved > 0 || skipped > 0 {
		log.Info().Str("event", oplog.EventAttachmentLifecycle).Int("moved", moved).Int("skipped", skipped).
			Msg("migrated legacy flat-encoded attachment files")
	}
	return nil
}

func (r *AttachmentRepo) path(gid uuid.UUID, hash string) string {
	// Always use forward slashes for consistency across platforms
	// This ensures paths are stored in the database with forward slashes
	return collectionDocumentsPrefix(gid) + hash
}

func (r *AttachmentRepo) fullPath(relativePath string) string {
	// Normalize path separators to forward slashes for blob storage
	// The blob library expects forward slashes in keys regardless of OS
	normalizedRelativePath := normalizePath(relativePath)

	// Always use forward slashes when joining paths for blob storage
	if r.storage.PrefixPath == "" {
		return normalizedRelativePath
	}
	normalizedPrefix := normalizePath(r.storage.PrefixPath)

	if normalizedPrefix == "" {
		return normalizedRelativePath
	}

	return fmt.Sprintf("%s/%s", normalizedPrefix, normalizedRelativePath)
}

func (r *AttachmentRepo) GetFullPath(relativePath string) string {
	return r.fullPath(relativePath)
}

// DeleteBlob removes one blob under the shared storage prefix. It is used by
// collection deletion for export archives and staged imports, which are not
// attachment rows.
func (r *AttachmentRepo) DeleteBlob(ctx context.Context, relativePath string) error {
	if relativePath == "" {
		return nil
	}
	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		return err
	}
	defer func() { _ = bucket.Close() }()
	err = bucket.Delete(ctx, r.fullPath(relativePath))
	if gcerrors.Code(err) == gcerrors.NotFound {
		return nil
	}
	return err
}

func (r *AttachmentRepo) GetConnString() string {
	// Handle the default case for file storage
	// which is file:///./ meaning relative to the current working directory
	if strings.HasPrefix(r.storage.ConnString, "file:///./") {
		dir, err := filepath.Abs(strings.TrimPrefix(r.storage.ConnString, "file:///./"))
		if runtime.GOOS == "windows" {
			dir = fmt.Sprintf("/%s", dir)
		}
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to get absolute path for attachment directory")
			return r.storage.ConnString
		}
		return strings.ReplaceAll(fmt.Sprintf("file://%s?no_tmp_dir=true", dir), "\\", "/")
	} else if strings.HasPrefix(r.storage.ConnString, "file://") {
		// Handle the case for file storage with an absolute path
		// Convert Windows paths to a format compatible with fileblob
		// e.g. file:///C:/path/to/file becomes file:///C/path
		dir := strings.TrimPrefix(strings.ReplaceAll(r.storage.ConnString, "\\", "/"), "file://")
		if runtime.GOOS == "windows" {
			// Remove the colon from the drive letter (in case the user adds it)
			dir = strings.ReplaceAll(dir, ":", "")
			// Ensure the path starts with a slash for Windows compatibility
			dir = fmt.Sprintf("/%s", dir)
		}
		return fmt.Sprintf("file://%s", dir)
	}
	return r.storage.ConnString
}

//nolint:gocyclo // upload accounting, primary-photo switch and history commit stay in one transaction
func (r *AttachmentRepo) Create(ctx context.Context, itemID uuid.UUID, doc ItemCreateAttachment, typ attachment.Type, primary bool) (*ent.Attachment, error) {
	ctx, span := otel.Tracer("data").Start(ctx, "repo.AttachmentRepo.Create")
	defer span.End()

	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}

	// If there is an error during file creation rollback the database
	defer func() {
		if v := recover(); v != nil {
			err := tx.Rollback()
			if err != nil {
				return
			}
		}
	}()

	bldrId := uuid.New()

	bldr := tx.Attachment.Create().
		SetID(bldrId).
		SetCreatedAt(time.Now()).
		SetUpdatedAt(time.Now()).
		SetType(typ).
		SetEntityID(itemID).
		SetTitle(doc.Title)

	// Get the group ID for the item the attachment is being created for
	itemGroup, err := tx.Entity.Query().QueryGroup().Where(group.HasEntitiesWith(entity.ID(itemID))).First(ctx)
	if err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to get item group")
		err := tx.Rollback()
		if err != nil {
			return nil, err
		}
		return nil, err
	}

	var previousPrimary []*ent.Attachment
	if typ == attachment.TypePhoto && primary {
		previousPrimary, err = loadPrimaryAttachmentRows(ctx, tx, itemGroup.ID, itemID, bldrId)
		if err != nil {
			if rollbackErr := tx.Rollback(); rollbackErr != nil {
				return nil, rollbackErr
			}
			return nil, err
		}
		bldr = bldr.SetPrimary(true)
		err := tx.Attachment.Update().
			Where(
				attachment.HasEntityWith(entity.ID(itemID)),
				attachment.IDNEQ(bldrId),
			).
			SetPrimary(false).
			Exec(ctx)
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to remove primary from other attachments")
			err := tx.Rollback()
			if err != nil {
				return nil, err
			}
			return nil, err
		}
	} else if typ == attachment.TypePhoto {
		// Autoset primary to true if this is the first attachment
		// that is of type photo
		cnt, err := tx.Attachment.Query().
			Where(
				attachment.HasEntityWith(entity.ID(itemID)),
				attachment.TypeEQ(typ),
			).
			Count(ctx)
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to count attachments")
			err := tx.Rollback()
			if err != nil {
				return nil, err
			}
			return nil, err
		}

		if cnt == 0 {
			bldr = bldr.SetPrimary(true)
		}
	}

	content, err := io.ReadAll(doc.Content)
	if err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to read file content")
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return nil, rollbackErr
		}
		return nil, err
	}
	uploadResult, contentMD5 := r.describeUpload(itemGroup.ID, content)

	// The owner's commercial allowance is checked against all of their
	// collections before the collection's technical ceiling. Both run in this
	// transaction, so a rejected upload reserves nothing.
	if err := ensureCommercialAttachmentGrowth(ctx, tx, itemGroup.ID, uploadResult.Path, uploadResult.Size); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return nil, rollbackErr
		}
		return nil, err
	}

	// Account the bytes before writing the blob. A rejected or interrupted
	// upload leaves the transaction without a committed reservation.
	rowBytes, reusesBlob, err := r.reserveBytes(ctx, tx, itemGroup.ID, uploadResult.Path, uploadResult.Size)
	if err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return nil, rollbackErr
		}
		return nil, err
	}
	cleanupBlob := func() {
		if !reusesBlob {
			r.deleteBlob(context.WithoutCancel(ctx), uploadResult.Path)
		}
	}

	if err := r.writeUpload(ctx, uploadResult, content, contentMD5); err != nil {
		cleanupBlob()
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return nil, rollbackErr
		}
		return nil, err
	}

	bldr = bldr.SetMimeType(uploadResult.ContentType).
		SetPath(uploadResult.Path).
		SetSizeBytes(rowBytes)

	attachmentDb, err := bldr.Save(ctx)
	if err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to save attachment to database")
		cleanupBlob()
		err = tx.Rollback()
		if err != nil {
			return nil, err
		}
		return nil, err
	}

	if err := recordAttachmentCreatedHistory(ctx, tx, itemGroup.ID, itemID, previousPrimary, attachmentDb); err != nil {
		cleanupBlob()
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return nil, rollbackErr
		}
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		// A commit error is ambiguous: the transaction may have committed. Do
		// not delete a blob that a committed row might now reference.
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to commit transaction")
		return nil, err
	}

	if r.thumbnail.Enabled {
		pubsubString, err := utils.GenerateSubPubConn(r.pubSubConn, "thumbnails")
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to generate pubsub connection string")
			return nil, err
		}
		topic, err := pubsub.OpenTopic(ctx, pubsubString)
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to open pubsub topic")
			return nil, err
		}

		err = topic.Send(ctx, &pubsub.Message{
			Body: []byte(fmt.Sprintf("attachment_created:%s", attachmentDb.ID.String())),
			Metadata: map[string]string{
				"group_id":                  itemGroup.ID.String(),
				"attachment_id":             attachmentDb.ID.String(),
				offlineAttachmentFieldTitle: doc.Title,
				"path":                      attachmentDb.Path,
			},
		})
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to send message to topic")
			return nil, err
		}
	}

	return attachmentDb, nil
}

func (r *AttachmentRepo) CreateExternalLink(ctx context.Context, entityID uuid.UUID, externalID string, title string, mimeType string, attType attachment.Type) (*ent.Attachment, error) {
	ctx, span := otel.Tracer("data").Start(ctx, "repo.AttachmentRepo.CreateExternalLink")
	defer span.End()

	if attType == "" {
		attType = attachment.TypeAttachment
	}

	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	itemGroup, err := tx.Entity.Query().QueryGroup().Where(group.HasEntitiesWith(entity.ID(entityID))).First(ctx)
	if err != nil {
		return nil, err
	}

	att, err := tx.Attachment.Create().
		SetID(uuid.New()).
		SetCreatedAt(time.Now()).
		SetUpdatedAt(time.Now()).
		SetType(attType).
		SetEntityID(entityID).
		SetTitle(title).
		SetPath(externalID).
		SetMimeType(mimeType).
		SetPrimary(false).
		Save(ctx)
	if err != nil {
		return nil, err
	}

	newSnapshot := attachmentHistorySnapshotFromRow(att)
	changes := appendAttachmentHistoryChange(nil, nil, &newSnapshot)
	if err := recordRelatedEntityHistory(ctx, tx, itemGroup.ID, entityID, nil, changes); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return att, nil
}

// getScoped loads an attachment that belongs to gid. When entityID is
// non-nil, the attachment itself (or, for a thumbnail, the attachment that
// owns the thumbnail edge) must also belong to that entity.
func (r *AttachmentRepo) getScoped(ctx context.Context, gid uuid.UUID, id uuid.UUID, entityID *uuid.UUID) (*ent.Attachment, error) {
	ownerPred := attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid)))
	if entityID != nil {
		ownerPred = attachment.HasEntityWith(
			entity.ID(*entityID),
			entity.HasGroupWith(group.ID(gid)),
		)
	}

	att, err := r.db.Attachment.
		Query().
		Where(
			attachment.ID(id),
			attachment.Or(
				attachment.And(
					attachment.TypeEQ(attachment.TypeThumbnail),
					attachment.HasThumbnailWith(ownerPred),
				),
				attachment.And(
					attachment.TypeNEQ(attachment.TypeThumbnail),
					ownerPred,
				),
			),
		).
		WithEntity().
		WithThumbnail().
		Only(ctx)
	if err != nil {
		return nil, err
	}

	// External links have no blob key; the handler redirects instead. Every
	// blob-backed attachment must resolve to a key owned by this collection.
	if isExternalLink(att.MimeType) && att.Type != attachment.TypeThumbnail {
		return att, nil
	}
	canonical, ok := canonicalCollectionPath(gid, att.Path)
	if !ok {
		log.Warn().Str("event", oplog.EventAttachmentLifecycle).
			Str("attachment_id", id.String()).
			Str("group_id", gid.String()).
			Msg("attachment path is outside the requested collection")
		return nil, &ent.NotFoundError{}
	}
	att.Path = canonical
	return att, nil
}

// Get loads an attachment that belongs to the requested collection.
func (r *AttachmentRepo) Get(ctx context.Context, gid uuid.UUID, id uuid.UUID) (*ent.Attachment, error) {
	return r.getScoped(ctx, gid, id, nil)
}

// GetForEntity loads an attachment for the attachment HTTP handler. Both a
// regular attachment and the parent of a thumbnail must belong to the route
// entity in the requested collection.
func (r *AttachmentRepo) GetForEntity(ctx context.Context, gid, entityID, id uuid.UUID) (*ent.Attachment, error) {
	return r.getScoped(ctx, gid, id, &entityID)
}

func (r *AttachmentRepo) Update(ctx context.Context, gid uuid.UUID, id uuid.UUID, data *ItemAttachmentUpdate) (*ent.Attachment, error) {
	return r.updateAttachment(ctx, gid, id, data, data.Title != "")
}

// UpdateWithTitle applies metadata and title edits in one transaction and one
// history revision. It is the repository path used by the attachment update
// service.
func (r *AttachmentRepo) UpdateWithTitle(ctx context.Context, gid uuid.UUID, id uuid.UUID, data *ItemAttachmentUpdate) (*ent.Attachment, error) {
	return r.updateAttachment(ctx, gid, id, data, true)
}

func (r *AttachmentRepo) updateAttachment(ctx context.Context, gid uuid.UUID, id uuid.UUID, data *ItemAttachmentUpdate, updateTitle bool) (*ent.Attachment, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	target, err := tx.Attachment.Query().
		Where(
			attachment.ID(id),
			attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid))),
		).
		WithEntity().
		Only(ctx)
	if err != nil {
		return nil, err
	}
	if target.Edges.Entity == nil {
		return nil, &ent.NotFoundError{}
	}
	entityID := target.Edges.Entity.ID

	typ := attachment.Type(data.Type)
	desiredPrimary := false
	if typ == attachment.TypePhoto {
		desiredPrimary = data.Primary
	}

	var siblings []*ent.Attachment
	if typ == attachment.TypePhoto && desiredPrimary {
		siblings, err = tx.Attachment.Query().
			Where(
				attachment.HasEntityWith(entity.ID(entityID), entity.HasGroupWith(group.ID(gid))),
				attachment.TypeEQ(attachment.TypePhoto),
				attachment.IDNEQ(id),
				attachment.Primary(true),
			).
			All(ctx)
		if err != nil {
			return nil, err
		}
	}

	bldr := tx.Attachment.UpdateOneID(id).
		SetType(typ).
		SetPrimary(desiredPrimary)
	if updateTitle {
		bldr = bldr.SetTitle(data.Title)
	}
	updatedAttachment, err := bldr.Save(ctx)
	if err != nil {
		return nil, err
	}

	// Only remove primary status from other photo attachments when setting a new photo as primary
	if typ == attachment.TypePhoto && desiredPrimary {
		err = tx.Attachment.Update().
			Where(
				attachment.HasEntityWith(entity.ID(entityID)),
				attachment.IDNEQ(updatedAttachment.ID),
				attachment.TypeEQ(attachment.TypePhoto),
			).
			SetPrimary(false).
			Exec(ctx)
		if err != nil {
			return nil, err
		}
	}

	if target.Type != attachment.TypeThumbnail {
		changes := attachmentUpdateHistoryChanges(target, updatedAttachment, siblings)
		if err := recordRelatedEntityHistory(ctx, tx, gid, entityID, nil, changes); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.Get(ctx, gid, id)
}

func (r *AttachmentRepo) Delete(ctx context.Context, gid uuid.UUID, id uuid.UUID) error {
	ctx, span := otel.Tracer("data").Start(ctx, "repo.AttachmentRepo.Delete")
	defer span.End()

	if r.inTx {
		return r.deleteWithin(ctx, nil, gid, id, false)
	}

	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	inner := *r
	inner.db = tx.Client()
	inner.inTx = true
	if err := inner.deleteWithin(ctx, tx, gid, id, true); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteWithin deletes one attachment row and its blob. The caller must hold a
// transaction; the group row is locked first so the "last row for this blob"
// check cannot race with another delete in the same collection.
func (r *AttachmentRepo) deleteWithin(ctx context.Context, tx *ent.Tx, gid uuid.UUID, id uuid.UUID, recordHistory bool) error {
	// A no-op increment locks the group row until commit and does not change
	// the accounted bytes.
	if _, err := r.db.Group.UpdateOneID(gid).AddAttachmentBytes(0).Save(ctx); err != nil {
		return err
	}

	// Validate that the attachment belongs to the specified group
	doc, err := r.db.Attachment.Query().
		Where(
			attachment.ID(id),
			attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid))),
		).
		WithEntity().
		Only(ctx)
	if err != nil {
		return err
	}

	oldSnapshot, entityID := attachmentDeleteHistoryState(doc, recordHistory)
	if err := recordAttachmentDeletedHistory(ctx, tx, gid, entityID, oldSnapshot); err != nil {
		return err
	}

	if isExternalLink(doc.MimeType) {
		return r.db.Attachment.DeleteOneID(id).Exec(ctx)
	}

	canonical, ok := canonicalCollectionPath(gid, doc.Path)
	if !ok {
		log.Warn().Str("event", oplog.EventAttachmentLifecycle).
			Str("attachment_id", id.String()).
			Str("group_id", gid.String()).
			Msg("refusing to delete an attachment outside the requested collection")
		return &ent.NotFoundError{}
	}

	// Count rows that resolve to the same blob. Legacy Windows rows may still
	// store backslashes, so include both the stored and canonical forms.
	paths := []string{doc.Path, canonical, strings.ReplaceAll(canonical, "/", "\\")}
	all, err := r.db.Attachment.Query().Where(attachment.PathIn(paths...)).All(ctx)
	if err != nil {
		return err
	}
	blobBytes := maxAttachmentSize(all)
	// If this is the last attachment for this path, delete the file
	if len(all) == 1 {
		// Only follow the thumbnail edge to a row whose blob lives under this
		// group's prefix. The attachment_thumbnail FK is id-only, so a row
		// that was linked to another group's thumbnail (e.g. via a crafted
		// import) must not be able to delete that group's blob or row.
		thumb, err := doc.QueryThumbnail().First(ctx)
		if err != nil && !ent.IsNotFound(err) {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to query thumbnail for attachment")
			return err
		}
		var thumbCanonical string
		if thumb != nil {
			thumbCanonical, ok = canonicalCollectionPath(gid, thumb.Path)
			if !ok {
				log.Warn().Str("event", oplog.EventAttachmentLifecycle).
					Str("attachment_id", id.String()).
					Str("thumbnail_id", thumb.ID.String()).
					Msg("refusing to delete a thumbnail outside the requested collection")
				thumb = nil
			}
		}
		if thumb != nil {
			// If any other attachment row still points at this thumbnail,
			// just unlink ours and leave the shared row and blob alone.
			others, err := r.db.Attachment.Query().
				Where(
					attachment.IDNEQ(doc.ID),
					func(s *entsql.Selector) {
						s.Where(entsql.EQ(s.C(attachment.ThumbnailColumn), thumb.ID))
					},
				).
				Count(ctx)
			if err != nil {
				return err
			}
			if others > 0 {
				_ = doc.Update().SetNillableThumbnailID(nil).SaveX(ctx)
				thumb = nil
			}
		}
		if thumb != nil {
			// Only the last row for a shared thumbnail key releases its bytes.
			othersOnPath, err := r.db.Attachment.Query().
				Where(
					attachment.PathIn(blobPathVariants(thumbCanonical)...),
					attachment.IDNEQ(thumb.ID),
				).
				Count(ctx)
			if err != nil {
				return err
			}
			thumbBucket, err := blob.OpenBucket(ctx, r.GetConnString())
			if err != nil {
				log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to open bucket for thumbnail deletion")
				return err
			}
			err = thumbBucket.Delete(ctx, r.fullPath(thumbCanonical))
			if err != nil {
				return err
			}
			_ = doc.Update().SetNillableThumbnailID(nil).SaveX(ctx)
			_ = thumb.Update().SetNillableThumbnailID(nil).SaveX(ctx)
			err = r.db.Attachment.DeleteOneID(thumb.ID).Exec(ctx)
			if err != nil {
				return err
			}
			if othersOnPath == 0 {
				if err := r.releaseBytes(ctx, gid, thumb.SizeBytes); err != nil {
					return err
				}
			}
		}
		bucket, err := blob.OpenBucket(ctx, r.GetConnString())
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to open bucket")
			return err
		}
		defer func(bucket *blob.Bucket) {
			err := bucket.Close()
			if err != nil {
				log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to close bucket")
			}
		}(bucket)
		err = bucket.Delete(ctx, r.fullPath(canonical))
		if err != nil {
			return err
		}
	}

	if err := r.db.Attachment.DeleteOneID(id).Exec(ctx); err != nil {
		return err
	}
	if len(all) == 1 {
		if err := r.releaseBytes(ctx, gid, blobBytes); err != nil {
			return err
		}
	}
	return nil
}

func (r *AttachmentRepo) Rename(ctx context.Context, gid uuid.UUID, id uuid.UUID, title string) (*ent.Attachment, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	target, err := tx.Attachment.Query().
		Where(
			attachment.ID(id),
			attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid))),
		).
		WithEntity().
		Only(ctx)
	if err != nil {
		return nil, err
	}

	updated, err := tx.Attachment.UpdateOneID(id).SetTitle(title).Save(ctx)
	if err != nil {
		return nil, err
	}

	if target.Type != attachment.TypeThumbnail && target.Edges.Entity != nil {
		oldSnapshot := attachmentHistorySnapshotFromRow(target)
		newSnapshot := attachmentHistorySnapshotFromRow(updated)
		changes := appendAttachmentHistoryChange(nil, &oldSnapshot, &newSnapshot)
		if err := recordRelatedEntityHistory(ctx, tx, gid, target.Edges.Entity.ID, nil, changes); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return updated, nil
}

//nolint:gocyclo
func (r *AttachmentRepo) CreateThumbnail(ctx context.Context, groupId, attachmentId uuid.UUID) error {
	ctx, span := otel.Tracer("data").Start(ctx, "repo.AttachmentRepo.CreateThumbnail")
	defer span.End()

	log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("starting thumbnail creation")
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	// Always end the transaction, whatever the return path
	// After a successful Commit this is a no-op (returns sql.ErrTxDone)
	defer func() { _ = tx.Rollback() }()
	// If there is an error during file creation rollback the database
	defer func() {
		if v := recover(); v != nil {
			err := tx.Rollback()
			if err != nil {
				return
			}
		}
	}()

	log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("resolving authoritative attachment")
	parent, err := tx.Attachment.
		Query().
		Where(
			attachment.ID(attachmentId),
			attachment.TypeNEQ(attachment.TypeThumbnail),
			attachment.HasEntityWith(entity.HasGroupWith(group.ID(groupId))),
		).
		WithThumbnail().
		Only(ctx)
	if err != nil {
		return err
	}
	if isExternalLink(parent.MimeType) {
		return fmt.Errorf("cannot create a thumbnail for external link attachment %s", attachmentId)
	}
	canonicalPath, ok := canonicalCollectionPath(groupId, parent.Path)
	if !ok {
		log.Warn().Str("event", oplog.EventAttachmentLifecycle).
			Str("attachment_id", attachmentId.String()).
			Str("group_id", groupId.String()).
			Msg("refusing to create a thumbnail outside the requested collection")
		return fmt.Errorf("attachment %s path is outside collection %s", attachmentId, groupId)
	}

	// A redelivered job for an attachment that already has a valid thumbnail in
	// this collection is a no-op.
	if parent.Edges.Thumbnail != nil && parent.Edges.Thumbnail.Type == attachment.TypeThumbnail {
		if _, ok := canonicalCollectionPath(groupId, parent.Edges.Thumbnail.Path); ok {
			return nil
		}
	}

	// The attachment row is authoritative for both values, so a stale or
	// crafted queue message cannot redirect the thumbnail.
	title := parent.Title
	path := canonicalPath

	log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("set initial database transaction")
	att := tx.Attachment.Create().
		SetID(uuid.New()).
		SetTitle(fmt.Sprintf("%s-thumb", title)).
		SetType("thumbnail")

	log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("opening original file")
	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to open bucket")
		err := tx.Rollback()
		if err != nil {
			return err
		}
		return err
	}
	defer func(bucket *blob.Bucket) {
		err := bucket.Close()
		if err != nil {
			err := tx.Rollback()
			if err != nil {
				return
			}
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to close bucket")
		}
	}(bucket)

	origFile, err := bucket.Open(r.fullPath(path))
	if err != nil {
		err := tx.Rollback()
		if err != nil {
			return err
		}
		return err
	}
	defer func(file fs.File) {
		err := file.Close()
		if err != nil {
			err := tx.Rollback()
			if err != nil {
				return
			}
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to close file")
		}
	}(origFile)

	log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("stat original file for file size")
	stats, err := origFile.Stat()
	if err != nil {
		err := tx.Rollback()
		if err != nil {
			return err
		}
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to stat original file")
		return err
	}

	if stats.Size() > 100*1024*1024 {
		return fmt.Errorf("original file %s is too large to create a thumbnail", title)
	}

	log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("reading original file content")
	// Use LimitReader as a safety measure to prevent reading more than 100MB
	// even if the stat size is incorrect or tampered
	limitedReader := io.LimitReader(origFile, 100*1024*1024)
	contentBytes, err := io.ReadAll(limitedReader)
	if err != nil {
		err := tx.Rollback()
		if err != nil {
			return err
		}
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to read original file content")
		return err
	}

	log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("detecting content type of original file")
	contentType := http.DetectContentType(contentBytes[:min(512, len(contentBytes))])

	if contentType == mimeTypeOctetStream {
		switch {
		case strings.HasSuffix(title, ".heic") || strings.HasSuffix(title, ".heif"):
			contentType = "image/heic"
		case strings.HasSuffix(title, ".avif"):
			contentType = "image/avif"
		case strings.HasSuffix(title, ".jxl"):
			contentType = "image/jxl"
		}
	}

	// Pre-read orientation once for all image types that support it
	// This avoids re-decoding the metadata for each image type
	var orientation uint16 = 1 // Default orientation
	if contentType != "image/avif" && contentType != "image/jxl" {
		imageMeta, err := imagemeta.Decode(bytes.NewReader(contentBytes))
		if err == nil {
			// imagemeta v1 groups the primary image tags under IFD0 rather than
			// exposing Orientation directly on Exif.
			orientation = uint16(imageMeta.IFD0.Orientation)
		}
		// If error, just use default orientation (1)
	}

	var uploadResult UploadResult
	switch {
	case isImageFile(contentType):
		log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("creating thumbnail for image file")
		img, _, err := image.Decode(bytes.NewReader(contentBytes))
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to decode image file")
			err := tx.Rollback()
			if err != nil {
				log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to rollback transaction")
				return err
			}
			return err
		}
		uploadResult, err = r.processThumbnailFromImage(ctx, groupId, img, title, orientation)
		if err != nil {
			err := tx.Rollback()
			if err != nil {
				return err
			}
			return err
		}
	case contentType == "image/webp":
		log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("creating thumbnail for webp file")
		img, err := webp.Decode(bytes.NewReader(contentBytes))
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to decode webp image")
			err := tx.Rollback()
			if err != nil {
				return err
			}
			return err
		}
		uploadResult, err = r.processThumbnailFromImage(ctx, groupId, img, title, orientation)
		if err != nil {
			err := tx.Rollback()
			if err != nil {
				return err
			}
			return err
		}
	case contentType == "image/avif":
		log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("creating thumbnail for avif file")
		img, err := avif.Decode(bytes.NewReader(contentBytes))
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to decode avif image")
			err := tx.Rollback()
			if err != nil {
				return err
			}
			return err
		}
		uploadResult, err = r.processThumbnailFromImage(ctx, groupId, img, title, uint16(1))
		if err != nil {
			err := tx.Rollback()
			if err != nil {
				return err
			}
			return err
		}
	case contentType == "image/heic" || contentType == "image/heif":
		log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("creating thumbnail for heic file")
		img, err := heic.Decode(bytes.NewReader(contentBytes))
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to decode avif image")
			err := tx.Rollback()
			if err != nil {
				return err
			}
			return err
		}
		uploadResult, err = r.processThumbnailFromImage(ctx, groupId, img, title, orientation)
		if err != nil {
			err := tx.Rollback()
			if err != nil {
				return err
			}
			return err
		}
	case contentType == "image/jxl":
		log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("creating thumbnail for jpegxl file")
		img, err := jpegxl.Decode(bytes.NewReader(contentBytes))
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to decode avif image")
			err := tx.Rollback()
			if err != nil {
				return err
			}
			return err
		}
		uploadResult, err = r.processThumbnailFromImage(ctx, groupId, img, title, uint16(1))
		if err != nil {
			err := tx.Rollback()
			if err != nil {
				return err
			}
			return err
		}
	default:
		return fmt.Errorf("file type %s is not supported for thumbnail creation or document thumnails disabled", title)
	}

	// Derived thumbnails occupy collection storage too. They are admitted
	// through the same ceiling; at the limit the attachment stays usable
	// without a thumbnail rather than the upload being rejected retroactively.
	rowBytes, _, err := r.reserveBytes(ctx, tx, groupId, uploadResult.Path, uploadResult.Size)
	if err != nil {
		if _, found, lookupErr := recordedPathBytes(ctx, tx.Attachment.Query(), blobPathVariants(uploadResult.Path)); lookupErr == nil && !found {
			r.deleteBlob(context.WithoutCancel(ctx), uploadResult.Path)
		}
		return err
	}
	att.SetPath(uploadResult.Path).
		SetMimeType("image/webp").
		SetSizeBytes(rowBytes)

	log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("saving thumbnail attachment to database")
	thumbnail, err := att.Save(ctx)
	if err != nil {
		return err
	}

	// A concurrent job may have linked its thumbnail since we read the parent.
	// Only replace the link we actually inspected.
	originalLink := attachment.Not(attachment.HasThumbnail())
	if existing := parent.Edges.Thumbnail; existing != nil {
		originalLink = attachment.HasThumbnailWith(attachment.ID(existing.ID))
	}
	linked, err := tx.Attachment.Update().
		Where(
			attachment.ID(attachmentId),
			attachment.TypeNEQ(attachment.TypeThumbnail),
			attachment.HasEntityWith(entity.HasGroupWith(group.ID(groupId))),
			attachment.PathEQ(parent.Path),
			originalLink,
		).
		SetThumbnailID(thumbnail.ID).
		Save(ctx)
	if err != nil {
		return err
	}
	if linked != 1 {
		return fmt.Errorf("attachment %s changed before its thumbnail could be linked", attachmentId)
	}

	log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("finishing thumbnail creation transaction")
	if err := tx.Commit(); err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to commit transaction")
		return err
	}
	return nil
}

func (r *AttachmentRepo) CreateMissingThumbnails(ctx context.Context, groupId uuid.UUID) (int, error) {
	ctx, span := otel.Tracer("data").Start(ctx, "repo.AttachmentRepo.CreateMissingThumbnails")
	defer span.End()

	attachments, err := r.db.Attachment.Query().
		Where(
			attachment.HasEntityWith(entity.HasGroupWith(group.ID(groupId))),
			attachment.TypeNEQ("thumbnail"),
			attachment.MimeTypeNotIn(externalLinkMimeTypes...),
		).
		All(ctx)
	if err != nil {
		return 0, err
	}

	pubsubString, err := utils.GenerateSubPubConn(r.pubSubConn, "thumbnails")
	if err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to generate pubsub connection string")
		return 0, fmt.Errorf("generate thumbnail topic connection: %w", err)
	}
	topic, err := pubsub.OpenTopic(ctx, pubsubString)
	if err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to open pubsub topic")
		return 0, fmt.Errorf("open thumbnail topic: %w", err)
	}

	count := 0
	for _, attachment := range attachments {
		if r.thumbnail.Enabled {
			if !attachment.QueryThumbnail().ExistX(ctx) {
				if count > 0 && count%100 == 0 {
					time.Sleep(2 * time.Second)
				}
				err = topic.Send(ctx, &pubsub.Message{
					Body: []byte(fmt.Sprintf("attachment_created:%s", attachment.ID.String())),
					Metadata: map[string]string{
						"group_id":                  groupId.String(),
						"attachment_id":             attachment.ID.String(),
						offlineAttachmentFieldTitle: attachment.Title,
						"path":                      attachment.Path,
					},
				})
				if err != nil {
					log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to send message to topic")
					continue
				} else {
					count++
				}
			}
		}
	}

	return count, nil
}

// UploadResult contains the results of uploading a file
type UploadResult struct {
	Path        string
	ContentType string
	Size        int64
}

// describeUpload derives the content-addressed storage key and content type
// without writing anything, so callers can check quota before storing bytes.
func (r *AttachmentRepo) describeUpload(groupID uuid.UUID, content []byte) (UploadResult, []byte) {
	hashOut := make([]byte, 32)
	// Derive the blake3 key using the group ID as context.
	blake3.DeriveKey(groupID.String(), content, hashOut)

	contentType := http.DetectContentType(content[:min(512, len(content))])
	sum := md5.Sum(content)
	return UploadResult{
		Path:        r.path(groupID, fmt.Sprintf("%x", hashOut)),
		ContentType: contentType,
		Size:        int64(len(content)),
	}, sum[:]
}

// writeUpload stores an already described payload in the blob bucket.
func (r *AttachmentRepo) writeUpload(ctx context.Context, upload UploadResult, content, contentMD5 []byte) error {
	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to open bucket")
		return err
	}
	defer func(bucket *blob.Bucket) {
		err := bucket.Close()
		if err != nil {
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to close bucket")
		}
	}(bucket)

	options := &blob.WriterOptions{
		ContentType: upload.ContentType,
		ContentMD5:  contentMD5,
	}
	if err := bucket.WriteAll(ctx, r.fullPath(upload.Path), content, options); err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to write file to bucket")
		return err
	}
	return nil
}

func (r *AttachmentRepo) UploadFile(ctx context.Context, itemGroup *ent.Group, doc ItemCreateAttachment) (UploadResult, error) {
	ctx, span := otel.Tracer("data").Start(ctx, "repo.AttachmentRepo.UploadFile")
	defer span.End()

	content, err := io.ReadAll(doc.Content)
	if err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to read file content")
		return UploadResult{}, err
	}

	upload, contentMD5 := r.describeUpload(itemGroup.ID, content)
	if err := r.writeUpload(ctx, upload, content, contentMD5); err != nil {
		return UploadResult{}, err
	}
	return upload, nil
}

func isImageFile(mimetype string) bool {
	// Check file extension for image types
	return strings.Contains(mimetype, "image/jpeg") || strings.Contains(mimetype, "image/png") || strings.Contains(mimetype, "image/gif")
}

// calculateThumbnailDimensions calculates new dimensions that preserve aspect ratio
// while fitting within the configured maximum width and height
func calculateThumbnailDimensions(origWidth, origHeight, maxWidth, maxHeight int) (int, int) {
	if origWidth <= maxWidth && origHeight <= maxHeight {
		return origWidth, origHeight
	}

	// Calculate scaling factors for both dimensions
	scaleX := float64(maxWidth) / float64(origWidth)
	scaleY := float64(maxHeight) / float64(origHeight)

	// Use the smaller scaling factor to ensure both dimensions fit
	scale := scaleX
	if scaleY < scaleX {
		scale = scaleY
	}

	newWidth := int(float64(origWidth) * scale)
	newHeight := int(float64(origHeight) * scale)

	// Ensure we don't get zero dimensions
	if newWidth < 1 {
		newWidth = 1
	}
	if newHeight < 1 {
		newHeight = 1
	}

	return newWidth, newHeight
}

// processThumbnailFromImage handles the common thumbnail processing logic after image decoding
// Returns the thumbnail file path or an error
func (r *AttachmentRepo) processThumbnailFromImage(ctx context.Context, groupId uuid.UUID, img image.Image, title string, orientation uint16) (UploadResult, error) {
	ctx, span := otel.Tracer("data").Start(ctx, "repo.AttachmentRepo.processThumbnailFromImage")
	defer span.End()

	bounds := img.Bounds()

	_, exifSpan := otel.Tracer("data").Start(ctx, "repo.AttachmentRepo.processThumbnailFromImage.exif")
	// Apply EXIF orientation if needed
	if orientation > 1 {
		img = utils.ApplyOrientation(img, orientation)
		bounds = img.Bounds()
	}
	exifSpan.End()

	_, resizeSpan := otel.Tracer("data").Start(ctx, "repo.AttachmentRepo.processThumbnailFromImage.resize")
	newWidth, newHeight := calculateThumbnailDimensions(bounds.Dx(), bounds.Dy(), r.thumbnail.Width, r.thumbnail.Height)
	dst := image.NewRGBA(image.Rect(0, 0, newWidth, newHeight))
	draw.CatmullRom.Scale(dst, dst.Rect, img, img.Bounds(), draw.Over, nil)
	resizeSpan.End()

	_, encodeSpan := otel.Tracer("data").Start(ctx, "repo.AttachmentRepo.processThumbnailFromImage.encode")
	buf := new(bytes.Buffer)
	err := webp.Encode(buf, dst, webp.Options{Quality: 80, Lossless: false})
	if err != nil {
		return UploadResult{}, err
	}
	contentBytes := buf.Bytes()
	encodeSpan.End()

	log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("uploading thumbnail file")
	// Get the group for uploading the thumbnail
	group, err := r.db.Group.Get(ctx, groupId)
	if err != nil {
		return UploadResult{}, err
	}

	uploadResult, err := r.UploadFile(ctx, group, ItemCreateAttachment{
		Title:   fmt.Sprintf("%s-thumb", title),
		Content: bytes.NewReader(contentBytes),
	})
	if err != nil {
		log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to upload thumbnail file")
		return UploadResult{}, err
	}

	return uploadResult, nil
}

// VerifyCollectionAttachments checks that every original and thumbnail row in
// one collection points at an object of that same collection and, when the row
// recorded a size, that the stored size matches. It returns an empty reason on
// success, or a human-readable refusal reason. A storage error is returned as
// an error because the collection cannot be verified at all then.
//
// The whole-archive checksum protects the archive in storage and transfer; it
// cannot detect a file that was already missing or corrupt at the copy point.
// This pass is what makes that damage visible before file delivery reopens.
func (r *AttachmentRepo) VerifyCollectionAttachments(ctx context.Context, gid uuid.UUID) (string, error) {
	rows, err := r.db.Attachment.Query().
		Where(attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid)))).
		WithThumbnail().
		All(ctx)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", nil
	}

	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		return "", err
	}
	defer func() { _ = bucket.Close() }()

	check := func(path string, size int64) (string, error) {
		full := r.fullPath(path)
		attrs, err := bucket.Attributes(ctx, full)
		if err != nil {
			if gcerrors.Code(err) == gcerrors.NotFound {
				return "stored file " + path + " is missing", nil
			}
			return "", err
		}
		if size > 0 && attrs.Size != size {
			return fmt.Sprintf("stored file %s is %d bytes but the row records %d", path, attrs.Size, size), nil
		}
		return "", nil
	}

	for _, row := range rows {
		if isExternalLink(row.MimeType) {
			continue
		}
		path, ok := attachmentPathInCollection(gid, row)
		if !ok {
			return "attachment " + row.ID.String() + " points outside the collection", nil
		}
		if reason, err := check(path, row.SizeBytes); err != nil || reason != "" {
			return reason, err
		}
		thumbnail := row.Edges.Thumbnail
		if thumbnail == nil || thumbnail.Type != attachment.TypeThumbnail {
			continue
		}
		thumbPath, ok := canonicalCollectionPath(gid, thumbnail.Path)
		if !ok {
			return "thumbnail " + thumbnail.ID.String() + " points outside the collection", nil
		}
		if reason, err := check(thumbPath, thumbnail.SizeBytes); err != nil || reason != "" {
			return reason, err
		}
	}
	return "", nil
}

// PurgeCollectionStorage deletes every blob under the collection's prefix,
// including attachments, thumbnails, export archives and staged imports.
// Listing the prefix also removes orphaned files left by a previous partial
// cleanup or an unfinished background job.
func (r *AttachmentRepo) PurgeCollectionStorage(ctx context.Context, gid uuid.UUID) error {
	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		return err
	}
	defer func() { _ = bucket.Close() }()

	prefix := r.GetFullPath(gid.String() + "/")
	iter := bucket.List(&blob.ListOptions{Prefix: prefix})
	var errs []error
	for {
		entry, err := iter.Next(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if gcerrors.Code(err) == gcerrors.Unimplemented {
				// Some remote backends cannot list; the row-based deletes
				// already removed every referenced file in that case.
				return nil
			}
			errs = append(errs, err)
			break
		}
		if entry.IsDir {
			continue
		}
		if err := bucket.Delete(ctx, entry.Key); err != nil && gcerrors.Code(err) != gcerrors.NotFound {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
