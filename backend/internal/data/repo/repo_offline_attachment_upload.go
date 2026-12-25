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
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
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
	StagingKey       string
	SizeBytes        int64
	SHA256           string
	MD5              []byte
	DetectedMimeType string
	StoredMimeType   string
	Path             string
	AttachmentID     uuid.UUID
	Title            string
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
		ContentType: "application/octet-stream",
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
		StagingKey:       stagingKey,
		SizeBytes:        written,
		SHA256:           hex.EncodeToString(sha.Sum(nil)),
		MD5:              md5Hash.Sum(nil),
		DetectedMimeType: detected,
		Path:             r.path(gid, fmt.Sprintf("%x", derivedKey)),
	}, nil
}

// DiscardOfflineUpload removes one staged upload object. Missing objects are
// ignored so cleanup is safe after a promote or a previous cleanup attempt.
func (r *AttachmentRepo) DiscardOfflineUpload(ctx context.Context, upload OfflineUploadStaging) error {
	if upload.StagingKey == "" {
		return nil
	}
	return r.DeleteBlob(ctx, upload.StagingKey)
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
	defer func() { _ = topic.Shutdown(ctx) }()
	if err := topic.Send(ctx, &pubsub.Message{
		Body: []byte(fmt.Sprintf("attachment_created:%s", attachmentID.String())),
		Metadata: map[string]string{
			"group_id":      gid.String(),
			"attachment_id": attachmentID.String(),
			"title":         title,
			"path":          path,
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
	if upload.StagingKey == "" || upload.Path == "" {
		return errors.New("offline attachment staging is incomplete")
	}
	contentType := upload.StoredMimeType
	if contentType == "" {
		contentType = upload.DetectedMimeType
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		return err
	}
	defer func() { _ = bucket.Close() }()

	source, err := bucket.NewReader(ctx, r.fullPath(upload.StagingKey), nil)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()

	writeCtx, cancelWrite := context.WithCancel(ctx)
	defer cancelWrite()
	writer, err := bucket.NewWriter(writeCtx, r.fullPath(upload.Path), &blob.WriterOptions{
		ContentType: contentType,
		ContentMD5:  upload.MD5,
	})
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(writer, source)
	if copyErr != nil {
		cancelWrite()
		_ = writer.Close()
		return copyErr
	}
	if written != upload.SizeBytes {
		cancelWrite()
		_ = writer.Close()
		return fmt.Errorf("offline attachment staging size changed: got %d want %d", written, upload.SizeBytes)
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return nil
}

// SanitizeAttachmentName applies the existing upload filename rules to a
// client-supplied title. Offline attachment commands use the same sanitizer as
// the ordinary multipart upload handler.
func SanitizeAttachmentName(name string) string {
	name = filepath.Base(name)
	name = strings.ReplaceAll(name, "..", "")
	name = strings.ReplaceAll(name, "/", "")
	name = strings.ReplaceAll(name, "\\", "")
	return name
}

// ParseExternalAttachmentURL validates the safe HTTP(S) link form accepted by
// external-link attachments. User-info URLs are refused so credentials cannot
// be stored in snapshot metadata.
func ParseExternalAttachmentURL(raw string) (*url.URL, bool) {
	u, err := url.ParseRequestURI(strings.TrimSpace(raw))
	if err != nil {
		return nil, false
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return nil, false
	}
	if u.Host == "" || u.User != nil {
		return nil, false
	}
	return u, true
}

// SanitizeExternalAttachmentTitle derives the default link title without query
// parameters, fragments or user information.
func SanitizeExternalAttachmentTitle(raw string) string {
	u, ok := ParseExternalAttachmentURL(raw)
	if !ok {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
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
		detectedBase = "application/octet-stream"
	}
	if declaredBase == "application/octet-stream" {
		if detectedBase == "" {
			return "", false
		}
		return detectedBase, true
	}
	if detectedBase == "application/octet-stream" || detectedBase == declaredBase {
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
