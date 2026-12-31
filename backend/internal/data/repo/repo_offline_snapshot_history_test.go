package repo

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityhistoryevent"
)

const (
	offlineHistoryTestIndexKey  = "index"
	offlineHistoryTestFromKey   = "from"
	offlineHistoryTestToKey     = "to"
	offlineHistoryTestMarkerKey = "marker"
)

func createOfflineHistoryEntity(t *testing.T, client *ent.Client, gid, typeID uuid.UUID, name string) uuid.UUID {
	t.Helper()
	entityRow, err := client.Entity.Create().
		SetName(name).
		SetGroupID(gid).
		SetEntityTypeID(typeID).
		SetQuantity(1).
		Save(context.Background())
	require.NoError(t, err)
	return entityRow.ID
}

func appendOfflineHistoryEvents(
	t *testing.T,
	client *ent.Client,
	repos *AllRepos,
	events ...EntityHistoryEventCreate,
) {
	t.Helper()
	ctx := context.Background()
	tx, err := client.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, repos.Entities.AppendHistoryEvents(ctx, tx, events))
	require.NoError(t, tx.Commit())
}

func offlineHistoryEvent(
	gid, entityID uuid.UUID,
	kind HistoryKind,
	at time.Time,
	payload map[string]any,
) EntityHistoryEventCreate {
	actorID := uuid.New()
	return EntityHistoryEventCreate{
		GroupID:    gid,
		EntityID:   entityID,
		RevisionID: uuid.New(),
		OccurredAt: at,
		Kind:       kind,
		Actor: HistoryActor{
			UserID: &actorID,
			Name:   "Alice",
			Kind:   HistoryActorUser,
			Source: HistorySourceWeb,
		},
		Payload: payload,
	}
}

func historyEventsByEntity(events []OfflineHistoryEvent) map[uuid.UUID][]OfflineHistoryEvent {
	grouped := make(map[uuid.UUID][]OfflineHistoryEvent)
	for _, event := range events {
		grouped[event.EntityID] = append(grouped[event.EntityID], event)
	}
	return grouped
}

func assertOfflineHistoryOrdered(t *testing.T, events []OfflineHistoryEvent) {
	t.Helper()
	for i := 1; i < len(events); i++ {
		prev := events[i-1]
		cur := events[i]
		assert.False(t, cur.OccurredAt.After(prev.OccurredAt) ||
			(cur.OccurredAt.Equal(prev.OccurredAt) && cur.ID.String() > prev.ID.String()),
			"history must be sorted occurred_at DESC, id DESC")
	}
}

type offlineHistorySeed struct {
	id         uuid.UUID
	entityID   uuid.UUID
	revisionID uuid.UUID
	occurredAt time.Time
	payload    map[string]any
}

func bulkInsertOfflineHistory(t *testing.T, client *ent.Client, gid uuid.UUID, seeds []offlineHistorySeed) {
	t.Helper()
	ctx := context.Background()
	const chunkSize = 500
	for start := 0; start < len(seeds); start += chunkSize {
		end := min(start+chunkSize, len(seeds))
		builders := make([]*ent.EntityHistoryEventCreate, 0, end-start)
		for _, seed := range seeds[start:end] {
			payload := seed.payload
			if payload == nil {
				payload = map[string]any{}
			}
			builders = append(builders, client.EntityHistoryEvent.Create().
				SetID(seed.id).
				SetGroupID(gid).
				SetEntityID(seed.entityID).
				SetRevisionID(seed.revisionID).
				SetOccurredAt(seed.occurredAt.UTC()).
				SetKind(entityhistoryevent.KindUpdated).
				SetSource(entityhistoryevent.SourceWeb).
				SetActorName("Bulk Alice").
				SetActorKind(entityhistoryevent.ActorKindUser).
				SetPayload(payload))
		}
		_, err := client.EntityHistoryEvent.CreateBulk(builders...).Save(ctx)
		require.NoError(t, err)
	}
}

func runOfflineSnapshotHistoryContract(t *testing.T, client *ent.Client, repos *AllRepos) {
	t.Helper()
	ctx := context.Background()

	newGroup := func(name string) (Group, uuid.UUID, uuid.UUID) {
		t.Helper()
		group, err := repos.Groups.GroupCreate(ctx, name, uuid.Nil)
		require.NoError(t, err)
		itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
		require.NoError(t, err)
		locationType, err := repos.EntityTypes.GetDefault(ctx, group.ID, true)
		require.NoError(t, err)
		return group, itemType.ID, locationType.ID
	}

	t.Run("snapshot without history", func(t *testing.T) {
		group, _, _ := newGroup("No history")
		snapshot, err := repos.Entities.OfflineSnapshot(ctx, group.ID)
		require.NoError(t, err)
		require.NotNil(t, snapshot.History)
		assert.Empty(t, snapshot.History)
		assert.Equal(t, OfflineHistoryWindow{
			Months:       OfflineHistoryWindowMonths,
			MaxPerEntity: OfflineHistoryMaxPerEntity,
			MaxTotal:     OfflineHistoryMaxTotal,
			Truncated:    false,
		}, snapshot.HistoryWindow)

		raw, err := json.Marshal(snapshot)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"history":[]`)
		assert.Contains(t, string(raw), `"historyWindow":{"months":12,"maxPerEntity":100,"maxTotal":20000,"truncated":false}`)

		var legacy map[string]any
		require.NoError(t, json.Unmarshal(raw, &legacy))
		delete(legacy, "history")
		delete(legacy, "historyWindow")
		legacyRaw, err := json.Marshal(legacy)
		require.NoError(t, err)
		var accepted OfflineCollectionSnapshot
		require.NoError(t, json.Unmarshal(legacyRaw, &accepted))
		assert.Empty(t, accepted.History, "a snapshot without history is accepted as empty history")
	})

	t.Run("all history outside window is empty and truncated", func(t *testing.T) {
		group, itemTypeID, _ := newGroup("Old history only")
		itemID := createOfflineHistoryEntity(t, client, group.ID, itemTypeID, "Old item")
		oldAt := time.Now().UTC().AddDate(0, -13, 0)
		appendOfflineHistoryEvents(t, client, repos,
			offlineHistoryEvent(group.ID, itemID, HistoryKindCreated, oldAt, map[string]any{offlineHistoryTestMarkerKey: "old"}),
		)

		snapshot, err := repos.Entities.OfflineSnapshot(ctx, group.ID)
		require.NoError(t, err)
		require.NotNil(t, snapshot.History)
		assert.Empty(t, snapshot.History)
		assert.True(t, snapshot.HistoryWindow.Truncated)

		raw, err := json.Marshal(snapshot)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"history":[]`)
		assert.Contains(t, string(raw), `"truncated":true`)
	})

	t.Run("window, ordering, format and deleted snapshots", func(t *testing.T) {
		group, itemTypeID, locationTypeID := newGroup("History window")
		itemID := createOfflineHistoryEntity(t, client, group.ID, itemTypeID, "Drill")
		locationID := createOfflineHistoryEntity(t, client, group.ID, locationTypeID, historyTestAttic)
		deletedLocationID := createOfflineHistoryEntity(t, client, group.ID, locationTypeID, "Old attic")

		now := time.Now().UTC()
		oldAt := now.AddDate(0, -13, 0)
		base := now.Add(-2 * time.Hour).Truncate(time.Second)
		actor, err := repos.Users.Create(ctx, UserCreate{
			Name:           "Former member",
			Email:          uuid.NewString() + "@example.test",
			DefaultGroupID: group.ID,
		})
		require.NoError(t, err)

		updatedPayload := map[string]any{
			"changes": []any{
				map[string]any{"key": "name", "old": "Drill", "new": "Cordless drill"},
				map[string]any{
					"key":   "tags",
					"old":   []any{},
					"new":   []any{map[string]any{"id": uuid.NewString(), "name": "Fragile"}},
					"label": "Tags",
				},
			},
		}
		movedPayload := map[string]any{
			offlineHistoryTestFromKey: map[string]any{
				historyTestLocationKey: map[string]any{"id": deletedLocationID.String(), "name": "Old attic"},
				historyTestParentKey:   map[string]any{"id": deletedLocationID.String(), "name": "Old attic"},
			},
			offlineHistoryTestToKey: map[string]any{
				historyTestLocationKey: map[string]any{"id": locationID.String(), "name": historyTestAttic},
				historyTestParentKey:   map[string]any{"id": locationID.String(), "name": historyTestAttic},
			},
		}
		updated := offlineHistoryEvent(group.ID, itemID, HistoryKindUpdated, base, updatedPayload)
		updated.Actor = HistoryActor{
			UserID: &actor.ID,
			Name:   actor.Name,
			Kind:   HistoryActorUser,
			Source: HistorySourceAPI,
		}
		moved := offlineHistoryEvent(group.ID, itemID, HistoryKindMoved, base.Add(-time.Minute), movedPayload)
		moved.Actor = updated.Actor
		locationCreated := offlineHistoryEvent(group.ID, locationID, HistoryKindCreated, base.Add(-2*time.Minute), map[string]any{
			historyTestLocationKey: nil,
			historyTestParentKey:   nil,
		})
		appendOfflineHistoryEvents(t, client, repos,
			offlineHistoryEvent(group.ID, itemID, HistoryKindCreated, oldAt, map[string]any{offlineHistoryTestMarkerKey: "old"}),
			updated,
			moved,
			locationCreated,
		)

		require.NoError(t, repos.Entities.Delete(ctx, deletedLocationID))
		require.NoError(t, repos.Users.Delete(ctx, actor.ID))

		snapshot, err := repos.Entities.OfflineSnapshot(ctx, group.ID)
		require.NoError(t, err)
		require.Len(t, snapshot.History, 3, "events older than 12 months must be excluded")
		assert.True(t, snapshot.HistoryWindow.Truncated)
		assert.Equal(t, []uuid.UUID{itemID, itemID, locationID}, []uuid.UUID{
			snapshot.History[0].EntityID, snapshot.History[1].EntityID, snapshot.History[2].EntityID,
		})
		assert.Equal(t, []HistoryKind{HistoryKindUpdated, HistoryKindMoved, HistoryKindCreated}, []HistoryKind{
			snapshot.History[0].Kind, snapshot.History[1].Kind, snapshot.History[2].Kind,
		})
		assert.True(t, snapshot.History[0].OccurredAt.After(snapshot.History[1].OccurredAt))
		assert.True(t, snapshot.History[1].OccurredAt.After(snapshot.History[2].OccurredAt))

		gotUpdated := snapshot.History[0]
		require.NotNil(t, gotUpdated.Actor.ID)
		assert.Equal(t, actor.ID, *gotUpdated.Actor.ID)
		assert.Equal(t, "Former member", gotUpdated.Actor.Name)
		assert.Equal(t, HistoryActorUser, gotUpdated.Actor.Kind)
		assert.Equal(t, HistorySourceAPI, gotUpdated.Source)
		assert.Equal(t, updatedPayload, gotUpdated.Payload)

		gotMoved := snapshot.History[1]
		from := gotMoved.Payload[offlineHistoryTestFromKey].(map[string]any)
		assert.Equal(t, "Old attic", from[historyTestLocationKey].(map[string]any)["name"],
			"deleted location name snapshot must remain readable")

		page, err := repos.Entities.ListEntityHistory(ctx, group.ID, itemID, EntityHistoryQuery{Limit: 10})
		require.NoError(t, err)
		var restUpdated *EntityHistoryEvent
		for i := range page.Items {
			if page.Items[i].ID == gotUpdated.ID {
				restUpdated = &page.Items[i]
				break
			}
		}
		require.NotNil(t, restUpdated)
		assert.Equal(t, restUpdated.ID, gotUpdated.ID)
		assert.Equal(t, restUpdated.RevisionID, gotUpdated.RevisionID)
		assert.Equal(t, restUpdated.OccurredAt.UTC(), gotUpdated.OccurredAt.UTC())
		assert.Equal(t, restUpdated.Kind, gotUpdated.Kind)
		assert.Equal(t, restUpdated.Source, gotUpdated.Source)
		assert.Equal(t, restUpdated.Actor, gotUpdated.Actor)
		assert.Equal(t, restUpdated.Payload, gotUpdated.Payload)

		raw, err := json.Marshal(snapshot)
		require.NoError(t, err)
		var decoded struct {
			History []map[string]any `json:"history"`
		}
		require.NoError(t, json.Unmarshal(raw, &decoded))
		require.NotEmpty(t, decoded.History)
		_, hasEntityID := decoded.History[0]["entityId"]
		_, hasRevisionID := decoded.History[0]["revisionId"]
		_, hasActor := decoded.History[0]["actor"]
		_, hasPayload := decoded.History[0]["payload"]
		_, hasNestedEvent := decoded.History[0]["EntityHistoryEvent"]
		assert.True(t, hasEntityID, "history events expose entityId at the top level")
		assert.True(t, hasRevisionID)
		assert.True(t, hasActor)
		assert.True(t, hasPayload)
		assert.False(t, hasNestedEvent, "REST event fields must be flattened, not nested")
	})

	t.Run("equal timestamps use id descending", func(t *testing.T) {
		group, itemTypeID, _ := newGroup("History tie order")
		itemID := createOfflineHistoryEntity(t, client, group.ID, itemTypeID, "Tie item")
		at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
		ids := []uuid.UUID{
			uuid.MustParse("00000000-0000-4000-8000-000000000001"),
			uuid.MustParse("00000000-0000-4000-8000-000000000002"),
			uuid.MustParse("00000000-0000-4000-8000-000000000003"),
		}
		seeds := make([]offlineHistorySeed, 0, len(ids))
		for _, id := range ids {
			seeds = append(seeds, offlineHistorySeed{
				id:         id,
				entityID:   itemID,
				revisionID: uuid.New(),
				occurredAt: at,
				payload:    map[string]any{},
			})
		}
		bulkInsertOfflineHistory(t, client, group.ID, seeds)

		snapshot, err := repos.Entities.OfflineSnapshot(ctx, group.ID)
		require.NoError(t, err)
		require.Len(t, snapshot.History, 3)
		assert.False(t, snapshot.HistoryWindow.Truncated)
		assert.Equal(t, []uuid.UUID{ids[2], ids[1], ids[0]}, []uuid.UUID{
			snapshot.History[0].ID, snapshot.History[1].ID, snapshot.History[2].ID,
		})
	})

	t.Run("per-entity limit keeps newest events including locations", func(t *testing.T) {
		group, itemTypeID, locationTypeID := newGroup("History per entity")
		itemA := createOfflineHistoryEntity(t, client, group.ID, itemTypeID, "Item A")
		itemB := createOfflineHistoryEntity(t, client, group.ID, itemTypeID, "Item B")
		location := createOfflineHistoryEntity(t, client, group.ID, locationTypeID, "Location")
		base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

		events := make([]EntityHistoryEventCreate, 0, 111)
		for i := 0; i < 105; i++ {
			events = append(events, offlineHistoryEvent(group.ID, itemA, HistoryKindUpdated, base.Add(time.Duration(i)*time.Second), map[string]any{offlineHistoryTestIndexKey: i}))
		}
		for i := 0; i < 5; i++ {
			events = append(events, offlineHistoryEvent(group.ID, itemB, HistoryKindUpdated, base.Add(time.Duration(1000+i)*time.Second), map[string]any{offlineHistoryTestIndexKey: 1000 + i}))
		}
		events = append(events, offlineHistoryEvent(group.ID, location, HistoryKindCreated, base.Add(2000*time.Second), map[string]any{historyTestLocationKey: nil}))
		appendOfflineHistoryEvents(t, client, repos, events...)

		snapshot, err := repos.Entities.OfflineSnapshot(ctx, group.ID)
		require.NoError(t, err)
		assert.True(t, snapshot.HistoryWindow.Truncated)
		require.Len(t, snapshot.History, 106)
		grouped := historyEventsByEntity(snapshot.History)
		require.Len(t, grouped[itemA], OfflineHistoryMaxPerEntity)
		require.Len(t, grouped[itemB], 5)
		require.Len(t, grouped[location], 1)
		for i, event := range grouped[itemA] {
			assert.Equal(t, base.Add(time.Duration(104-i)*time.Second), event.OccurredAt)
		}
		assert.Equal(t, base.Add(2000*time.Second), snapshot.History[0].OccurredAt)
		assert.Equal(t, base.Add(1004*time.Second), snapshot.History[1].OccurredAt)
		assertOfflineHistoryOrdered(t, snapshot.History)
	})

	t.Run("exactly per-entity limit is not truncated", func(t *testing.T) {
		group, itemTypeID, _ := newGroup("History exact per entity")
		itemID := createOfflineHistoryEntity(t, client, group.ID, itemTypeID, "Exact item")
		base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
		events := make([]EntityHistoryEventCreate, 0, OfflineHistoryMaxPerEntity)
		for i := 0; i < OfflineHistoryMaxPerEntity; i++ {
			events = append(events, offlineHistoryEvent(group.ID, itemID, HistoryKindUpdated, base.Add(time.Duration(i)*time.Second), map[string]any{offlineHistoryTestIndexKey: i}))
		}
		appendOfflineHistoryEvents(t, client, repos, events...)
		snapshot, err := repos.Entities.OfflineSnapshot(ctx, group.ID)
		require.NoError(t, err)
		assert.Len(t, snapshot.History, OfflineHistoryMaxPerEntity)
		assert.False(t, snapshot.HistoryWindow.Truncated)
	})

	t.Run("collection total limit keeps newest 20000", func(t *testing.T) {
		group, itemTypeID, _ := newGroup("History total limit")
		const entityCount = 201
		entityIDs := make([]uuid.UUID, 0, entityCount)
		for i := 0; i < entityCount; i++ {
			entityIDs = append(entityIDs, createOfflineHistoryEntity(t, client, group.ID, itemTypeID, "Total item"))
		}
		base := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Second)
		totalEvents := entityCount * OfflineHistoryMaxPerEntity
		seeds := make([]offlineHistorySeed, 0, totalEvents)
		for i := 0; i < totalEvents; i++ {
			seeds = append(seeds, offlineHistorySeed{
				id:         uuid.New(),
				entityID:   entityIDs[i%entityCount],
				revisionID: uuid.New(),
				occurredAt: base.Add(time.Duration(i) * time.Second),
				payload:    map[string]any{offlineHistoryTestIndexKey: i},
			})
		}
		bulkInsertOfflineHistory(t, client, group.ID, seeds)

		snapshot, err := repos.Entities.OfflineSnapshot(ctx, group.ID)
		require.NoError(t, err)
		assert.True(t, snapshot.HistoryWindow.Truncated)
		require.Len(t, snapshot.History, OfflineHistoryMaxTotal)
		assert.Equal(t, base.Add(time.Duration(totalEvents-1)*time.Second), snapshot.History[0].OccurredAt)
		oldestKept := base.Add(time.Duration(totalEvents-OfflineHistoryMaxTotal) * time.Second)
		assert.Equal(t, oldestKept, snapshot.History[len(snapshot.History)-1].OccurredAt)
		assertOfflineHistoryOrdered(t, snapshot.History)
	})

	t.Run("collection isolation excludes foreign history and window flags", func(t *testing.T) {
		group, itemTypeID, _ := newGroup("History isolation")
		itemID := createOfflineHistoryEntity(t, client, group.ID, itemTypeID, "Own item")
		foreignGroup, foreignItemTypeID, _ := newGroup("History foreign")
		foreignItemID := createOfflineHistoryEntity(t, client, foreignGroup.ID, foreignItemTypeID, "Foreign item")

		now := time.Now().UTC()
		appendOfflineHistoryEvents(t, client, repos,
			offlineHistoryEvent(group.ID, itemID, HistoryKindUpdated, now.Add(-time.Hour), map[string]any{offlineHistoryTestMarkerKey: "own"}),
			offlineHistoryEvent(foreignGroup.ID, foreignItemID, HistoryKindUpdated, now.AddDate(0, -13, 0), map[string]any{offlineHistoryTestMarkerKey: "foreign-old"}),
		)
		snapshot, err := repos.Entities.OfflineSnapshot(ctx, group.ID)
		require.NoError(t, err)
		require.Len(t, snapshot.History, 1)
		assert.Equal(t, itemID, snapshot.History[0].EntityID)
		assert.Equal(t, "own", snapshot.History[0].Payload[offlineHistoryTestMarkerKey])
		assert.False(t, snapshot.HistoryWindow.Truncated,
			"a foreign collection's old history must not mark this snapshot truncated")
	})
}

func TestOfflineSnapshotHistorySQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineSnapshotHistoryContract(t, client, repos)
}

func TestPostgresOfflineSnapshotHistory(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineSnapshotHistoryContract(t, client, repos)
}

func TestOfflineSnapshotHistoryQueryCountAndDeletedRecords(t *testing.T) {
	ctx := context.Background()
	client, repos, queryCount := newOfflineSnapshotCountingRepos(t, "history-count.db")

	group, err := repos.Groups.GroupCreate(ctx, "History query count", uuid.Nil)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	locationType, err := repos.EntityTypes.GetDefault(ctx, group.ID, true)
	require.NoError(t, err)
	itemID := createOfflineHistoryEntity(t, client, group.ID, itemType.ID, "Counted item")
	locationID := createOfflineHistoryEntity(t, client, group.ID, locationType.ID, "Deleted location")

	measure := func() (OfflineCollectionSnapshot, int64) {
		t.Helper()
		queryCount.Store(0)
		snapshot, snapshotErr := repos.Entities.OfflineSnapshot(ctx, group.ID)
		require.NoError(t, snapshotErr)
		return snapshot, queryCount.Load()
	}

	now := time.Now().UTC()
	appendOfflineHistoryEvents(t, client, repos,
		offlineHistoryEvent(group.ID, itemID, HistoryKindUpdated, now.Add(-time.Hour), map[string]any{offlineHistoryTestIndexKey: 0}),
	)
	singleSnapshot, singleEventCount := measure()
	assert.Len(t, singleSnapshot.History, 1)

	events := make([]EntityHistoryEventCreate, 0, 60)
	for i := 1; i <= 60; i++ {
		events = append(events, offlineHistoryEvent(group.ID, itemID, HistoryKindUpdated, now.Add(-time.Hour-time.Duration(i)*time.Second), map[string]any{offlineHistoryTestIndexKey: i}))
	}
	appendOfflineHistoryEvents(t, client, repos, events...)
	manySnapshot, manyEventsCount := measure()
	assert.Len(t, manySnapshot.History, 61)
	assert.Equal(t, singleEventCount, manyEventsCount, "snapshot query count must not grow with history events")

	actor, err := repos.Users.Create(ctx, UserCreate{
		Name:           "Deleted actor",
		Email:          uuid.NewString() + "@example.test",
		DefaultGroupID: group.ID,
	})
	require.NoError(t, err)
	deletedEvent := offlineHistoryEvent(group.ID, itemID, HistoryKindMoved, now.Add(-30*time.Minute), map[string]any{
		offlineHistoryTestFromKey: map[string]any{
			historyTestLocationKey: map[string]any{"id": locationID.String(), "name": "Deleted location"},
			historyTestParentKey:   nil,
		},
		offlineHistoryTestToKey: map[string]any{historyTestLocationKey: nil, historyTestParentKey: nil},
	})
	deletedEvent.Actor = HistoryActor{
		UserID: &actor.ID,
		Name:   actor.Name,
		Kind:   HistoryActorUser,
		Source: HistorySourceWeb,
	}
	appendOfflineHistoryEvents(t, client, repos, deletedEvent)
	require.NoError(t, repos.Entities.Delete(ctx, locationID))
	require.NoError(t, repos.Users.Delete(ctx, actor.ID))

	snapshot, afterDeleteCount := measure()
	assert.Len(t, snapshot.History, 62)
	assert.Equal(t, singleEventCount, afterDeleteCount,
		"snapshot query count must not change when referenced records are deleted")
	var gotMoved *OfflineHistoryEvent
	for i := range snapshot.History {
		if snapshot.History[i].Kind == HistoryKindMoved {
			gotMoved = &snapshot.History[i]
			break
		}
	}
	require.NotNil(t, gotMoved)
	require.NotNil(t, gotMoved.Actor.ID)
	assert.Equal(t, actor.ID, *gotMoved.Actor.ID)
	assert.Equal(t, "Deleted actor", gotMoved.Actor.Name)
	assert.Equal(t, "Deleted location", gotMoved.Payload[offlineHistoryTestFromKey].(map[string]any)[historyTestLocationKey].(map[string]any)["name"])
}
