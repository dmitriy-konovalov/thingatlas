package repo

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/pkgs/utils"
	"github.com/zeebo/blake3"
	"gocloud.dev/blob"
	"gocloud.dev/pubsub"
)

// ErrOfflineUploadTooLarge reports a file part that exceeds the configured
// per-upload body limit. The incomplete staging blob is cleaned before this
// error is returned.
var ErrOfflineUploadTooLarge = errors.New("offline upload exceeds the configured size limit")

// ErrOfflineUploadIncomplete reports a multipart file body that ended before
// its declared boundary or failed while reading from the client.
var ErrOfflineUploadIncomplete = errors.New("offline upload body was interrupted")

const offlineAttachmentStagingPrefix = "offline-staging"

const offlineAttachmentPrefixMaxBytes = 512

// OfflineUploadStaging is the verified staged copy of one offline
// attachment.createFile file part. It is never referenced by attachment rows
// until the command transaction commits; the canonical content-addressed blob
// is published only from this copy.
type OfflineUploadStaging struct {
	collectionID     uuid.UUID
	stagingKey       string
	sizeBytes        int64
	sha256           string
	md5              []byte
	detectedMimeType string
	storedMimeType   string
	path             string
}

type offlinePrefixWriter struct {
	buf       *bytes.Buffer
	remaining int
}

func (w *offlinePrefixWriter) Write(p []byte) (int, error) {
	if w.remaining > 0 {
		take := len(p)
		if take > w.remaining {
			take = w.remaining
		}
		_, _ = w.buf.Write(p[:take])
		w.remaining -= take
	}
	return len(p), nil
}

func offlineUploadStagingKey(gid, uploadID uuid.UUID) string {
	return gid.String() + "/" + offlineAttachmentStagingPrefix + "/" + uploadID.String()
}

// StageOfflineUpload streams one attachment file part into hidden staging
// storage while hashing the exact bytes. Staging lives outside the collection
// documents prefix so it is never exposed as an attachment or listed in a
// snapshot. Any read, size or storage failure aborts the writer and removes the
// staging object before returning.
//
//nolint:gocyclo // streaming write, hash collection and abort cleanup stay in one place
func (r *AttachmentRepo) StageOfflineUpload(
	ctx context.Context,
	gid, uploadID uuid.UUID,
	content io.Reader,
	maxBytes int64,
) (OfflineUploadStaging, error) {
	if gid == uuid.Nil || uploadID == uuid.Nil {
		return OfflineUploadStaging{}, errors.New("offline upload requires collection and upload IDs")
	}
	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		return OfflineUploadStaging{}, err
	}
	defer func() { _ = bucket.Close() }()

	stagingKey := offlineUploadStagingKey(gid, uploadID)
	fullKey := r.fullPath(stagingKey)
	writerCtx, cancelWriter := context.WithCancel(ctx)
	defer cancelWriter()

	writer, err := bucket.NewWriter(writerCtx, fullKey, &blob.WriterOptions{
		ContentType: mimeTypeOctetStream,
	})
	if err != nil {
		return OfflineUploadStaging{}, err
	}

	closed := false
	committed := false
	defer func() {
		if committed {
			return
		}
		cancelWriter()
		if !closed {
			closed = true
			_ = writer.Close()
		}
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancelCleanup()
		_ = bucket.Delete(cleanupCtx, fullKey)
	}()

	sha := sha256.New()
	md5Hash := md5.New()
	derive := blake3.NewDeriveKey(gid.String())
	prefix := &bytes.Buffer{}
	sink := io.MultiWriter(
		writer, sha, md5Hash, derive,
		&offlinePrefixWriter{buf: prefix, remaining: offlineAttachmentPrefixMaxBytes},
	)

	var written int64
	buffer := make([]byte, 32*1024)
	for {
		n, readErr := content.Read(buffer)
		if n > 0 {
			written += int64(n)
			if maxBytes > 0 && written > maxBytes {
				return OfflineUploadStaging{}, ErrOfflineUploadTooLarge
			}
			if _, writeErr := sink.Write(buffer[:n]); writeErr != nil {
				return OfflineUploadStaging{}, writeErr
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return OfflineUploadStaging{}, fmt.Errorf("%w: %w", ErrOfflineUploadIncomplete, readErr)
		}
	}
	if err := writer.Close(); err != nil {
		closed = true
		return OfflineUploadStaging{}, err
	}
	closed = true
	committed = true

	derivedKey := derive.Sum(nil)
	detected := http.DetectContentType(prefix.Bytes())

	return OfflineUploadStaging{
		collectionID:     gid,
		stagingKey:       stagingKey,
		sizeBytes:        written,
		sha256:           hex.EncodeToString(sha.Sum(nil)),
		md5:              md5Hash.Sum(nil),
		detectedMimeType: detected,
		path:             r.path(gid, fmt.Sprintf("%x", derivedKey)),
	}, nil
}

// DiscardOfflineUpload removes one staged upload object. Missing objects are
// ignored so cleanup is safe after a promote or a previous cleanup attempt.
func (r *AttachmentRepo) DiscardOfflineUpload(ctx context.Context, gid uuid.UUID, upload OfflineUploadStaging) error {
	if upload.stagingKey == "" {
		return nil
	}
	if gid == uuid.Nil || upload.collectionID != gid ||
		!strings.HasPrefix(upload.stagingKey, gid.String()+"/"+offlineAttachmentStagingPrefix+"/") {
		return errors.New("offline upload staging does not belong to the collection")
	}
	return r.DeleteBlob(ctx, upload.stagingKey)
}

func (r *AttachmentRepo) offlineUploadObjectExists(ctx context.Context, path string) bool {
	if path == "" {
		return false
	}
	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		return false
	}
	defer func() { _ = bucket.Close() }()
	_, err = bucket.Attributes(ctx, r.fullPath(path))
	return err == nil
}

func (r *AttachmentRepo) cleanupOfflinePromotedBlob(ctx context.Context, path string) error {
	if path == "" {
		return nil
	}
	referenced, err := r.db.Attachment.Query().Where(attachment.PathEQ(path)).Exist(ctx)
	if err != nil {
		return err
	}
	if referenced {
		return nil
	}
	return r.DeleteBlob(ctx, path)
}

// notifyOfflineAttachmentCreated enqueues the ordinary derived-thumbnail job
// after the offline attachment transaction commits. Delivery is best effort:
// the accepted attachment and receipt are already durable and must not be
// reported as failed if the optional thumbnail notification cannot be sent.
func (r *AttachmentRepo) notifyOfflineAttachmentCreated(
	ctx context.Context,
	gid, attachmentID uuid.UUID,
	title, path string,
) {
	if !r.thumbnail.Enabled || attachmentID == uuid.Nil {
		return
	}
	pubsubString, err := utils.GenerateSubPubConn(r.pubSubConn, "thumbnails")
	if err != nil {
		log.Warn().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).
			Msg("failed to generate offline attachment thumbnail connection")
		return
	}
	topic, err := pubsub.OpenTopic(ctx, pubsubString)
	if err != nil {
		log.Warn().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).
			Msg("failed to open offline attachment thumbnail topic")
		return
	}
	// The default mem:// driver returns a shared singleton topic per URL.
	// Shutting it down here would make every later REST or offline attachment
	// publish in this process fail with "Topic has been Shutdown".
	if err := topic.Send(ctx, &pubsub.Message{
		Body: []byte(fmt.Sprintf("attachment_created:%s", attachmentID.String())),
		Metadata: map[string]string{
			"group_id":                  gid.String(),
			"attachment_id":             attachmentID.String(),
			offlineAttachmentFieldTitle: title,
			"path":                      path,
		},
	}); err != nil {
		log.Warn().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).
			Msg("failed to enqueue offline attachment thumbnail job")
	}
}

// promoteOfflineUpload publishes the verified staged bytes at their
// content-addressed collection path using the stored content type and digest.
// The target key is deterministic for the exact bytes, so a retry overwrites
// the same object and never creates a second file.
func (r *AttachmentRepo) promoteOfflineUpload(ctx context.Context, upload *OfflineUploadStaging) error {
	if upload == nil {
		return errors.New("offline attachment upload is missing")
	}
	if upload.stagingKey == "" || upload.path == "" {
		return errors.New("offline attachment staging is incomplete")
	}
	contentType := upload.storedMimeType
	if contentType == "" {
		contentType = upload.detectedMimeType
	}
	if contentType == "" {
		contentType = mimeTypeOctetStream
	}

	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		return err
	}
	defer func() { _ = bucket.Close() }()

	source, err := bucket.NewReader(ctx, r.fullPath(upload.stagingKey), nil)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()

	writeCtx, cancelWrite := context.WithCancel(ctx)
	defer cancelWrite()
	writer, err := bucket.NewWriter(writeCtx, r.fullPath(upload.path), &blob.WriterOptions{
		ContentType: contentType,
		ContentMD5:  upload.md5,
	})
	if err != nil {
		return err
	}
	sha := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(writer, sha), source)
	if copyErr != nil {
		cancelWrite()
		_ = writer.Close()
		return copyErr
	}
	if written != upload.sizeBytes {
		cancelWrite()
		_ = writer.Close()
		return fmt.Errorf("offline attachment staging size changed: got %d want %d", written, upload.sizeBytes)
	}
	if hex.EncodeToString(sha.Sum(nil)) != upload.sha256 {
		cancelWrite()
		_ = writer.Close()
		return errors.New("offline attachment staging hash changed")
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return nil
}

// normalizeOfflineUploadMimeType checks the declared MIME type against the
// server-detected content type and returns the media type stored on the row.
// Generic octet-stream on either side is treated as unknown so browsers and
// tests that omit a file type can still upload normal content.
func normalizeOfflineUploadMimeType(declared, detected string) (string, bool) {
	declaredBase, ok := mediaTypeBase(declared)
	if !ok {
		return "", false
	}
	detectedBase, detectedOK := mediaTypeBase(detected)
	if !detectedOK {
		detectedBase = mimeTypeOctetStream
	}
	if declaredBase == mimeTypeOctetStream {
		if detectedBase == "" {
			return "", false
		}
		return detectedBase, true
	}
	if detectedBase == mimeTypeOctetStream || detectedBase == declaredBase {
		return declaredBase, true
	}
	return "", false
}

func mediaTypeBase(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	parsed, _, err := mime.ParseMediaType(trimmed)
	if err != nil || parsed == "" {
		return "", false
	}
	return strings.ToLower(parsed), true
}
