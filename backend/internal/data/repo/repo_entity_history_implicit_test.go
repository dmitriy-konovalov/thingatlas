package repo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

const (
	implicitTestCabinetName   = "Cabinet"
	implicitTestContainerName = "Container"
)

func locationTypeIDForGroup(t *testing.T, gid uuid.UUID) uuid.UUID {
	t.Helper()
	et, err := tRepos.EntityTypes.GetDefault(context.Background(), gid, true)
	require.NoError(t, err)
	return et.ID
}

func historyMovedEvents(events []EntityHistoryEvent) []EntityHistoryEvent {
	moved := make([]EntityHistoryEvent, 0)
	for _, event := range events {
		if event.Kind == HistoryKindMoved {
			moved = append(moved, event)
		}
	}
	return moved
}

func historyPlacementSide(t *testing.T, event EntityHistoryEvent, side string) map[string]any {
	t.Helper()
	placement, ok := event.Payload[side].(map[string]any)
	require.True(t, ok, "payload %s must be a placement map: %#v", side, event.Payload)
	return placement
}

func assertImplicitMoveEvent(
	t *testing.T,
	event EntityHistoryEvent,
	causeID uuid.UUID,
	causeName string,
	causeEventID uuid.UUID,
	revisionID uuid.UUID,
	occurredAt time.Time,
) {
	t.Helper()
	assert.Equal(t, HistoryKindMoved, event.Kind)
	assert.Equal(t, revisionID, event.RevisionID)
	assert.True(t, event.OccurredAt.Equal(occurredAt), "implicit move must share occurredAt with its action")
	assert.Equal(t, true, event.Payload["implicit"])
	assertNamedRef(t, event.Payload["causeEntity"], causeID, causeName)
	if causeEventID == uuid.Nil {
		_, hasCause := event.Payload["causeEventId"]
		assert.False(t, hasCause, "implicit move without a direct event must omit causeEventId")
	} else {
		assert.Equal(t, causeEventID.String(), event.Payload["causeEventId"])
	}
}

func TestEntityRepository_PatchImplicitMoveLocationTree(t *testing.T) {
	f := newLocationFixture(t, "implicit-location-tree")
	ctx := context.Background()
	locTypeID := locationTypeIDForGroup(t, f.gid)

	cabinet, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: implicitTestCabinetName, EntityTypeID: locTypeID, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	shelf, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: testShelfLocationName, EntityTypeID: locTypeID, ParentID: cabinet.ID,
	})
	require.NoError(t, err)
	item, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Item", EntityTypeID: f.itemType, ParentID: shelf.ID,
	})
	require.NoError(t, err)
	unrelated, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Unrelated", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)

	actorID := uuid.New()
	actorCtx := patchHistoryActorContext(actorID, "Alice", HistorySourceWeb)
	require.NoError(t, tRepos.Entities.Patch(actorCtx, f.gid, cabinet.ID, EntityPatch{
		Name:     strPtr("Moved cabinet"),
		ParentID: f.basement.ID,
	}))

	cabinetEvents := listAllEntityHistory(t, tRepos, f.gid, cabinet.ID)
	require.Len(t, cabinetEvents, 3)
	updatedCabinet := findHistoryEvent(t, cabinetEvents, HistoryKindUpdated)
	movedCabinet := findHistoryEvent(t, cabinetEvents, HistoryKindMoved)
	assert.Equal(t, updatedCabinet.RevisionID, movedCabinet.RevisionID)
	assert.Equal(t, updatedCabinet.OccurredAt, movedCabinet.OccurredAt)
	assert.Equal(t, HistorySourceWeb, movedCabinet.Source)
	require.NotNil(t, movedCabinet.Actor.ID)
	assert.Equal(t, actorID, *movedCabinet.Actor.ID)
	assert.Nil(t, movedCabinet.Payload["implicit"], "direct move must not be marked implicit")
	assert.Len(t, historyMovedEvents(cabinetEvents), 1, "direct entity must not get a duplicate implicit move")

	for _, descendant := range []EntityOut{shelf, item} {
		events := listAllEntityHistory(t, tRepos, f.gid, descendant.ID)
		require.Len(t, events, 2, "descendant %s must have one created and one implicit moved event", descendant.Name)
		moved := findHistoryEvent(t, events, HistoryKindMoved)
		assertImplicitMoveEvent(t, moved, cabinet.ID, "Moved cabinet", movedCabinet.ID, movedCabinet.RevisionID, movedCabinet.OccurredAt)
		assert.Equal(t, HistorySourceWeb, moved.Source)
		require.NotNil(t, moved.Actor.ID)
		assert.Equal(t, actorID, *moved.Actor.ID)
		assert.Equal(t, "Alice", moved.Actor.Name)
	}

	shelfMoved := findHistoryEvent(t, listAllEntityHistory(t, tRepos, f.gid, shelf.ID), HistoryKindMoved)
	assertNamedRef(t, historyPlacementSide(t, shelfMoved, "from")["location"], cabinet.ID, implicitTestCabinetName)
	assertNamedRef(t, historyPlacementSide(t, shelfMoved, "from")["parent"], cabinet.ID, implicitTestCabinetName)
	assertNamedRef(t, historyPlacementSide(t, shelfMoved, "to")["location"], cabinet.ID, "Moved cabinet")
	assertNamedRef(t, historyPlacementSide(t, shelfMoved, "to")["parent"], cabinet.ID, "Moved cabinet")

	itemMoved := findHistoryEvent(t, listAllEntityHistory(t, tRepos, f.gid, item.ID), HistoryKindMoved)
	assertNamedRef(t, historyPlacementSide(t, itemMoved, "from")["location"], shelf.ID, testShelfLocationName)
	assertNamedRef(t, historyPlacementSide(t, itemMoved, "from")["parent"], shelf.ID, testShelfLocationName)
	assertNamedRef(t, historyPlacementSide(t, itemMoved, "to")["location"], shelf.ID, testShelfLocationName)
	assertNamedRef(t, historyPlacementSide(t, itemMoved, "to")["parent"], shelf.ID, testShelfLocationName)

	unrelatedEvents := listAllEntityHistory(t, tRepos, f.gid, unrelated.ID)
	require.Len(t, unrelatedEvents, 1)
	assert.Equal(t, HistoryKindCreated, unrelatedEvents[0].Kind)

	shelfHistoryCount := len(listAllEntityHistory(t, tRepos, f.gid, shelf.ID))
	itemHistoryCount := len(listAllEntityHistory(t, tRepos, f.gid, item.ID))
	require.NoError(t, tRepos.Entities.Patch(actorCtx, f.gid, cabinet.ID, EntityPatch{
		Name: strPtr("Renamed cabinet"),
	}))
	assert.Len(t, listAllEntityHistory(t, tRepos, f.gid, shelf.ID), shelfHistoryCount,
		"renaming a location must not create events for its descendants")
	assert.Len(t, listAllEntityHistory(t, tRepos, f.gid, item.ID), itemHistoryCount,
		"renaming a location must not create events for its descendants")
	assert.Len(t, historyMovedEvents(listAllEntityHistory(t, tRepos, f.gid, cabinet.ID)), 1)
}

func TestEntityRepository_PatchImplicitMoveItemContainer(t *testing.T) {
	f := newLocationFixture(t, "implicit-item-container")
	ctx := context.Background()
	cabinet, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: implicitTestCabinetName, EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	shelf, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: testShelfLocationName, EntityTypeID: f.itemType, ParentID: cabinet.ID,
	})
	require.NoError(t, err)
	item, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Item", EntityTypeID: f.itemType, ParentID: shelf.ID,
	})
	require.NoError(t, err)

	require.NoError(t, tRepos.Entities.Patch(context.Background(), f.gid, cabinet.ID, EntityPatch{
		ParentID: f.basement.ID,
	}))
	cabinetMoved := findHistoryEvent(t, listAllEntityHistory(t, tRepos, f.gid, cabinet.ID), HistoryKindMoved)
	assertNamedRef(t, historyPlacementSide(t, cabinetMoved, "from")["location"], f.attic.ID, f.attic.Name)
	assertNamedRef(t, historyPlacementSide(t, cabinetMoved, "to")["location"], f.basement.ID, f.basement.Name)

	for _, descendant := range []EntityOut{shelf, item} {
		events := listAllEntityHistory(t, tRepos, f.gid, descendant.ID)
		require.Len(t, events, 2)
		moved := findHistoryEvent(t, events, HistoryKindMoved)
		assertImplicitMoveEvent(t, moved, cabinet.ID, implicitTestCabinetName, cabinetMoved.ID, cabinetMoved.RevisionID, cabinetMoved.OccurredAt)
		assertNamedRef(t, historyPlacementSide(t, moved, "from")["location"], f.attic.ID, f.attic.Name)
		assertNamedRef(t, historyPlacementSide(t, moved, "to")["location"], f.basement.ID, f.basement.Name)
		assertNamedRef(t, historyPlacementSide(t, moved, "from")["parent"], descendant.Parent.ID, descendant.Parent.Name)
		assertNamedRef(t, historyPlacementSide(t, moved, "to")["parent"], descendant.Parent.ID, descendant.Parent.Name)
	}
}

func TestEntityRepository_UpdateByGroupParentMoveImplicitMoves(t *testing.T) {
	f := newLocationFixture(t, "implicit-update-group-move")
	ctx := context.Background()
	locTypeID := locationTypeIDForGroup(t, f.gid)
	cabinet, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: implicitTestCabinetName, EntityTypeID: locTypeID, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	shelf, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: testShelfLocationName, EntityTypeID: locTypeID, ParentID: cabinet.ID,
	})
	require.NoError(t, err)
	item, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Item", EntityTypeID: f.itemType, ParentID: shelf.ID,
	})
	require.NoError(t, err)

	_, err = tRepos.Entities.UpdateByGroup(
		patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb), f.gid, EntityUpdate{
			ID: cabinet.ID, Name: implicitTestCabinetName, Quantity: 1,
			ParentID: f.basement.ID, EntityTypeID: locTypeID,
		},
	)
	require.NoError(t, err)
	cabinetMoved := findHistoryEvent(t, listAllEntityHistory(t, tRepos, f.gid, cabinet.ID), HistoryKindMoved)
	for _, descendant := range []EntityOut{shelf, item} {
		events := listAllEntityHistory(t, tRepos, f.gid, descendant.ID)
		require.Len(t, events, 2)
		moved := findHistoryEvent(t, events, HistoryKindMoved)
		assertImplicitMoveEvent(t, moved, cabinet.ID, implicitTestCabinetName, cabinetMoved.ID, cabinetMoved.RevisionID, cabinetMoved.OccurredAt)
		assert.Equal(t, HistorySourceWeb, moved.Source)
	}
}

func TestEntityRepository_UpdateByGroupSyncChildrenImplicitMoves(t *testing.T) {
	f := newLocationFixture(t, "implicit-sync-children")
	ctx := context.Background()
	root, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Root", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	child, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Child", EntityTypeID: f.itemType, ParentID: root.ID, LocationID: f.basement.ID,
	})
	require.NoError(t, err)
	grandchild, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Grandchild", EntityTypeID: f.itemType, ParentID: child.ID,
	})
	require.NoError(t, err)
	unaffected, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Unaffected", EntityTypeID: f.itemType, ParentID: root.ID,
	})
	require.NoError(t, err)

	actorID := uuid.New()
	actorCtx := patchHistoryActorContext(actorID, "Alice", HistorySourceWeb)
	_, err = tRepos.Entities.UpdateByGroup(actorCtx, f.gid, EntityUpdate{
		ID:                       root.ID,
		Name:                     "Renamed root",
		Quantity:                 1,
		ParentID:                 f.attic.ID,
		EntityTypeID:             f.itemType,
		SyncChildEntityLocations: true,
	})
	require.NoError(t, err)

	rootEvents := listAllEntityHistory(t, tRepos, f.gid, root.ID)
	require.Len(t, rootEvents, 2)
	rootUpdated := findHistoryEvent(t, rootEvents, HistoryKindUpdated)
	assert.Empty(t, historyMovedEvents(rootEvents))

	childEvents := listAllEntityHistory(t, tRepos, f.gid, child.ID)
	require.Len(t, childEvents, 2)
	childMoved := findHistoryEvent(t, childEvents, HistoryKindMoved)
	assertImplicitMoveEvent(t, childMoved, root.ID, "Renamed root", rootUpdated.ID, rootUpdated.RevisionID, rootUpdated.OccurredAt)
	assert.Equal(t, HistorySourceWeb, childMoved.Source)
	require.NotNil(t, childMoved.Actor.ID)
	assert.Equal(t, actorID, *childMoved.Actor.ID)
	assertNamedRef(t, historyPlacementSide(t, childMoved, "from")["location"], f.basement.ID, f.basement.Name)
	assertNamedRef(t, historyPlacementSide(t, childMoved, "to")["location"], f.attic.ID, f.attic.Name)
	assertNamedRef(t, historyPlacementSide(t, childMoved, "from")["parent"], root.ID, "Root")
	assertNamedRef(t, historyPlacementSide(t, childMoved, "to")["parent"], root.ID, "Renamed root")

	for _, descendant := range []EntityOut{grandchild, unaffected} {
		events := listAllEntityHistory(t, tRepos, f.gid, descendant.ID)
		require.Len(t, events, 1, "%s placement did not change and must not get an implicit move", descendant.Name)
		assert.Equal(t, HistoryKindCreated, events[0].Kind)
	}
}

func TestEntityRepository_UpdateByGroupSyncOnlyImplicitMoveHasNoCauseEvent(t *testing.T) {
	f := newLocationFixture(t, "implicit-sync-only")
	ctx := context.Background()
	root, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Root", EntityTypeID: f.itemType, ParentID: f.attic.ID, Quantity: 1,
	})
	require.NoError(t, err)
	child, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Child", EntityTypeID: f.itemType, ParentID: root.ID, LocationID: f.basement.ID, Quantity: 1,
	})
	require.NoError(t, err)

	_, err = tRepos.Entities.UpdateByGroup(ctx, f.gid, EntityUpdate{
		ID:                       root.ID,
		Name:                     root.Name,
		Quantity:                 1,
		ParentID:                 f.attic.ID,
		EntityTypeID:             f.itemType,
		SyncChildEntityLocations: true,
	})
	require.NoError(t, err)

	rootEvents := listAllEntityHistory(t, tRepos, f.gid, root.ID)
	require.Len(t, rootEvents, 1, "sync flag change without placement change writes no direct event")
	childEvents := listAllEntityHistory(t, tRepos, f.gid, child.ID)
	require.Len(t, childEvents, 2)
	childMoved := findHistoryEvent(t, childEvents, HistoryKindMoved)
	assertImplicitMoveEvent(t, childMoved, root.ID, "Root", uuid.Nil, childMoved.RevisionID, childMoved.OccurredAt)
	assert.Equal(t, HistorySourceSystem, childMoved.Source)
	assert.Equal(t, HistoryActorSystem, childMoved.Actor.Kind)
}

func TestEntityRepository_PatchImplicitTypeChangeWithDescendants(t *testing.T) {
	t.Run("location to item", func(t *testing.T) {
		f := newLocationFixture(t, "implicit-type-location-to-item")
		ctx := context.Background()
		locTypeID := locationTypeIDForGroup(t, f.gid)
		cabinet, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: implicitTestCabinetName, EntityTypeID: locTypeID, ParentID: f.attic.ID,
		})
		require.NoError(t, err)
		shelf, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: testShelfLocationName, EntityTypeID: locTypeID, ParentID: cabinet.ID,
		})
		require.NoError(t, err)
		item, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: "Item", EntityTypeID: f.itemType, ParentID: shelf.ID,
		})
		require.NoError(t, err)
		holder, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: "Holder", EntityTypeID: f.itemType, ParentID: cabinet.ID,
		})
		require.NoError(t, err)
		nestedLocation, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: "Nested location", EntityTypeID: locTypeID, ParentID: cabinet.ID,
		})
		require.NoError(t, err)
		spare, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: "Spare", EntityTypeID: f.itemType, ParentID: holder.ID, LocationID: f.basement.ID,
		})
		require.NoError(t, err)
		stored, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: "Stored", EntityTypeID: f.itemType, ParentID: holder.ID, LocationID: nestedLocation.ID,
		})
		require.NoError(t, err)

		actorCtx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
		require.NoError(t, tRepos.Entities.Patch(actorCtx, f.gid, cabinet.ID, EntityPatch{
			EntityTypeID: f.itemType,
		}))
		cabinetEvents := listAllEntityHistory(t, tRepos, f.gid, cabinet.ID)
		require.Len(t, cabinetEvents, 2)
		cabinetUpdated := findHistoryEvent(t, cabinetEvents, HistoryKindUpdated)
		assert.Empty(t, historyMovedEvents(cabinetEvents))

		for _, descendant := range []EntityOut{shelf, holder, nestedLocation} {
			events := listAllEntityHistory(t, tRepos, f.gid, descendant.ID)
			require.Len(t, events, 2, "%s must receive an implicit move", descendant.Name)
			moved := findHistoryEvent(t, events, HistoryKindMoved)
			assertImplicitMoveEvent(t, moved, cabinet.ID, implicitTestCabinetName, cabinetUpdated.ID, cabinetUpdated.RevisionID, cabinetUpdated.OccurredAt)
		}

		shelfMoved := findHistoryEvent(t, listAllEntityHistory(t, tRepos, f.gid, shelf.ID), HistoryKindMoved)
		assertNamedRef(t, historyPlacementSide(t, shelfMoved, "from")["location"], cabinet.ID, implicitTestCabinetName)
		assertNamedRef(t, historyPlacementSide(t, shelfMoved, "to")["location"], f.attic.ID, f.attic.Name)
		holderMoved := findHistoryEvent(t, listAllEntityHistory(t, tRepos, f.gid, holder.ID), HistoryKindMoved)
		assertNamedRef(t, historyPlacementSide(t, holderMoved, "from")["location"], cabinet.ID, implicitTestCabinetName)
		assertNamedRef(t, historyPlacementSide(t, holderMoved, "to")["location"], f.attic.ID, f.attic.Name)

		for _, unchanged := range []EntityOut{item, spare, stored} {
			events := listAllEntityHistory(t, tRepos, f.gid, unchanged.ID)
			require.Len(t, events, 1, "%s keeps its effective location and parent path", unchanged.Name)
			assert.Equal(t, HistoryKindCreated, events[0].Kind)
		}
	})

	t.Run("item to location", func(t *testing.T) {
		f := newLocationFixture(t, "implicit-type-item-to-location")
		ctx := context.Background()
		locTypeID := locationTypeIDForGroup(t, f.gid)
		parent, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: implicitTestContainerName, EntityTypeID: f.itemType, ParentID: f.attic.ID,
		})
		require.NoError(t, err)
		child, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: "Nested", EntityTypeID: f.itemType, ParentID: parent.ID,
		})
		require.NoError(t, err)

		require.NoError(t, tRepos.Entities.Patch(context.Background(), f.gid, parent.ID, EntityPatch{
			EntityTypeID: locTypeID,
		}))
		parentEvents := listAllEntityHistory(t, tRepos, f.gid, parent.ID)
		require.Len(t, parentEvents, 2)
		parentUpdated := findHistoryEvent(t, parentEvents, HistoryKindUpdated)
		assert.Empty(t, historyMovedEvents(parentEvents))

		childEvents := listAllEntityHistory(t, tRepos, f.gid, child.ID)
		require.Len(t, childEvents, 2)
		childMoved := findHistoryEvent(t, childEvents, HistoryKindMoved)
		assertImplicitMoveEvent(t, childMoved, parent.ID, implicitTestContainerName, parentUpdated.ID, parentUpdated.RevisionID, parentUpdated.OccurredAt)
		assertNamedRef(t, historyPlacementSide(t, childMoved, "from")["location"], f.attic.ID, f.attic.Name)
		assertNamedRef(t, historyPlacementSide(t, childMoved, "to")["location"], parent.ID, implicitTestContainerName)
	})
}

func TestEntityRepository_UpdateContainerImplicitMovesAndRename(t *testing.T) {
	f := newLocationFixture(t, "implicit-container-update")
	ctx := context.Background()
	locTypeID := locationTypeIDForGroup(t, f.gid)
	cabinet, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: implicitTestCabinetName, EntityTypeID: locTypeID, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	shelf, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: testShelfLocationName, EntityTypeID: locTypeID, ParentID: cabinet.ID,
	})
	require.NoError(t, err)
	item, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Item", EntityTypeID: f.itemType, ParentID: shelf.ID,
	})
	require.NoError(t, err)
	actorCtx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)

	_, err = tRepos.Entities.UpdateContainer(actorCtx, f.gid, cabinet.ID, EntityUpdate{
		Name: "Renamed cabinet", ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	for _, descendant := range []EntityOut{shelf, item} {
		events := listAllEntityHistory(t, tRepos, f.gid, descendant.ID)
		require.Len(t, events, 1, "renaming a container must not create descendant events")
		assert.Equal(t, HistoryKindCreated, events[0].Kind)
	}

	_, err = tRepos.Entities.UpdateContainer(actorCtx, f.gid, cabinet.ID, EntityUpdate{
		Name: "Moved cabinet", ParentID: f.basement.ID,
	})
	require.NoError(t, err)
	cabinetEvents := listAllEntityHistory(t, tRepos, f.gid, cabinet.ID)
	updatedCabinet := findHistoryEvent(t, cabinetEvents, HistoryKindUpdated)
	movedCabinet := findHistoryEvent(t, cabinetEvents, HistoryKindMoved)
	for _, descendant := range []EntityOut{shelf, item} {
		events := listAllEntityHistory(t, tRepos, f.gid, descendant.ID)
		require.Len(t, events, 2)
		moved := findHistoryEvent(t, events, HistoryKindMoved)
		assertImplicitMoveEvent(t, moved, cabinet.ID, "Moved cabinet", movedCabinet.ID, movedCabinet.RevisionID, movedCabinet.OccurredAt)
		assert.Equal(t, updatedCabinet.RevisionID, moved.RevisionID)
	}
}

func TestEntityRepository_ImplicitMovesCollectionIsolation(t *testing.T) {
	ctx := context.Background()
	a := newLocationFixture(t, "implicit-isolation-a")
	b := newLocationFixture(t, "implicit-isolation-b")
	locTypeA := locationTypeIDForGroup(t, a.gid)
	locTypeB := locationTypeIDForGroup(t, b.gid)
	makeTree := func(f locationFixture, locTypeID uuid.UUID) (EntityOut, EntityOut, EntityOut) {
		cabinet, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: implicitTestCabinetName, EntityTypeID: locTypeID, ParentID: f.attic.ID,
		})
		require.NoError(t, err)
		shelf, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: testShelfLocationName, EntityTypeID: locTypeID, ParentID: cabinet.ID,
		})
		require.NoError(t, err)
		item, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: "Item", EntityTypeID: f.itemType, ParentID: shelf.ID,
		})
		require.NoError(t, err)
		return cabinet, shelf, item
	}
	cabinetA, shelfA, itemA := makeTree(a, locTypeA)
	cabinetB, shelfB, itemB := makeTree(b, locTypeB)
	foreignChild, err := tClient.Entity.Create().
		SetName("Foreign child").
		SetGroupID(b.gid).
		SetEntityTypeID(b.itemType).
		SetParentID(cabinetA.ID).
		Save(ctx)
	require.NoError(t, err)

	// A foreign collection cannot be mutated through another collection's
	// repository scope.
	err = tRepos.Entities.Patch(ctx, a.gid, cabinetB.ID, EntityPatch{ParentID: a.basement.ID})
	require.Error(t, err)
	assert.Empty(t, listAllEntityHistory(t, tRepos, b.gid, foreignChild.ID))

	require.NoError(t, tRepos.Entities.Patch(ctx, a.gid, cabinetA.ID, EntityPatch{ParentID: a.basement.ID}))
	for _, descendant := range []EntityOut{shelfA, itemA} {
		events := listAllEntityHistory(t, tRepos, a.gid, descendant.ID)
		require.Len(t, events, 2, "allowed collection descendants must receive implicit moves")
		assert.Equal(t, HistoryKindMoved, events[0].Kind)
	}
	for _, untouched := range []EntityOut{cabinetB, shelfB, itemB} {
		events := listAllEntityHistory(t, tRepos, b.gid, untouched.ID)
		require.Len(t, events, 1, "foreign collection entities must not receive implicit moves")
		assert.Equal(t, HistoryKindCreated, events[0].Kind)
	}
	assert.Empty(t, listAllEntityHistory(t, tRepos, b.gid, foreignChild.ID),
		"the descendant walk must stay inside the changed collection")
	gotB, err := tRepos.Entities.GetOneByGroup(ctx, b.gid, cabinetB.ID)
	require.NoError(t, err)
	require.NotNil(t, gotB.Parent)
	assert.Equal(t, b.attic.ID, gotB.Parent.ID)
}

func TestEntityRepository_ImplicitMovesRollbackLeavesNoHistory(t *testing.T) {
	f := newLocationFixture(t, "implicit-rollback")
	ctx := context.Background()
	locTypeID := locationTypeIDForGroup(t, f.gid)
	cabinet, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: implicitTestCabinetName, EntityTypeID: locTypeID, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	shelf, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: testShelfLocationName, EntityTypeID: locTypeID, ParentID: cabinet.ID,
	})
	require.NoError(t, err)
	item, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Item", EntityTypeID: f.itemType, ParentID: shelf.ID,
	})
	require.NoError(t, err)

	before := map[uuid.UUID]int{
		cabinet.ID: len(listAllEntityHistory(t, tRepos, f.gid, cabinet.ID)),
		shelf.ID:   len(listAllEntityHistory(t, tRepos, f.gid, shelf.ID)),
		item.ID:    len(listAllEntityHistory(t, tRepos, f.gid, item.ID)),
	}
	_, err = tClient.ExecContext(ctx, `
		CREATE TRIGGER fail_implicit_move_history
		BEFORE INSERT ON entity_history_events
		WHEN NEW.kind = 'moved' AND CAST(NEW.payload AS TEXT) LIKE '%"implicit":true%'
		BEGIN
			SELECT RAISE(ABORT, 'implicit history blocked');
		END`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = tClient.ExecContext(context.Background(), `DROP TRIGGER IF EXISTS fail_implicit_move_history`)
	})

	err = tRepos.Entities.Patch(patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb), f.gid, cabinet.ID, EntityPatch{
		ParentID: f.basement.ID,
	})
	require.Error(t, err)

	gotCabinet, err := tRepos.Entities.GetOneByGroup(ctx, f.gid, cabinet.ID)
	require.NoError(t, err)
	require.NotNil(t, gotCabinet.Parent)
	assert.Equal(t, f.attic.ID, gotCabinet.Parent.ID, "failed implicit history insert must roll back the move")
	for id, count := range before {
		assert.Len(t, listAllEntityHistory(t, tRepos, f.gid, id), count)
	}

	// The same guarantee holds for a type change applied through UpdateByGroup.
	_, err = tRepos.Entities.UpdateByGroup(
		patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb), f.gid, EntityUpdate{
			ID: cabinet.ID, Name: "Cabinet", Quantity: 1, ParentID: f.attic.ID, EntityTypeID: f.itemType,
		},
	)
	require.Error(t, err)
	typeID, err := tClient.Entity.Query().Where(entity.ID(cabinet.ID)).QueryEntityType().OnlyID(ctx)
	require.NoError(t, err)
	assert.Equal(t, locTypeID, typeID, "failed implicit history insert must roll back the type change")
	for id, count := range before {
		assert.Len(t, listAllEntityHistory(t, tRepos, f.gid, id), count)
	}
}

func TestOfflineCommandEntityMoveImplicitMoves(t *testing.T) {
	ctx := context.Background()
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	fixture := seedOfflineCommandFixture(t, repos, "implicit-offline-move")
	secondLocation, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: testBasementLocationName, EntityTypeID: fixture.locationType.ID,
	})
	require.NoError(t, err)
	cabinet, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: implicitTestCabinetName, EntityTypeID: fixture.locationType.ID, ParentID: fixture.location.ID,
	})
	require.NoError(t, err)
	shelf, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: testShelfLocationName, EntityTypeID: fixture.locationType.ID, ParentID: cabinet.ID,
	})
	require.NoError(t, err)
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Item", EntityTypeID: fixture.itemType.ID, ParentID: shelf.ID,
	})
	require.NoError(t, err)

	envelope := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   cabinet.ID.String(),
		"set":               map[string]any{testParentIDField: secondLocation.ID.String()},
		testExpectedField: map[string]any{
			testParentIDField:     fixture.location.ID.String(),
			testLocationIDField:   nil,
			testEntityTypeIDField: fixture.locationType.ID.String(),
			testSyncChildrenField: false,
		},
	}, map[string]any{testEntityExistsField: true})
	serverNow := time.Date(2027, 1, 2, 7, 8, 9, 0, time.UTC)

	response := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(response), string(response.Body))
	require.Equal(t, offlineCommandStatusApplied, decodeOfflineCommandResult(t, response).Status)

	cabinetMoved := findHistoryEvent(t, listAllEntityHistory(t, repos, fixture.group.ID, cabinet.ID), HistoryKindMoved)
	assert.Equal(t, serverNow, cabinetMoved.OccurredAt)
	assert.Equal(t, HistorySourceOffline, cabinetMoved.Source)
	assert.Equal(t, fixture.user.Name, cabinetMoved.Actor.Name)
	require.NotNil(t, cabinetMoved.Actor.ID)
	assert.Equal(t, fixture.user.ID, *cabinetMoved.Actor.ID)

	for _, descendant := range []EntityOut{shelf, item} {
		events := listAllEntityHistory(t, repos, fixture.group.ID, descendant.ID)
		require.Len(t, events, 2)
		moved := findHistoryEvent(t, events, HistoryKindMoved)
		assertImplicitMoveEvent(t, moved, cabinet.ID, implicitTestCabinetName, cabinetMoved.ID, cabinetMoved.RevisionID, serverNow)
		assert.Equal(t, HistorySourceOffline, moved.Source)
		assert.Equal(t, fixture.user.Name, moved.Actor.Name)
		require.NotNil(t, moved.Actor.ID)
		assert.Equal(t, fixture.user.ID, *moved.Actor.ID)
	}

	replay := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow.Add(time.Hour) },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, response.Body, replay.Body)
	for _, id := range []uuid.UUID{cabinet.ID, shelf.ID, item.ID} {
		assert.Len(t, listAllEntityHistory(t, repos, fixture.group.ID, id), 2)
	}
}

func TestOfflineCommandEntityMoveSyncChildrenImplicitMoves(t *testing.T) {
	ctx := context.Background()
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	fixture := seedOfflineCommandFixture(t, repos, "implicit-offline-sync")
	secondLocation, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: testBasementLocationName, EntityTypeID: fixture.locationType.ID,
	})
	require.NoError(t, err)
	container, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: implicitTestContainerName, EntityTypeID: fixture.itemType.ID, ParentID: fixture.location.ID,
	})
	require.NoError(t, err)
	listed, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Listed", EntityTypeID: fixture.itemType.ID, ParentID: container.ID, LocationID: secondLocation.ID,
	})
	require.NoError(t, err)
	grandchild, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Grandchild", EntityTypeID: fixture.itemType.ID, ParentID: listed.ID,
	})
	require.NoError(t, err)

	snapshot := mustSnapshot(t, repos, fixture)
	listedVersion := findSnapshotEntity(t, snapshot, listed.ID).Version
	envelope := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   container.ID.String(),
		"set": map[string]any{
			testParentIDField:     secondLocation.ID.String(),
			testSyncChildrenField: true,
		},
		testExpectedField: map[string]any{
			testParentIDField:     fixture.location.ID.String(),
			testLocationIDField:   nil,
			testEntityTypeIDField: fixture.itemType.ID.String(),
			testSyncChildrenField: false,
		},
		"children": []map[string]any{{"id": listed.ID.String(), "version": listedVersion}},
	}, map[string]any{testEntityExistsField: true})
	serverNow := time.Date(2027, 1, 2, 8, 9, 10, 0, time.UTC)

	response := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(response), string(response.Body))
	require.Equal(t, offlineCommandStatusApplied, decodeOfflineCommandResult(t, response).Status)

	containerMoved := findHistoryEvent(t, listAllEntityHistory(t, repos, fixture.group.ID, container.ID), HistoryKindMoved)
	for _, descendant := range []EntityOut{listed, grandchild} {
		events := listAllEntityHistory(t, repos, fixture.group.ID, descendant.ID)
		require.Len(t, events, 2)
		moved := findHistoryEvent(t, events, HistoryKindMoved)
		assertImplicitMoveEvent(t, moved, container.ID, implicitTestContainerName, containerMoved.ID, containerMoved.RevisionID, serverNow)
		assert.Equal(t, HistorySourceOffline, moved.Source)
	}
	listedAfter, err := repos.Entities.GetOneByGroup(ctx, fixture.group.ID, listed.ID)
	require.NoError(t, err)
	assert.Nil(t, listedAfter.LocationID)

	replay := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow.Add(time.Hour) },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, response.Body, replay.Body)
	for _, id := range []uuid.UUID{listed.ID, grandchild.ID} {
		assert.Len(t, listAllEntityHistory(t, repos, fixture.group.ID, id), 2)
	}
}

func TestOfflineCommandEntityMoveTypeChangeImplicitMoves(t *testing.T) {
	ctx := context.Background()
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	fixture := seedOfflineCommandFixture(t, repos, "implicit-offline-type")
	cabinet, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: implicitTestCabinetName, EntityTypeID: fixture.locationType.ID, ParentID: fixture.location.ID,
	})
	require.NoError(t, err)
	shelf, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: testShelfLocationName, EntityTypeID: fixture.locationType.ID, ParentID: cabinet.ID,
	})
	require.NoError(t, err)
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Item", EntityTypeID: fixture.itemType.ID, ParentID: shelf.ID,
	})
	require.NoError(t, err)

	envelope := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   cabinet.ID.String(),
		"set":               map[string]any{testEntityTypeIDField: fixture.itemType.ID.String()},
		testExpectedField:   map[string]any{testEntityTypeIDField: fixture.locationType.ID.String()},
	}, map[string]any{testEntityExistsField: true})
	serverNow := time.Date(2027, 1, 2, 9, 10, 11, 0, time.UTC)

	response := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(response), string(response.Body))
	require.Equal(t, offlineCommandStatusApplied, decodeOfflineCommandResult(t, response).Status)

	cabinetEvents := listAllEntityHistory(t, repos, fixture.group.ID, cabinet.ID)
	cabinetUpdated := findHistoryEvent(t, cabinetEvents, HistoryKindUpdated)
	assert.Empty(t, historyMovedEvents(cabinetEvents))
	shelfEvents := listAllEntityHistory(t, repos, fixture.group.ID, shelf.ID)
	require.Len(t, shelfEvents, 2)
	shelfMoved := findHistoryEvent(t, shelfEvents, HistoryKindMoved)
	assertImplicitMoveEvent(t, shelfMoved, cabinet.ID, implicitTestCabinetName, cabinetUpdated.ID, cabinetUpdated.RevisionID, serverNow)
	assert.Equal(t, HistorySourceOffline, shelfMoved.Source)
	assertNamedRef(t, historyPlacementSide(t, shelfMoved, "from")["location"], cabinet.ID, implicitTestCabinetName)
	assertNamedRef(t, historyPlacementSide(t, shelfMoved, "to")["location"], fixture.location.ID, fixture.location.Name)

	itemEvents := listAllEntityHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, itemEvents, 1, "grandchild pair is unchanged by the type change")
	assert.Equal(t, HistoryKindCreated, itemEvents[0].Kind)

	replay := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		Now: func() time.Time { return serverNow.Add(time.Hour) },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, response.Body, replay.Body)
	assert.Len(t, listAllEntityHistory(t, repos, fixture.group.ID, shelf.ID), 2)
}

func listEntityHistoryForRepos(t *testing.T, repos *AllRepos, gid, entityID uuid.UUID) []EntityHistoryEvent {
	t.Helper()
	page, err := repos.Entities.ListEntityHistory(
		context.Background(), gid, entityID, EntityHistoryQuery{Limit: EntityHistoryMaxLimit},
	)
	require.NoError(t, err)
	return page.Items
}

func TestPostgresEntityRepository_ImplicitMoves(t *testing.T) {
	client := postgresRevocationClient(t)
	repos := New(client, tbus, config.Storage{
		PrefixPath: "/", ConnString: "file://" + t.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	ctx := context.Background()
	group, err := repos.Groups.GroupCreate(ctx, "postgres-implicit", uuid.Nil)
	require.NoError(t, err)
	locType, err := repos.EntityTypes.GetDefault(ctx, group.ID, true)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	attic, err := repos.Entities.Create(ctx, group.ID, EntityCreate{Name: historyTestAttic, EntityTypeID: locType.ID})
	require.NoError(t, err)
	basement, err := repos.Entities.Create(ctx, group.ID, EntityCreate{Name: testBasementLocationName, EntityTypeID: locType.ID})
	require.NoError(t, err)
	cabinet, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
		Name: implicitTestCabinetName, EntityTypeID: locType.ID, ParentID: attic.ID,
	})
	require.NoError(t, err)
	shelf, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
		Name: testShelfLocationName, EntityTypeID: locType.ID, ParentID: cabinet.ID,
	})
	require.NoError(t, err)
	item, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
		Name: "Item", EntityTypeID: itemType.ID, ParentID: shelf.ID,
	})
	require.NoError(t, err)

	require.NoError(t, repos.Entities.Patch(
		patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb), group.ID, cabinet.ID,
		EntityPatch{ParentID: basement.ID},
	))
	cabinetMoved := findHistoryEvent(t, listEntityHistoryForRepos(t, repos, group.ID, cabinet.ID), HistoryKindMoved)
	for _, descendant := range []EntityOut{shelf, item} {
		events := listEntityHistoryForRepos(t, repos, group.ID, descendant.ID)
		require.Len(t, events, 2)
		moved := findHistoryEvent(t, events, HistoryKindMoved)
		assertImplicitMoveEvent(t, moved, cabinet.ID, implicitTestCabinetName, cabinetMoved.ID, cabinetMoved.RevisionID, cabinetMoved.OccurredAt)
	}
}

func TestEntityRepository_ImplicitMovesMediumCollection(t *testing.T) {
	f := newLocationFixture(t, "implicit-medium")
	ctx := context.Background()
	locTypeID := locationTypeIDForGroup(t, f.gid)
	cabinet, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: implicitTestCabinetName, EntityTypeID: locTypeID, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	shelf, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: testShelfLocationName, EntityTypeID: locTypeID, ParentID: cabinet.ID,
	})
	require.NoError(t, err)

	const nestedItems = 30
	nestedIDs := make([]uuid.UUID, 0, nestedItems)
	for i := 0; i < nestedItems; i++ {
		item, createErr := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
			Name: "Nested item", EntityTypeID: f.itemType, ParentID: shelf.ID,
		})
		require.NoError(t, createErr)
		nestedIDs = append(nestedIDs, item.ID)
	}

	const unrelatedLocations = 4
	const unrelatedItemsPerLocation = 80
	unrelatedIDs := make([]uuid.UUID, 0, unrelatedLocations*unrelatedItemsPerLocation)
	for i := 0; i < unrelatedLocations; i++ {
		location, createErr := tClient.Entity.Create().
			SetName("Unrelated location").
			SetGroupID(f.gid).
			SetEntityTypeID(locTypeID).
			SetParentID(f.basement.ID).
			Save(ctx)
		require.NoError(t, createErr)
		for j := 0; j < unrelatedItemsPerLocation; j++ {
			item, itemErr := tClient.Entity.Create().
				SetName("Unrelated item").
				SetGroupID(f.gid).
				SetEntityTypeID(f.itemType).
				SetParentID(location.ID).
				Save(ctx)
			require.NoError(t, itemErr)
			unrelatedIDs = append(unrelatedIDs, item.ID)
		}
	}

	start := time.Now()
	require.NoError(t, tRepos.Entities.Patch(context.Background(), f.gid, cabinet.ID, EntityPatch{
		ParentID: f.basement.ID,
	}))
	elapsed := time.Since(start)
	require.Less(t, elapsed, 5*time.Second, "subtree history capture must stay bounded on a medium collection")

	cabinetMoved := findHistoryEvent(t, listAllEntityHistory(t, tRepos, f.gid, cabinet.ID), HistoryKindMoved)
	shelfEvents := listAllEntityHistory(t, tRepos, f.gid, shelf.ID)
	require.Len(t, shelfEvents, 2)
	assertImplicitMoveEvent(t, findHistoryEvent(t, shelfEvents, HistoryKindMoved), cabinet.ID, implicitTestCabinetName, cabinetMoved.ID, cabinetMoved.RevisionID, cabinetMoved.OccurredAt)
	for _, id := range nestedIDs {
		events := listAllEntityHistory(t, tRepos, f.gid, id)
		require.Len(t, events, 2)
		moved := findHistoryEvent(t, events, HistoryKindMoved)
		assert.Equal(t, true, moved.Payload["implicit"])
		assert.Equal(t, cabinetMoved.RevisionID, moved.RevisionID)
	}
	for _, id := range unrelatedIDs {
		assert.Empty(t, listAllEntityHistory(t, tRepos, f.gid, id), "unrelated entities must not receive implicit moves")
	}
}
