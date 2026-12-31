package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

func offlineSnapshotPath(collectionID uuid.UUID) string {
	return "/api/v1/offline/collections/" + collectionID.String() + "/snapshot"
}

func offlineRequest(t *testing.T, router http.Handler, method, path, token string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "https://pilot.example.test"+path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if mutate != nil {
		mutate(r)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func offlineErrorCode(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body.Code
}

func assertOfflineNoStore(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	assert.Empty(t, response.Header().Get("X-ThingAtlas-Offline-Cache"))
}

// seedOfflineCollection creates a small collection directly in the repository.
func seedOfflineCollection(t *testing.T, a *app, name string, ownerID uuid.UUID) (repo.Group, repo.EntityOut) {
	t.Helper()
	ctx := context.Background()
	group, err := a.repos.Groups.GroupCreate(ctx, name, ownerID)
	require.NoError(t, err)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name:         "Seeded item " + name,
		Description:  "desc " + name,
		EntityTypeID: itemType.ID,
		Quantity:     2,
	})
	require.NoError(t, err)
	return group, item
}

func TestOfflineSnapshotSelfHostAccessAndHeaders(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()

	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)

	firstGroup, firstItem := seedOfflineCollection(t, a, "Offline first", profile.ID)
	secondGroup, _ := seedOfflineCollection(t, a, "Offline second", profile.ID)
	foreignGroup, foreignItem := seedOfflineCollection(t, a, "Offline foreign secret", uuid.Nil)

	legacyLabelOrigins := []string{"https://homebox.example.com", "http://localhost:7745"}
	_, err = a.repos.Groups.GroupUpdate(ctx, firstGroup.ID, repo.GroupUpdate{
		Name:               firstGroup.Name,
		Currency:           firstGroup.Currency,
		LegacyLabelOrigins: legacyLabelOrigins,
	})
	require.NoError(t, err)

	// Allowed collection: complete snapshot with no-store and no self-host
	// service-worker cache advertisement.
	response := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(firstGroup.ID), session.Raw, nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assertOfflineNoStore(t, response)
	assert.Contains(t, response.Header().Get("Content-Type"), "application/json")
	assert.Equal(t, strconv.Itoa(len(response.Body.Bytes())), response.Header().Get("Content-Length"))
	var snapshot repo.OfflineCollectionSnapshot
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &snapshot))
	assert.Equal(t, 1, snapshot.ContractVersion)
	assert.Equal(t, firstGroup.ID, snapshot.CollectionID)
	assert.Equal(t, firstGroup.ID, snapshot.Collection.ID)
	assert.Equal(t, legacyLabelOrigins, snapshot.Collection.LegacyLabelOrigins)
	assert.Contains(t, response.Body.String(), `"legacyLabelOrigins":["https://homebox.example.com","http://localhost:7745"]`)
	assert.NotEmpty(t, snapshot.SnapshotVersion)
	require.Len(t, snapshot.Entities, 1)
	assert.Equal(t, firstItem.ID, snapshot.Entities[0].ID)

	repeat := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(firstGroup.ID), session.Raw, nil)
	require.Equal(t, http.StatusOK, repeat.Code, repeat.Body.String())
	var repeated repo.OfflineCollectionSnapshot
	require.NoError(t, json.Unmarshal(repeat.Body.Bytes(), &repeated))
	assert.NotEqual(t, snapshot.SnapshotVersion, repeated.SnapshotVersion)

	// The explicit path collection wins over a different X-Tenant header.
	pathWins := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(secondGroup.ID), session.Raw, func(r *http.Request) {
		r.Header.Set("X-Tenant", firstGroup.ID.String())
	})
	require.Equal(t, http.StatusOK, pathWins.Code, pathWins.Body.String())
	var pathWinsSnapshot repo.OfflineCollectionSnapshot
	require.NoError(t, json.Unmarshal(pathWins.Body.Bytes(), &pathWinsSnapshot))
	assert.Equal(t, secondGroup.ID, pathWinsSnapshot.CollectionID)
	require.NotNil(t, pathWinsSnapshot.Collection.LegacyLabelOrigins)
	assert.Empty(t, pathWinsSnapshot.Collection.LegacyLabelOrigins)
	assert.Contains(t, pathWins.Body.String(), `"legacyLabelOrigins":[]`)
	assert.NotContains(t, pathWins.Body.String(), firstGroup.ID.String())

	// A tenant query switch is never accepted.
	tenantQuery := offlineRequest(t, router, http.MethodGet,
		offlineSnapshotPath(secondGroup.ID)+"?tenant="+firstGroup.ID.String(), session.Raw, nil)
	require.Equal(t, http.StatusBadRequest, tenantQuery.Code, tenantQuery.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, tenantQuery))
	assertOfflineNoStore(t, tenantQuery)

	// Browser cookie authentication is accepted.
	cookieRequest := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(firstGroup.ID), "", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: "hb.auth.token", Value: session.Raw})
		r.AddCookie(&http.Cookie{Name: "hb.auth.remember", Value: "true"})
	})
	require.Equal(t, http.StatusOK, cookieRequest.Code, cookieRequest.Body.String())

	// Self-host API keys do not authenticate the offline route.
	if !hasher.APIKeyPepperConfigured() {
		hasher.SetAPIKeyPepper([]byte("test-api-key-pepper-0123456789abcdef"))
	}
	createdKey, err := a.services.User.CreateAPIKey(ctx, profile.ID, repo.APIKeyCreate{Name: "offline-key"})
	require.NoError(t, err)
	apiKeyResponse := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(firstGroup.ID), createdKey.Token, nil)
	require.Equal(t, http.StatusUnauthorized, apiKeyResponse.Code, apiKeyResponse.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, apiKeyResponse))
	assertOfflineNoStore(t, apiKeyResponse)

	// Query-string attachment credentials and attachment-only tokens are
	// refused rather than treated as a session.
	queryToken := offlineRequest(t, router, http.MethodGet,
		offlineSnapshotPath(firstGroup.ID)+"?access_token="+url.QueryEscape(session.AttachmentToken), "", nil)
	require.Equal(t, http.StatusUnauthorized, queryToken.Code, queryToken.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, queryToken))
	attachmentBearer := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(firstGroup.ID), session.AttachmentToken, nil)
	require.Equal(t, http.StatusUnauthorized, attachmentBearer.Code, attachmentBearer.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, attachmentBearer))

	// Anonymous access is refused.
	anonymous := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(firstGroup.ID), "", nil)
	require.Equal(t, http.StatusUnauthorized, anonymous.Code, anonymous.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, anonymous))
	assertOfflineNoStore(t, anonymous)

	// Foreign, unknown and deleted collections all produce the same generic
	// final refusal and never leak another collection's data.
	foreign := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(foreignGroup.ID), session.Raw, nil)
	unknown := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(uuid.New()), session.Raw, nil)
	require.Equal(t, http.StatusForbidden, foreign.Code, foreign.Body.String())
	require.Equal(t, http.StatusForbidden, unknown.Code, unknown.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreign))
	assert.Equal(t, foreign.Body.String(), unknown.Body.String())
	assert.NotContains(t, foreign.Body.String(), foreignItem.Name)
	assert.NotContains(t, foreign.Body.String(), foreignGroup.Name)
	assert.NotContains(t, foreign.Body.String(), foreignGroup.ID.String())
	assertOfflineNoStore(t, foreign)
	assertOfflineNoStore(t, unknown)

	require.NoError(t, a.repos.Groups.GroupDelete(ctx, secondGroup.ID))
	deleted := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(secondGroup.ID), session.Raw, nil)
	require.Equal(t, http.StatusForbidden, deleted.Code, deleted.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, deleted))
	assert.Equal(t, foreign.Body.String(), deleted.Body.String())

	// Existing self-host routes keep their service-worker cache advertisement.
	normal := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/entities", nil)
	normal.Header.Set("Authorization", "Bearer "+session.Raw)
	normal.Header.Set("X-Tenant", firstGroup.ID.String())
	normalResponse := httptest.NewRecorder()
	router.ServeHTTP(normalResponse, normal)
	require.Equal(t, http.StatusOK, normalResponse.Code, normalResponse.Body.String())
	assert.Equal(t, "allowed", normalResponse.Header().Get("X-ThingAtlas-Offline-Cache"))

	// Invalid path UUID is a malformed request, not a collection refusal.
	invalid := offlineRequest(t, router, http.MethodGet, "/api/v1/offline/collections/not-a-uuid/snapshot", session.Raw, nil)
	require.Equal(t, http.StatusBadRequest, invalid.Code, invalid.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, invalid))
	assertOfflineNoStore(t, invalid)

	// Every response under the offline path prefix stays no-store and never
	// advertises the self-host service-worker cache, even outside the GET route.
	wrongMethod := offlineRequest(t, router, http.MethodPost, offlineSnapshotPath(firstGroup.ID), session.Raw, nil)
	require.Equal(t, http.StatusMethodNotAllowed, wrongMethod.Code, wrongMethod.Body.String())
	assertOfflineNoStore(t, wrongMethod)
	unknownPath := offlineRequest(t, router, http.MethodGet, "/api/v1/offline/unknown", session.Raw, nil)
	require.Equal(t, http.StatusNotFound, unknownPath.Code, unknownPath.Body.String())
	assertOfflineNoStore(t, unknownPath)
}

func TestOfflineSnapshotIncludesHistoryWindow(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	group, item := seedOfflineCollection(t, a, "Offline history", profile.ID)

	response := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assertOfflineNoStore(t, response)

	var snapshot repo.OfflineCollectionSnapshot
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &snapshot))
	assert.Equal(t, 1, snapshot.ContractVersion)
	if snapshot.Write != nil {
		assert.Equal(t, 1, snapshot.Write.ContractVersion, "write contract version must not change")
	}
	assert.Equal(t, repo.OfflineHistoryWindow{
		Months:       repo.OfflineHistoryWindowMonths,
		MaxPerEntity: repo.OfflineHistoryMaxPerEntity,
		MaxTotal:     repo.OfflineHistoryMaxTotal,
		Truncated:    false,
	}, snapshot.HistoryWindow)
	require.NotEmpty(t, snapshot.History)
	var itemEvent *repo.OfflineHistoryEvent
	for i := range snapshot.History {
		if snapshot.History[i].EntityID == item.ID {
			itemEvent = &snapshot.History[i]
			break
		}
	}
	require.NotNil(t, itemEvent, "snapshot history must include the item's creation event")
	assert.Equal(t, repo.HistoryKindCreated, itemEvent.Kind)
	assert.NotEmpty(t, itemEvent.Actor.Name)
	assert.Contains(t, response.Body.String(), `"historyWindow":{"months":12,"maxPerEntity":100,"maxTotal":20000,"truncated":false}`)
	page, err := a.repos.Entities.ListEntityHistory(ctx, group.ID, item.ID, repo.EntityHistoryQuery{Limit: 10})
	require.NoError(t, err)
	var restEvent *repo.EntityHistoryEvent
	for i := range page.Items {
		if page.Items[i].ID == itemEvent.ID {
			restEvent = &page.Items[i]
			break
		}
	}
	require.NotNil(t, restEvent)
	assert.Equal(t, restEvent.RevisionID, itemEvent.RevisionID)
	assert.Equal(t, restEvent.OccurredAt.UTC(), itemEvent.OccurredAt.UTC())
	assert.Equal(t, restEvent.Kind, itemEvent.Kind)
	assert.Equal(t, restEvent.Source, itemEvent.Source)
	assert.Equal(t, restEvent.Actor, itemEvent.Actor)
	assert.Equal(t, restEvent.Payload, itemEvent.Payload)

	// Older clients ignore the additive fields and still accept contractVersion 1.
	var legacy struct {
		ContractVersion int    `json:"contractVersion"`
		CollectionID    string `json:"collectionId"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &legacy))
	assert.Equal(t, 1, legacy.ContractVersion)
	assert.Equal(t, group.ID.String(), legacy.CollectionID)
}

func TestOfflineSnapshotSelfHostMembershipRemoval(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)

	group, _ := seedOfflineCollection(t, a, "Removed member", profile.ID)

	allowed := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil)
	require.Equal(t, http.StatusOK, allowed.Code, allowed.Body.String())

	require.NoError(t, a.repos.Groups.RemoveMember(ctx, group.ID, profile.ID))
	refused := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil)
	require.Equal(t, http.StatusForbidden, refused.Code, refused.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, refused))
	assertOfflineNoStore(t, refused)
}

func TestOfflineSnapshotHostedOutcomes(t *testing.T) {
	f := newCloudIsolationFixture(t)

	// Member access to a shared collection is allowed.
	second := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.second), f.shared, nil)
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	assertOfflineNoStore(t, second)
	var secondSnapshot repo.OfflineCollectionSnapshot
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &secondSnapshot))
	assert.Equal(t, f.second, secondSnapshot.CollectionID)

	// A foreign collection and an unknown UUID are the same final refusal.
	foreign := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.otherOwner, nil)
	unknown := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(uuid.New()), f.otherOwner, nil)
	require.Equal(t, http.StatusForbidden, foreign.Code, foreign.Body.String())
	require.Equal(t, http.StatusForbidden, unknown.Code, unknown.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreign))
	assert.Equal(t, foreign.Body.String(), unknown.Body.String())
	assertNotContains := func(body, needle string) { require.NotContains(t, body, needle) }
	assertNotContains(foreign.Body.String(), f.first.String())
	assertOfflineNoStore(t, foreign)

	// Anonymous hosted access is unverified.
	anonymous := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), "", nil)
	require.Equal(t, http.StatusUnauthorized, anonymous.Code, anonymous.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, anonymous))

	// Pausing the owner's commercial scope is a temporary explicit refusal.
	f.activity(f.first, 2, false)
	paused := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.shared, nil)
	require.Equal(t, http.StatusForbidden, paused.Code, paused.Body.String())
	assert.Equal(t, "collection_suspended", offlineErrorCode(t, paused))
	assertOfflineNoStore(t, paused)
	f.activity(f.first, 3, true)
	resumed := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.shared, nil)
	require.Equal(t, http.StatusOK, resumed.Code, resumed.Body.String())

	// An active closure is also a temporary refusal.
	f.closeOpen(t, f.first)
	closed := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.shared, nil)
	require.Equal(t, http.StatusForbidden, closed.Code, closed.Body.String())
	assert.Equal(t, "collection_suspended", offlineErrorCode(t, closed))
	f.request("DELETE", "/api/service/v1/collections/"+f.first.String()+"/closure", testCloudServiceToken, uuid.Nil,
		`{"revision":2}`, http.StatusOK)
	reopened := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.shared, nil)
	require.Equal(t, http.StatusOK, reopened.Code, reopened.Body.String())

	// Revoking membership is a final refusal.
	f.request("DELETE", "/api/v1/groups/members/"+f.sharedID.String(), f.otherOwner, f.second, "", http.StatusNoContent)
	revoked := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.second), f.shared, nil)
	require.Equal(t, http.StatusForbidden, revoked.Code, revoked.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, revoked))
	assert.Equal(t, foreign.Body.String(), revoked.Body.String())
	assertOfflineNoStore(t, revoked)
}

// TestOfflineSnapshotHostedDeletionAndAppKey keeps the final deletion and
// App-key cases on a fresh fixture so closure and membership state do not mix.
func TestOfflineSnapshotHostedDeletionAndAppKey(t *testing.T) {
	f := newCloudIsolationFixture(t)
	ctx := context.Background()
	itemType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.first, false)
	require.NoError(t, err)
	_, err = f.app.repos.Entities.Create(ctx, f.first, repo.EntityCreate{Name: "Doomed item", EntityTypeID: itemType.ID})
	require.NoError(t, err)

	f.closeExpired(t, f.first)
	f.finalize(t, f.first, uuid.New(), http.StatusOK)
	deleted := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.shared, nil)
	require.Equal(t, http.StatusForbidden, deleted.Code, deleted.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, deleted))
	assertOfflineNoStore(t, deleted)

	// Hosted App keys do not authenticate the offline route.
	clock := newTestClock()
	newAppKeyStatus(t, f.app, clock, time.Minute)
	created := createAppKey(t, f.router, f.otherOwner, fmt.Sprintf(
		`{"name":"Offline automation","collections":[{"collectionId":%q,"access":"read"}]}`, f.second), http.StatusCreated)
	appKeyResponse := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.second), created.Token, func(r *http.Request) {
		r.Header.Set("X-Tenant", f.second.String())
	})
	require.NotEqual(t, http.StatusOK, appKeyResponse.Code, appKeyResponse.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, appKeyResponse), appKeyResponse.Body.String())
	assertOfflineNoStore(t, appKeyResponse)
}

func TestOfflineSnapshotHostedConsentGate(t *testing.T) {
	f := newCloudIsolationFixture(t)
	server := consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`)
	consentGateFor(t, f.app, server.URL)

	required := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.shared, nil)
	require.Equal(t, http.StatusForbidden, required.Code, required.Body.String())
	assert.Equal(t, personalDataConsentRequiredCode, offlineErrorCode(t, required))
	assert.Equal(t, testConsentURL, required.Header().Get(personalDataConsentURLHeader))
	assertOfflineNoStore(t, required)

	unavailableServer := consentTestServer(t, http.StatusServiceUnavailable, `{"error":"unavailable"}`)
	consentGateFor(t, f.app, unavailableServer.URL)
	unavailable := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.shared, nil)
	require.Equal(t, http.StatusForbidden, unavailable.Code, unavailable.Body.String())
	assert.Equal(t, personalDataConsentUnavailableCode, offlineErrorCode(t, unavailable))
	assertOfflineNoStore(t, unavailable)
}

func TestOfflineSnapshotHostedRestore(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()
	owner, subject := newHostedProfile(t, a)
	now := time.Now().UTC().Truncate(time.Second)
	body := snapshotBody(testCloudInstanceID, subject, 1, 10, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Restore snapshot", http.StatusCreated)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, collection, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{Name: "Kept item", EntityTypeID: itemType.ID})
	require.NoError(t, err)

	// An unprepared restore marker is an unknown/unavailable outcome, not a
	// refusal.
	_, err = a.repos.Restore.Start(ctx, "unprepared", now.Add(-time.Hour), now.Add(-time.Minute))
	require.NoError(t, err)
	unprepared := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil)
	require.Equal(t, http.StatusServiceUnavailable, unprepared.Code, unprepared.Body.String())
	assert.Equal(t, "snapshot_unavailable", offlineErrorCode(t, unprepared))
	assertOfflineNoStore(t, unprepared)

	// After preparation, the stale commercial snapshot from before the restore
	// keeps ordinary access closed (temporary refusal) until it is redelivered.
	require.NoError(t, a.services.Restore.Start(ctx, "prepared", now.Add(-time.Hour)))
	require.NoError(t, a.services.Restore.Start(ctx, "", time.Time{}))
	// The restore ends old sessions and tokens.
	staleToken := loginHosted(t, a, owner)
	stale := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), staleToken, nil)
	require.Equal(t, http.StatusForbidden, stale.Code, stale.Body.String())
	assert.Equal(t, "collection_suspended", offlineErrorCode(t, stale))
	assertOfflineNoStore(t, stale)

	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	allowed := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), staleToken, nil)
	require.Equal(t, http.StatusOK, allowed.Code, allowed.Body.String())
	var snapshot repo.OfflineCollectionSnapshot
	require.NoError(t, json.Unmarshal(allowed.Body.Bytes(), &snapshot))
	require.Len(t, snapshot.Entities, 1)
	assert.Equal(t, item.ID, snapshot.Entities[0].ID)
	assertOfflineNoStore(t, allowed)

	// An expired or revoked session is unverified, not an access refusal.
	logout := httptest.NewRequest(http.MethodPost, "https://pilot.example.test/api/v1/users/logout", nil)
	logout.Header.Set("Authorization", "Bearer "+staleToken)
	logoutResponse := httptest.NewRecorder()
	router.ServeHTTP(logoutResponse, logout)
	require.Equal(t, http.StatusNoContent, logoutResponse.Code, logoutResponse.Body.String())
	revoked := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), staleToken, nil)
	require.Equal(t, http.StatusUnauthorized, revoked.Code, revoked.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, revoked))
	assertOfflineNoStore(t, revoked)
}

func TestOfflineSnapshotMalformedAndHeaders(t *testing.T) {
	f := newCloudIsolationFixture(t)
	// Hosted errors also carry no-store and never the self-host advertisement.
	response := offlineRequest(t, f.router, http.MethodGet, "/api/v1/offline/collections/not-a-uuid/snapshot", f.shared, nil)
	require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, response))
	assertOfflineNoStore(t, response)

	queryTenant := offlineRequest(t, f.router, http.MethodGet,
		offlineSnapshotPath(f.first)+"?tenant="+f.second.String(), f.shared, nil)
	require.Equal(t, http.StatusBadRequest, queryTenant.Code, queryTenant.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, queryTenant))
	assertOfflineNoStore(t, queryTenant)

	wrongMethod := offlineRequest(t, f.router, http.MethodPost, offlineSnapshotPath(f.first), f.shared, nil)
	require.Equal(t, http.StatusMethodNotAllowed, wrongMethod.Code, wrongMethod.Body.String())
	assertOfflineNoStore(t, wrongMethod)

	// A normal hosted route still keeps the existing global no-store policy.
	normal := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/entities", nil)
	normal.Header.Set("Authorization", "Bearer "+f.shared)
	normal.Header.Set("X-Tenant", f.first.String())
	normalResponse := httptest.NewRecorder()
	f.router.ServeHTTP(normalResponse, normal)
	require.Equal(t, http.StatusOK, normalResponse.Code, normalResponse.Body.String())
	assert.Equal(t, "no-store", normalResponse.Header().Get("Cache-Control"))
}

func TestOfflineSnapshotHostedJournalRevocation(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)

	allowed := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.second), f.shared, nil)
	require.Equal(t, http.StatusOK, allowed.Code, allowed.Body.String())

	revoked := f.revoke(uuid.New(), f.sharedID)
	require.Equal(t, http.StatusNoContent, revoked.Code, revoked.Body.String())

	refused := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.second), f.shared, nil)
	require.Equal(t, http.StatusForbidden, refused.Code, refused.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, refused))
	unknown := offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(uuid.New()), f.shared, nil)
	require.Equal(t, http.StatusForbidden, unknown.Code, unknown.Body.String())
	assert.Equal(t, unknown.Body.String(), refused.Body.String())
	assertOfflineNoStore(t, refused)
}

func TestOfflineSnapshotLongResponseClearsWriteDeadline(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	group, item := seedOfflineCollection(t, a, "Slow snapshot", profile.ID)

	// Delay the request beyond Web.WriteTimeout (50ms here) before the handler
	// starts; allowSlowResponse must clear the absolute write deadline so the
	// complete snapshot still reaches the client.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		router.ServeHTTP(w, r)
	})
	server := httptest.NewUnstartedServer(handler)
	server.Config.WriteTimeout = 50 * time.Millisecond
	server.Start()
	t.Cleanup(server.Close)

	request, err := http.NewRequest(http.MethodGet, server.URL+offlineSnapshotPath(group.ID), nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer "+session.Raw)
	response, err := server.Client().Do(request)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, response.StatusCode, string(body))
	var snapshot repo.OfflineCollectionSnapshot
	require.NoError(t, json.Unmarshal(body, &snapshot))
	require.Len(t, snapshot.Entities, 1)
	assert.Equal(t, item.ID, snapshot.Entities[0].ID)
	assert.Equal(t, strconv.Itoa(len(body)), response.Header.Get("Content-Length"))
}

type offlineCountingTx struct {
	dialect.Tx
	count *atomic.Int64
}

func (tx *offlineCountingTx) Exec(ctx context.Context, query string, args, v any) error {
	tx.count.Add(1)
	return tx.Tx.Exec(ctx, query, args, v)
}

func (tx *offlineCountingTx) Query(ctx context.Context, query string, args, v any) error {
	tx.count.Add(1)
	return tx.Tx.Query(ctx, query, args, v)
}

type offlineCountingDriver struct {
	*entsql.Driver
	count *atomic.Int64
}

func (d *offlineCountingDriver) Exec(ctx context.Context, query string, args, v any) error {
	d.count.Add(1)
	return d.Driver.Exec(ctx, query, args, v)
}

func (d *offlineCountingDriver) Query(ctx context.Context, query string, args, v any) error {
	d.count.Add(1)
	return d.Driver.Query(ctx, query, args, v)
}

func (d *offlineCountingDriver) BeginTx(ctx context.Context, opts *sql.TxOptions) (dialect.Tx, error) {
	tx, err := d.Driver.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &offlineCountingTx{Tx: tx, count: d.count}, nil
}

func newOfflineCountingAuthTestApp(t *testing.T) (*app, string, *atomic.Int64) {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite3", "file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var count atomic.Int64
	driver := &offlineCountingDriver{Driver: entsql.OpenDB(dialect.SQLite, db), count: &count}
	client := ent.NewClient(ent.Driver(driver))
	require.NoError(t, client.Schema.Create(ctx))
	bus := eventbus.New()
	repos := repo.New(client, bus, config.Storage{
		PrefixPath: "/",
		ConnString: "file://" + t.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	group, err := repos.Groups.GroupCreate(ctx, "auth-test", uuid.Nil)
	require.NoError(t, err)
	const email, password = "offline-count@example.com", "correct horse battery staple"
	hash, err := hasher.HashPassword(password)
	require.NoError(t, err)
	_, err = repos.Users.Create(ctx, repo.UserCreate{
		Name: "Offline Count", Email: email, Password: &hash, DefaultGroupID: group.ID,
	})
	require.NoError(t, err)
	svc := services.New(repos)
	tokens, err := svc.User.Login(ctx, email, password, false)
	require.NoError(t, err)
	require.NotEmpty(t, tokens.Raw)
	return &app{conf: &config.Config{}, db: client, repos: repos, services: svc, bus: bus}, tokens.Raw, &count
}

func TestOfflineSnapshotHTTPQueryCount(t *testing.T) {
	a, token, count := newOfflineCountingAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, token)
	require.NoError(t, err)
	group, _ := seedOfflineCollection(t, a, "HTTP count", profile.ID)

	measure := func() (int64, time.Duration) {
		count.Store(0)
		start := time.Now()
		response := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), token, nil)
		elapsed := time.Since(start)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		return count.Load(), elapsed
	}
	smallCount, smallTime := measure()
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	for i := 0; i < 25; i++ {
		_, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
			Name: fmt.Sprintf("HTTP item %02d", i), EntityTypeID: itemType.ID,
		})
		require.NoError(t, err)
	}
	largeCount, largeTime := measure()
	t.Logf("snapshot HTTP GET SQL queries: 1 entity=%d (%s), 26 entities=%d (%s)",
		smallCount, smallTime, largeCount, largeTime)
	assert.Positive(t, smallCount)
	assert.Equal(t, smallCount, largeCount, "HTTP request SQL query count must not grow with collection size")
}

func newPostgresAuthTestApp(t *testing.T) (*app, string) {
	t.Helper()
	db := revocationTestJournal(t)
	ctx := context.Background()
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	require.NoError(t, client.Schema.Create(ctx))
	bus := eventbus.New()
	repos := repo.New(client, bus, config.Storage{
		PrefixPath: "/",
		ConnString: "file://" + t.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	group, err := repos.Groups.GroupCreate(ctx, "postgres-offline-auth", uuid.Nil)
	require.NoError(t, err)
	const email, password = "offline-postgres@example.com", "correct horse battery staple"
	hash, err := hasher.HashPassword(password)
	require.NoError(t, err)
	_, err = repos.Users.Create(ctx, repo.UserCreate{
		Name: "Offline Postgres", Email: email, Password: &hash, DefaultGroupID: group.ID,
	})
	require.NoError(t, err)
	svc := services.New(repos)
	tokens, err := svc.User.Login(ctx, email, password, false)
	require.NoError(t, err)
	require.NotEmpty(t, tokens.Raw)
	return &app{conf: &config.Config{}, db: client, repos: repos, services: svc, bus: bus}, tokens.Raw
}

func TestOfflineSnapshotPostgresAPI(t *testing.T) {
	a, token := newPostgresAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, token)
	require.NoError(t, err)
	group, item := seedOfflineCollection(t, a, "Postgres API", profile.ID)
	foreignGroup, foreignItem := seedOfflineCollection(t, a, "Postgres foreign API secret", uuid.Nil)

	response := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), token, nil)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assertOfflineNoStore(t, response)
	var snapshot repo.OfflineCollectionSnapshot
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &snapshot))
	assert.Equal(t, group.ID, snapshot.CollectionID)
	require.Len(t, snapshot.Entities, 1)
	assert.Equal(t, item.ID, snapshot.Entities[0].ID)
	assert.NotContains(t, response.Body.String(), foreignGroup.ID.String())
	assert.NotContains(t, response.Body.String(), foreignItem.ID.String())

	foreign := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(foreignGroup.ID), token, nil)
	unknown := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(uuid.New()), token, nil)
	require.Equal(t, http.StatusForbidden, foreign.Code, foreign.Body.String())
	require.Equal(t, http.StatusForbidden, unknown.Code, unknown.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreign))
	assert.Equal(t, foreign.Body.String(), unknown.Body.String())
	assert.NotContains(t, foreign.Body.String(), foreignGroup.Name)
	assertOfflineNoStore(t, foreign)
}
