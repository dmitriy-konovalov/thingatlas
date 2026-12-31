package repo

import (
	"context"
	"reflect"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityfield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

type historyNamedRef struct {
	ID   uuid.UUID
	Name string
}

type historyFieldValue struct {
	Name  string
	Value any
}

type entityHistorySnapshot struct {
	EntityID         uuid.UUID
	Name             string
	Description      string
	Notes            string
	Manufacturer     string
	ModelNumber      string
	SerialNumber     string
	Archived         bool
	Insured          bool
	LifetimeWarranty bool
	WarrantyExpires  time.Time
	WarrantyDetails  string
	PurchaseDate     time.Time
	PurchaseFrom     string
	PurchasePrice    float64
	SoldDate         time.Time
	SoldTo           string
	SoldPrice        float64
	SoldNotes        string
	AssetID          int64
	Quantity         float64

	EntityType        *historyNamedRef
	Tags              []historyNamedRef
	Fields            map[uuid.UUID]historyFieldValue
	Parent            *historyNamedRef
	Override          *historyNamedRef
	EffectiveLocation *historyNamedRef
}

type entityHistoryMeta struct {
	revisionID uuid.UUID
	occurredAt time.Time
}

func newEntityHistoryMeta() *entityHistoryMeta {
	return newEntityHistoryMetaAt(time.Now())
}

func newEntityHistoryMetaAt(at time.Time) *entityHistoryMeta {
	if at.IsZero() {
		at = time.Now()
	}
	return &entityHistoryMeta{
		revisionID: uuid.New(),
		occurredAt: at.UTC(),
	}
}

func entityHistorySnapshotFromEntity(ctx context.Context, tx *ent.Tx, e *ent.Entity) (entityHistorySnapshot, error) {
	effectiveLocation, err := resolveEntityLocation(ctx, tx.Entity, e)
	if err != nil {
		return entityHistorySnapshot{}, err
	}

	snapshot := entityHistorySnapshot{
		EntityID:         e.ID,
		Name:             e.Name,
		Description:      e.Description,
		Notes:            e.Notes,
		Manufacturer:     e.Manufacturer,
		ModelNumber:      e.ModelNumber,
		SerialNumber:     e.SerialNumber,
		Archived:         e.Archived,
		Insured:          e.Insured,
		LifetimeWarranty: e.LifetimeWarranty,
		WarrantyExpires:  e.WarrantyExpires,
		WarrantyDetails:  e.WarrantyDetails,
		PurchaseDate:     e.PurchaseDate,
		PurchaseFrom:     e.PurchaseFrom,
		PurchasePrice:    e.PurchasePrice,
		SoldDate:         e.SoldDate,
		SoldTo:           e.SoldTo,
		SoldPrice:        e.SoldPrice,
		SoldNotes:        e.SoldNotes,
		AssetID:          e.AssetID,
		Quantity:         e.Quantity,
		Fields:           make(map[uuid.UUID]historyFieldValue, len(e.Edges.Fields)),
	}
	if e.Edges.EntityType != nil {
		snapshot.EntityType = &historyNamedRef{ID: e.Edges.EntityType.ID, Name: e.Edges.EntityType.Name}
	}
	if e.Edges.Parent != nil {
		snapshot.Parent = &historyNamedRef{ID: e.Edges.Parent.ID, Name: e.Edges.Parent.Name}
	}
	if e.Edges.Location != nil {
		snapshot.Override = &historyNamedRef{ID: e.Edges.Location.ID, Name: e.Edges.Location.Name}
	}
	if effectiveLocation != nil {
		snapshot.EffectiveLocation = &historyNamedRef{ID: effectiveLocation.ID, Name: effectiveLocation.Name}
	}

	tags := make([]historyNamedRef, 0, len(e.Edges.Tag))
	for _, tag := range e.Edges.Tag {
		tags = append(tags, historyNamedRef{ID: tag.ID, Name: tag.Name})
	}
	sort.Slice(tags, func(i, j int) bool {
		if tags[i].Name != tags[j].Name {
			return tags[i].Name < tags[j].Name
		}
		return tags[i].ID.String() < tags[j].ID.String()
	})
	snapshot.Tags = tags

	for _, field := range e.Edges.Fields {
		snapshot.Fields[field.ID] = historyFieldValue{
			Name:  field.Name,
			Value: entityFieldHistoryValue(field),
		}
	}
	return snapshot, nil
}

func loadEntityHistorySnapshot(ctx context.Context, tx *ent.Tx, gid, entityID uuid.UUID) (entityHistorySnapshot, error) {
	entities, err := loadCardEntitiesForUpdate(ctx, tx, gid, []uuid.UUID{entityID})
	if err != nil {
		return entityHistorySnapshot{}, err
	}
	return entityHistorySnapshotFromEntity(ctx, tx, entities[0])
}

func entityFieldHistoryValue(field *ent.EntityField) any {
	switch field.Type {
	case entityfield.TypeText:
		return field.TextValue
	case entityfield.TypeNumber:
		return field.NumberValue
	case entityfield.TypeBoolean:
		return field.BooleanValue
	case entityfield.TypeTime:
		if field.TimeValue.IsZero() {
			return nil
		}
		return field.TimeValue.UTC().Format(time.RFC3339Nano)
	default:
		return nil
	}
}

// recordEntityHistoryChange writes the direct events for one entity change and
// returns the ID of the direct event that caused descendant moves: the moved
// event when present, otherwise the updated event, or uuid.Nil when no direct
// event was written.
func (r *EntityRepository) recordEntityHistoryChange(
	ctx context.Context,
	tx *ent.Tx,
	gid uuid.UUID,
	before entityHistorySnapshot,
	after *entityHistorySnapshot,
	includeAssetID bool,
	meta *entityHistoryMeta,
) (uuid.UUID, error) {
	if entityHistorySuppressed(ctx) {
		return uuid.Nil, nil
	}
	resolvedAfter := after
	if resolvedAfter == nil {
		loaded, err := loadEntityHistorySnapshot(ctx, tx, gid, before.EntityID)
		if err != nil {
			return uuid.Nil, err
		}
		resolvedAfter = &loaded
	}
	events := buildEntityPatchHistoryEvents(
		gid, before, *resolvedAfter, HistoryActorFromContext(ctx), meta.revisionID, meta.occurredAt, includeAssetID,
	)
	ids, err := appendEntityHistoryEventsReturningIDs(ctx, tx, events)
	if err != nil {
		return uuid.Nil, err
	}
	return entityHistoryCauseEventID(events, ids), nil
}

func entityHistoryCauseEventID(events []EntityHistoryEventCreate, ids []uuid.UUID) uuid.UUID {
	cause := uuid.Nil
	for i := range events {
		if i >= len(ids) {
			break
		}
		switch events[i].Kind {
		case HistoryKindMoved:
			return ids[i]
		case HistoryKindUpdated:
			if cause == uuid.Nil {
				cause = ids[i]
			}
		case HistoryKindCreated, HistoryKindImported, HistoryKindDuplicated:
		}
	}
	return cause
}

func entityCreationHistoryKind(actor HistoryActor) HistoryKind {
	if actor.Source == HistorySourceImport {
		return HistoryKindImported
	}
	return HistoryKindCreated
}

func (r *EntityRepository) recordEntityCreatedHistory(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID uuid.UUID,
	meta *entityHistoryMeta,
) error {
	if entityHistorySuppressed(ctx) {
		return nil
	}
	actor := HistoryActorFromContext(ctx)
	return r.appendCreationHistory(ctx, tx, gid, entityID, entityCreationHistoryKind(actor), actor, meta, nil)
}

func (r *EntityRepository) recordEntityDuplicatedHistory(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID, sourceID uuid.UUID,
	sourceName string,
	meta *entityHistoryMeta,
) error {
	if entityHistorySuppressed(ctx) {
		return nil
	}
	actor := HistoryActorFromContext(ctx)
	return r.appendCreationHistory(
		ctx, tx, gid, entityID, HistoryKindDuplicated, actor, meta,
		historySourceEntityPayload(sourceID, sourceName),
	)
}

func (r *EntityRepository) appendCreationHistory(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID uuid.UUID,
	kind HistoryKind,
	actor HistoryActor,
	meta *entityHistoryMeta,
	extraPayload map[string]any,
) error {
	after, err := loadEntityHistorySnapshot(ctx, tx, gid, entityID)
	if err != nil {
		return err
	}
	payload := historyPlacementPayload(after)
	for key, value := range extraPayload {
		payload[key] = value
	}
	return r.AppendHistoryEvents(ctx, tx, []EntityHistoryEventCreate{{
		GroupID:    gid,
		EntityID:   entityID,
		RevisionID: meta.revisionID,
		OccurredAt: meta.occurredAt.UTC(),
		Kind:       kind,
		Actor:      actor,
		Payload:    payload,
	}})
}

func historySourceEntityPayload(id uuid.UUID, name string) map[string]any {
	return map[string]any{"sourceEntity": historyNamedRefPayload(id, name)}
}

func buildEntityPatchHistoryEvents(
	gid uuid.UUID,
	before, after entityHistorySnapshot,
	actor HistoryActor,
	revisionID uuid.UUID,
	occurredAt time.Time,
	includeAssetID bool,
) []EntityHistoryEventCreate {
	entityID := after.EntityID
	if entityID == uuid.Nil {
		entityID = before.EntityID
	}
	events := make([]EntityHistoryEventCreate, 0, 2)
	if changes := diffEntityHistory(before, after, includeAssetID); len(changes) > 0 {
		events = append(events, EntityHistoryEventCreate{
			GroupID:    gid,
			EntityID:   entityID,
			RevisionID: revisionID,
			OccurredAt: occurredAt.UTC(),
			Kind:       HistoryKindUpdated,
			Actor:      actor,
			Payload:    map[string]any{"changes": changes},
		})
	}
	if placementChanged(before, after) {
		events = append(events, EntityHistoryEventCreate{
			GroupID:    gid,
			EntityID:   entityID,
			RevisionID: revisionID,
			OccurredAt: occurredAt.UTC(),
			Kind:       HistoryKindMoved,
			Actor:      actor,
			Payload: map[string]any{
				"from": historyPlacementPayload(before),
				"to":   historyPlacementPayload(after),
			},
		})
	}
	return events
}

func diffEntityHistory(before, after entityHistorySnapshot, includeAssetID bool) []any {
	changes := make([]any, 0, 4)
	if before.Name != after.Name {
		changes = append(changes, historyChange("name", before.Name, after.Name))
	}
	changes = appendOptionalStringChange(changes, "description", before.Description, after.Description)
	changes = appendOptionalStringChange(changes, "notes", before.Notes, after.Notes)
	changes = appendOptionalStringChange(changes, "manufacturer", before.Manufacturer, after.Manufacturer)
	changes = appendOptionalStringChange(changes, "modelNumber", before.ModelNumber, after.ModelNumber)
	changes = appendOptionalStringChange(changes, "serialNumber", before.SerialNumber, after.SerialNumber)
	if before.Archived != after.Archived {
		changes = append(changes, historyChange("archived", before.Archived, after.Archived))
	}
	if before.Insured != after.Insured {
		changes = append(changes, historyChange("insured", before.Insured, after.Insured))
	}
	if before.LifetimeWarranty != after.LifetimeWarranty {
		changes = append(changes, historyChange("lifetimeWarranty", before.LifetimeWarranty, after.LifetimeWarranty))
	}
	changes = appendDateChange(changes, "warrantyExpires", before.WarrantyExpires, after.WarrantyExpires)
	changes = appendOptionalStringChange(changes, "warrantyDetails", before.WarrantyDetails, after.WarrantyDetails)
	changes = appendDateChange(changes, "purchaseDate", before.PurchaseDate, after.PurchaseDate)
	changes = appendOptionalStringChange(changes, "purchaseFrom", before.PurchaseFrom, after.PurchaseFrom)
	if before.PurchasePrice != after.PurchasePrice {
		changes = append(changes, historyChange("purchasePrice", before.PurchasePrice, after.PurchasePrice))
	}
	changes = appendDateChange(changes, "soldDate", before.SoldDate, after.SoldDate)
	changes = appendOptionalStringChange(changes, "soldTo", before.SoldTo, after.SoldTo)
	if before.SoldPrice != after.SoldPrice {
		changes = append(changes, historyChange("soldPrice", before.SoldPrice, after.SoldPrice))
	}
	changes = appendOptionalStringChange(changes, "soldNotes", before.SoldNotes, after.SoldNotes)
	if includeAssetID && before.AssetID != after.AssetID {
		changes = append(changes, historyChange("assetId", historyAssetIDValue(before.AssetID), historyAssetIDValue(after.AssetID)))
	}
	if before.Quantity != after.Quantity {
		changes = append(changes, historyChange("quantity", before.Quantity, after.Quantity))
	}
	if historyRefChanged(before.EntityType, after.EntityType) {
		changes = append(changes, historyChange(
			"entityTypeId",
			historyNamedRefValue(before.EntityType),
			historyNamedRefValue(after.EntityType),
		))
	}
	if !historyTagSetsEqual(before.Tags, after.Tags) {
		changes = append(changes, historyChange(
			"tags",
			historyTagsValue(before.Tags),
			historyTagsValue(after.Tags),
		))
	}
	changes = append(changes, customFieldHistoryChanges(before.Fields, after.Fields)...)
	return changes
}

func historyChange(key string, oldValue, newValue any) map[string]any {
	return map[string]any{"key": key, "old": oldValue, "new": newValue}
}

func appendOptionalStringChange(changes []any, key, oldValue, newValue string) []any {
	if oldValue == newValue {
		return changes
	}
	return append(changes, historyChange(key, nullableHistoryString(oldValue), nullableHistoryString(newValue)))
}

func nullableHistoryString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func appendDateChange(changes []any, key string, oldValue, newValue time.Time) []any {
	oldDate := historyDateValue(oldValue)
	newDate := historyDateValue(newValue)
	if oldDate == newDate {
		return changes
	}
	return append(changes, historyChange(key, historyDateAny(oldDate), historyDateAny(newDate)))
}

func historyDateValue(value time.Time) string {
	return types.DateFromDBTime(value).String()
}

func historyDateAny(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func historyAssetIDValue(value int64) any {
	aid := AssetID(value)
	if aid.Nil() {
		return nil
	}
	return aid.String()
}

func historyNamedRefValue(ref *historyNamedRef) any {
	if ref == nil {
		return nil
	}
	return historyNamedRefPayload(ref.ID, ref.Name)
}

func historyNamedRefPayload(id uuid.UUID, name string) map[string]any {
	return map[string]any{"id": id.String(), "name": name}
}

func historyRefChanged(before, after *historyNamedRef) bool {
	beforeID, afterID := uuid.Nil, uuid.Nil
	if before != nil {
		beforeID = before.ID
	}
	if after != nil {
		afterID = after.ID
	}
	return beforeID != afterID
}

func historyTagSetsEqual(before, after []historyNamedRef) bool {
	if len(before) != len(after) {
		return false
	}
	beforeSet := make(map[uuid.UUID]struct{}, len(before))
	for _, tag := range before {
		beforeSet[tag.ID] = struct{}{}
	}
	for _, tag := range after {
		if _, ok := beforeSet[tag.ID]; !ok {
			return false
		}
	}
	return true
}

func historyTagsValue(tags []historyNamedRef) []any {
	out := make([]any, 0, len(tags))
	for _, tag := range tags {
		out = append(out, historyNamedRefPayload(tag.ID, tag.Name))
	}
	return out
}

func customFieldHistoryChanges(before, after map[uuid.UUID]historyFieldValue) []any {
	type entry struct {
		id    uuid.UUID
		label string
		old   any
		new   any
	}
	entries := make([]entry, 0)
	for id, oldField := range before {
		newField, exists := after[id]
		if !exists {
			entries = append(entries, entry{id: id, label: oldField.Name, old: oldField.Value, new: nil})
			continue
		}
		if oldField.Name != newField.Name || !reflect.DeepEqual(oldField.Value, newField.Value) {
			entries = append(entries, entry{id: id, label: newField.Name, old: oldField.Value, new: newField.Value})
		}
	}
	for id, newField := range after {
		if _, exists := before[id]; !exists {
			entries = append(entries, entry{id: id, label: newField.Name, old: nil, new: newField.Value})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].label != entries[j].label {
			return entries[i].label < entries[j].label
		}
		return entries[i].id.String() < entries[j].id.String()
	})
	changes := make([]any, 0, len(entries))
	for _, item := range entries {
		changes = append(changes, map[string]any{
			"key":   "customField:" + item.id.String(),
			"label": item.label,
			"old":   item.old,
			"new":   item.new,
		})
	}
	return changes
}

func placementChanged(before, after entityHistorySnapshot) bool {
	return historyNamedRefID(before.EffectiveLocation) != historyNamedRefID(after.EffectiveLocation) ||
		historyNamedRefID(before.Parent) != historyNamedRefID(after.Parent)
}

func historyNamedRefID(ref *historyNamedRef) uuid.UUID {
	if ref == nil {
		return uuid.Nil
	}
	return ref.ID
}

func historyPlacementPayload(snapshot entityHistorySnapshot) map[string]any {
	return historyPlacementRefsPayload(snapshot.EffectiveLocation, snapshot.Parent)
}

func historyPlacementRefsPayload(location, parent *historyNamedRef) map[string]any {
	return map[string]any{
		"location": historyNamedRefValue(location),
		"parent":   historyNamedRefValue(parent),
	}
}
