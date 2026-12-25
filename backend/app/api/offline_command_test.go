package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

func offlineCommandPath(collectionID uuid.UUID) string {
	return "/api/v1/offline/collections/" + collectionID.String() + "/commands"
}

func offlineCommandPOST(t *testing.T, router http.Handler, token string, collectionID uuid.UUID, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+offlineCommandPath(collectionID), bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func offlineCommandBody(
	t *testing.T,
	commandID uuid.UUID,
	collectionID uuid.UUID,
	epoch, membership, commandType string,
	payload map[string]any,
	preconditions map[string]any,
) []byte {
	t.Helper()
	if preconditions == nil {
		switch commandType {
		case "entity.create":
			preconditions = map[string]any{"entityIdAbsent": true}
		case "entity.update":
			preconditions = map[string]any{testOfflineEntityExistsField: true}
		}
	}
	raw, err := json.Marshal(map[string]any{
		"contractVersion": 1,
		"commandId":       commandID.String(),
		"collectionId":    collectionID.String(),
		"instanceEpoch":   epoch,
		"membershipId":    membership,
		"type":            commandType,
		"payload":         payload,
		"preconditions":   preconditions,
	})
	require.NoError(t, err)
	return raw
}

const testCommandEntityIDField = "entityId"

func offlineCreatePayload(
	entityID, entityTypeID uuid.UUID,
	parentID *uuid.UUID,
	name string,
) map[string]any {
	payload := map[string]any{
		testCommandEntityIDField:     entityID.String(),
		testCommandEntityTypeIDField: entityTypeID.String(),
		testCommandParentIDField:     nil,
		"locationId":                 nil,
		"name":                       name,
	}
	if parentID != nil {
		payload[testCommandParentIDField] = parentID.String()
	}
	return payload
}

func decodeOfflineCommandAPIResult(t *testing.T, response *httptest.ResponseRecorder) repo.OfflineCommandResult {
	t.Helper()
	var result repo.OfflineCommandResult
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result), response.Body.String())
	return result
}

func selfHostOfflineFixture(t *testing.T) (*app, string, http.Handler, repo.Group, repo.Group, repo.OfflineCollectionSnapshot, string) {
	t.Helper()
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	group, _ := seedOfflineCollection(t, a, "Command self-host", profile.ID)
	foreignGroup, _ := seedOfflineCollection(t, a, "Command foreign secret", uuid.Nil)
	state, err := a.repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	markerPath := t.TempDir() + "/offline-epoch"
	t.Setenv("HBOX_OFFLINE_EPOCH_FILE", markerPath)
	writeOfflineMarker(t, markerPath, state.InstanceEpoch, true)
	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil))
	require.NotNil(t, snapshot.Write)
	return a, session.Raw, router, group, foreignGroup, snapshot, markerPath
}

func TestOfflineCommandSelfHostAPI(t *testing.T) {
	a, token, router, group, foreignGroup, snapshot, markerPath := selfHostOfflineFixture(t)
	ctx := context.Background()
	locationType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, true)
	require.NoError(t, err)
	location, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "Attic", EntityTypeID: locationType.ID,
	})
	require.NoError(t, err)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	epoch := snapshot.Write.InstanceEpoch
	membership := snapshot.Write.MembershipID

	newItemID := uuid.New()
	createCommandID := uuid.New()
	createBody := offlineCommandBody(t, createCommandID, group.ID, epoch, membership, "entity.create",
		offlineCreatePayload(newItemID, itemType.ID, &location.ID, "Offline item"), nil)
	createdResponse := offlineCommandPOST(t, router, token, group.ID, createBody)
	require.Equal(t, http.StatusOK, createdResponse.Code, createdResponse.Body.String())
	assertOfflineNoStore(t, createdResponse)
	created := decodeOfflineCommandAPIResult(t, createdResponse)
	assert.Equal(t, testCommandAppliedStatus, created.Status)
	require.NotNil(t, created.Records)
	var createdEntity *repo.OfflineSnapshotEntity
	for i := range created.Records.Entities {
		if created.Records.Entities[i].ID == newItemID {
			createdEntity = &created.Records.Entities[i]
		}
	}
	require.NotNil(t, createdEntity)
	assert.NotEmpty(t, createdEntity.AssetID)
	assert.Zero(t, createdEntity.Quantity, "omitted quantity uses the REST create default")
	require.NotNil(t, createdEntity.ParentID)
	assert.Equal(t, location.ID, *createdEntity.ParentID)

	// Exact retry after a lost response returns byte-identical recorded output
	// and does not create a second row.
	replayResponse := offlineCommandPOST(t, router, token, group.ID, createBody)
	require.Equal(t, http.StatusOK, replayResponse.Code, replayResponse.Body.String())
	assert.Equal(t, createdResponse.Body.Bytes(), replayResponse.Body.Bytes())
	matches, err := a.db.Entity.Query().Where(entity.NameEQ("Offline item")).Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, matches)

	// Same ID with different content is refused without overwriting.
	changedBody := offlineCommandBody(t, createCommandID, group.ID, epoch, membership, "entity.create",
		offlineCreatePayload(newItemID, itemType.ID, &location.ID, "Changed content"), nil)
	changedResponse := offlineCommandPOST(t, router, token, group.ID, changedBody)
	require.Equal(t, http.StatusConflict, changedResponse.Code, changedResponse.Body.String())
	changed := decodeOfflineCommandAPIResult(t, changedResponse)
	assert.Equal(t, "conflict", changed.Status)
	assert.Equal(t, "command_id_conflict", changed.Code)
	matches, err = a.db.Entity.Query().Where(entity.NameEQ("Offline item")).Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, matches)

	// Independent name and notes updates merge; a stale same-field update is a
	// conflict with current values and no effect.
	nameBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "entity.update", map[string]any{
		testCommandEntityIDField: newItemID.String(),
		"scalars": map[string]any{
			"set":                    map[string]any{"name": "Renamed offline"},
			testOfflineExpectedField: map[string]any{"name": "Offline item"},
		},
	}, nil)
	nameResponse := offlineCommandPOST(t, router, token, group.ID, nameBody)
	require.Equal(t, http.StatusOK, nameResponse.Code, nameResponse.Body.String())
	notesBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "entity.update", map[string]any{
		testCommandEntityIDField: newItemID.String(),
		"scalars": map[string]any{
			"set":                    map[string]any{"notes": "Kept note"},
			testOfflineExpectedField: map[string]any{"notes": ""},
		},
	}, nil)
	notesResponse := offlineCommandPOST(t, router, token, group.ID, notesBody)
	require.Equal(t, http.StatusOK, notesResponse.Code, notesResponse.Body.String())
	notesResult := decodeOfflineCommandAPIResult(t, notesResponse)
	require.NotNil(t, notesResult.Records)
	require.Len(t, notesResult.Records.Entities, 1)
	assert.Equal(t, "Renamed offline", notesResult.Records.Entities[0].Name)
	assert.Equal(t, "Kept note", notesResult.Records.Entities[0].Notes)

	staleBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "entity.update", map[string]any{
		testCommandEntityIDField: newItemID.String(),
		"scalars": map[string]any{
			"set":                    map[string]any{"name": "Stale"},
			testOfflineExpectedField: map[string]any{"name": "Offline item"},
		},
	}, nil)
	staleResponse := offlineCommandPOST(t, router, token, group.ID, staleBody)
	require.Equal(t, http.StatusConflict, staleResponse.Code, staleResponse.Body.String())
	stale := decodeOfflineCommandAPIResult(t, staleResponse)
	assert.Equal(t, "conflict", stale.Status)
	assert.Equal(t, "precondition_conflict", stale.Code)
	require.NotNil(t, stale.Current)
	require.Len(t, stale.Current.Entities, 1)
	assert.Equal(t, "Renamed offline", stale.Current.Entities[0].Name)

	// Ordinary online REST remains unchanged and its edit is visible to the
	// offline command preconditions.
	restPatch := httptest.NewRequest(http.MethodPatch,
		"https://pilot.example.test/api/v1/entities/"+newItemID.String(),
		bytes.NewReader([]byte(`{"description":"REST description"}`)))
	restPatch.Header.Set("Authorization", "Bearer "+token)
	restPatch.Header.Set("X-Tenant", group.ID.String())
	restPatch.Header.Set("Content-Type", "application/json")
	restResponse := httptest.NewRecorder()
	router.ServeHTTP(restResponse, restPatch)
	require.Equal(t, http.StatusOK, restResponse.Code, restResponse.Body.String())
	restItem, err := a.repos.Entities.GetOneByGroup(ctx, group.ID, newItemID)
	require.NoError(t, err)
	assert.Equal(t, "REST description", restItem.Description)
	assert.Equal(t, "Renamed offline", restItem.Name)

	// Shape, tenant switch, authentication and key restrictions.
	malformed := offlineCommandPOST(t, router, token, group.ID, []byte(`{"contractVersion":1`))
	require.Equal(t, http.StatusBadRequest, malformed.Code, malformed.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, malformed))
	assertOfflineNoStore(t, malformed)

	mismatchBody := offlineCommandBody(t, uuid.New(), foreignGroup.ID, epoch, membership, "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, nil, "Wrong path collection"), nil)
	mismatch := offlineCommandPOST(t, router, token, group.ID, mismatchBody)
	require.Equal(t, http.StatusBadRequest, mismatch.Code, mismatch.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, mismatch))

	queryTenant := offlineCommandPOSTWithQuery(t, router, token, group.ID, "?tenant="+foreignGroup.ID.String(), createBody)
	require.Equal(t, http.StatusBadRequest, queryTenant.Code, queryTenant.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, queryTenant))

	anonymous := offlineCommandPOST(t, router, "", group.ID, createBody)
	require.Equal(t, http.StatusUnauthorized, anonymous.Code, anonymous.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, anonymous))
	assertOfflineNoStore(t, anonymous)

	if !hasher.APIKeyPepperConfigured() {
		hasher.SetAPIKeyPepper([]byte("test-api-key-pepper-0123456789abcdef"))
	}
	profile, err := a.services.User.GetSelf(ctx, token)
	require.NoError(t, err)
	createdKey, err := a.services.User.CreateAPIKey(ctx, profile.ID, repo.APIKeyCreate{Name: "offline-command-key"})
	require.NoError(t, err)
	keyResponse := offlineCommandPOST(t, router, createdKey.Token, group.ID, createBody)
	require.Equal(t, http.StatusUnauthorized, keyResponse.Code, keyResponse.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, keyResponse))
	assertOfflineNoStore(t, keyResponse)

	// Foreign and unknown collections give the same final refusal and no data.
	foreignBody := offlineCommandBody(t, uuid.New(), foreignGroup.ID, epoch, membership, "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, nil, "Foreign item"), nil)
	foreign := offlineCommandPOST(t, router, token, foreignGroup.ID, foreignBody)
	unknownID := uuid.New()
	unknownBody := offlineCommandBody(t, uuid.New(), unknownID, epoch, membership, "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, nil, "Unknown item"), nil)
	unknown := offlineCommandPOST(t, router, token, unknownID, unknownBody)
	require.Equal(t, http.StatusForbidden, foreign.Code, foreign.Body.String())
	require.Equal(t, http.StatusForbidden, unknown.Code, unknown.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreign))
	assert.Equal(t, foreign.Body.String(), unknown.Body.String())
	assertOfflineNoStore(t, foreign)

	// A closed/mismatched self-host marker fails closed as epoch_closed.
	writeOfflineMarker(t, markerPath, epoch, false)
	closedEpoch := offlineCommandPOST(t, router, token, group.ID, createBody)
	require.Equal(t, http.StatusConflict, closedEpoch.Code, closedEpoch.Body.String())
	closedResult := decodeOfflineCommandAPIResult(t, closedEpoch)
	assert.Equal(t, "outcome_unknown", closedResult.Status)
	assert.Equal(t, "epoch_closed", closedResult.Code)
	writeOfflineMarker(t, markerPath, epoch, true)

	// A new membership incarnation stops old commands and accepts fresh IDs
	// under the new membership.
	newMembership := uuid.New()
	_, err = a.db.UserGroup.Update().
		Where(usergroup.UserID(profile.ID), usergroup.GroupID(group.ID)).
		SetMembershipID(newMembership).
		Save(ctx)
	require.NoError(t, err)
	oldMembershipResponse := offlineCommandPOST(t, router, token, group.ID, createBody)
	require.Equal(t, http.StatusConflict, oldMembershipResponse.Code, oldMembershipResponse.Body.String())
	oldMembershipResult := decodeOfflineCommandAPIResult(t, oldMembershipResponse)
	assert.Equal(t, "membership_changed", oldMembershipResult.Status)
	assert.Equal(t, "membership_changed", oldMembershipResult.Code)
	newMembershipBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, newMembership.String(), "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, &location.ID, "New incarnation item"), nil)
	newMembershipResponse := offlineCommandPOST(t, router, token, group.ID, newMembershipBody)
	require.Equal(t, http.StatusOK, newMembershipResponse.Code, newMembershipResponse.Body.String())

	// Revocation is the final access refusal.
	require.NoError(t, a.repos.Groups.RemoveMember(ctx, group.ID, profile.ID))
	revokedBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, newMembership.String(), "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, &location.ID, "Revoked member item"), nil)
	revoked := offlineCommandPOST(t, router, token, group.ID, revokedBody)
	require.Equal(t, http.StatusForbidden, revoked.Code, revoked.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, revoked))
}

func offlineCommandPOSTWithQuery(
	t *testing.T,
	router http.Handler,
	token string,
	collectionID uuid.UUID,
	query string,
	body []byte,
) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost,
		"https://pilot.example.test"+offlineCommandPath(collectionID)+query,
		bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func TestOfflineCommandHostedRestoreWritePaused(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()
	owner, subject := newHostedProfile(t, a)
	now := time.Now().UTC().Truncate(time.Second)
	commercialBody := snapshotBody(testCloudInstanceID, subject, 1, 10, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, commercialBody, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Command restore", http.StatusCreated)
	locationType, err := a.repos.EntityTypes.GetDefault(ctx, collection, true)
	require.NoError(t, err)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, collection, false)
	require.NoError(t, err)
	location, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{Name: "Room", EntityTypeID: locationType.ID})
	require.NoError(t, err)
	before := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, before.Write)
	itemID := uuid.New()
	body := offlineCommandBody(t, uuid.New(), collection, before.Write.InstanceEpoch, before.Write.MembershipID, "entity.create",
		offlineCreatePayload(itemID, itemType.ID, &location.ID, "Restore blocked item"), nil)

	require.NoError(t, a.services.Restore.Start(ctx, "command-restore", now.Add(-time.Hour)))
	deliverCommercial(t, router, testCloudCommercialToken, commercialBody, http.StatusOK)
	token = loginHosted(t, a, owner)

	paused := offlineCommandPOST(t, router, token, collection, body)
	require.Equal(t, http.StatusServiceUnavailable, paused.Code, paused.Body.String())
	assert.Equal(t, "write_paused", offlineErrorCode(t, paused))
	assertOfflineNoStore(t, paused)
	exists, err := a.db.Entity.Query().Where(entity.NameEQ("Restore blocked item")).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists)

	_, err = a.services.Restore.Reconcile(ctx, "command-restore")
	require.NoError(t, err)
	after := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, after.Write)
	assert.NotEqual(t, before.Write.InstanceEpoch, after.Write.InstanceEpoch)
	closedEpoch := offlineCommandPOST(t, router, token, collection, body)
	require.Equal(t, http.StatusConflict, closedEpoch.Code, closedEpoch.Body.String())
	closedResult := decodeOfflineCommandAPIResult(t, closedEpoch)
	assert.Equal(t, "outcome_unknown", closedResult.Status)
	assert.Equal(t, "epoch_closed", closedResult.Code)
	freshBody := offlineCommandBody(t, uuid.New(), collection, after.Write.InstanceEpoch, after.Write.MembershipID, "entity.create",
		offlineCreatePayload(itemID, itemType.ID, &location.ID, "Restored item"), nil)
	fresh := offlineCommandPOST(t, router, token, collection, freshBody)
	require.Equal(t, http.StatusOK, fresh.Code, fresh.Body.String())
	assert.Equal(t, testCommandAppliedStatus, decodeOfflineCommandAPIResult(t, fresh).Status)
}

func TestOfflineCommandHostedConsentAndCommercialLimit(t *testing.T) {
	f := newCloudIsolationFixture(t)
	ctx := context.Background()
	itemType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.first, false)
	require.NoError(t, err)
	body := offlineCommandBody(t, uuid.New(), f.first, "epoch_consent", "membership_consent", "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, nil, "Consent blocked item"), nil)

	// Foreign collection access and hosted App keys are refused.
	foreignBody := offlineCommandBody(t, uuid.New(), f.first, "epoch_consent", "membership_consent", "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, nil, "Foreign hosted item"), nil)
	foreign := offlineCommandPOST(t, f.router, f.otherOwner, f.first, foreignBody)
	require.Equal(t, http.StatusForbidden, foreign.Code, foreign.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreign))
	assertOfflineNoStore(t, foreign)

	server := consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`)
	consentGateFor(t, f.app, server.URL)
	required := offlineCommandPOST(t, f.router, f.shared, f.first, body)
	require.Equal(t, http.StatusForbidden, required.Code, required.Body.String())
	assert.Equal(t, personalDataConsentRequiredCode, offlineErrorCode(t, required))
	assert.Equal(t, testConsentURL, required.Header().Get(personalDataConsentURLHeader))
	assertOfflineNoStore(t, required)
	unavailableServer := consentTestServer(t, http.StatusServiceUnavailable, `{"error":"unavailable"}`)
	consentGateFor(t, f.app, unavailableServer.URL)
	unavailable := offlineCommandPOST(t, f.router, f.shared, f.first, body)
	require.Equal(t, http.StatusForbidden, unavailable.Code, unavailable.Body.String())
	assert.Equal(t, personalDataConsentUnavailableCode, offlineErrorCode(t, unavailable))

	// A fresh hosted fixture exercises the owner-wide item allowance and
	// temporary commercial suspension.
	g := newCloudIsolationFixture(t)
	grantCommercialRightWithLimits(t, g.app, g.sharedSubject, 2, 100, 0, 1<<30, true)
	locationType, err := g.app.repos.EntityTypes.GetDefault(ctx, g.first, true)
	require.NoError(t, err)
	gItemType, err := g.app.repos.EntityTypes.GetDefault(ctx, g.first, false)
	require.NoError(t, err)
	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, g.router, http.MethodGet, offlineSnapshotPath(g.first), g.shared, nil))
	require.NotNil(t, snapshot.Write)
	locationCommand := offlineCommandBody(t, uuid.New(), g.first, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.create",
		offlineCreatePayload(uuid.New(), locationType.ID, nil, "Allowed hosted location"), nil)
	locationResponse := offlineCommandPOST(t, g.router, g.shared, g.first, locationCommand)
	require.Equal(t, http.StatusOK, locationResponse.Code, locationResponse.Body.String())
	itemCommand := offlineCommandBody(t, uuid.New(), g.first, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.create",
		offlineCreatePayload(uuid.New(), gItemType.ID, nil, "Over limit hosted item"), nil)
	limitResponse := offlineCommandPOST(t, g.router, g.shared, g.first, itemCommand)
	require.Equal(t, http.StatusConflict, limitResponse.Code, limitResponse.Body.String())
	limitResult := decodeOfflineCommandAPIResult(t, limitResponse)
	assert.Equal(t, "rejected", limitResult.Status)
	assert.Equal(t, "itemLimitReached", limitResult.Code)
	exists, err := g.app.db.Entity.Query().Where(entity.NameEQ("Over limit hosted item")).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists)

	grantCommercialRightWithLimits(t, g.app, g.sharedSubject, 3, 100, 1000, 1<<30, false)
	suspended := offlineCommandPOST(t, g.router, g.shared, g.first, itemCommand)
	require.Equal(t, http.StatusForbidden, suspended.Code, suspended.Body.String())
	assert.Equal(t, "collection_suspended", offlineErrorCode(t, suspended))
	assertOfflineNoStore(t, suspended)
}

func TestOfflineCommandPostgresAPI(t *testing.T) {
	a, token := newOfflinePostgresAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, token)
	require.NoError(t, err)
	group, item := seedOfflineCollection(t, a, "Postgres command API", profile.ID)
	foreignGroup, _ := seedOfflineCollection(t, a, "Postgres foreign command API", uuid.Nil)
	state, err := a.repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	markerPath := t.TempDir() + "/offline-epoch"
	t.Setenv("HBOX_OFFLINE_EPOCH_FILE", markerPath)
	writeOfflineMarker(t, markerPath, state.InstanceEpoch, true)
	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), token, nil))
	require.NotNil(t, snapshot.Write)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)

	updateBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.update", map[string]any{
		testCommandEntityIDField: item.ID.String(),
		"scalars": map[string]any{
			"set":                    map[string]any{"name": "Postgres updated"},
			testOfflineExpectedField: map[string]any{"name": item.Name},
		},
	}, nil)
	updated := offlineCommandPOST(t, router, token, group.ID, updateBody)
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	assertOfflineNoStore(t, updated)
	replay := offlineCommandPOST(t, router, token, group.ID, updateBody)
	require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
	assert.Equal(t, updated.Body.Bytes(), replay.Body.Bytes())

	createID := uuid.New()
	createBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.create",
		offlineCreatePayload(createID, itemType.ID, nil, "Postgres created"), nil)
	created := offlineCommandPOST(t, router, token, group.ID, createBody)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	assert.Equal(t, testCommandAppliedStatus, decodeOfflineCommandAPIResult(t, created).Status)

	foreignBody := offlineCommandBody(t, uuid.New(), foreignGroup.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, nil, "Foreign postgres item"), nil)
	foreign := offlineCommandPOST(t, router, token, foreignGroup.ID, foreignBody)
	require.Equal(t, http.StatusForbidden, foreign.Code, foreign.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreign))
	assertOfflineNoStore(t, foreign)

	newMembership := uuid.New()
	_, err = a.db.UserGroup.Update().
		Where(usergroup.UserID(profile.ID), usergroup.GroupID(group.ID)).
		SetMembershipID(newMembership).
		Save(ctx)
	require.NoError(t, err)
	oldMembershipBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, nil, "Stale membership postgres item"), nil)
	oldMembership := offlineCommandPOST(t, router, token, group.ID, oldMembershipBody)
	require.Equal(t, http.StatusConflict, oldMembership.Code, oldMembership.Body.String())
	assert.Equal(t, "membership_changed", decodeOfflineCommandAPIResult(t, oldMembership).Status)
	newMembershipBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, newMembership.String(), "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, nil, "Fresh membership postgres item"), nil)
	freshMembership := offlineCommandPOST(t, router, token, group.ID, newMembershipBody)
	require.Equal(t, http.StatusOK, freshMembership.Code, freshMembership.Body.String())

	require.NoError(t, a.repos.Groups.RemoveMember(ctx, group.ID, profile.ID))
	revokedBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, newMembership.String(), "entity.create",
		offlineCreatePayload(uuid.New(), itemType.ID, nil, "Revoked postgres item"), nil)
	revoked := offlineCommandPOST(t, router, token, group.ID, revokedBody)
	require.Equal(t, http.StatusForbidden, revoked.Code, revoked.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, revoked))
}

func TestOfflineCommandPostgresHostedAPI(t *testing.T) {
	a, token := newOfflinePostgresAuthTestApp(t)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, token)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	a.conf.Cloud.Enabled = true
	a.conf.Cloud.InstanceID = testCloudInstanceID
	a.conf.Cloud.ServiceToken = testCloudServiceToken
	a.conf.Cloud.CommercialToken = testCloudCommercialToken
	a.conf.Cloud.UsageToken = testCloudUsageToken
	a.conf.Cloud.MCPChannelToken = testCloudMCPChannelToken
	a.conf.Options.AllowLocalLogin = true
	a.conf.Options.Hostname = "https://pilot.example.test"
	router := newRouterForTest(a)
	grantCommercialRightWithLimits(t, a, subject, 1, 5, 0, 1<<30, true)
	collection := createHostedCollectionHTTP(t, router, token, "Postgres hosted commands", http.StatusCreated)
	locationType, err := a.repos.EntityTypes.GetDefault(ctx, collection, true)
	require.NoError(t, err)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, collection, false)
	require.NoError(t, err)
	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, snapshot.Write)
	locationCommand := offlineCommandBody(t, uuid.New(), collection, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.create",
		offlineCreatePayload(uuid.New(), locationType.ID, nil, "Postgres hosted location"), nil)
	locationResponse := offlineCommandPOST(t, router, token, collection, locationCommand)
	require.Equal(t, http.StatusOK, locationResponse.Code, locationResponse.Body.String())
	itemID := uuid.New()
	itemCommand := offlineCommandBody(t, uuid.New(), collection, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.create",
		offlineCreatePayload(itemID, itemType.ID, nil, "Postgres hosted limited item"), nil)
	limitResponse := offlineCommandPOST(t, router, token, collection, itemCommand)
	require.Equal(t, http.StatusConflict, limitResponse.Code, limitResponse.Body.String())
	limitResult := decodeOfflineCommandAPIResult(t, limitResponse)
	assert.Equal(t, "rejected", limitResult.Status)
	assert.Equal(t, "itemLimitReached", limitResult.Code)

	restrictedServer := consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`)
	consentGateFor(t, a, restrictedServer.URL)
	consentResponse := offlineCommandPOST(t, router, token, collection, itemCommand)
	require.Equal(t, http.StatusForbidden, consentResponse.Code, consentResponse.Body.String())
	assert.Equal(t, personalDataConsentRequiredCode, offlineErrorCode(t, consentResponse))
	assertOfflineNoStore(t, consentResponse)
	allowedConsent := consentTestServer(t, http.StatusOK, `{"restricted":false,"revision":8}`)
	consentGateFor(t, a, allowedConsent.URL)

	require.NoError(t, a.services.Restore.Start(ctx, "pg-command-restore", time.Now().Add(-time.Hour)))
	grantCommercialRightWithLimits(t, a, subject, 2, 5, 1000, 1<<30, true)
	owner, err := a.repos.Users.GetOneID(ctx, profile.ID)
	require.NoError(t, err)
	token = loginHosted(t, a, owner)
	paused := offlineCommandPOST(t, router, token, collection, itemCommand)
	require.Equal(t, http.StatusServiceUnavailable, paused.Code, paused.Body.String())
	assert.Equal(t, "write_paused", offlineErrorCode(t, paused))
	assertOfflineNoStore(t, paused)
	_, err = a.services.Restore.Reconcile(ctx, "pg-command-restore")
	require.NoError(t, err)
	closedEpoch := offlineCommandPOST(t, router, token, collection, itemCommand)
	require.Equal(t, http.StatusConflict, closedEpoch.Code, closedEpoch.Body.String())
	closedResult := decodeOfflineCommandAPIResult(t, closedEpoch)
	assert.Equal(t, "outcome_unknown", closedResult.Status)
	assert.Equal(t, "epoch_closed", closedResult.Code)
	after := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, after.Write)
	require.NotEqual(t, snapshot.Write.InstanceEpoch, after.Write.InstanceEpoch)
	freshCommand := offlineCommandBody(t, uuid.New(), collection, after.Write.InstanceEpoch, after.Write.MembershipID, "entity.create",
		offlineCreatePayload(itemID, itemType.ID, nil, "Postgres restored item"), nil)
	fresh := offlineCommandPOST(t, router, token, collection, freshCommand)
	require.Equal(t, http.StatusOK, fresh.Code, fresh.Body.String())
	assert.Equal(t, testCommandAppliedStatus, decodeOfflineCommandAPIResult(t, fresh).Status)
}
