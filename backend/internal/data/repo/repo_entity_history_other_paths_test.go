package repo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityhistoryevent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/offlinecommandreceipt"
)

const (
	testShelfLocationName        = "Shelf"
	testBasementLocationName     = "Basement"
	testSourceExistsPrecond      = "sourceExists"
	testNewEntityIdAbsentPrecond = "newEntityIdAbsent"
)

func listAllEntityHistory(t *testing.T, repos *AllRepos, gid, entityID uuid.UUID) []EntityHistoryEvent {
	t.Helper()
	page, err := repos.Entities.ListEntityHistory(context.Background(), gid, entityID, EntityHistoryQuery{Limit: EntityHistoryMaxLimit})
	require.NoError(t, err)
	return page.Items
}

func assertNamedRef(t *testing.T, value any, id uuid.UUID, name string) {
	t.Helper()
	ref, ok := value.(map[string]any)
	require.True(t, ok, "expected named ref map, got %#v", value)
	assert.Equal(t, id.String(), ref["id"])
	assert.Equal(t, name, ref["name"])
}

func assertCreatedPayload(t *testing.T, payload map[string]any, location, parent *EntityOut) {
	t.Helper()
	if location == nil {
		assert.Nil(t, payload["location"])
	} else {
		assertNamedRef(t, payload["location"], location.ID, location.Name)
	}
	if parent == nil {
		assert.Nil(t, payload["parent"])
	} else {
		assertNamedRef(t, payload["parent"], parent.ID, parent.Name)
	}
}

func findHistoryEvent(t *testing.T, events []EntityHistoryEvent, kind HistoryKind) EntityHistoryEvent {
	t.Helper()
	for _, event := range events {
		if event.Kind == kind {
			return event
		}
	}
	t.Fatalf("history event %q not found in %#v", kind, events)
	return EntityHistoryEvent{}
}

func TestEntityRepository_CreateWritesHistory(t *testing.T) {
	f := newLocationFixture(t, "history-create")
	actorID := uuid.New()
	ctx := patchHistoryActorContext(actorID, "Alice", HistorySourceAPI)
	tag, err := tRepos.Tags.Create(context.Background(), f.gid, TagCreate{Name: historyTestFragileTag})
	require.NoError(t, err)

	item, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name:         "Chair",
		Description:  "Seat",
		EntityTypeID: f.itemType,
		ParentID:     f.attic.ID,
		Quantity:     2,
		TagIDs:       []uuid.UUID{tag.ID},
	})
	require.NoError(t, err)

	events := listAllEntityHistory(t, tRepos, f.gid, item.ID)
	require.Len(t, events, 1)
	event := events[0]
	assert.Equal(t, HistoryKindCreated, event.Kind)
	assert.Equal(t, HistorySourceAPI, event.Source)
	assert.Equal(t, HistoryActorUser, event.Actor.Kind)
	assert.Equal(t, "Alice", event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, actorID, *event.Actor.ID)
	assert.NotEqual(t, uuid.Nil, event.RevisionID)
	assert.WithinDuration(t, time.Now().UTC(), event.OccurredAt, time.Minute)
	assertCreatedPayload(t, event.Payload, &f.attic, &f.attic)
}

func TestEntityRepository_CreateFromTemplateWritesHistory(t *testing.T) {
	f := newLocationFixture(t, "history-template")
	actorID := uuid.New()
	ctx := patchHistoryActorContext(actorID, "Alice", HistorySourceWeb)
	tag, err := tRepos.Tags.Create(context.Background(), f.gid, TagCreate{Name: historyTestFragileTag})
	require.NoError(t, err)

	item, err := tRepos.Entities.CreateFromTemplate(ctx, f.gid, EntityCreateFromTemplate{
		Name:         "Template item",
		Description:  "From template",
		Quantity:     3,
		ParentID:     f.attic.ID,
		EntityTypeID: f.itemType,
		TagIDs:       []uuid.UUID{tag.ID},
		Fields: []EntityFieldData{
			{Name: "Serial", Type: "text", TextValue: "SN-1"},
		},
	})
	require.NoError(t, err)

	events := listAllEntityHistory(t, tRepos, f.gid, item.ID)
	require.Len(t, events, 1)
	event := events[0]
	assert.Equal(t, HistoryKindCreated, event.Kind)
	assert.Equal(t, HistorySourceWeb, event.Source)
	assert.Equal(t, "Alice", event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, actorID, *event.Actor.ID)
	assertCreatedPayload(t, event.Payload, &f.attic, &f.attic)

	// A failure after inserting the entity rolls the entity and its history
	// back together.
	beforeEntities, err := tClient.Entity.Query().Where(entity.HasGroupWith(group.ID(f.gid))).Count(context.Background())
	require.NoError(t, err)
	beforeHistory := countHistoryEvents(t, f.gid)
	_, err = tRepos.Entities.CreateFromTemplate(ctx, f.gid, EntityCreateFromTemplate{
		Name:         "Broken template item",
		Quantity:     1,
		ParentID:     f.attic.ID,
		EntityTypeID: f.itemType,
		Fields: []EntityFieldData{
			{Name: "Broken", Type: "invalid", TextValue: "x"},
		},
	})
	require.Error(t, err)
	afterEntities, err := tClient.Entity.Query().Where(entity.HasGroupWith(group.ID(f.gid))).Count(context.Background())
	require.NoError(t, err)
	assert.Equal(t, beforeEntities, afterEntities)
	assert.Equal(t, beforeHistory, countHistoryEvents(t, f.gid))
}

func TestEntityRepository_DuplicateWritesHistory(t *testing.T) {
	f := newLocationFixture(t, "history-duplicate")
	source, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name:         "Original chair",
		EntityTypeID: f.itemType,
		ParentID:     f.attic.ID,
		Quantity:     1,
	})
	require.NoError(t, err)
	actorID := uuid.New()
	ctx := patchHistoryActorContext(actorID, "Alice", HistorySourceWeb)

	duplicate, err := tRepos.Entities.Duplicate(ctx, f.gid, source.ID, DuplicateOptions{CopyCustomFields: true})
	require.NoError(t, err)

	events := listAllEntityHistory(t, tRepos, f.gid, duplicate.ID)
	require.Len(t, events, 1)
	event := events[0]
	assert.Equal(t, HistoryKindDuplicated, event.Kind)
	assert.Equal(t, HistorySourceWeb, event.Source)
	assert.Equal(t, "Alice", event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, actorID, *event.Actor.ID)
	assertCreatedPayload(t, event.Payload, &f.attic, &f.attic)
	assertNamedRef(t, event.Payload["sourceEntity"], source.ID, source.Name)

	sourceEvents := listAllEntityHistory(t, tRepos, f.gid, source.ID)
	require.Len(t, sourceEvents, 1)
	assert.Equal(t, HistoryKindCreated, sourceEvents[0].Kind)
}

func TestEntityRepository_CreateContainerWritesHistory(t *testing.T) {
	f := newLocationFixture(t, "history-container-create")
	actorID := uuid.New()
	ctx := patchHistoryActorContext(actorID, "Alice", HistorySourceAPI)

	container, err := tRepos.Entities.CreateContainer(ctx, f.gid, EntityCreate{
		Name:     testShelfLocationName,
		ParentID: f.attic.ID,
	})
	require.NoError(t, err)

	events := listAllEntityHistory(t, tRepos, f.gid, container.ID)
	require.Len(t, events, 1)
	event := events[0]
	assert.Equal(t, HistoryKindCreated, event.Kind)
	assert.Equal(t, HistorySourceAPI, event.Source)
	assert.Equal(t, "Alice", event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, actorID, *event.Actor.ID)
	assertCreatedPayload(t, event.Payload, &f.attic, &f.attic)
}

func TestEntityRepository_UpdateContainerWritesHistory(t *testing.T) {
	f := newLocationFixture(t, "history-container-update")
	container, err := tRepos.Entities.CreateContainer(context.Background(), f.gid, EntityCreate{
		Name:     testShelfLocationName,
		ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	actorID := uuid.New()
	ctx := patchHistoryActorContext(actorID, "Alice", HistorySourceWeb)

	updated, err := tRepos.Entities.UpdateContainer(ctx, f.gid, container.ID, EntityUpdate{
		Name:     "Renamed shelf",
		ParentID: f.basement.ID,
	})
	require.NoError(t, err)
	require.NotNil(t, updated.Parent)
	assert.Equal(t, f.basement.ID, updated.Parent.ID)

	events := listAllEntityHistory(t, tRepos, f.gid, container.ID)
	require.Len(t, events, 3)
	updatedEvent := findHistoryEvent(t, events, HistoryKindUpdated)
	movedEvent := findHistoryEvent(t, events, HistoryKindMoved)
	assert.Equal(t, updatedEvent.RevisionID, movedEvent.RevisionID)
	assert.Equal(t, updatedEvent.OccurredAt, movedEvent.OccurredAt)
	assert.Equal(t, HistorySourceWeb, updatedEvent.Source)
	assert.Equal(t, HistorySourceWeb, movedEvent.Source)
	nameChange := historyChangeByKey(t, updatedEvent.Payload, "name")
	assert.Equal(t, testShelfLocationName, nameChange["old"])
	assert.Equal(t, "Renamed shelf", nameChange["new"])
	from := movedEvent.Payload["from"].(map[string]any)
	to := movedEvent.Payload["to"].(map[string]any)
	assertNamedRef(t, from["location"], f.attic.ID, f.attic.Name)
	assertNamedRef(t, from["parent"], f.attic.ID, f.attic.Name)
	assertNamedRef(t, to["location"], f.basement.ID, f.basement.Name)
	assertNamedRef(t, to["parent"], f.basement.ID, f.basement.Name)

	// Repeating the same values leaves history unchanged.
	_, err = tRepos.Entities.UpdateContainer(ctx, f.gid, container.ID, EntityUpdate{
		Name:     "Renamed shelf",
		ParentID: f.basement.ID,
	})
	require.NoError(t, err)
	assert.Len(t, listAllEntityHistory(t, tRepos, f.gid, container.ID), 3)
}

func TestEntityRepository_UpdateByGroupWritesHistory(t *testing.T) {
	f := newLocationFixture(t, "history-update-group")
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name:         "Lamp",
		EntityTypeID: f.itemType,
		ParentID:     f.attic.ID,
		Quantity:     1,
	})
	require.NoError(t, err)
	tag, err := tRepos.Tags.Create(context.Background(), f.gid, TagCreate{Name: historyTestFragileTag})
	require.NoError(t, err)
	actorID := uuid.New()
	ctx := patchHistoryActorContext(actorID, "Alice", HistorySourceWeb)

	updatedItem, err := tRepos.Entities.UpdateByGroup(ctx, f.gid, EntityUpdate{
		ID:           item.ID,
		Name:         "Desk lamp",
		Description:  "Reading light",
		Quantity:     2,
		AssetID:      42,
		ParentID:     f.basement.ID,
		EntityTypeID: f.itemType,
		TagIDs:       []uuid.UUID{tag.ID},
		Fields: []EntityFieldData{
			{Name: "Serial", Type: "text", TextValue: "SN-1"},
		},
	})
	require.NoError(t, err)
	require.Len(t, updatedItem.Fields, 1)
	field := updatedItem.Fields[0]

	events := listAllEntityHistory(t, tRepos, f.gid, item.ID)
	require.Len(t, events, 3)
	updatedEvent := findHistoryEvent(t, events, HistoryKindUpdated)
	movedEvent := findHistoryEvent(t, events, HistoryKindMoved)
	assert.Equal(t, updatedEvent.RevisionID, movedEvent.RevisionID)
	assert.Equal(t, updatedEvent.OccurredAt, movedEvent.OccurredAt)
	assert.Equal(t, HistorySourceWeb, updatedEvent.Source)
	assert.Equal(t, "Alice", updatedEvent.Actor.Name)
	require.NotNil(t, updatedEvent.Actor.ID)
	assert.Equal(t, actorID, *updatedEvent.Actor.ID)

	nameChange := historyChangeByKey(t, updatedEvent.Payload, "name")
	assert.Equal(t, "Lamp", nameChange["old"])
	assert.Equal(t, "Desk lamp", nameChange["new"])
	descriptionChange := historyChangeByKey(t, updatedEvent.Payload, "description")
	assert.Nil(t, descriptionChange["old"])
	assert.Equal(t, "Reading light", descriptionChange["new"])
	quantityChange := historyChangeByKey(t, updatedEvent.Payload, "quantity")
	assert.InDelta(t, 1, quantityChange["old"], 0.0001)
	assert.InDelta(t, 2, quantityChange["new"], 0.0001)
	assetChange := historyChangeByKey(t, updatedEvent.Payload, "assetId")
	assert.Nil(t, assetChange["old"])
	assert.Equal(t, "000-042", assetChange["new"])
	tagsChange := historyChangeByKey(t, updatedEvent.Payload, "tags")
	assert.Equal(t, []any{}, tagsChange["old"])
	assert.Equal(t, []any{map[string]any{"id": tag.ID.String(), "name": historyTestFragileTag}}, tagsChange["new"])
	custom := historyChangeByKey(t, updatedEvent.Payload, "customField:"+field.ID.String())
	assert.Equal(t, "Serial", custom["label"])
	assert.Nil(t, custom["old"])
	assert.Equal(t, "SN-1", custom["new"])

	from := movedEvent.Payload["from"].(map[string]any)
	to := movedEvent.Payload["to"].(map[string]any)
	assertNamedRef(t, from["location"], f.attic.ID, f.attic.Name)
	assertNamedRef(t, from["parent"], f.attic.ID, f.attic.Name)
	assertNamedRef(t, to["location"], f.basement.ID, f.basement.Name)
	assertNamedRef(t, to["parent"], f.basement.ID, f.basement.Name)

	// A repeat update with identical values writes no new revision.
	_, err = tRepos.Entities.UpdateByGroup(ctx, f.gid, EntityUpdate{
		ID:           item.ID,
		Name:         "Desk lamp",
		Description:  "Reading light",
		Quantity:     2,
		AssetID:      42,
		ParentID:     f.basement.ID,
		EntityTypeID: f.itemType,
		TagIDs:       []uuid.UUID{tag.ID},
		Fields: []EntityFieldData{
			{ID: field.ID, Name: field.Name, Type: field.Type, TextValue: field.TextValue},
		},
	})
	require.NoError(t, err)
	assert.Len(t, listAllEntityHistory(t, tRepos, f.gid, item.ID), 3)
}

func TestEntityRepository_UpdateByGroupRollbackLeavesNoHistory(t *testing.T) {
	f := newLocationFixture(t, "history-update-rollback")
	item, err := tRepos.Entities.Create(context.Background(), f.gid, EntityCreate{
		Name:         "Lamp",
		EntityTypeID: f.itemType,
		ParentID:     f.attic.ID,
		Quantity:     1,
	})
	require.NoError(t, err)
	before := listAllEntityHistory(t, tRepos, f.gid, item.ID)
	require.Len(t, before, 1)
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)

	_, err = tRepos.Entities.UpdateByGroup(ctx, f.gid, EntityUpdate{
		ID:           item.ID,
		Name:         "Should roll back",
		Quantity:     5,
		ParentID:     f.basement.ID,
		EntityTypeID: f.itemType,
		Fields: []EntityFieldData{
			{Name: "Broken", Type: "invalid", TextValue: "x"},
		},
	})
	require.Error(t, err)

	after, err := tRepos.Entities.GetOneByGroup(context.Background(), f.gid, item.ID)
	require.NoError(t, err)
	assert.Equal(t, "Lamp", after.Name)
	assert.InDelta(t, 1, after.Quantity, 0.0001)
	require.NotNil(t, after.Parent)
	assert.Equal(t, f.attic.ID, after.Parent.ID)
	assert.Len(t, listAllEntityHistory(t, tRepos, f.gid, item.ID), 1)
}

func TestEntityRepository_DeleteWritesNoHistory(t *testing.T) {
	ctx := context.Background()
	f := newLocationFixture(t, "history-delete")
	first, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Delete me", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	second, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Delete me too", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	container, err := tRepos.Entities.CreateContainer(ctx, f.gid, EntityCreate{
		Name: "Delete container too", ParentID: f.attic.ID,
	})
	require.NoError(t, err)

	// A trigger that aborts any history insert proves deletion never attempts
	// to record a deletion event, even though cascade removes existing rows.
	createHistoryInsertBlockTrigger(t, tClient, "fail_delete_history_insert")

	require.NoError(t, tRepos.Entities.Delete(ctx, first.ID))
	require.NoError(t, tRepos.Entities.DeleteByGroup(ctx, f.gid, second.ID))
	require.NoError(t, tRepos.Entities.DeleteContainerByGroup(ctx, f.gid, container.ID))

	for _, id := range []uuid.UUID{first.ID, second.ID, container.ID} {
		count, err := tClient.EntityHistoryEvent.Query().
			Where(entityhistoryevent.EntityIDEQ(id)).
			Count(ctx)
		require.NoError(t, err)
		assert.Zero(t, count, "deletion must not leave history events")
	}
}

func TestEntityRepository_HistoryInsertFailureRollsBackMutations(t *testing.T) {
	ctx := context.Background()
	f := newLocationFixture(t, "history-failure-rollback")
	actorCtx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	item, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Original", EntityTypeID: f.itemType, ParentID: f.attic.ID, Quantity: 1,
	})
	require.NoError(t, err)
	container, err := tRepos.Entities.CreateContainer(ctx, f.gid, EntityCreate{
		Name: "Container", ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	source, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Source", EntityTypeID: f.itemType, ParentID: f.attic.ID, Quantity: 1,
	})
	require.NoError(t, err)

	beforeEntities := countGroupEntities(t, f.gid)
	beforeHistory := countHistoryEvents(t, f.gid)
	createHistoryInsertBlockTrigger(t, tClient, "fail_history_insert")

	_, err = tRepos.Entities.Create(actorCtx, f.gid, EntityCreate{
		Name: "New", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.Error(t, err)
	_, err = tRepos.Entities.CreateFromTemplate(actorCtx, f.gid, EntityCreateFromTemplate{
		Name: "Template", EntityTypeID: f.itemType, ParentID: f.attic.ID, Quantity: 1,
	})
	require.Error(t, err)
	_, err = tRepos.Entities.Duplicate(actorCtx, f.gid, source.ID, DuplicateOptions{})
	require.Error(t, err)
	_, err = tRepos.Entities.CreateContainer(actorCtx, f.gid, EntityCreate{
		Name: "New container", ParentID: f.attic.ID,
	})
	require.Error(t, err)
	_, err = tRepos.Entities.UpdateContainer(actorCtx, f.gid, container.ID, EntityUpdate{
		Name: "Changed container", ParentID: f.basement.ID,
	})
	require.Error(t, err)
	_, err = tRepos.Entities.UpdateByGroup(actorCtx, f.gid, EntityUpdate{
		ID: item.ID, Name: "Changed", Quantity: 2, ParentID: f.basement.ID, EntityTypeID: f.itemType,
	})
	require.Error(t, err)

	assert.Equal(t, beforeEntities, countGroupEntities(t, f.gid))
	assert.Equal(t, beforeHistory, countHistoryEvents(t, f.gid))
	gotItem, err := tRepos.Entities.GetOneByGroup(ctx, f.gid, item.ID)
	require.NoError(t, err)
	assert.Equal(t, "Original", gotItem.Name)
	require.NotNil(t, gotItem.Parent)
	assert.Equal(t, f.attic.ID, gotItem.Parent.ID)
	gotContainer, err := tRepos.Entities.GetOneByGroup(ctx, f.gid, container.ID)
	require.NoError(t, err)
	assert.Equal(t, "Container", gotContainer.Name)
	require.NotNil(t, gotContainer.Parent)
	assert.Equal(t, f.attic.ID, gotContainer.Parent.ID)
}

func TestOfflineCommandEntityCreateHistoryAndReplay(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	fixture := seedOfflineCommandFixture(t, repos, "history-offline-create")
	itemID := uuid.New()
	parentID := fixture.location.ID
	envelope := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), itemID, fixture.itemType.ID, &parentID, nil, "Offline item"), nil)
	serverNow := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)

	response := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(response), string(response.Body))
	require.Equal(t, offlineCommandStatusApplied, decodeOfflineCommandResult(t, response).Status)

	events := listAllEntityHistory(t, repos, fixture.group.ID, itemID)
	require.Len(t, events, 1)
	event := events[0]
	assert.Equal(t, HistoryKindCreated, event.Kind)
	assert.Equal(t, HistorySourceOffline, event.Source)
	assert.Equal(t, HistoryActorUser, event.Actor.Kind)
	assert.Equal(t, fixture.user.Name, event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, fixture.user.ID, *event.Actor.ID)
	assert.Equal(t, serverNow, event.OccurredAt)
	assertCreatedPayload(t, event.Payload, &fixture.location, &fixture.location)

	replay := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow.Add(time.Hour) },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, response.Body, replay.Body)
	events = listAllEntityHistory(t, repos, fixture.group.ID, itemID)
	require.Len(t, events, 1)
	assert.Equal(t, serverNow, events[0].OccurredAt, "replay must not record a second event or time")
}

func TestOfflineCommandEntityDuplicateHistoryAndReplay(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	fixture := seedOfflineCommandFixture(t, repos, "history-offline-duplicate")
	source, err := repos.Entities.Create(context.Background(), fixture.group.ID, EntityCreate{
		Name: "Source item", EntityTypeID: fixture.itemType.ID, ParentID: fixture.location.ID, Quantity: 1,
	})
	require.NoError(t, err)
	snapshot := mustSnapshot(t, repos, fixture)
	newEntityID := uuid.New()
	envelope := parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField:       fixture.group.ID.String(),
		testSourceIDField:         source.ID.String(),
		testExpectedVersionField:  findSnapshotEntity(t, snapshot, source.ID).Version,
		testNewEntityIDField:      newEntityID.String(),
		testCopyPrefixField:       testDefaultCopyPrefix,
		testCopyAttachmentsField:  false,
		testCopyMaintenanceField:  false,
		testCopyCustomFieldsField: true,
	}, map[string]any{testSourceExistsPrecond: true, testNewEntityIdAbsentPrecond: true})
	serverNow := time.Date(2027, 1, 2, 4, 5, 6, 0, time.UTC)

	response := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(response), string(response.Body))
	require.Equal(t, offlineCommandStatusApplied, decodeOfflineCommandResult(t, response).Status)

	events := listAllEntityHistory(t, repos, fixture.group.ID, newEntityID)
	require.Len(t, events, 1)
	event := events[0]
	assert.Equal(t, HistoryKindDuplicated, event.Kind)
	assert.Equal(t, HistorySourceOffline, event.Source)
	assert.Equal(t, fixture.user.Name, event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, fixture.user.ID, *event.Actor.ID)
	assert.Equal(t, serverNow, event.OccurredAt)
	assertCreatedPayload(t, event.Payload, &fixture.location, &fixture.location)
	assertNamedRef(t, event.Payload["sourceEntity"], source.ID, source.Name)

	replay := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow.Add(time.Hour) },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, response.Body, replay.Body)
	assert.Len(t, listAllEntityHistory(t, repos, fixture.group.ID, newEntityID), 1)
}

func TestOfflineCommandEntityCreateFromTemplateHistoryAndReplay(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	fixture := seedOfflineCommandFixture(t, repos, "history-offline-template")
	templateID := uuid.New()
	basisCreate := parseOfflineCommandForTest(t, uuid.New(), "template.create", fixture.epoch, fixture.membership,
		templateCreatePayload(t, fixture, templateID, "History template", fixture.tag.ID, &fixture.location.ID, templateCreateFields()), nil)
	basisResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, basisCreate, OfflineCommandOptions{}))
	require.Equal(t, offlineCommandStatusApplied, basisResult.Status)
	basisTemplate := templateRecordFromResult(t, basisResult, templateID)
	entityID := uuid.New()
	payload := map[string]any{
		testCollectionField:    fixture.group.ID.String(),
		testEntityIDField:      entityID.String(),
		testTemplateIDField:    basisTemplate.ID.String(),
		testTemplateVerField:   basisTemplate.Version,
		testTemplateBasisField: basisTemplate,
		testValuesField: map[string]any{
			"name":                "Template item",
			testDescriptionField:  "From template",
			testQuantityField:     2,
			testParentIDField:     fixture.location.ID.String(),
			locationField:         nil,
			testEntityTypeIDField: fixture.itemType.ID.String(),
			testTagIDsField:       []string{fixture.tag.ID.String()},
		},
	}
	envelope := parseOfflineCommandForTest(t, uuid.New(), "entity.createFromTemplate", fixture.epoch, fixture.membership, payload, nil)
	serverNow := time.Date(2027, 1, 2, 5, 6, 7, 0, time.UTC)

	response := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(response), string(response.Body))
	require.Equal(t, offlineCommandStatusApplied, decodeOfflineCommandResult(t, response).Status)

	events := listAllEntityHistory(t, repos, fixture.group.ID, entityID)
	require.Len(t, events, 1)
	event := events[0]
	assert.Equal(t, HistoryKindCreated, event.Kind)
	assert.Equal(t, HistorySourceOffline, event.Source)
	assert.Equal(t, fixture.user.Name, event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, fixture.user.ID, *event.Actor.ID)
	assert.Equal(t, serverNow, event.OccurredAt)
	assertCreatedPayload(t, event.Payload, &fixture.location, &fixture.location)

	replay := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow.Add(time.Hour) },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, response.Body, replay.Body)
	assert.Len(t, listAllEntityHistory(t, repos, fixture.group.ID, entityID), 1)
}

func TestOfflineCommandEntityMoveHistoryAndReplay(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	fixture := seedOfflineCommandFixture(t, repos, "history-offline-move")
	secondLocation, err := repos.Entities.Create(context.Background(), fixture.group.ID, EntityCreate{
		Name: testBasementLocationName, EntityTypeID: fixture.locationType.ID,
	})
	require.NoError(t, err)
	item, err := repos.Entities.Create(context.Background(), fixture.group.ID, EntityCreate{
		Name: "Movable", EntityTypeID: fixture.itemType.ID, ParentID: fixture.location.ID,
	})
	require.NoError(t, err)
	moveEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   item.ID.String(),
		"set":               map[string]any{testParentIDField: secondLocation.ID.String()},
		testExpectedField: map[string]any{
			testParentIDField:     fixture.location.ID.String(),
			testLocationIDField:   nil,
			testEntityTypeIDField: fixture.itemType.ID.String(),
			testSyncChildrenField: false,
		},
	}, map[string]any{testEntityExistsField: true})
	serverNow := time.Date(2027, 1, 2, 6, 7, 8, 0, time.UTC)

	response := runOfflineCommand(t, repos, fixture, moveEnvelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(response), string(response.Body))
	require.Equal(t, offlineCommandStatusApplied, decodeOfflineCommandResult(t, response).Status)

	events := listAllEntityHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 2)
	moved := findHistoryEvent(t, events, HistoryKindMoved)
	assert.Equal(t, HistorySourceOffline, moved.Source)
	assert.Equal(t, fixture.user.Name, moved.Actor.Name)
	require.NotNil(t, moved.Actor.ID)
	assert.Equal(t, fixture.user.ID, *moved.Actor.ID)
	assert.Equal(t, serverNow, moved.OccurredAt)
	from := moved.Payload["from"].(map[string]any)
	to := moved.Payload["to"].(map[string]any)
	assertNamedRef(t, from["location"], fixture.location.ID, fixture.location.Name)
	assertNamedRef(t, from["parent"], fixture.location.ID, fixture.location.Name)
	assertNamedRef(t, to["location"], secondLocation.ID, secondLocation.Name)
	assertNamedRef(t, to["parent"], secondLocation.ID, secondLocation.Name)

	replay := runOfflineCommand(t, repos, fixture, moveEnvelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow.Add(time.Hour) },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, response.Body, replay.Body)
	assert.Len(t, listAllEntityHistory(t, repos, fixture.group.ID, item.ID), 2)
}

func TestOfflineCommandHistoryInsertFailureRollsBackCommand(t *testing.T) {
	ctx := context.Background()
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	fixture := seedOfflineCommandFixture(t, repos, "history-offline-rollback")
	itemID := uuid.New()
	parentID := fixture.location.ID
	envelope := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), itemID, fixture.itemType.ID, &parentID, nil, "Offline item"), nil)
	createHistoryInsertBlockTrigger(t, client, "fail_offline_history_insert")

	_, err := repos.Entities.ExecuteOfflineCommand(
		ctx, fixture.group.ID, fixture.user.ID, envelope, fixture.epoch,
		OfflineCommandOptions{AutoIncrementAssetID: true},
	)
	require.Error(t, err)

	exists, err := client.Entity.Query().Where(entity.ID(itemID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists, "failed history write must roll back the entity")
	eventCount, err := client.EntityHistoryEvent.Query().
		Where(entityhistoryevent.EntityIDEQ(itemID)).
		Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, eventCount)
	receiptCount, err := client.OfflineCommandReceipt.Query().
		Where(offlinecommandreceipt.CommandIDEQ(envelope.CommandID)).
		Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, receiptCount, "failed history write must roll back the receipt")
}

func createHistoryInsertBlockTrigger(t *testing.T, client *ent.Client, name string) {
	t.Helper()
	query := `CREATE TRIGGER ` + name + ` BEFORE INSERT ON entity_history_events
		BEGIN SELECT RAISE(ABORT, 'history insert blocked'); END`
	_, err := client.Sql().ExecContext(context.Background(), query)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = client.Sql().ExecContext(context.Background(), `DROP TRIGGER IF EXISTS `+name)
	})
}

func countGroupEntities(t *testing.T, gid uuid.UUID) int {
	t.Helper()
	count, err := tClient.Entity.Query().Where(entity.HasGroupWith(group.ID(gid))).Count(context.Background())
	require.NoError(t, err)
	return count
}

func countHistoryEvents(t *testing.T, gid uuid.UUID) int {
	t.Helper()
	count, err := tClient.EntityHistoryEvent.Query().
		Where(entityhistoryevent.GroupIDEQ(gid)).
		Count(context.Background())
	require.NoError(t, err)
	return count
}
