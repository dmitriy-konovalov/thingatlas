package repo

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/maintenanceentry"
)

type offlineEntityDeletePayload struct {
	EntityID        uuid.UUID `json:"entityId"`
	ExpectedVersion string    `json:"expectedVersion"`
}

type offlineDeleteFilePlan struct {
	DeleteRowIDs []uuid.UUID
	BlobPaths    []string
	ReleaseBytes int64
}

//nolint:gocyclo // delete validation, attachment cascade, receipt and durable file task stay in one transaction
func handleOfflineEntityDelete(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineEntityDeletePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{"entityExists": true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.EntityID == uuid.Nil || strings.TrimSpace(payload.ExpectedVersion) == "" {
		return offlineRejected("invalid_request", "invalid_delete_payload"), nil
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	target := findOfflineSnapshotEntity(snapshot, payload.EntityID)
	if target == nil {
		return offlineRecordMissingConflict(offlineEntityRecordType, payload.EntityID, offlineRecordSelection{}), nil
	}
	targetSelection := offlineRecordSelection{EntityIDs: []uuid.UUID{payload.EntityID}}
	if target.Version != payload.ExpectedVersion {
		return offlineVersionMismatchConflict(payload.EntityID, payload.ExpectedVersion, target.Version, targetSelection), nil
	}

	filePlan, err := planOfflineEntityDeleteFiles(c.ctx, c.tx, c.gid, payload.EntityID)
	if err != nil {
		if errors.Is(err, errOfflineAttachmentPathInvalid) {
			return offlineRejected("rule_violation", "attachment_path_invalid"), nil
		}
		return offlineCommandApplyResult{}, err
	}

	maintenanceIDs, err := c.tx.MaintenanceEntry.Query().
		Where(maintenanceentry.HasEntityWith(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid)))).
		IDs(c.ctx)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	if maintenanceIDs == nil {
		maintenanceIDs = []uuid.UUID{}
	}
	sort.Slice(maintenanceIDs, func(i, j int) bool { return maintenanceIDs[i].String() < maintenanceIDs[j].String() })

	affectedIDs := []uuid.UUID{}
	if target.ParentID != nil {
		affectedIDs = append(affectedIDs, *target.ParentID)
	}
	for _, item := range snapshot.Entities {
		if item.ID == payload.EntityID {
			continue
		}
		if (item.ParentID != nil && *item.ParentID == payload.EntityID) ||
			(item.LocationID != nil && *item.LocationID == payload.EntityID) {
			affectedIDs = append(affectedIDs, item.ID)
		}
	}

	if err := deleteOfflineEntityAttachmentsScoped(c.ctx, c.tx, c.gid, payload.EntityID, filePlan); err != nil {
		return offlineCommandApplyResult{}, err
	}
	if filePlan.ReleaseBytes > 0 {
		groupRow, groupErr := c.tx.Group.Query().Where(group.ID(c.gid)).Only(c.ctx)
		if groupErr != nil {
			return offlineCommandApplyResult{}, groupErr
		}
		nextBytes := groupRow.AttachmentBytes - filePlan.ReleaseBytes
		if nextBytes < 0 {
			nextBytes = 0
		}
		if _, err := c.tx.Group.UpdateOneID(c.gid).SetAttachmentBytes(nextBytes).Save(c.ctx); err != nil {
			return offlineCommandApplyResult{}, err
		}
	}
	if len(filePlan.BlobPaths) > 0 {
		if err := insertOfflineFileTask(
			c.ctx, c.tx, c.gid, c.principalID, envelope.CommandID,
			offlineFileTaskKindCleanupDelete, filePlan.BlobPaths,
		); err != nil {
			return offlineCommandApplyResult{}, err
		}
	}

	affected, err := c.tx.Entity.Delete().
		Where(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid))).
		Exec(c.ctx)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	if affected != 1 {
		return offlineCommandApplyResult{}, &ent.NotFoundError{}
	}

	removed := emptyOfflineRemovedRecords()
	removed.Entities = []uuid.UUID{payload.EntityID}
	removed.MaintenanceEntries = maintenanceIDs
	removed.Attachments = filePlan.DeleteRowIDs
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: offlineRecordSelection{EntityIDs: uniqueUUIDs(affectedIDs)},
		Removed:         &removed,
	}, nil
}

// deleteOfflineEntityAttachmentsScoped deletes the planned attachment rows
// with collection predicates. Thumbnail rows have no entity edge, so their
// scoped predicate follows the parent attachment to a collection entity; they
// are deleted before the target entity's direct rows that reference them.
func deleteOfflineEntityAttachmentsScoped(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID uuid.UUID,
	plan offlineDeleteFilePlan,
) error {
	directIDs := make([]uuid.UUID, 0, len(plan.DeleteRowIDs))
	thumbnailIDs := make([]uuid.UUID, 0, len(plan.DeleteRowIDs))
	rows, err := tx.Attachment.Query().
		Where(attachment.IDIn(plan.DeleteRowIDs...)).
		Select(attachment.FieldID, attachment.FieldType).
		All(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Type == attachment.TypeThumbnail {
			thumbnailIDs = append(thumbnailIDs, row.ID)
		} else {
			directIDs = append(directIDs, row.ID)
		}
	}
	for _, thumbnailID := range thumbnailIDs {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM attachments
			 WHERE id = $1
			   AND id IN (
			       SELECT parent.attachment_thumbnail
			       FROM attachments parent
			       JOIN entities entity ON entity.id = parent.entity_attachments
			       WHERE entity.group_entities = $2
			         AND parent.attachment_thumbnail IS NOT NULL
			   )`,
			thumbnailID, gid,
		); err != nil {
			return err
		}
	}
	if len(directIDs) > 0 {
		if _, err := tx.Attachment.Delete().
			Where(
				attachment.IDIn(directIDs...),
				attachment.HasEntityWith(entity.ID(entityID), entity.HasGroupWith(group.ID(gid))),
			).
			Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

//nolint:gocyclo // shared-blob accounting and thumbnail ownership stay explicit
func planOfflineEntityDeleteFiles(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID uuid.UUID,
) (offlineDeleteFilePlan, error) {
	directRows, err := tx.Attachment.Query().
		Where(attachment.HasEntityWith(entity.ID(entityID), entity.HasGroupWith(group.ID(gid)))).
		WithThumbnail().
		All(ctx)
	if err != nil {
		return offlineDeleteFilePlan{}, err
	}
	if len(directRows) == 0 {
		return offlineDeleteFilePlan{
			DeleteRowIDs: []uuid.UUID{},
			BlobPaths:    []string{},
		}, nil
	}
	collectionRows, err := tx.Attachment.Query().
		Where(attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid)))).
		WithThumbnail().
		All(ctx)
	if err != nil {
		return offlineDeleteFilePlan{}, err
	}

	directSet := map[uuid.UUID]bool{}
	removedRows := map[uuid.UUID]*ent.Attachment{}
	for _, row := range directRows {
		directSet[row.ID] = true
		removedRows[row.ID] = row
	}
	collectionByID := map[uuid.UUID]*ent.Attachment{}
	for _, row := range collectionRows {
		collectionByID[row.ID] = row
		if thumb := row.Edges.Thumbnail; thumb != nil && thumbnailBelongsToCollection(gid, thumb) {
			collectionByID[thumb.ID] = thumb
		}
	}

	for _, row := range directRows {
		if isExternalLink(row.MimeType) {
			continue
		}
		thumb := row.Edges.Thumbnail
		if thumb == nil || directSet[thumb.ID] || !thumbnailBelongsToCollection(gid, thumb) ||
			isExternalLink(thumb.MimeType) {
			continue
		}
		if _, alreadyRemoved := removedRows[thumb.ID]; alreadyRemoved {
			continue
		}
		referencedByRemaining := false
		for _, other := range collectionRows {
			if directSet[other.ID] {
				continue
			}
			if other.Edges.Thumbnail != nil && other.Edges.Thumbnail.ID == thumb.ID {
				referencedByRemaining = true
				break
			}
		}
		if !referencedByRemaining {
			removedRows[thumb.ID] = thumb
		}
	}

	type blobGroup struct {
		maxSize int64
	}
	groupsByPath := map[string]*blobGroup{}
	for _, row := range removedRows {
		if isExternalLink(row.MimeType) {
			continue
		}
		canonical, ok := canonicalCollectionPath(gid, row.Path)
		if !ok {
			return offlineDeleteFilePlan{}, errOfflineAttachmentPathInvalid
		}
		groupInfo := groupsByPath[canonical]
		if groupInfo == nil {
			groupInfo = &blobGroup{}
			groupsByPath[canonical] = groupInfo
		}
		if row.SizeBytes > groupInfo.maxSize {
			groupInfo.maxSize = row.SizeBytes
		}
	}

	remainingPaths := map[string]bool{}
	for id, row := range collectionByID {
		if _, removed := removedRows[id]; removed || isExternalLink(row.MimeType) {
			continue
		}
		if canonical, ok := canonicalCollectionPath(gid, row.Path); ok {
			remainingPaths[canonical] = true
		}
	}

	blobPaths := make([]string, 0, len(groupsByPath))
	var releaseBytes int64
	for canonical, groupInfo := range groupsByPath {
		if remainingPaths[canonical] {
			continue
		}
		blobPaths = append(blobPaths, canonical)
		releaseBytes += groupInfo.maxSize
	}
	sort.Strings(blobPaths)

	removedIDs := make([]uuid.UUID, 0, len(removedRows))
	for id := range removedRows {
		removedIDs = append(removedIDs, id)
	}
	sort.Slice(removedIDs, func(i, j int) bool { return removedIDs[i].String() < removedIDs[j].String() })
	return offlineDeleteFilePlan{
		DeleteRowIDs: removedIDs,
		BlobPaths:    blobPaths,
		ReleaseBytes: releaseBytes,
	}, nil
}
