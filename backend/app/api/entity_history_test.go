package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityhistoryevent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

const (
	historyTestAttic       = "Attic"
	historyTestLocationKey = "location"
	historyTestParentKey   = "parent"
)

type entityHistoryResponse struct {
	Items      []repo.EntityHistoryEvent `json:"items"`
	NextCursor *string                   `json:"nextCursor"`
}

func entityHistoryHTTP(
	t *testing.T,
	router http.Handler,
	method, path, token string,
	collection uuid.UUID,
	body string,
	wantStatus int,
) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "https://pilot.example.test"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if collection != uuid.Nil {
		r.Header.Set("X-Tenant", collection.String())
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	require.Equal(t, wantStatus, w.Code, "%s %s: %s", method, path, w.Body.String())
	return w
}

func appendHistoryViaRepo(t *testing.T, a *app, events ...repo.EntityHistoryEventCreate) {
	t.Helper()
	ctx := context.Background()
	tx, err := a.db.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, a.repos.Entities.AppendHistoryEvents(ctx, tx, events))
	require.NoError(t, tx.Commit())
}

func deleteHistoryForEntity(t *testing.T, a *app, entityID uuid.UUID) {
	t.Helper()
	_, err := a.db.EntityHistoryEvent.Delete().
		Where(entityhistoryevent.EntityIDEQ(entityID)).
		Exec(context.Background())
	require.NoError(t, err)
}

func apiHistoryEvent(
	gid, entityID uuid.UUID,
	kind repo.HistoryKind,
	at time.Time,
	payload map[string]any,
) repo.EntityHistoryEventCreate {
	actorID := uuid.New()
	return repo.EntityHistoryEventCreate{
		GroupID:    gid,
		EntityID:   entityID,
		RevisionID: uuid.New(),
		OccurredAt: at,
		Kind:       kind,
		Actor: repo.HistoryActor{
			UserID: &actorID,
			Name:   "Alice",
			Kind:   repo.HistoryActorUser,
			Source: repo.HistorySourceWeb,
		},
		Payload: payload,
	}
}

func decodeEntityHistory(t *testing.T, response *httptest.ResponseRecorder) entityHistoryResponse {
	t.Helper()
	var body entityHistoryResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body
}

func createHistoryEntityHTTP(t *testing.T, router http.Handler, token string, collection uuid.UUID, name string) uuid.UUID {
	t.Helper()
	response := entityHistoryHTTP(t, router, http.MethodPost, "/api/v1/entities", token, collection,
		fmt.Sprintf(`{"name":%q,"quantity":1}`, name), http.StatusCreated)
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.ID)
	return created.ID
}

func entityHistoryPath(entityID uuid.UUID) string {
	return "/api/v1/entities/" + entityID.String() + "/history"
}

func TestEntityHistoryAPI(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	gid := profile.DefaultGroupID

	entityID := createHistoryEntityHTTP(t, router, session.Raw, uuid.Nil, "History item")
	path := entityHistoryPath(entityID)

	initial := entityHistoryHTTP(t, router, http.MethodGet, path, session.Raw, uuid.Nil, "", http.StatusOK)
	assert.Contains(t, initial.Body.String(), `"nextCursor":null`)
	initialBody := decodeEntityHistory(t, initial)
	require.Len(t, initialBody.Items, 1)
	assert.Equal(t, repo.HistoryKindCreated, initialBody.Items[0].Kind)
	assert.Equal(t, repo.HistorySourceWeb, initialBody.Items[0].Source)
	assert.Equal(t, profile.Name, initialBody.Items[0].Actor.Name)
	deleteHistoryForEntity(t, a, entityID)

	base := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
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
			map[string]any{"key": "name", "old": "History item", "new": "Renamed"},
		},
	}
	appendHistoryViaRepo(t, a,
		apiHistoryEvent(gid, entityID, repo.HistoryKindCreated, base, createdPayload),
		apiHistoryEvent(gid, entityID, repo.HistoryKindMoved, base.Add(time.Minute), movedPayload),
		apiHistoryEvent(gid, entityID, repo.HistoryKindUpdated, base.Add(2*time.Minute), updatedPayload),
	)

	response := entityHistoryHTTP(t, router, http.MethodGet, path, session.Raw, uuid.Nil, "", http.StatusOK)
	assert.Contains(t, response.Body.String(), `"occurredAt":"2026-12-31T12:00:00Z"`)
	assert.Contains(t, response.Body.String(), `"nextCursor":null`)
	body := decodeEntityHistory(t, response)
	require.Len(t, body.Items, 3)
	assert.Nil(t, body.NextCursor)
	assert.Equal(t, []repo.HistoryKind{repo.HistoryKindUpdated, repo.HistoryKindMoved, repo.HistoryKindCreated}, []repo.HistoryKind{
		body.Items[0].Kind, body.Items[1].Kind, body.Items[2].Kind,
	})
	assert.Equal(t, base.Add(2*time.Minute), body.Items[0].OccurredAt)
	assert.Equal(t, time.UTC, body.Items[0].OccurredAt.Location())
	assert.Equal(t, "Alice", body.Items[0].Actor.Name)
	assert.Equal(t, repo.HistoryActorUser, body.Items[0].Actor.Kind)
	require.NotNil(t, body.Items[0].Actor.ID)
	assert.Equal(t, updatedPayload, body.Items[0].Payload)
	assert.Equal(t, movedPayload, body.Items[1].Payload)
	assert.Equal(t, createdPayload, body.Items[2].Payload)
	assert.Equal(t, repo.HistorySourceWeb, body.Items[0].Source)

	movement := entityHistoryHTTP(t, router, http.MethodGet, path+"?kind=movement", session.Raw, uuid.Nil, "", http.StatusOK)
	require.Len(t, decodeEntityHistory(t, movement).Items, 1)
	assert.Equal(t, repo.HistoryKindMoved, decodeEntityHistory(t, movement).Items[0].Kind)

	change := entityHistoryHTTP(t, router, http.MethodGet, path+"?kind=change", session.Raw, uuid.Nil, "", http.StatusOK)
	changeBody := decodeEntityHistory(t, change)
	require.Len(t, changeBody.Items, 2)
	assert.Equal(t, repo.HistoryKindUpdated, changeBody.Items[0].Kind)
	assert.Equal(t, repo.HistoryKindCreated, changeBody.Items[1].Kind)

	for _, query := range []string{"?kind=bogus", "?limit=0", "?limit=201", "?limit=abc", "?cursor=not-a-cursor"} {
		response := entityHistoryHTTP(t, router, http.MethodGet, path+query, session.Raw, uuid.Nil, "", http.StatusUnprocessableEntity)
		assert.Contains(t, response.Body.String(), `"fields"`, query)
	}
	badCursorPayload := base64.RawURLEncoding.EncodeToString([]byte("not-a-time|not-a-uuid"))
	entityHistoryHTTP(t, router, http.MethodGet, path+"?cursor="+badCursorPayload, session.Raw, uuid.Nil, "", http.StatusUnprocessableEntity)

	entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(uuid.New()), session.Raw, uuid.Nil, "", http.StatusNotFound)

	foreignGroup, err := a.repos.Groups.GroupCreate(ctx, "foreign-history-group", uuid.Nil)
	require.NoError(t, err)
	foreignType, err := a.repos.EntityTypes.GetDefault(ctx, foreignGroup.ID, false)
	require.NoError(t, err)
	foreign, err := a.repos.Entities.Create(ctx, foreignGroup.ID, repo.EntityCreate{
		Name: "Foreign history item", EntityTypeID: foreignType.ID, Quantity: 1,
	})
	require.NoError(t, err)
	entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(foreign.ID), session.Raw, uuid.Nil, "", http.StatusNotFound)

	t.Run("pagination stable with equal timestamps", func(t *testing.T) {
		pagedEntity := createHistoryEntityHTTP(t, router, session.Raw, uuid.Nil, "Paged history item")
		deleteHistoryForEntity(t, a, pagedEntity)
		at := time.Date(2026, 12, 31, 13, 0, 0, 500000000, time.UTC)
		events := make([]repo.EntityHistoryEventCreate, 0, 7)
		for i := 0; i < 7; i++ {
			events = append(events, apiHistoryEvent(gid, pagedEntity, repo.HistoryKindUpdated, at, map[string]any{"index": i}))
		}
		appendHistoryViaRepo(t, a, events...)

		full := decodeEntityHistory(t, entityHistoryHTTP(t, router, http.MethodGet,
			entityHistoryPath(pagedEntity)+"?limit=200", session.Raw, uuid.Nil, "", http.StatusOK))
		require.Len(t, full.Items, 7)
		var collected []repo.EntityHistoryEvent
		cursor := ""
		for page := 0; ; page++ {
			require.Less(t, page, 10)
			url := entityHistoryPath(pagedEntity) + "?limit=2"
			if cursor != "" {
				url += "&cursor=" + cursor
			}
			pageBody := decodeEntityHistory(t, entityHistoryHTTP(t, router, http.MethodGet, url, session.Raw, uuid.Nil, "", http.StatusOK))
			collected = append(collected, pageBody.Items...)
			if pageBody.NextCursor == nil {
				break
			}
			cursor = *pageBody.NextCursor
		}
		assert.Equal(t, full.Items, collected)
		seen := make(map[uuid.UUID]bool, len(collected))
		for _, item := range collected {
			assert.False(t, seen[item.ID], "duplicate event across pages")
			seen[item.ID] = true
		}
	})

	t.Run("snapshots remain readable after referenced records are deleted", func(t *testing.T) {
		snapshotEntity := createHistoryEntityHTTP(t, router, session.Raw, uuid.Nil, "Snapshot item")
		locationType, err := a.repos.EntityTypes.GetDefault(ctx, gid, true)
		require.NoError(t, err)
		location, err := a.repos.Entities.Create(ctx, gid, repo.EntityCreate{
			Name: historyTestAttic, EntityTypeID: locationType.ID,
		})
		require.NoError(t, err)
		tag, err := a.repos.Tags.Create(ctx, gid, repo.TagCreate{Name: "Fragile"})
		require.NoError(t, err)
		actor, err := a.repos.Users.Create(ctx, repo.UserCreate{
			Name:           "Former member",
			Email:          uuid.NewString() + "@example.test",
			DefaultGroupID: gid,
		})
		require.NoError(t, err)
		itemType, err := a.repos.EntityTypes.GetDefault(ctx, gid, false)
		require.NoError(t, err)
		withField, err := a.repos.Entities.UpdateByGroup(ctx, gid, repo.EntityUpdate{
			ID:           snapshotEntity,
			Name:         "Snapshot item",
			Quantity:     1,
			Fields:       []repo.EntityFieldData{{Name: "Serial", Type: "text", TextValue: "abc"}},
			EntityTypeID: itemType.ID,
		})
		require.NoError(t, err)
		require.Len(t, withField.Fields, 1)
		fieldID := withField.Fields[0].ID
		deleteHistoryForEntity(t, a, snapshotEntity)

		moved := apiHistoryEvent(gid, snapshotEntity, repo.HistoryKindMoved, base.Add(3*time.Minute), map[string]any{
			"from": map[string]any{historyTestLocationKey: nil, historyTestParentKey: nil},
			"to": map[string]any{
				historyTestLocationKey: map[string]any{"id": location.ID.String(), "name": historyTestAttic},
				historyTestParentKey:   map[string]any{"id": location.ID.String(), "name": historyTestAttic},
			},
		})
		moved.Actor = repo.HistoryActor{
			UserID: &actor.ID, Name: actor.Name, Kind: repo.HistoryActorUser, Source: repo.HistorySourceWeb,
		}
		updated := apiHistoryEvent(gid, snapshotEntity, repo.HistoryKindUpdated, base.Add(4*time.Minute), map[string]any{
			"changes": []any{
				map[string]any{
					"key": "tags", "old": []any{},
					"new": []any{map[string]any{"id": tag.ID.String(), "name": "Fragile"}},
				},
				map[string]any{
					"key": "customField:" + fieldID.String(), "label": "Serial",
					"old": "abc", "new": "xyz",
				},
			},
		})
		appendHistoryViaRepo(t, a, moved, updated)

		require.NoError(t, a.repos.Entities.Delete(ctx, location.ID))
		require.NoError(t, a.repos.Tags.DeleteByGroup(ctx, gid, tag.ID))
		require.NoError(t, a.db.EntityField.DeleteOneID(fieldID).Exec(ctx))
		require.NoError(t, a.repos.Users.Delete(ctx, actor.ID))

		snapshotResponse := entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(snapshotEntity), session.Raw, uuid.Nil, "", http.StatusOK)
		assert.Contains(t, snapshotResponse.Body.String(), historyTestAttic)
		assert.Contains(t, snapshotResponse.Body.String(), "Fragile")
		assert.Contains(t, snapshotResponse.Body.String(), "Serial")
		assert.Contains(t, snapshotResponse.Body.String(), "Former member")
		snapshotBody := decodeEntityHistory(t, snapshotResponse)
		require.Len(t, snapshotBody.Items, 2)
		require.NotNil(t, snapshotBody.Items[1].Actor.ID)
		assert.Equal(t, actor.ID, *snapshotBody.Items[1].Actor.ID)
	})
}

func TestEntityHistoryCloudIsolationAndReadOnlyAppKey(t *testing.T) {
	f := newCloudIsolationFixture(t)
	clock := newTestClock()
	newAppKeyStatus(t, f.app, clock, time.Minute)

	firstEntity := createHistoryEntityHTTP(t, f.router, f.shared, f.first, "First history item")
	secondEntity := createHistoryEntityHTTP(t, f.router, f.otherOwner, f.second, "Second history item")
	deleteHistoryForEntity(t, f.app, firstEntity)
	deleteHistoryForEntity(t, f.app, secondEntity)
	firstEvent := apiHistoryEvent(f.first, firstEntity, repo.HistoryKindCreated, time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC), map[string]any{"owner": "first"})
	secondEvent := apiHistoryEvent(f.second, secondEntity, repo.HistoryKindCreated, time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC), map[string]any{"owner": "second"})
	appendHistoryViaRepo(t, f.app, firstEvent, secondEvent)

	// Any collection member may read history under the same isolation as the entity.
	firstAsShared := entityHistoryHTTP(t, f.router, http.MethodGet, entityHistoryPath(firstEntity), f.shared, f.first, "", http.StatusOK)
	require.Len(t, decodeEntityHistory(t, firstAsShared).Items, 1)
	secondAsMember := entityHistoryHTTP(t, f.router, http.MethodGet, entityHistoryPath(secondEntity), f.shared, f.second, "", http.StatusOK)
	require.Len(t, decodeEntityHistory(t, secondAsMember).Items, 1)
	entityHistoryHTTP(t, f.router, http.MethodGet, entityHistoryPath(firstEntity), f.shared, f.second, "", http.StatusNotFound)
	entityHistoryHTTP(t, f.router, http.MethodGet, entityHistoryPath(secondEntity), f.otherOwner, f.second, "", http.StatusOK)
	entityHistoryHTTP(t, f.router, http.MethodGet, entityHistoryPath(firstEntity), f.otherOwner, f.first, "", http.StatusForbidden)

	readKey := createAppKey(t, f.router, f.shared,
		fmt.Sprintf(`{"name":"History reader","collections":[{"collectionId":%q,"access":"read"}]}`, f.first),
		http.StatusCreated)
	keyResponse := entityHistoryHTTP(t, f.router, http.MethodGet, entityHistoryPath(firstEntity), readKey.Token, f.first, "", http.StatusOK)
	keyBody := decodeEntityHistory(t, keyResponse)
	require.Len(t, keyBody.Items, 1)
	assert.Equal(t, "first", keyBody.Items[0].Payload["owner"])
	entityHistoryHTTP(t, f.router, http.MethodGet, entityHistoryPath(firstEntity), readKey.Token, f.second, "", http.StatusForbidden)

	bothKey := createAppKey(t, f.router, f.shared,
		fmt.Sprintf(`{"name":"History reader both","collections":[{"collectionId":%q,"access":"read"},{"collectionId":%q,"access":"read"}]}`, f.first, f.second),
		http.StatusCreated)
	entityHistoryHTTP(t, f.router, http.MethodGet, entityHistoryPath(firstEntity), bothKey.Token, f.second, "", http.StatusNotFound)
	secondAsKey := entityHistoryHTTP(t, f.router, http.MethodGet, entityHistoryPath(secondEntity), bothKey.Token, f.second, "", http.StatusOK)
	require.Len(t, decodeEntityHistory(t, secondAsKey).Items, 1)
}

func TestEntityHistoryPostgresAPI(t *testing.T) {
	a, token := newPostgresAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, token)
	require.NoError(t, err)
	gid := profile.DefaultGroupID

	itemType, err := a.repos.EntityTypes.GetDefault(ctx, gid, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, gid, repo.EntityCreate{
		Name: "Postgres history item", EntityTypeID: itemType.ID, Quantity: 1,
	})
	require.NoError(t, err)
	deleteHistoryForEntity(t, a, item.ID)
	at := time.Date(2026, 12, 31, 12, 0, 0, 123456000, time.UTC)
	events := []repo.EntityHistoryEventCreate{
		apiHistoryEvent(gid, item.ID, repo.HistoryKindCreated, at.Add(-time.Hour), map[string]any{historyTestLocationKey: nil, historyTestParentKey: nil}),
		apiHistoryEvent(gid, item.ID, repo.HistoryKindUpdated, at, map[string]any{"changes": []any{map[string]any{"key": "name", "old": "a", "new": "b"}}}),
		apiHistoryEvent(gid, item.ID, repo.HistoryKindMoved, at, map[string]any{"from": map[string]any{historyTestLocationKey: nil, historyTestParentKey: nil}, "to": map[string]any{historyTestLocationKey: nil, historyTestParentKey: nil}}),
	}
	appendHistoryViaRepo(t, a, events...)

	page := decodeEntityHistory(t, entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(item.ID)+"?limit=2", token, uuid.Nil, "", http.StatusOK))
	require.Len(t, page.Items, 2)
	require.NotNil(t, page.NextCursor)
	next := decodeEntityHistory(t, entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(item.ID)+"?limit=2&cursor="+*page.NextCursor, token, uuid.Nil, "", http.StatusOK))
	require.Len(t, next.Items, 1)
	assert.Nil(t, next.NextCursor)
	assert.Equal(t, at.Add(-time.Hour), next.Items[0].OccurredAt)
	assert.Equal(t, time.UTC, next.Items[0].OccurredAt.Location())

	entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(item.ID)+"?kind=bad", token, uuid.Nil, "", http.StatusUnprocessableEntity)
	entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(item.ID)+"?cursor=bad", token, uuid.Nil, "", http.StatusUnprocessableEntity)
	entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(uuid.New()), token, uuid.Nil, "", http.StatusNotFound)

	foreignGroup, err := a.repos.Groups.GroupCreate(ctx, "postgres-foreign-history", uuid.Nil)
	require.NoError(t, err)
	foreignType, err := a.repos.EntityTypes.GetDefault(ctx, foreignGroup.ID, false)
	require.NoError(t, err)
	foreign, err := a.repos.Entities.Create(ctx, foreignGroup.ID, repo.EntityCreate{
		Name: "Foreign postgres history item", EntityTypeID: foreignType.ID, Quantity: 1,
	})
	require.NoError(t, err)
	entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(foreign.ID), token, uuid.Nil, "", http.StatusNotFound)
}
