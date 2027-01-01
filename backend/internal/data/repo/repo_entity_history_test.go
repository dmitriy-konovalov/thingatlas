package repo

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityfield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityhistoryevent"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

const (
	historyTestAttic       = "Attic"
	historyTestLocationKey = "location"
	historyTestParentKey   = "parent"
)

type historyHarness struct {
	repos    *EntityRepository
	client   *ent.Client
	gid      uuid.UUID
	itemType uuid.UUID
	entityID uuid.UUID
}

func newHistoryHarness(t *testing.T, repos *AllRepos, client *ent.Client, prefix string) historyHarness {
	t.Helper()
	ctx := context.Background()

	group, err := repos.Groups.GroupCreate(ctx, prefix+"-"+uuid.NewString()[:8], uuid.Nil)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	item, err := client.Entity.Create().
		SetName("History item").
		SetGroupID(group.ID).
		SetEntityTypeID(itemType.ID).
		SetQuantity(1).
		Save(ctx)
	require.NoError(t, err)
	return historyHarness{
		repos:    repos.Entities,
		client:   client,
		gid:      group.ID,
		itemType: itemType.ID,
		entityID: item.ID,
	}
}

func (h historyHarness) append(t *testing.T, events ...EntityHistoryEventCreate) {
	t.Helper()
	for i := range events {
		if events[i].GroupID == uuid.Nil {
			events[i].GroupID = h.gid
		}
		if events[i].EntityID == uuid.Nil {
			events[i].EntityID = h.entityID
		}
	}
	tx, err := h.client.Tx(context.Background())
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, h.repos.AppendHistoryEvents(context.Background(), tx, events))
	require.NoError(t, tx.Commit())
}

func historyEvent(kind HistoryKind, at time.Time, payload map[string]any) EntityHistoryEventCreate {
	actorID := uuid.New()
	return EntityHistoryEventCreate{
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

func historyKinds(items []EntityHistoryEvent) []string {
	kinds := make([]string, len(items))
	for i, item := range items {
		kinds[i] = string(item.Kind)
	}
	return kinds
}

func TestEntityRepository_AppendAndListHistory(t *testing.T) {
	ctx := context.Background()
	h := newHistoryHarness(t, tRepos, tClient, "history-append")
	base := time.Date(2026, 12, 31, 12, 0, 0, 123456789, time.UTC)

	createdPayload := map[string]any{historyTestLocationKey: nil, historyTestParentKey: nil}
	movedPayload := map[string]any{
		"from": map[string]any{historyTestLocationKey: nil, historyTestParentKey: nil},
		"to": map[string]any{
			historyTestLocationKey: map[string]any{"id": uuid.NewString(), "name": historyTestAttic},
			historyTestParentKey:   map[string]any{"id": uuid.NewString(), "name": historyTestAttic},
		},
	}
	updatedPayload := map[string]any{
		"changes": []any{
			map[string]any{"key": "name", "old": "Old", "new": "New"},
		},
	}
	duplicatedPayload := map[string]any{
		"sourceEntity": map[string]any{"id": uuid.NewString(), "name": "Source"},
	}

	events := []EntityHistoryEventCreate{
		historyEvent(HistoryKindCreated, base.Add(-2*time.Hour), createdPayload),
		historyEvent(HistoryKindMoved, base.Add(-time.Hour), movedPayload),
		historyEvent(HistoryKindUpdated, base, updatedPayload),
		historyEvent(HistoryKindImported, base.Add(time.Hour), map[string]any{}),
		historyEvent(HistoryKindDuplicated, base.Add(2*time.Hour), duplicatedPayload),
	}
	h.append(t, events...)

	page, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{})
	require.NoError(t, err)
	require.Nil(t, page.NextCursor)
	require.Len(t, page.Items, 5)
	assert.Equal(t, []string{"duplicated", "imported", "updated", "moved", "created"}, historyKinds(page.Items))

	created := page.Items[4]
	assert.Equal(t, events[0].RevisionID, created.RevisionID)
	assert.Equal(t, HistoryKindCreated, created.Kind)
	assert.Equal(t, HistorySourceWeb, created.Source)
	assert.Equal(t, HistoryActorUser, created.Actor.Kind)
	assert.Equal(t, "Alice", created.Actor.Name)
	require.NotNil(t, created.Actor.ID)
	assert.Equal(t, *events[0].Actor.UserID, *created.Actor.ID)
	assert.Equal(t, base.Add(-2*time.Hour).UTC(), created.OccurredAt)
	assert.Equal(t, time.UTC, created.OccurredAt.Location())
	assert.Equal(t, createdPayload, created.Payload)

	moved := page.Items[3]
	assert.Equal(t, movedPayload, moved.Payload)
	assert.Equal(t, historyTestAttic, moved.Payload["to"].(map[string]any)[historyTestLocationKey].(map[string]any)["name"])

	updated := page.Items[2]
	assert.Equal(t, updatedPayload, updated.Payload)
}

func TestHistorySourceNormalizesLegacyOfflineToApp(t *testing.T) {
	ctx := context.Background()
	h := newHistoryHarness(t, tRepos, tClient, "history-legacy-source")
	event := historyEvent(HistoryKindUpdated, time.Now().UTC(), map[string]any{
		"changes": []any{map[string]any{"key": "name", "old": "Old", "new": "New"}},
	})
	event.Actor.Source = HistorySource("offline")
	h.append(t, event)

	page, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, HistorySourceApp, page.Items[0].Source)
	assert.Equal(t, HistorySourceApp, NormalizeHistorySource(HistorySource("offline")))
	assert.Equal(t, HistorySourceWeb, NormalizeHistorySource(HistorySourceWeb))
}

func TestEntityRepository_AppendHistoryEventsUsesTransaction(t *testing.T) {
	ctx := context.Background()
	h := newHistoryHarness(t, tRepos, tClient, "history-tx")
	event := historyEvent(HistoryKindCreated, time.Now().UTC(), map[string]any{})
	event.GroupID = h.gid
	event.EntityID = h.entityID

	tx, err := tClient.Tx(ctx)
	require.NoError(t, err)
	require.NoError(t, h.repos.AppendHistoryEvents(ctx, tx, []EntityHistoryEventCreate{event}))
	require.NoError(t, tx.Rollback())

	page, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{})
	require.NoError(t, err)
	assert.Empty(t, page.Items, "rolled-back transaction must leave no history event")

	require.Error(t, h.repos.AppendHistoryEvents(ctx, nil, []EntityHistoryEventCreate{event}),
		"appending history without a transaction must fail")
}

func TestEntityRepository_ListEntityHistoryFilters(t *testing.T) {
	ctx := context.Background()
	h := newHistoryHarness(t, tRepos, tClient, "history-filter")
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	h.append(t,
		historyEvent(HistoryKindCreated, base, map[string]any{}),
		historyEvent(HistoryKindMoved, base.Add(time.Minute), map[string]any{}),
		historyEvent(HistoryKindUpdated, base.Add(2*time.Minute), map[string]any{}),
		historyEvent(HistoryKindImported, base.Add(3*time.Minute), map[string]any{}),
		historyEvent(HistoryKindDuplicated, base.Add(4*time.Minute), map[string]any{}),
	)

	all, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Filter: EntityHistoryFilterAll})
	require.NoError(t, err)
	assert.Equal(t, []string{"duplicated", "imported", "updated", "moved", "created"}, historyKinds(all.Items))

	movement, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Filter: EntityHistoryFilterMovement})
	require.NoError(t, err)
	assert.Equal(t, []string{"moved"}, historyKinds(movement.Items))

	change, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Filter: EntityHistoryFilterChange})
	require.NoError(t, err)
	assert.Equal(t, []string{"duplicated", "imported", "updated", "created"}, historyKinds(change.Items))

	_, err = h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Filter: EntityHistoryFilter("unknown")})
	require.ErrorIs(t, err, ErrInvalidEntityHistoryFilter)
}

func TestEntityRepository_ListEntityHistoryPaginationStableWithEqualTimes(t *testing.T) {
	ctx := context.Background()
	h := newHistoryHarness(t, tRepos, tClient, "history-pagination")
	at := time.Date(2026, 12, 31, 12, 0, 0, 500000000, time.UTC)
	events := make([]EntityHistoryEventCreate, 0, 7)
	for i := 0; i < 7; i++ {
		events = append(events, historyEvent(HistoryKindUpdated, at, map[string]any{"index": i}))
	}
	h.append(t, events...)

	full, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Limit: EntityHistoryMaxLimit})
	require.NoError(t, err)
	require.Len(t, full.Items, 7)
	require.Nil(t, full.NextCursor)

	expectedIDs := make([]string, len(full.Items))
	for i, item := range full.Items {
		expectedIDs[i] = item.ID.String()
	}
	sort.Sort(sort.Reverse(sort.StringSlice(expectedIDs)))
	actualIDs := make([]string, len(full.Items))
	for i, item := range full.Items {
		actualIDs[i] = item.ID.String()
	}
	assert.Equal(t, expectedIDs, actualIDs, "equal timestamps must sort by id DESC")

	var paged []EntityHistoryEvent
	cursor := ""
	for pageNumber := 0; ; pageNumber++ {
		require.Less(t, pageNumber, 10, "pagination did not terminate")
		page, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Limit: 2, Cursor: cursor})
		require.NoError(t, err)
		paged = append(paged, page.Items...)
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	require.Len(t, paged, 7)
	assert.Equal(t, full.Items, paged, "pages must reproduce the full stable order without gaps or duplicates")

	_, err = h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Cursor: "not-a-cursor"})
	require.ErrorIs(t, err, ErrInvalidEntityHistoryCursor)

	_, err = h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Limit: EntityHistoryMaxLimit + 1})
	require.ErrorIs(t, err, ErrInvalidEntityHistoryLimit)
}

func TestEntityRepository_ListEntityHistoryDefaultsAndLimits(t *testing.T) {
	ctx := context.Background()
	h := newHistoryHarness(t, tRepos, tClient, "history-limits")
	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	events := make([]EntityHistoryEventCreate, 0, EntityHistoryDefaultLimit+5)
	for i := 0; i < EntityHistoryDefaultLimit+5; i++ {
		events = append(events, historyEvent(HistoryKindUpdated, base.Add(time.Duration(i)*time.Second), map[string]any{"index": i}))
	}
	h.append(t, events...)

	page, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{})
	require.NoError(t, err)
	assert.Len(t, page.Items, EntityHistoryDefaultLimit)
	require.NotNil(t, page.NextCursor)

	all, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Limit: EntityHistoryMaxLimit})
	require.NoError(t, err)
	assert.Len(t, all.Items, EntityHistoryDefaultLimit+5)
	assert.Nil(t, all.NextCursor)
}

func TestEntityRepository_ListEntityHistoryCollectionIsolation(t *testing.T) {
	ctx := context.Background()
	first := newHistoryHarness(t, tRepos, tClient, "history-isolation-a")
	second := newHistoryHarness(t, tRepos, tClient, "history-isolation-b")
	first.append(t, historyEvent(HistoryKindCreated, time.Now().UTC(), map[string]any{"owner": "first"}))
	second.append(t, historyEvent(HistoryKindCreated, time.Now().UTC(), map[string]any{"owner": "second"}))

	_, err := first.repos.ListEntityHistory(ctx, first.gid, second.entityID, EntityHistoryQuery{})
	require.True(t, ent.IsNotFound(err), "foreign entity must not reveal history")
	_, err = first.repos.ListEntityHistory(ctx, second.gid, first.entityID, EntityHistoryQuery{})
	require.True(t, ent.IsNotFound(err), "foreign collection scope must not reveal history")

	foreign := historyEvent(HistoryKindCreated, time.Now().UTC(), map[string]any{})
	foreign.GroupID = first.gid
	foreign.EntityID = second.entityID
	tx, err := tClient.Tx(ctx)
	require.NoError(t, err)
	err = first.repos.AppendHistoryEvents(ctx, tx, []EntityHistoryEventCreate{foreign})
	require.True(t, ent.IsNotFound(err), "append must reject an entity outside the event group")
	require.NoError(t, tx.Rollback())

	// A stray row whose group and entity do not belong together must not leak
	// through either collection's entity history.
	_, err = tClient.EntityHistoryEvent.Create().
		SetGroupID(first.gid).
		SetEntityID(second.entityID).
		SetRevisionID(uuid.New()).
		SetOccurredAt(time.Now().UTC()).
		SetKind(entityhistoryevent.KindUpdated).
		SetSource(entityhistoryevent.SourceWeb).
		SetActorName("Alice").
		SetActorKind(entityhistoryevent.ActorKindUser).
		SetPayload(map[string]any{"owner": "cross"}).
		Save(ctx)
	require.NoError(t, err)

	page, err := second.repos.ListEntityHistory(ctx, second.gid, second.entityID, EntityHistoryQuery{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, "second", page.Items[0].Payload["owner"])
}

func TestEntityRepository_ListEntityHistoryKeepsSnapshotsAfterDeletion(t *testing.T) {
	ctx := context.Background()
	h := newHistoryHarness(t, tRepos, tClient, "history-snapshots")

	locationType, err := tRepos.EntityTypes.GetDefault(ctx, h.gid, true)
	require.NoError(t, err)
	location, err := tRepos.Entities.Create(ctx, h.gid, EntityCreate{
		Name:         historyTestAttic,
		EntityTypeID: locationType.ID,
	})
	require.NoError(t, err)
	tag, err := tRepos.Tags.Create(ctx, h.gid, TagCreate{Name: "Fragile"})
	require.NoError(t, err)
	actor, err := tRepos.Users.Create(ctx, userFactory())
	require.NoError(t, err)

	field, err := tClient.EntityField.Create().
		SetEntityID(h.entityID).
		SetName("Serial").
		SetType(entityfield.TypeText).
		SetTextValue("abc").
		Save(ctx)
	require.NoError(t, err)
	fieldID := field.ID
	attachmentID := uuid.New()
	maintenanceID := uuid.New()

	moved := historyEvent(HistoryKindMoved, time.Now().UTC(), map[string]any{
		"from": map[string]any{historyTestLocationKey: nil, historyTestParentKey: nil},
		"to": map[string]any{
			historyTestLocationKey: map[string]any{"id": location.ID.String(), "name": historyTestAttic},
			historyTestParentKey:   map[string]any{"id": location.ID.String(), "name": historyTestAttic},
		},
	})
	moved.Actor = HistoryActor{
		UserID: &actor.ID,
		Name:   actor.Name,
		Kind:   HistoryActorUser,
		Source: HistorySourceWeb,
	}
	updated := historyEvent(HistoryKindUpdated, time.Now().UTC(), map[string]any{
		"changes": []any{
			map[string]any{"key": "name", "old": "History item", "new": "Renamed"},
			map[string]any{
				"key":   "customField:" + fieldID.String(),
				"label": "Serial",
				"old":   "abc",
				"new":   "xyz",
			},
			map[string]any{
				"key": "tags",
				"old": []any{},
				"new": []any{map[string]any{"id": tag.ID.String(), "name": "Fragile"}},
			},
			map[string]any{
				"key":   "attachment:" + attachmentID.String(),
				"label": "Photo",
				"old":   nil,
				"new":   map[string]any{"title": "Photo", "type": "photo", "primary": true, "externalLink": false},
			},
			map[string]any{
				"key":   "maintenance:" + maintenanceID.String(),
				"label": "Oil change",
				"old":   nil,
				"new":   map[string]any{"name": "Oil change", "completedDate": "2026-12-31", "scheduledDate": nil, "cost": 10},
			},
		},
	})
	h.append(t, moved, updated)

	require.NoError(t, tRepos.Entities.Delete(ctx, location.ID))
	require.NoError(t, tRepos.Tags.DeleteByGroup(ctx, h.gid, tag.ID))
	require.NoError(t, tClient.EntityField.DeleteOneID(fieldID).Exec(ctx))
	require.NoError(t, tRepos.Users.Delete(ctx, actor.ID))

	page, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{})
	require.NoError(t, err)
	require.Len(t, page.Items, 2)

	moveEvent := page.Items[1]
	assert.Equal(t, historyTestAttic, moveEvent.Payload["to"].(map[string]any)[historyTestLocationKey].(map[string]any)["name"])
	require.NotNil(t, moveEvent.Actor.ID)
	assert.Equal(t, actor.ID, *moveEvent.Actor.ID)
	assert.Equal(t, actor.Name, moveEvent.Actor.Name)

	changes := page.Items[0].Payload["changes"].([]any)
	require.Len(t, changes, 5)
	assert.Equal(t, "Serial", changes[1].(map[string]any)["label"])
	tagsNew := changes[2].(map[string]any)["new"].([]any)
	assert.Equal(t, "Fragile", tagsNew[0].(map[string]any)["name"])
	assert.Equal(t, "Photo", changes[3].(map[string]any)["label"])
	assert.Equal(t, "Oil change", changes[4].(map[string]any)["label"])
}

func TestPostgresEntityHistoryRepository(t *testing.T) {
	ctx := context.Background()
	client := postgresRevocationClient(t)
	repos := New(client, tbus, config.Storage{
		PrefixPath: "/", ConnString: "file://" + t.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	h := newHistoryHarness(t, repos, client, "postgres-history")

	at := time.Date(2026, 12, 31, 12, 0, 0, 123456000, time.UTC)
	events := make([]EntityHistoryEventCreate, 0, 4)
	for i := 0; i < 4; i++ {
		events = append(events, historyEvent(HistoryKindUpdated, at, map[string]any{"index": i}))
	}
	events = append(events, historyEvent(HistoryKindMoved, at.Add(-time.Hour), map[string]any{"from": nil, "to": nil}))
	h.append(t, events...)

	page, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Filter: EntityHistoryFilterChange, Limit: 2})
	require.NoError(t, err)
	require.Len(t, page.Items, 2)
	require.NotNil(t, page.NextCursor)

	next, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Filter: EntityHistoryFilterChange, Limit: 2, Cursor: *page.NextCursor})
	require.NoError(t, err)
	require.Len(t, next.Items, 2)
	assert.Nil(t, next.NextCursor)
	assert.Equal(t, at.UTC(), next.Items[1].OccurredAt)
	assert.Equal(t, time.UTC, next.Items[1].OccurredAt.Location())

	movement, err := h.repos.ListEntityHistory(ctx, h.gid, h.entityID, EntityHistoryQuery{Filter: EntityHistoryFilterMovement})
	require.NoError(t, err)
	require.Len(t, movement.Items, 1)
	assert.Equal(t, HistoryKindMoved, movement.Items[0].Kind)
}
