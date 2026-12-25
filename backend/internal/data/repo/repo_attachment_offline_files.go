package repo

import (
	"context"
	"fmt"
	"io"

	"github.com/google/uuid"
	"gocloud.dev/blob"
	"gocloud.dev/gcerrors"
)

// copyCollectionBlob copies one blob inside gid to a new key inside the same
// collection. Source and destination paths are validated against the
// collection prefix so a crafted row can never read or write another tenant.
func (r *AttachmentRepo) copyCollectionBlob(
	ctx context.Context,
	gid uuid.UUID,
	sourcePath, destinationPath, contentType string,
) error {
	sourceCanonical, ok := canonicalCollectionPath(gid, sourcePath)
	if !ok {
		return fmt.Errorf("source attachment path is outside collection %s", gid)
	}
	destinationCanonical, ok := canonicalCollectionPath(gid, destinationPath)
	if !ok {
		return fmt.Errorf("destination attachment path is outside collection %s", gid)
	}
	if sourceCanonical == destinationCanonical {
		return nil
	}

	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		return err
	}
	defer func() { _ = bucket.Close() }()

	reader, err := bucket.NewReader(ctx, r.fullPath(sourceCanonical), nil)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()

	writer, err := bucket.NewWriter(ctx, r.fullPath(destinationCanonical), &blob.WriterOptions{
		ContentType: contentType,
	})
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(writer, reader)
	closeErr := writer.Close()
	if copyErr != nil || closeErr != nil {
		_ = bucket.Delete(ctx, r.fullPath(destinationCanonical))
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	return nil
}

// deleteCollectionBlob removes one blob inside the requested collection. A
// missing blob is already cleaned up and is not an error, which makes retrying
// a durable cleanup task idempotent.
func (r *AttachmentRepo) deleteCollectionBlob(ctx context.Context, gid uuid.UUID, relativePath string) error {
	canonical, ok := canonicalCollectionPath(gid, relativePath)
	if !ok {
		return fmt.Errorf("attachment path is outside collection %s", gid)
	}
	bucket, err := blob.OpenBucket(ctx, r.GetConnString())
	if err != nil {
		return err
	}
	defer func() { _ = bucket.Close() }()
	err = bucket.Delete(ctx, r.fullPath(canonical))
	if gcerrors.Code(err) == gcerrors.NotFound {
		return nil
	}
	return err
}
