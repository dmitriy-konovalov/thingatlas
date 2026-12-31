package repo

import (
	"context"
	"sort"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

const (
	attachmentHistoryExternalLinkField = "externalLink"
	attachmentHistoryTypeField         = "type"
)

// attachmentHistorySnapshot is the delta shape recorded for one attachment.
type attachmentHistorySnapshot struct {
	ID           uuid.UUID
	Title        string
	Type         string
	Primary      bool
	ExternalLink bool
}

func attachmentHistorySnapshotFromRow(row *ent.Attachment) attachmentHistorySnapshot {
	return attachmentHistorySnapshot{
		ID:           row.ID,
		Title:        row.Title,
		Type:         row.Type.String(),
		Primary:      row.Primary,
		ExternalLink: isExternalLink(row.MimeType),
	}
}

func attachmentHistorySnapshotsEqual(before, after attachmentHistorySnapshot) bool {
	return before.ID == after.ID &&
		before.Title == after.Title &&
		before.Type == after.Type &&
		before.Primary == after.Primary &&
		before.ExternalLink == after.ExternalLink
}

func attachmentHistoryPayload(snapshot attachmentHistorySnapshot) map[string]any {
	return map[string]any{
		"title":                            snapshot.Title,
		"type":                             snapshot.Type,
		offlineAttachmentFieldPrimary:      snapshot.Primary,
		attachmentHistoryExternalLinkField: snapshot.ExternalLink,
	}
}

func loadPrimaryAttachmentRows(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID, excludeID uuid.UUID,
) ([]*ent.Attachment, error) {
	query := tx.Attachment.Query().Where(
		attachment.HasEntityWith(entity.ID(entityID), entity.HasGroupWith(group.ID(gid))),
		attachment.Primary(true),
		attachment.TypeNEQ(attachment.TypeThumbnail),
	)
	if excludeID != uuid.Nil {
		query = query.Where(attachment.IDNEQ(excludeID))
	}
	return query.All(ctx)
}

func loadPrimaryPhotoSiblingRows(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID, excludeID uuid.UUID,
) ([]*ent.Attachment, error) {
	return tx.Attachment.Query().Where(
		attachment.HasEntityWith(entity.ID(entityID), entity.HasGroupWith(group.ID(gid))),
		attachment.TypeEQ(attachment.TypePhoto),
		attachment.IDNEQ(excludeID),
		attachment.Primary(true),
	).All(ctx)
}

func recordAttachmentCreatedHistory(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID uuid.UUID,
	previousPrimary []*ent.Attachment,
	created *ent.Attachment,
) error {
	changes := make([]any, 0, len(previousPrimary)+1)
	for _, row := range previousPrimary {
		oldSnapshot := attachmentHistorySnapshotFromRow(row)
		newSnapshot := oldSnapshot
		newSnapshot.Primary = false
		changes = appendAttachmentHistoryChange(changes, &oldSnapshot, &newSnapshot)
	}
	newSnapshot := attachmentHistorySnapshotFromRow(created)
	changes = appendAttachmentHistoryChange(changes, nil, &newSnapshot)
	return recordRelatedEntityHistory(ctx, tx, gid, entityID, changes)
}

func attachmentUpdateHistoryChanges(
	before, after *ent.Attachment,
	oldPrimarySiblings []*ent.Attachment,
) []any {
	oldSnapshot := attachmentHistorySnapshotFromRow(before)
	newSnapshot := attachmentHistorySnapshotFromRow(after)
	changes := appendAttachmentHistoryChange(nil, &oldSnapshot, &newSnapshot)
	for _, sibling := range oldPrimarySiblings {
		oldSibling := attachmentHistorySnapshotFromRow(sibling)
		newSibling := oldSibling
		newSibling.Primary = false
		changes = appendAttachmentHistoryChange(changes, &oldSibling, &newSibling)
	}
	return changes
}

func attachmentDeleteHistoryState(
	doc *ent.Attachment,
	recordHistory bool,
) (*attachmentHistorySnapshot, uuid.UUID) {
	if !recordHistory || doc.Type == attachment.TypeThumbnail || doc.Edges.Entity == nil {
		return nil, uuid.Nil
	}
	snapshot := attachmentHistorySnapshotFromRow(doc)
	return &snapshot, doc.Edges.Entity.ID
}

func recordAttachmentDeletedHistory(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID uuid.UUID,
	oldSnapshot *attachmentHistorySnapshot,
) error {
	if oldSnapshot == nil {
		return nil
	}
	changes := appendAttachmentHistoryChange(nil, oldSnapshot, nil)
	return recordRelatedEntityHistory(ctx, tx, gid, entityID, changes)
}

func attachmentHistoryChange(before, after *attachmentHistorySnapshot) map[string]any {
	var id uuid.UUID
	label := ""
	switch {
	case after != nil:
		id = after.ID
		label = after.Title
	case before != nil:
		id = before.ID
		label = before.Title
	}
	var oldValue, newValue any
	if before != nil {
		oldValue = attachmentHistoryPayload(*before)
	}
	if after != nil {
		newValue = attachmentHistoryPayload(*after)
	}
	return map[string]any{
		"key":   "attachment:" + id.String(),
		"label": label,
		"old":   oldValue,
		"new":   newValue,
	}
}

func appendAttachmentHistoryChange(
	changes []any,
	before, after *attachmentHistorySnapshot,
) []any {
	if before != nil && after != nil && attachmentHistorySnapshotsEqual(*before, *after) {
		return changes
	}
	if before == nil && after == nil {
		return changes
	}
	return append(changes, attachmentHistoryChange(before, after))
}

// maintenanceHistorySnapshot is the delta shape recorded for one maintenance
// entry. It intentionally covers only the contract fields.
type maintenanceHistorySnapshot struct {
	ID            uuid.UUID
	EntityID      uuid.UUID
	Name          string
	CompletedDate types.Date
	ScheduledDate types.Date
	Cost          float64
}

func maintenanceHistorySnapshotFromRow(row *ent.MaintenanceEntry) maintenanceHistorySnapshot {
	return maintenanceHistorySnapshot{
		ID:            row.ID,
		EntityID:      row.EntityID,
		Name:          row.Name,
		CompletedDate: types.DateFromDBTime(row.Date),
		ScheduledDate: types.DateFromDBTime(row.ScheduledDate),
		Cost:          row.Cost,
	}
}

func maintenanceHistorySnapshotsEqual(before, after maintenanceHistorySnapshot) bool {
	return before.ID == after.ID &&
		before.EntityID == after.EntityID &&
		before.Name == after.Name &&
		before.CompletedDate.String() == after.CompletedDate.String() &&
		before.ScheduledDate.String() == after.ScheduledDate.String() &&
		before.Cost == after.Cost
}

func maintenanceHistoryPayload(snapshot maintenanceHistorySnapshot) map[string]any {
	return map[string]any{
		offlineMaintenanceFieldName:      snapshot.Name,
		offlineMaintenanceFieldCompleted: historyDateAny(snapshot.CompletedDate.String()),
		offlineMaintenanceFieldScheduled: historyDateAny(snapshot.ScheduledDate.String()),
		offlineMaintenanceFieldCost:      snapshot.Cost,
	}
}

func maintenanceHistoryChange(before, after *maintenanceHistorySnapshot) map[string]any {
	var id uuid.UUID
	label := ""
	switch {
	case after != nil:
		id = after.ID
		label = after.Name
	case before != nil:
		id = before.ID
		label = before.Name
	}
	var oldValue, newValue any
	if before != nil {
		oldValue = maintenanceHistoryPayload(*before)
	}
	if after != nil {
		newValue = maintenanceHistoryPayload(*after)
	}
	return map[string]any{
		"key":   "maintenance:" + id.String(),
		"label": label,
		"old":   oldValue,
		"new":   newValue,
	}
}

func appendMaintenanceHistoryChange(
	changes []any,
	before, after *maintenanceHistorySnapshot,
) []any {
	if before != nil && after != nil && maintenanceHistorySnapshotsEqual(*before, *after) {
		return changes
	}
	if before == nil && after == nil {
		return changes
	}
	return append(changes, maintenanceHistoryChange(before, after))
}

func relatedHistoryChangeKey(change any) string {
	entry, ok := change.(map[string]any)
	if !ok {
		return ""
	}
	key, _ := entry["key"].(string)
	return key
}

func sortRelatedHistoryChanges(changes []any) {
	sort.SliceStable(changes, func(i, j int) bool {
		return relatedHistoryChangeKey(changes[i]) < relatedHistoryChangeKey(changes[j])
	})
}

// recordRelatedEntityHistory appends one updated event on the owning entity
// for changes to related records such as attachments and maintenance entries.
func recordRelatedEntityHistory(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID uuid.UUID,
	changes []any,
) error {
	if len(changes) == 0 {
		return nil
	}
	meta := newEntityPatchHistoryMeta()
	sortRelatedHistoryChanges(changes)
	return appendEntityHistoryEvents(ctx, tx, []EntityHistoryEventCreate{{
		GroupID:    gid,
		EntityID:   entityID,
		RevisionID: meta.revisionID,
		OccurredAt: meta.occurredAt.UTC(),
		Kind:       HistoryKindUpdated,
		Actor:      HistoryActorFromContext(ctx),
		Payload:    map[string]any{"changes": changes},
	}})
}
