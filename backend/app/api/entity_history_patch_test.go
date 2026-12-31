package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityhistoryevent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

const historyOfflineScalarsField = "scalars"

func historyChange(t *testing.T, payload map[string]any, key string) map[string]any {
	t.Helper()
	changes, ok := payload["changes"].([]any)
	require.True(t, ok, "payload changes must be an array: %#v", payload)
	for _, raw := range changes {
		change := raw.(map[string]any)
		if change["key"] == key {
			return change
		}
	}
	return nil
}

func historyHasCustomField(payload map[string]any) bool {
	changes, ok := payload["changes"].([]any)
	if !ok {
		return false
	}
	for _, raw := range changes {
		key, _ := raw.(map[string]any)["key"].(string)
		if len(key) > len("customField:") && key[:len("customField:")] == "customField:" {
			return true
		}
	}
	return false
}

func TestEntityHistoryRESTPatchCapture(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	gid := profile.DefaultGroupID

	attic, err := a.repos.Entities.CreateContainer(ctx, gid, repo.EntityCreate{Name: historyTestAttic})
	require.NoError(t, err)
	basement, err := a.repos.Entities.CreateContainer(ctx, gid, repo.EntityCreate{Name: "Basement"})
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, gid, repo.EntityCreate{
		Name: "Chair", ParentID: attic.ID, Quantity: 1,
	})
	require.NoError(t, err)
	tag, err := a.repos.Tags.Create(ctx, gid, repo.TagCreate{Name: "Fragile"})
	require.NoError(t, err)

	path := "/api/v1/entities/" + item.ID.String()
	entityHistoryHTTP(t, router, http.MethodPatch, path, session.Raw, uuid.Nil, fmt.Sprintf(`{
		"name":"Armchair",
		"description":"Favourite reading chair",
		"quantity":2,
		"archived":true,
		"tagIds":[%q],
		"fields":{"set":[{"name":"Serial","type":"text","textValue":"SN-001"}]}
	}`, tag.ID), http.StatusOK)

	history := decodeEntityHistory(t, entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(item.ID), session.Raw, uuid.Nil, "", http.StatusOK))
	require.Len(t, history.Items, 2)
	first := history.Items[0]
	assert.Equal(t, repo.HistoryKindUpdated, first.Kind)
	assert.Equal(t, repo.HistorySourceWeb, first.Source)
	assert.Equal(t, repo.HistoryActorUser, first.Actor.Kind)
	assert.Equal(t, profile.Name, first.Actor.Name)
	require.NotNil(t, first.Actor.ID)
	assert.Equal(t, profile.ID, *first.Actor.ID)
	assert.NotEqual(t, uuid.Nil, first.RevisionID)
	nameChange := historyChange(t, first.Payload, "name")
	assert.Equal(t, "Chair", nameChange["old"])
	assert.Equal(t, "Armchair", nameChange["new"])
	descriptionChange := historyChange(t, first.Payload, "description")
	assert.Nil(t, descriptionChange["old"])
	assert.Equal(t, "Favourite reading chair", descriptionChange["new"])
	quantityChange := historyChange(t, first.Payload, "quantity")
	assert.InDelta(t, 1, quantityChange["old"], 0.0001)
	assert.InDelta(t, 2, quantityChange["new"], 0.0001)
	tagsChange := historyChange(t, first.Payload, "tags")
	assert.Equal(t, []any{}, tagsChange["old"])
	assert.Equal(t, []any{map[string]any{"id": tag.ID.String(), "name": "Fragile"}}, tagsChange["new"])
	assert.True(t, historyHasCustomField(first.Payload))
	assert.Nil(t, historyChange(t, first.Payload, "importRef"))

	// A field change and a move in one PATCH are two events of one revision.
	entityHistoryHTTP(t, router, http.MethodPatch, path, session.Raw, uuid.Nil, fmt.Sprintf(`{
		"name":"Desk chair",
		"parentId":%q
	}`, basement.ID), http.StatusOK)
	history = decodeEntityHistory(t, entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(item.ID), session.Raw, uuid.Nil, "", http.StatusOK))
	require.Len(t, history.Items, 4)
	var updated, moved *repo.EntityHistoryEvent
	for i := range history.Items {
		event := history.Items[i]
		if event.RevisionID == first.RevisionID {
			continue
		}
		switch event.Kind {
		case repo.HistoryKindUpdated:
			updated = &history.Items[i]
		case repo.HistoryKindMoved:
			moved = &history.Items[i]
		case repo.HistoryKindCreated, repo.HistoryKindImported, repo.HistoryKindDuplicated:
			continue
		}
	}
	require.NotNil(t, updated)
	require.NotNil(t, moved)
	assert.Equal(t, updated.RevisionID, moved.RevisionID)
	assert.Equal(t, updated.OccurredAt, moved.OccurredAt)
	assert.Equal(t, repo.HistorySourceWeb, updated.Source)
	assert.Equal(t, repo.HistorySourceWeb, moved.Source)
	secondName := historyChange(t, updated.Payload, "name")
	assert.Equal(t, "Armchair", secondName["old"])
	assert.Equal(t, "Desk chair", secondName["new"])
	from := moved.Payload["from"].(map[string]any)
	to := moved.Payload["to"].(map[string]any)
	assert.Equal(t, map[string]any{"id": attic.ID.String(), "name": historyTestAttic}, from["location"])
	assert.Equal(t, map[string]any{"id": attic.ID.String(), "name": historyTestAttic}, from["parent"])
	assert.Equal(t, map[string]any{"id": basement.ID.String(), "name": "Basement"}, to["location"])
	assert.Equal(t, map[string]any{"id": basement.ID.String(), "name": "Basement"}, to["parent"])

	// A PATCH that changes nothing writes no history.
	entityHistoryHTTP(t, router, http.MethodPatch, path, session.Raw, uuid.Nil, `{"name":"Desk chair"}`, http.StatusOK)
	history = decodeEntityHistory(t, entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(item.ID), session.Raw, uuid.Nil, "", http.StatusOK))
	assert.Len(t, history.Items, 4)
}

func TestEntityHistoryMCPBatchCapture(t *testing.T) {
	f := newMCPBatchFixture(t)
	one := seedBatchEntity(t, f, f.alpha, "One", "Old Maker", "", "", false, uuid.Nil, uuid.Nil)
	two := seedBatchEntity(t, f, f.alpha, "Two", "Old Maker", "", "", false, uuid.Nil, uuid.Nil)
	unchanged := seedBatchEntity(t, f, f.alpha, "Three", "Acme", "", "", false, uuid.Nil, uuid.Nil)

	commandID := uuid.New()
	request := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    commandID,
		EntityIDs:    []uuid.UUID{one.ID, two.ID, unchanged.ID},
		Patch: repo.EntityBatchPatch{
			Manufacturer: ptrString("Acme"),
			Fields: &repo.EntityFieldPatchOps{Set: []repo.EntityFieldSet{
				{Name: ptrString("Color"), Type: "text", TextValue: ptrString("Red")},
			}},
		},
	}
	body := batchJSON(t, request)
	result := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, body, http.StatusOK))
	assert.Equal(t, 3, result.Matched)
	assert.Equal(t, 3, result.Changed)
	assert.Equal(t, 0, result.Unchanged)

	ctx := context.Background()
	oneEvents, err := f.a.repos.Entities.ListEntityHistory(ctx, f.alpha, one.ID, repo.EntityHistoryQuery{})
	require.NoError(t, err)
	require.Len(t, oneEvents.Items, 2)
	twoEvents, err := f.a.repos.Entities.ListEntityHistory(ctx, f.alpha, two.ID, repo.EntityHistoryQuery{})
	require.NoError(t, err)
	require.Len(t, twoEvents.Items, 2)
	thirdEvents, err := f.a.repos.Entities.ListEntityHistory(ctx, f.alpha, unchanged.ID, repo.EntityHistoryQuery{})
	require.NoError(t, err)
	require.Len(t, thirdEvents.Items, 2)
	assert.Equal(t, oneEvents.Items[0].RevisionID, thirdEvents.Items[0].RevisionID)

	first, second := oneEvents.Items[0], twoEvents.Items[0]
	assert.Equal(t, repo.HistoryKindUpdated, first.Kind)
	assert.Equal(t, repo.HistorySourceMCP, first.Source)
	assert.Equal(t, repo.HistoryActorUser, first.Actor.Kind)
	assert.Equal(t, f.profile.Name, first.Actor.Name)
	require.NotNil(t, first.Actor.ID)
	assert.Equal(t, f.profile.ID, *first.Actor.ID)
	assert.Equal(t, first.RevisionID, second.RevisionID, "one batch action shares a revision")
	assert.Equal(t, first.OccurredAt, second.OccurredAt)
	manufacturer := historyChange(t, first.Payload, "manufacturer")
	assert.Equal(t, "Old Maker", manufacturer["old"])
	assert.Equal(t, "Acme", manufacturer["new"])
	assert.True(t, historyHasCustomField(first.Payload))

	row, err := f.a.db.EntityHistoryEvent.Query().
		Where(entityhistoryevent.EntityIDEQ(one.ID), entityhistoryevent.KindEQ(entityhistoryevent.KindUpdated)).
		Only(ctx)
	require.NoError(t, err)
	require.NotNil(t, row.AppKeyID)
	assert.Equal(t, f.writeKey.ID, *row.AppKeyID)
	require.NotNil(t, row.ActorUserID)
	assert.Equal(t, f.profile.ID, *row.ActorUserID)

	// Replaying the batch command does not duplicate history.
	replayed := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, body, http.StatusOK))
	assert.Equal(t, result, replayed)
	oneEvents, err = f.a.repos.Entities.ListEntityHistory(ctx, f.alpha, one.ID, repo.EntityHistoryQuery{})
	require.NoError(t, err)
	assert.Len(t, oneEvents.Items, 2)

	// A new batch command whose patch changes nothing writes no history.
	noop := request
	noop.CommandID = uuid.New()
	noopResult := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, noop), http.StatusOK))
	assert.Equal(t, 0, noopResult.Changed)
	assert.Equal(t, 3, noopResult.Unchanged)
	for _, id := range []uuid.UUID{one.ID, two.ID, unchanged.ID} {
		events, listErr := f.a.repos.Entities.ListEntityHistory(ctx, f.alpha, id, repo.EntityHistoryQuery{})
		require.NoError(t, listErr)
		assert.Len(t, events.Items, 2)
	}
}

func TestEntityHistoryMCPBatchImplicitMoves(t *testing.T) {
	f := newMCPBatchFixture(t)
	ctx := context.Background()
	locationType, err := f.a.repos.EntityTypes.GetDefault(ctx, f.alpha, true)
	require.NoError(t, err)
	itemType, err := f.a.repos.EntityTypes.GetDefault(ctx, f.alpha, false)
	require.NoError(t, err)
	attic, err := f.a.repos.Entities.CreateContainer(ctx, f.alpha, repo.EntityCreate{Name: "Attic"})
	require.NoError(t, err)
	basement, err := f.a.repos.Entities.CreateContainer(ctx, f.alpha, repo.EntityCreate{Name: "Basement"})
	require.NoError(t, err)
	cabinet, err := f.a.repos.Entities.Create(ctx, f.alpha, repo.EntityCreate{
		Name: "Cabinet", EntityTypeID: locationType.ID, ParentID: attic.ID,
	})
	require.NoError(t, err)
	shelf, err := f.a.repos.Entities.Create(ctx, f.alpha, repo.EntityCreate{
		Name: "Shelf", EntityTypeID: locationType.ID, ParentID: cabinet.ID,
	})
	require.NoError(t, err)
	item, err := f.a.repos.Entities.Create(ctx, f.alpha, repo.EntityCreate{
		Name: "Item", EntityTypeID: itemType.ID, ParentID: shelf.ID,
	})
	require.NoError(t, err)

	request := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{cabinet.ID},
		Patch: repo.EntityBatchPatch{
			Name:     ptrString("Moved cabinet"),
			ParentID: basement.ID,
		},
	}
	result := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, request), http.StatusOK))
	assert.Equal(t, 1, result.Changed)

	cabinetEvents := listAllHistoryForAPI(t, f.a, f.alpha, cabinet.ID)
	var cabinetMoved, cabinetUpdated *repo.EntityHistoryEvent
	for i := range cabinetEvents {
		switch cabinetEvents[i].Kind {
		case repo.HistoryKindMoved:
			cabinetMoved = &cabinetEvents[i]
		case repo.HistoryKindUpdated:
			cabinetUpdated = &cabinetEvents[i]
		case repo.HistoryKindCreated, repo.HistoryKindImported, repo.HistoryKindDuplicated:
		}
	}
	require.NotNil(t, cabinetMoved)
	require.NotNil(t, cabinetUpdated)
	assert.Equal(t, cabinetMoved.RevisionID, cabinetUpdated.RevisionID)
	assert.Equal(t, cabinetMoved.OccurredAt, cabinetUpdated.OccurredAt)
	assert.Equal(t, repo.HistorySourceMCP, cabinetMoved.Source)
	assert.Equal(t, f.profile.Name, cabinetMoved.Actor.Name)

	for _, descendant := range []uuid.UUID{shelf.ID, item.ID} {
		events := listAllHistoryForAPI(t, f.a, f.alpha, descendant)
		require.Len(t, events, 2)
		var moved *repo.EntityHistoryEvent
		for i := range events {
			if events[i].Kind == repo.HistoryKindMoved {
				moved = &events[i]
			}
		}
		require.NotNil(t, moved)
		assert.Equal(t, cabinetMoved.RevisionID, moved.RevisionID)
		assert.Equal(t, cabinetMoved.OccurredAt, moved.OccurredAt)
		assert.Equal(t, repo.HistorySourceMCP, moved.Source)
		assert.Equal(t, true, moved.Payload["implicit"])
		assert.Equal(t, cabinetMoved.ID.String(), moved.Payload["causeEventId"])
		cause := moved.Payload["causeEntity"].(map[string]any)
		assert.Equal(t, cabinet.ID.String(), cause["id"])
		assert.Equal(t, "Moved cabinet", cause["name"])
	}
}

func TestEntityHistoryCreateFromTemplateCapture(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	gid := profile.DefaultGroupID

	location, err := a.repos.Entities.CreateContainer(ctx, gid, repo.EntityCreate{Name: historyTestAttic})
	require.NoError(t, err)
	quantity := 2.0
	template, err := a.repos.EntityTemplates.Create(ctx, gid, repo.EntityTemplateCreate{
		Name:            "History template",
		DefaultQuantity: &quantity,
	})
	require.NoError(t, err)

	response := entityHistoryHTTP(t, router, http.MethodPost,
		"/api/v1/templates/"+template.ID.String()+"/create-item", session.Raw, uuid.Nil,
		fmt.Sprintf(`{"name":"From template","parentId":%q}`, location.ID), http.StatusCreated)
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.ID)

	events := listAllHistoryForAPI(t, a, gid, created.ID)
	require.Len(t, events, 1)
	event := events[0]
	assert.Equal(t, repo.HistoryKindCreated, event.Kind)
	assert.Equal(t, repo.HistorySourceWeb, event.Source)
	assert.Equal(t, repo.HistoryActorUser, event.Actor.Kind)
	assert.Equal(t, profile.Name, event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, profile.ID, *event.Actor.ID)
	locationRef := event.Payload["location"].(map[string]any)
	parentRef := event.Payload["parent"].(map[string]any)
	assert.Equal(t, location.ID.String(), locationRef["id"])
	assert.Equal(t, historyTestAttic, locationRef["name"])
	assert.Equal(t, location.ID.String(), parentRef["id"])
}

func listAllHistoryForAPI(t *testing.T, a *app, gid, entityID uuid.UUID) []repo.EntityHistoryEvent {
	t.Helper()
	page, err := a.repos.Entities.ListEntityHistory(context.Background(), gid, entityID, repo.EntityHistoryQuery{Limit: repo.EntityHistoryMaxLimit})
	require.NoError(t, err)
	return page.Items
}

func TestEntityHistoryOfflineUpdateCaptureAndReplay(t *testing.T) {
	a, token, router, group, _, snapshot, _ := selfHostOfflineFixture(t)
	require.NotNil(t, snapshot.Write)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, token)
	require.NoError(t, err)
	require.Len(t, snapshot.Entities, 1)
	item := snapshot.Entities[0]
	fieldID := uuid.New()
	commandID := uuid.New()
	body := offlineCommandBody(t, commandID, group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.update", map[string]any{
		testCommandEntityIDField: item.ID.String(),
		historyOfflineScalarsField: map[string]any{
			"set":                    map[string]any{"name": "Offline renamed"},
			testOfflineExpectedField: map[string]any{"name": item.Name},
		},
		"fields": map[string]any{
			"set": []map[string]any{{
				"id":        fieldID.String(),
				"type":      "text",
				"name":      "Serial",
				"textValue": "offline-1",
			}},
		},
	}, nil)
	response := offlineCommandPOST(t, router, token, group.ID, body)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	result := decodeOfflineCommandAPIResult(t, response)
	assert.Equal(t, testCommandAppliedStatus, result.Status)

	events, err := a.repos.Entities.ListEntityHistory(ctx, group.ID, item.ID, repo.EntityHistoryQuery{})
	require.NoError(t, err)
	require.Len(t, events.Items, 2)
	event := events.Items[0]
	assert.Equal(t, repo.HistoryKindUpdated, event.Kind)
	assert.Equal(t, repo.HistorySourceOffline, event.Source)
	assert.Equal(t, repo.HistoryActorUser, event.Actor.Kind)
	assert.Equal(t, profile.Name, event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, profile.ID, *event.Actor.ID)
	nameChange := historyChange(t, event.Payload, "name")
	assert.Equal(t, item.Name, nameChange["old"])
	assert.Equal(t, "Offline renamed", nameChange["new"])
	custom := historyChange(t, event.Payload, "customField:"+fieldID.String())
	require.NotNil(t, custom)
	assert.Equal(t, "Serial", custom["label"])
	assert.Nil(t, custom["old"])
	assert.Equal(t, "offline-1", custom["new"])

	// Replaying the accepted offline command returns the receipt and does not
	// append another history event.
	replay := offlineCommandPOST(t, router, token, group.ID, body)
	require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
	assert.Equal(t, response.Body.Bytes(), replay.Body.Bytes())
	events, err = a.repos.Entities.ListEntityHistory(ctx, group.ID, item.ID, repo.EntityHistoryQuery{})
	require.NoError(t, err)
	assert.Len(t, events.Items, 2)

	// A new command that changes nothing is unchanged and also writes no history.
	unchangedBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.update", map[string]any{
		testCommandEntityIDField: item.ID.String(),
		historyOfflineScalarsField: map[string]any{
			"set":                    map[string]any{"name": "Offline renamed"},
			testOfflineExpectedField: map[string]any{"name": "Offline renamed"},
		},
	}, nil)
	unchangedResponse := offlineCommandPOST(t, router, token, group.ID, unchangedBody)
	require.Equal(t, http.StatusOK, unchangedResponse.Code, unchangedResponse.Body.String())
	assert.Equal(t, "unchanged", decodeOfflineCommandAPIResult(t, unchangedResponse).Status)
	events, err = a.repos.Entities.ListEntityHistory(ctx, group.ID, item.ID, repo.EntityHistoryQuery{})
	require.NoError(t, err)
	assert.Len(t, events.Items, 2)
}
