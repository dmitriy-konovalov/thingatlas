package repo

import (
	"context"
	"errors"
	"sort"
	"strings"

	entgo "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/maintenanceentry"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/offlinefiletask"
)

type offlineEntityDeletePayload struct {
	EntityID        uuid.UUID `json:"entityId"`
	ExpectedVersion string    `json:"expectedVersion"`
}

type offlineDeleteFilePlan struct {
	RemovedAttachmentIDs []uuid.UUID
	DeleteRowIDs         []uuid.UUID
	BlobPaths            []string
	ReleaseBytes         int64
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
		return offlineConflict(
			"record_missing",
			"record_missing",
			[]OfflineCommandConflict{{
				RecordType:     offlineEntityRecordType,
				RecordID:       payload.EntityID,
				Field:          offlineConflictFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}},
			offlineRecordSelection{},
		), nil
	}
	targetSelection := offlineRecordSelection{EntityIDs: []uuid.UUID{payload.EntityID}}
	if target.Version != payload.ExpectedVersion {
		version := target.Version
		return offlineConflict(
			"precondition_conflict",
			"version_mismatch",
			[]OfflineCommandConflict{{
				RecordType:     offlineEntityRecordType,
				RecordID:       payload.EntityID,
				Field:          "version",
				Expected:       payload.ExpectedVersion,
				Current:        target.Version,
				CurrentVersion: &version,
			}},
			targetSelection,
		), nil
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

	if len(filePlan.DeleteRowIDs) > 0 {
		if _, err := c.tx.Attachment.Delete().
			Where(attachment.IDIn(filePlan.DeleteRowIDs...)).
			Exec(c.ctx); err != nil {
			return offlineCommandApplyResult{}, err
		}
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
		_, createErr := c.tx.OfflineFileTask.Create().
			SetGroupID(c.gid).
			SetPrincipalID(c.principalID).
			SetCommandID(envelope.CommandID).
			SetKind(offlinefiletask.KindCleanupDelete).
			SetPaths(filePlan.BlobPaths).
			Save(c.ctx)
		if createErr != nil && !ent.IsConstraintError(createErr) {
			return offlineCommandApplyResult{}, createErr
		}
		if ent.IsConstraintError(createErr) {
			if _, updateErr := c.tx.OfflineFileTask.Update().
				Where(
					offlinefiletask.GroupIDEQ(c.gid),
					offlinefiletask.PrincipalIDEQ(c.principalID),
					offlinefiletask.CommandIDEQ(envelope.CommandID),
					offlinefiletask.KindEQ(offlinefiletask.KindCleanupDelete),
				).
				SetPaths(filePlan.BlobPaths).
				Save(c.ctx); updateErr != nil {
				return offlineCommandApplyResult{}, updateErr
			}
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
	removed.Attachments = filePlan.RemovedAttachmentIDs
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: offlineRecordSelection{EntityIDs: uniqueUUIDs(affectedIDs)},
		Removed:         &removed,
	}, nil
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
			RemovedAttachmentIDs: []uuid.UUID{},
			DeleteRowIDs:         []uuid.UUID{},
			BlobPaths:            []string{},
		}, nil
	}

	directSet := map[uuid.UUID]bool{}
	removedRows := map[uuid.UUID]*ent.Attachment{}
	for _, row := range directRows {
		directSet[row.ID] = true
		removedRows[row.ID] = row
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
		refs, refErr := tx.Attachment.Query().
			Where(func(selector *entgo.Selector) {
				selector.Where(entgo.EQ(selector.C(attachment.ThumbnailColumn), thumb.ID))
			}).
			IDs(ctx)
		if refErr != nil {
			return offlineDeleteFilePlan{}, refErr
		}
		allReferencersRemoved := true
		for _, refID := range refs {
			if !directSet[refID] {
				allReferencersRemoved = false
				break
			}
		}
		if allReferencersRemoved {
			removedRows[thumb.ID] = thumb
		}
	}

	type blobGroup struct {
		maxSize  int64
		variants map[string]bool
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
			groupInfo = &blobGroup{variants: map[string]bool{}}
			groupsByPath[canonical] = groupInfo
		}
		if row.SizeBytes > groupInfo.maxSize {
			groupInfo.maxSize = row.SizeBytes
		}
		groupInfo.variants[row.Path] = true
		groupInfo.variants[canonical] = true
		for _, variant := range blobPathVariants(canonical) {
			groupInfo.variants[variant] = true
		}
	}

	blobPaths := make([]string, 0, len(groupsByPath))
	var releaseBytes int64
	for canonical, groupInfo := range groupsByPath {
		variants := make([]string, 0, len(groupInfo.variants))
		for variant := range groupInfo.variants {
			variants = append(variants, variant)
		}
		candidateIDs, queryErr := tx.Attachment.Query().
			Where(attachment.PathIn(variants...)).
			IDs(ctx)
		if queryErr != nil {
			return offlineDeleteFilePlan{}, queryErr
		}
		remaining := false
		for _, candidateID := range candidateIDs {
			if _, removed := removedRows[candidateID]; !removed {
				remaining = true
				break
			}
		}
		if !remaining {
			blobPaths = append(blobPaths, canonical)
			releaseBytes += groupInfo.maxSize
		}
	}
	sort.Strings(blobPaths)

	removedIDs := make([]uuid.UUID, 0, len(removedRows))
	for id := range removedRows {
		removedIDs = append(removedIDs, id)
	}
	sort.Slice(removedIDs, func(i, j int) bool { return removedIDs[i].String() < removedIDs[j].String() })
	return offlineDeleteFilePlan{
		RemovedAttachmentIDs: removedIDs,
		DeleteRowIDs:         removedIDs,
		BlobPaths:            blobPaths,
		ReleaseBytes:         releaseBytes,
	}, nil
}
