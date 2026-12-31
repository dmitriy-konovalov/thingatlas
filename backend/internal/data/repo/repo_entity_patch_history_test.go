package repo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const historyTestFragileTag = "Fragile"

func patchHistoryActorContext(actorID uuid.UUID, name string, source HistorySource) context.Context {
	return WithHistoryActor(context.Background(), HistoryActor{
		UserID: &actorID,
		Name:   name,
		Kind:   HistoryActorUser,
		Source: source,
	})
}

func listPatchHistory(t *testing.T, gid, entityID uuid.UUID) []EntityHistoryEvent {
	t.Helper()
	page, err := tRepos.Entities.ListEntityHistory(context.Background(), gid, entityID, EntityHistoryQuery{Limit: EntityHistoryMaxLimit})
	require.NoError(t, err)
	return page.Items
}

func historyChangeByKey(t *testing.T, payload map[string]any, key string) map[string]any {
	t.Helper()
	changes, ok := payload["changes"].([]any)
	require.True(t, ok, "payload changes must be an array: %#v", payload)
	for _, raw := range changes {
		change, ok := raw.(map[string]any)
		require.True(t, ok)
		if change["key"] == key {
			return change
		}
	}
	t.Fatalf("change %q not found in %#v", key, payload)
	return nil
}

func TestEntityRepository_PatchHistoryMultipleFieldsOneRevision(t *testing.T) {
	f := newLocationFixture(t, "patch-history-fields")
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name:         "Chair",
		EntityTypeID: f.itemType,
		ParentID:     f.attic.ID,
		Quantity:     1,
	})
	require.NoError(t, err)

	tag, err := tRepos.Tags.Create(context.Background(), f.gid, TagCreate{Name: historyTestFragileTag})
	require.NoError(t, err)
	newType, err := tRepos.EntityTypes.Create(context.Background(), f.gid, EntityTypeCreate{Name: "Furniture"})
	require.NoError(t, err)

	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{
		Name:            strPtr("Armchair"),
		Description:     strPtr("Favourite reading chair"),
		Quantity:        floatPtr(2),
		Archived:        boolPtr(true),
		PurchaseDate:    datePtr("2026-12-20"),
		EntityTypeID:    newType.ID,
		TagIDs:          []uuid.UUID{tag.ID},
		AssetID:         strPtr("000-123"),
		Fields:          &EntityFieldPatchOps{Set: []EntityFieldSet{{Name: strPtr("Serial"), Type: "text", TextValue: strPtr("SN-001")}}},
		ImportRef:       strPtr("technical-ref"),
		PurchasePrice:   floatPtr(12.5),
		WarrantyExpires: datePtr("2027-01-02"),
	}))

	events := listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 2)
	event := events[0]
	assert.Equal(t, HistoryKindUpdated, event.Kind)
	assert.Equal(t, HistoryKindCreated, events[1].Kind)
	assert.Equal(t, HistorySourceWeb, event.Source)
	assert.Equal(t, HistoryActorUser, event.Actor.Kind)
	assert.Equal(t, "Alice", event.Actor.Name)
	require.NotNil(t, event.Actor.ID)

	changes := event.Payload["changes"].([]any)
	keys := make([]string, 0, len(changes))
	for _, raw := range changes {
		keys = append(keys, raw.(map[string]any)["key"].(string))
	}
	assert.NotContains(t, keys, "importRef")
	assert.Contains(t, keys, "name")
	assert.Contains(t, keys, "description")
	assert.Contains(t, keys, "quantity")
	assert.Contains(t, keys, "archived")
	assert.Contains(t, keys, "purchaseDate")
	assert.Contains(t, keys, "entityTypeId")
	assert.Contains(t, keys, "tags")
	assert.Contains(t, keys, "assetId")
	assert.Contains(t, keys, "purchasePrice")
	assert.Contains(t, keys, "warrantyExpires")
	hasCustomField := false
	for _, key := range keys {
		if len(key) > len("customField:") && key[:len("customField:")] == "customField:" {
			hasCustomField = true
		}
	}
	assert.True(t, hasCustomField, "custom field change must be present: %v", keys)

	name := historyChangeByKey(t, event.Payload, "name")
	assert.Equal(t, "Chair", name["old"])
	assert.Equal(t, "Armchair", name["new"])
	description := historyChangeByKey(t, event.Payload, "description")
	assert.Nil(t, description["old"])
	assert.Equal(t, "Favourite reading chair", description["new"])
	quantity := historyChangeByKey(t, event.Payload, "quantity")
	assert.InDelta(t, 1, quantity["old"], 0.0001)
	assert.InDelta(t, 2, quantity["new"], 0.0001)
	archived := historyChangeByKey(t, event.Payload, "archived")
	assert.Equal(t, false, archived["old"])
	assert.Equal(t, true, archived["new"])
	purchaseDate := historyChangeByKey(t, event.Payload, "purchaseDate")
	assert.Nil(t, purchaseDate["old"])
	assert.Equal(t, "2026-12-20", purchaseDate["new"])
	entityType := historyChangeByKey(t, event.Payload, "entityTypeId")
	assert.Equal(t, map[string]any{"id": f.itemType.String(), "name": "Item"}, entityType["old"])
	assert.Equal(t, map[string]any{"id": newType.ID.String(), "name": "Furniture"}, entityType["new"])
	tags := historyChangeByKey(t, event.Payload, "tags")
	assert.Equal(t, []any{}, tags["old"])
	assert.Equal(t, []any{map[string]any{"id": tag.ID.String(), "name": historyTestFragileTag}}, tags["new"])
	assetID := historyChangeByKey(t, event.Payload, "assetId")
	assert.Nil(t, assetID["old"])
	assert.Equal(t, "000-123", assetID["new"])
	purchasePrice := historyChangeByKey(t, event.Payload, "purchasePrice")
	assert.InDelta(t, 0, purchasePrice["old"], 0.0001)
	assert.InDelta(t, 12.5, purchasePrice["new"], 0.0001)
	warranty := historyChangeByKey(t, event.Payload, "warrantyExpires")
	assert.Nil(t, warranty["old"])
	assert.Equal(t, "2027-01-02", warranty["new"])

	var customKey string
	for _, raw := range changes {
		change := raw.(map[string]any)
		if key, ok := change["key"].(string); ok && len(key) > len("customField:") && key[:len("customField:")] == "customField:" {
			customKey = key
		}
	}
	require.NotEmpty(t, customKey)
	custom := historyChangeByKey(t, event.Payload, customKey)
	assert.Equal(t, "Serial", custom["label"])
	assert.Nil(t, custom["old"])
	assert.Equal(t, "SN-001", custom["new"])
}

func TestEntityRepository_PatchHistoryMoveAndNameShareRevision(t *testing.T) {
	f := newLocationFixture(t, "patch-history-move")
	actorID := uuid.New()
	ctx := patchHistoryActorContext(actorID, "Alice", HistorySourceWeb)
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name: "Lamp", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)

	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{
		Name:     strPtr("Desk lamp"),
		ParentID: f.basement.ID,
	}))

	events := listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 3)
	var updated, moved EntityHistoryEvent
	for _, event := range events {
		switch event.Kind {
		case HistoryKindUpdated:
			updated = event
		case HistoryKindMoved:
			moved = event
		case HistoryKindCreated:
			continue
		default:
			t.Fatalf("unexpected kind %s", event.Kind)
		}
	}
	require.Equal(t, HistoryKindUpdated, updated.Kind)
	require.Equal(t, HistoryKindMoved, moved.Kind)
	assert.Equal(t, updated.RevisionID, moved.RevisionID)
	assert.Equal(t, updated.OccurredAt, moved.OccurredAt)
	assert.Equal(t, HistorySourceWeb, updated.Source)
	assert.Equal(t, HistorySourceWeb, moved.Source)

	name := historyChangeByKey(t, updated.Payload, "name")
	assert.Equal(t, "Lamp", name["old"])
	assert.Equal(t, "Desk lamp", name["new"])

	from := moved.Payload["from"].(map[string]any)
	to := moved.Payload["to"].(map[string]any)
	assert.Equal(t, map[string]any{"id": f.attic.ID.String(), "name": "Attic"}, from["location"])
	assert.Equal(t, map[string]any{"id": f.attic.ID.String(), "name": "Attic"}, from["parent"])
	assert.Equal(t, map[string]any{"id": f.basement.ID.String(), "name": testBasementLocationName}, to["location"])
	assert.Equal(t, map[string]any{"id": f.basement.ID.String(), "name": testBasementLocationName}, to["parent"])
}

func TestEntityRepository_PatchHistoryNoChangeWritesNothing(t *testing.T) {
	f := newLocationFixture(t, "patch-history-nochange")
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name: "Unchanged", EntityTypeID: f.itemType, ParentID: f.attic.ID, Quantity: 1,
	})
	require.NoError(t, err)

	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{Name: strPtr("Unchanged")}))
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{Quantity: floatPtr(1)}))
	events := listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 1)
	assert.Equal(t, HistoryKindCreated, events[0].Kind)
}

func TestEntityRepository_PatchHistoryTagsOnlyAndOverrideOnly(t *testing.T) {
	f := newLocationFixture(t, "patch-history-tags-override")
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	tag, err := tRepos.Tags.Create(context.Background(), f.gid, TagCreate{Name: historyTestFragileTag})
	require.NoError(t, err)
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name: "Tagged", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{TagIDs: []uuid.UUID{tag.ID}}))
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{TagIDs: []uuid.UUID{tag.ID}}))

	events := listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 2)
	assert.Equal(t, HistoryKindUpdated, events[0].Kind)
	tags := historyChangeByKey(t, events[0].Payload, "tags")
	assert.Equal(t, []any{}, tags["old"])
	assert.Equal(t, []any{map[string]any{"id": tag.ID.String(), "name": historyTestFragileTag}}, tags["new"])

	parent, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name: "Container", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	child, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name: "Child", EntityTypeID: f.itemType, ParentID: parent.ID,
	})
	require.NoError(t, err)
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, child.ID, EntityPatch{LocationID: f.attic.ID}))
	childEvents := listPatchHistory(t, f.gid, child.ID)
	require.Len(t, childEvents, 1, "override-only change with same effective location and parent must not create events")
	assert.Equal(t, HistoryKindCreated, childEvents[0].Kind)
}

func TestEntityRepository_PatchHistoryCustomFieldUpdateAndRemove(t *testing.T) {
	f := newLocationFixture(t, "patch-history-custom-fields")
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name: "Custom", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{
		Fields: &EntityFieldPatchOps{Set: []EntityFieldSet{{Name: strPtr("Serial"), Type: "text", TextValue: strPtr("abc")}}},
	}))
	got, err := tRepos.Entities.GetOneByGroup(context.Background(), f.gid, item.ID)
	require.NoError(t, err)
	require.Len(t, got.Fields, 1)
	fieldID := got.Fields[0].ID

	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{
		Fields: &EntityFieldPatchOps{Set: []EntityFieldSet{{ID: &fieldID, Type: "text", TextValue: strPtr("xyz")}}},
	}))
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{
		Fields: &EntityFieldPatchOps{Remove: []EntityFieldRemove{{ID: &fieldID}}},
	}))

	events := listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 4)
	key := "customField:" + fieldID.String()
	added := historyChangeByKey(t, events[2].Payload, key)
	assert.Equal(t, "Serial", added["label"])
	assert.Nil(t, added["old"])
	assert.Equal(t, "abc", added["new"])
	updated := historyChangeByKey(t, events[1].Payload, key)
	assert.Equal(t, "Serial", updated["label"])
	assert.Equal(t, "abc", updated["old"])
	assert.Equal(t, "xyz", updated["new"])
	removed := historyChangeByKey(t, events[0].Payload, key)
	assert.Equal(t, "Serial", removed["label"])
	assert.Equal(t, "xyz", removed["old"])
	assert.Nil(t, removed["new"])
}

func TestEntityRepository_PatchHistoryTechnicalFieldsExcludedAndSystemActor(t *testing.T) {
	f := newLocationFixture(t, "patch-history-technical")
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name: "Technical", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	require.NoError(t, tRepos.Entities.Patch(context.Background(), f.gid, item.ID, EntityPatch{
		ImportRef: strPtr("import-ref-1"),
	}))
	events := listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 1, "importRef-only patch must not write history")
	assert.Equal(t, HistoryKindCreated, events[0].Kind)

	require.NoError(t, tRepos.Entities.Patch(context.Background(), f.gid, item.ID, EntityPatch{
		Name: strPtr("Renamed"),
	}))
	events = listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 2)
	event := events[0]
	assert.Equal(t, HistorySourceSystem, event.Source)
	assert.Equal(t, HistoryActorSystem, event.Actor.Kind)
	assert.Equal(t, "System", event.Actor.Name)
	assert.Nil(t, event.Actor.ID)
	name := historyChangeByKey(t, event.Payload, "name")
	assert.Equal(t, "Technical", name["old"])
	assert.Equal(t, "Renamed", name["new"])
	_, hasImportRef := event.Payload["changes"].([]any)[0].(map[string]any)["importRef"]
	assert.False(t, hasImportRef)

	// Manual assetId changes are recorded, unlike importRef.
	require.NoError(t, tRepos.Entities.Patch(context.Background(), f.gid, item.ID, EntityPatch{
		AssetID: strPtr("000-042"),
	}))
	events = listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 3)
	assetChange := historyChangeByKey(t, events[0].Payload, "assetId")
	assert.Nil(t, assetChange["old"])
	assert.Equal(t, "000-042", assetChange["new"])
}

func TestEntityRepository_PatchHistoryDateAndNumberFormatting(t *testing.T) {
	f := newLocationFixture(t, "patch-history-format")
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name: "Formatted", EntityTypeID: f.itemType, ParentID: f.attic.ID, Quantity: 1,
	})
	require.NoError(t, err)
	warranty := datePtr("2027-05-06")
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{
		WarrantyExpires: warranty,
		PurchasePrice:   floatPtr(9.75),
	}))
	events := listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 2)
	dateChange := historyChangeByKey(t, events[0].Payload, "warrantyExpires")
	assert.Nil(t, dateChange["old"])
	assert.Equal(t, "2027-05-06", dateChange["new"])
	priceChange := historyChangeByKey(t, events[0].Payload, "purchasePrice")
	assert.InDelta(t, 0, priceChange["old"], 0.0001)
	assert.InDelta(t, 9.75, priceChange["new"], 0.0001)

	// Clearing a date records null on the new side.
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{
		WarrantyExpires: datePtr(""),
	}))
	events = listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 3)
	clearChange := historyChangeByKey(t, events[0].Payload, "warrantyExpires")
	assert.Equal(t, "2027-05-06", clearChange["old"])
	assert.Nil(t, clearChange["new"])
}

func TestEntityRepository_PatchHistoryPreservesActorAndRevisionAcrossRetry(t *testing.T) {
	f := newLocationFixture(t, "patch-history-actor")
	actorID := uuid.New()
	ctx := patchHistoryActorContext(actorID, "Alice", HistorySourceAPI)
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name: "Retry", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{Name: strPtr("Retry renamed")}))
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{Name: strPtr("Retry renamed")}))
	events := listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 2)
	assert.Equal(t, HistorySourceAPI, events[0].Source)
	require.NotNil(t, events[0].Actor.ID)
	assert.Equal(t, actorID, *events[0].Actor.ID)
	assert.WithinDuration(t, time.Now().UTC(), events[0].OccurredAt, time.Minute)
}

func TestDiffEntityHistoryExcludesAutomaticAssetIDAssignment(t *testing.T) {
	entityID := uuid.New()
	before := entityHistorySnapshot{EntityID: entityID, Name: "Item"}
	after := before
	after.AssetID = 42

	assert.Empty(t, diffEntityHistory(before, after, false), "automatic assetId assignment must not appear in updated changes")
	changes := diffEntityHistory(before, after, true)
	require.Len(t, changes, 1)
	change := changes[0].(map[string]any)
	assert.Equal(t, "assetId", change["key"])
	assert.Nil(t, change["old"])
	assert.Equal(t, "000-042", change["new"])
}

func TestEntityRepository_PatchHistoryTagSetAndTypeChange(t *testing.T) {
	f := newLocationFixture(t, "patch-history-tag-type")
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name: "Typed", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	newType, err := tRepos.EntityTypes.Create(context.Background(), f.gid, EntityTypeCreate{Name: "Book", IsLocation: false})
	require.NoError(t, err)
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, item.ID, EntityPatch{EntityTypeID: newType.ID}))
	events := listPatchHistory(t, f.gid, item.ID)
	require.Len(t, events, 2)
	typeChange := historyChangeByKey(t, events[0].Payload, "entityTypeId")
	assert.Equal(t, map[string]any{"id": f.itemType.String(), "name": "Item"}, typeChange["old"])
	assert.Equal(t, map[string]any{"id": newType.ID.String(), "name": "Book"}, typeChange["new"])
}
