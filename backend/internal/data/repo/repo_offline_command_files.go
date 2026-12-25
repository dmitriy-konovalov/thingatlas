package repo

import (
	"context"
	"errors"
	"sort"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/offlinecommandreceipt"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/offlinefiletask"
)

var errOfflineAttachmentPathInvalid = errors.New("attachment path is outside the collection")

// ensureOfflineDuplicateFileTask records the destination paths a duplicate
// command may write before its database transaction starts. If the transaction
// rolls back or the process stops, the durable task cleans those paths; if the
// receipt committed, the task keeps the files and is removed.
func (r *EntityRepository) ensureOfflineDuplicateFileTask(
	ctx context.Context,
	gid, principalID uuid.UUID,
	envelope OfflineCommandEnvelope,
) error {
	var payload offlineEntityDuplicatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return nil
	}
	if !payload.CopyAttachments || payload.SourceID == uuid.Nil || payload.NewEntityID == uuid.Nil {
		return nil
	}
	sourceRows, err := r.loadOfflineDuplicateSourceAttachments(ctx, r.db, gid, payload.SourceID)
	if err != nil {
		return err
	}
	if len(sourceRows) == 0 {
		return nil
	}
	specs, err := buildOfflineDuplicateAttachmentSpecs(r.attachments, gid, envelope.CommandID, principalID, sourceRows)
	if err != nil {
		if errors.Is(err, errOfflineAttachmentPathInvalid) {
			return nil
		}
		return err
	}
	paths := make([]string, 0, len(specs)*2)
	for _, spec := range specs {
		if spec.OriginalDestPath != "" {
			paths = append(paths, spec.OriginalDestPath)
		}
		if spec.ThumbnailDestPath != "" {
			paths = append(paths, spec.ThumbnailDestPath)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	sort.Strings(paths)
	paths = compactStrings(paths)
	exists, err := r.db.OfflineFileTask.Query().
		Where(
			offlinefiletask.GroupIDEQ(gid),
			offlinefiletask.PrincipalIDEQ(principalID),
			offlinefiletask.CommandIDEQ(envelope.CommandID),
			offlinefiletask.KindEQ(offlinefiletask.KindVerifyDuplicate),
		).
		Exist(ctx)
	if err != nil || exists {
		return err
	}
	_, err = r.db.OfflineFileTask.Create().
		SetGroupID(gid).
		SetPrincipalID(principalID).
		SetCommandID(envelope.CommandID).
		SetKind(offlinefiletask.KindVerifyDuplicate).
		SetPaths(paths).
		Save(ctx)
	if ent.IsConstraintError(err) {
		return nil
	}
	return err
}

// processOfflineFileTasksForCommand finishes the durable file side effects of
// one command after its database transaction ended. It serializes with command
// handlers through the collection row lock, retries idempotent blob deletes
// and returns an error while a task is still pending so the caller retries the
// same command ID.
func (r *EntityRepository) processOfflineFileTasksForCommand(
	ctx context.Context,
	gid, principalID, commandID uuid.UUID,
) error {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	locked, err := tx.ExecContext(ctx, `UPDATE groups SET state_revision = state_revision WHERE id = $1`, gid)
	if err != nil {
		return err
	}
	if affected, rowsErr := locked.RowsAffected(); rowsErr == nil && affected == 0 {
		return tx.Commit()
	}

	tasks, err := tx.OfflineFileTask.Query().
		Where(
			offlinefiletask.GroupIDEQ(gid),
			offlinefiletask.PrincipalIDEQ(principalID),
			offlinefiletask.CommandIDEQ(commandID),
		).
		Order(ent.Asc(offlinefiletask.FieldCreatedAt), ent.Asc(offlinefiletask.FieldID)).
		All(ctx)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		deletePaths := task.Kind == offlinefiletask.KindCleanupDelete
		if task.Kind == offlinefiletask.KindVerifyDuplicate {
			receiptExists, receiptErr := tx.OfflineCommandReceipt.Query().
				Where(
					offlinecommandreceipt.GroupIDEQ(gid),
					offlinecommandreceipt.PrincipalIDEQ(principalID),
					offlinecommandreceipt.CommandIDEQ(commandID),
				).
				Exist(ctx)
			if receiptErr != nil {
				return receiptErr
			}
			deletePaths = !receiptExists
		}
		if deletePaths {
			for _, path := range task.Paths {
				if deleteErr := r.attachments.deleteCollectionBlob(ctx, gid, path); deleteErr != nil {
					return deleteErr
				}
			}
		}
		if err := tx.OfflineFileTask.DeleteOneID(task.ID).Exec(ctx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *EntityRepository) loadOfflineDuplicateSourceAttachments(
	ctx context.Context,
	client *ent.Client,
	gid, sourceID uuid.UUID,
) ([]*ent.Attachment, error) {
	return client.Attachment.Query().
		Where(
			attachment.HasEntityWith(entity.ID(sourceID), entity.HasGroupWith(group.ID(gid))),
		).
		WithThumbnail().
		Order(ent.Asc(attachment.FieldCreatedAt), ent.Asc(attachment.FieldID)).
		All(ctx)
}

type offlineDuplicateAttachmentSpec struct {
	SourceOriginal      *ent.Attachment
	NewOriginalID       uuid.UUID
	OriginalSourcePath  string
	OriginalDestPath    string
	SourceThumbnail     *ent.Attachment
	NewThumbnailID      uuid.UUID
	ThumbnailSourcePath string
	ThumbnailDestPath   string
}

func offlineDuplicateAttachmentID(commandID, principalID, sourceID uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(commandID, []byte("offline-duplicate:"+principalID.String()+":"+sourceID.String()))
}

func offlineDuplicateBlobPath(repo *AttachmentRepo, gid, attachmentID uuid.UUID) string {
	return repo.path(gid, "copy-"+attachmentID.String())
}

func buildOfflineDuplicateAttachmentSpecs(
	repo *AttachmentRepo,
	gid, commandID, principalID uuid.UUID,
	rows []*ent.Attachment,
) ([]offlineDuplicateAttachmentSpec, error) {
	specs := make([]offlineDuplicateAttachmentSpec, 0, len(rows))
	for _, row := range rows {
		spec := offlineDuplicateAttachmentSpec{
			SourceOriginal: row,
			NewOriginalID:  offlineDuplicateAttachmentID(commandID, principalID, row.ID),
		}
		if !isExternalLink(row.MimeType) {
			canonical, ok := canonicalCollectionPath(gid, row.Path)
			if !ok {
				return nil, errOfflineAttachmentPathInvalid
			}
			spec.OriginalSourcePath = canonical
			spec.OriginalDestPath = offlineDuplicateBlobPath(repo, gid, spec.NewOriginalID)
			if thumb := row.Edges.Thumbnail; thumb != nil && thumbnailBelongsToCollection(gid, thumb) {
				canonical, ok = canonicalCollectionPath(gid, thumb.Path)
				if !ok {
					return nil, errOfflineAttachmentPathInvalid
				}
				spec.SourceThumbnail = thumb
				spec.NewThumbnailID = offlineDuplicateAttachmentID(commandID, principalID, thumb.ID)
				spec.ThumbnailSourcePath = canonical
				spec.ThumbnailDestPath = offlineDuplicateBlobPath(repo, gid, spec.NewThumbnailID)
			}
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func compactStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	out := values[:1]
	for _, value := range values[1:] {
		if value != out[len(out)-1] {
			out = append(out, value)
		}
	}
	return out
}
