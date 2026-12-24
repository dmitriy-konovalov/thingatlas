package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/testutil/homeboxfixture"
)

const (
	appKeyManagementPath = "/api/v1/users/self/app-keys"
	groupsCollectionPath = "/api/v1/groups"
	entities             = "/api/v1/entities"
	groupExportsPath     = "/api/v1/group/exports"
)

type appKeyStatusFixture struct {
	allowed atomic.Bool
	calls   atomic.Int64
	mode    atomic.Int32 // 0 allowed/denied by allowed, 1 unavailable
	server  *httptest.Server
}

func newAppKeyStatus(t *testing.T, a *app, clock *testClock, lease time.Duration) *appKeyStatusFixture {
	t.Helper()
	f := &appKeyStatusFixture{}
	f.allowed.Store(true)
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer app-status-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.mode.Load() == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"account_status_unavailable"}`))
			return
		}
		allowed := f.allowed.Load()
		if allowed {
			_, _ = w.Write([]byte(`{"allowed":true}`))
		} else {
			_, _ = w.Write([]byte(`{"allowed":false}`))
		}
	}))
	t.Cleanup(f.server.Close)
	nowFn := time.Now
	if clock != nil {
		nowFn = clock.Now
	}
	svc := services.NewHostedAccountStatusService(services.HostedAccountStatusSettings{
		StatusURL: f.server.URL,
		Token:     "app-status-token",
		Lease:     lease,
		Now:       nowFn,
	})
	a.services.AppKeys.AccountStatus = svc
	a.services.AppKeys.Now = nowFn
	return f
}

func cloudJSONRequest(t *testing.T, router http.Handler, method, path, token string, tenant uuid.UUID, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "https://pilot.example.test"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if tenant != uuid.Nil {
		r.Header.Set("X-Tenant", tenant.String())
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	require.Equal(t, status, w.Code, "%s %s: %s", method, path, w.Body.String())
	return w
}

type createdAppKey struct {
	ID          uuid.UUID  `json:"id"`
	Token       string     `json:"token"`
	Name        string     `json:"name"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	Collections []struct {
		CollectionID uuid.UUID `json:"collectionId"`
		Access       string    `json:"access"`
	} `json:"collections"`
}

func createAppKey(t *testing.T, router http.Handler, token, body string, status int) createdAppKey {
	t.Helper()
	response := cloudJSONRequest(t, router, http.MethodPost, appKeyManagementPath, token, uuid.Nil, body, status)
	if status != http.StatusCreated {
		return createdAppKey{}
	}
	var created createdAppKey
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.ID)
	require.NotEmpty(t, created.Token)
	return created
}

func TestCloudAppKeyLifecycleAndCollectionScopes(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantCommercialRight(t, a, subject, 1, 5, true)
	first := createHostedCollectionHTTP(t, router, session.Raw, "Read household", http.StatusCreated)
	second := createHostedCollectionHTTP(t, router, session.Raw, "Write household", http.StatusCreated)
	third := createHostedCollectionHTTP(t, router, session.Raw, "Unselected household", http.StatusCreated)

	clock := newTestClock()
	status := newAppKeyStatus(t, a, clock, time.Minute)

	created := createAppKey(t, router, session.Raw, fmt.Sprintf(
		`{"name":"Automation","collections":[{"collectionId":%q,"access":"read"},{"collectionId":%q,"access":"write"}]}`,
		first, second), http.StatusCreated)
	require.NotNil(t, created.ExpiresAt)
	require.WithinDuration(t, clock.Now().Add(30*24*time.Hour), *created.ExpiresAt, time.Minute)
	require.Len(t, created.Collections, 2)

	list := cloudJSONRequest(t, router, http.MethodGet, appKeyManagementPath, session.Raw, uuid.Nil, "", http.StatusOK)
	assert.NotContains(t, list.Body.String(), created.Token, "the secret is shown only at creation")
	var listed []repo.AppKeyOut
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &listed))
	require.Len(t, listed, 1)
	require.Equal(t, created.ID, listed[0].ID)
	require.Len(t, listed[0].Collections, 2)

	// Fixed collection permissions cannot be edited: there is no update route,
	// and a direct edit attempt leaves the stored scope unchanged.
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		cloudJSONRequest(t, router, method, "/api/v1/users/self/app-keys/"+created.ID.String(), session.Raw, uuid.Nil,
			fmt.Sprintf(`{"collections":[{"collectionId":%q,"access":"write"}]}`, first), http.StatusMethodNotAllowed)
	}
	unchanged := cloudJSONRequest(t, router, http.MethodGet, appKeyManagementPath, session.Raw, uuid.Nil, "", http.StatusOK)
	var afterEditAttempt []repo.AppKeyOut
	require.NoError(t, json.Unmarshal(unchanged.Body.Bytes(), &afterEditAttempt))
	require.Len(t, afterEditAttempt, 1)
	require.Equal(t, listed[0].Collections, afterEditAttempt[0].Collections)

	// App key can read its projected profile without collection identifiers.
	self := cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self", created.Token, uuid.Nil, "", http.StatusOK)
	var selfBody struct {
		Item map[string]any `json:"item"`
	}
	require.NoError(t, json.Unmarshal(self.Body.Bytes(), &selfBody))
	require.ElementsMatch(t, []string{"id", "name", "email"}, mapKeys(selfBody.Item))
	require.NotContains(t, self.Body.String(), "groupIds")
	require.NotContains(t, self.Body.String(), "oidcIssuer")

	// /groups/all lists only the collections permitted by this key.
	all := cloudJSONRequest(t, router, http.MethodGet, "/api/v1/groups/all", created.Token, uuid.Nil, "", http.StatusOK)
	require.Contains(t, all.Body.String(), first.String())
	require.Contains(t, all.Body.String(), second.String())
	require.NotContains(t, all.Body.String(), third.String())

	// Exact tenant is required; query switching is not accepted.
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", created.Token, uuid.Nil, "", http.StatusBadRequest)
	noTenantQuery := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/entities?tenant="+first.String(), nil)
	noTenantQuery.Header.Set("Authorization", "Bearer "+created.Token)
	noTenantResponse := httptest.NewRecorder()
	router.ServeHTTP(noTenantResponse, noTenantQuery)
	require.Equal(t, http.StatusBadRequest, noTenantResponse.Code, noTenantResponse.Body.String())

	// Read key reads the first collection and cannot write it or reach others.
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", created.Token, first, "", http.StatusOK)
	cloudJSONRequest(t, router, http.MethodPost, "/api/v1/entities", created.Token, first, `{"name":"denied"}`, http.StatusForbidden)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", created.Token, third, "", http.StatusForbidden)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", created.Token, second, "", http.StatusOK)
	createdEntity := cloudJSONRequest(t, router, http.MethodPost, "/api/v1/entities", created.Token, second, `{"name":"allowed"}`, http.StatusCreated)
	require.NotEmpty(t, createdEntity.Body.String())
	cloudJSONRequest(t, router, http.MethodPost, "/api/v1/tags", created.Token, first, `{"name":"denied"}`, http.StatusForbidden)
	cloudJSONRequest(t, router, http.MethodPost, "/api/v1/tags", created.Token, second, `{"name":"allowed"}`, http.StatusCreated)

	// Representative non-approved routes are refused.
	for _, route := range []struct {
		method, path string
		tenant       uuid.UUID
	}{
		{http.MethodGet, appKeyManagementPath, uuid.Nil},
		{http.MethodPost, appKeyManagementPath, uuid.Nil},
		{http.MethodGet, "/api/v1/users/self/settings", uuid.Nil},
		{http.MethodPost, "/api/v1/users/logout", uuid.Nil},
		{http.MethodGet, "/api/v1/groups/members", first},
		{http.MethodPost, groupsCollectionPath, first},
		{http.MethodPut, groupsCollectionPath, first},
		{http.MethodPost, "/api/v1/actions/ensure-asset-ids", first},
		{http.MethodGet, "/api/v1/labelmaker/entity/" + uuid.NewString() + "?print=true", first},
		{http.MethodGet, "/api/v1/ws/events", first},
	} {
		cloudJSONRequest(t, router, route.method, route.path, created.Token, route.tenant, "", http.StatusForbidden)
	}
	// Notifiers are not mounted in hosted mode. Collection import is mounted
	// for public REST App keys with write, while a read key and an unselected
	// collection are refused by the App-key policy.
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/notifiers", created.Token, first, "", http.StatusNotFound)
	for _, path := range []string{collectionImportPath, csvImportPath} {
		cloudJSONRequest(t, router, http.MethodPost, path, created.Token, first, "", http.StatusForbidden)
		cloudJSONRequest(t, router, http.MethodPost, path, created.Token, third, "", http.StatusForbidden)
	}

	// App keys are accepted only via Authorization: Bearer over HTTPS.
	plain := httptest.NewRequest(http.MethodGet, "http://pilot.example.test/api/v1/users/self", nil)
	plain.Header.Set("Authorization", "Bearer "+created.Token)
	plainResponse := httptest.NewRecorder()
	router.ServeHTTP(plainResponse, plain)
	require.Equal(t, http.StatusUnauthorized, plainResponse.Code, plainResponse.Body.String())
	query := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/users/self?access_token="+created.Token, nil)
	queryResponse := httptest.NewRecorder()
	router.ServeHTTP(queryResponse, query)
	require.Equal(t, http.StatusUnauthorized, queryResponse.Code, queryResponse.Body.String())
	cookie := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/users/self", nil)
	cookie.AddCookie(&http.Cookie{Name: "hb.auth.session", Value: created.Token})
	cookieResponse := httptest.NewRecorder()
	router.ServeHTTP(cookieResponse, cookie)
	require.Equal(t, http.StatusUnauthorized, cookieResponse.Code, cookieResponse.Body.String())

	// Revocation ends access irreversibly and does not trigger an IdP check.
	beforeCalls := status.calls.Load()
	cloudJSONRequest(t, router, http.MethodDelete, "/api/v1/users/self/app-keys/"+created.ID.String(), session.Raw, uuid.Nil, "", http.StatusNoContent)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self", created.Token, uuid.Nil, "", http.StatusUnauthorized)
	require.Equal(t, beforeCalls, status.calls.Load(), "a revoked key must not initiate an IdP check")
	emptyList := cloudJSONRequest(t, router, http.MethodGet, appKeyManagementPath, session.Raw, uuid.Nil, "", http.StatusOK)
	require.JSONEq(t, `[]`, emptyList.Body.String())
}

func mapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

func TestCloudAppKeyImportPublicRESTRolesAndProvenance(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantCommercialRight(t, a, subject, 1, 10, true)

	zipCollection := createHostedCollectionHTTP(t, router, session.Raw, "ZIP import", http.StatusCreated)
	csvCollection := createHostedCollectionHTTP(t, router, session.Raw, "CSV import", http.StatusCreated)
	foreignCollection := createHostedCollectionHTTP(t, router, session.Raw, "Foreign import", http.StatusCreated)

	member, _ := newHostedProfile(t, a)
	for _, collectionID := range []uuid.UUID{zipCollection, csvCollection} {
		_, err = a.db.UserGroup.Create().
			SetUserID(member.ID).
			SetGroupID(collectionID).
			SetRole(usergroup.RoleUser).
			Save(ctx)
		require.NoError(t, err)
	}
	memberToken := loginHosted(t, a, member)

	clock := newTestClock()
	newAppKeyStatus(t, a, clock, time.Minute)
	ownerZIP := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Owner ZIP","collections":[{"collectionId":%q,"access":"write"}]}`, zipCollection), http.StatusCreated)
	ownerCSV := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Owner CSV","collections":[{"collectionId":%q,"access":"write"}]}`, csvCollection), http.StatusCreated)
	memberZIP := createAppKey(t, router, memberToken,
		fmt.Sprintf(`{"name":"Member ZIP","collections":[{"collectionId":%q,"access":"write"}]}`, zipCollection), http.StatusCreated)
	memberCSV := createAppKey(t, router, memberToken,
		fmt.Sprintf(`{"name":"Member CSV","collections":[{"collectionId":%q,"access":"write"}]}`, csvCollection), http.StatusCreated)
	readKey := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Read imports","collections":[{"collectionId":%q,"access":"read"},{"collectionId":%q,"access":"read"}]}`,
			zipCollection, csvCollection), http.StatusCreated)

	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	memberCSVData := []byte("HB.import_ref,HB.location,HB.name,HB.quantity\nmember-csv,Kitchen,Member CSV item,1\n")
	ownerCSVData := []byte("HB.import_ref,HB.location,HB.name,HB.quantity\nowner-csv,Kitchen,Owner CSV item,1\n")

	// A read key is refused on both import routes, before any upload parsing.
	for _, collectionID := range []uuid.UUID{zipCollection, csvCollection} {
		serveCloudImport(t, router, cloudImportUpload{
			path: collectionImportPath, token: readKey.Token, collection: collectionID,
			field: archiveField, filename: archiveFilename, content: archive, status: http.StatusForbidden,
		})
		serveCloudImport(t, router, cloudImportUpload{
			path: csvImportPath, token: readKey.Token, collection: collectionID,
			field: csvField, filename: csvFilename, content: memberCSVData, status: http.StatusForbidden,
		})
	}

	// Write keys cannot reach a collection outside their fixed permission.
	serveCloudImport(t, router, cloudImportUpload{
		path: collectionImportPath, token: ownerZIP.Token, collection: foreignCollection,
		field: archiveField, filename: archiveFilename, content: archive, status: http.StatusForbidden,
	})
	serveCloudImport(t, router, cloudImportUpload{
		path: csvImportPath, token: ownerCSV.Token, collection: foreignCollection,
		field: csvField, filename: csvFilename, content: ownerCSVData, status: http.StatusForbidden,
	})

	// Any permitted member with write may import CSV, and so may the owner's key.
	serveCloudImport(t, router, cloudImportUpload{
		path: csvImportPath, token: memberCSV.Token, collection: csvCollection,
		field: csvField, filename: csvFilename, content: memberCSVData, status: http.StatusNoContent,
	})
	serveCloudImport(t, router, cloudImportUpload{
		path: csvImportPath, token: ownerCSV.Token, collection: csvCollection,
		field: csvField, filename: csvFilename, content: ownerCSVData, status: http.StatusNoContent,
	})
	listedCSV := cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities?q=CSV+item", memberCSV.Token, csvCollection, "", http.StatusOK)
	require.Contains(t, listedCSV.Body.String(), "Member CSV item")
	require.Contains(t, listedCSV.Body.String(), "Owner CSV item")

	// A member key with write may not import a collection archive.
	serveCloudImport(t, router, cloudImportUpload{
		path: collectionImportPath, token: memberZIP.Token, collection: zipCollection,
		field: archiveField, filename: archiveFilename, content: archive, status: http.StatusForbidden,
	})

	// The owner's write key may import an archive; provenance records the App
	// key and public REST origin on the existing export columns.
	accepted := serveCloudImport(t, router, cloudImportUpload{
		path: collectionImportPath, token: ownerZIP.Token, collection: zipCollection,
		field: archiveField, filename: archiveFilename, content: archive, status: http.StatusAccepted,
	})
	var queued repo.ExportOut
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &queued))
	require.NotEqual(t, uuid.Nil, queued.ID)
	require.Equal(t, zipCollection, queued.GroupID)
	require.NotNil(t, queued.AppKeyID)
	require.Equal(t, ownerZIP.ID, *queued.AppKeyID)
	require.Nil(t, queued.SessionID)

	stored, err := a.repos.Exports.Get(ctx, zipCollection, queued.ID)
	require.NoError(t, err)
	require.NotNil(t, stored.AppKeyID)
	require.Equal(t, ownerZIP.ID, *stored.AppKeyID)
	require.Equal(t, repo.ExportOriginREST, stored.Origin)
	require.Nil(t, stored.SessionID)

	// The queued owner job executes through the worker with the recorded App
	// key still active and authorized.
	a.services.Exports.RunImport(ctx, zipCollection, profile.ID, queued.ID)
	completed, err := a.repos.Exports.Get(ctx, zipCollection, queued.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", completed.Status, completed.Error)
	imported, err := a.db.Entity.Query().Where(entity.HasGroupWith(group.ID(zipCollection))).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 4, imported)
}

func TestCloudAppKeyIssuanceRejectsPartialAccessAndRechecksAccount(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantCommercialRight(t, a, subject, 1, 5, true)
	first := createHostedCollectionHTTP(t, router, session.Raw, "Own", http.StatusCreated)

	other, otherSubject := newHostedProfile(t, a)
	grantCommercialRight(t, a, otherSubject, 1, 2, true)
	otherToken := loginHosted(t, a, other)
	foreign := createHostedCollectionHTTP(t, router, otherToken, "Foreign", http.StatusCreated)

	clock := newTestClock()
	status := newAppKeyStatus(t, a, clock, time.Minute)

	// One inaccessible selection rejects the whole request and issues no key.
	createAppKey(t, router, session.Raw, fmt.Sprintf(
		`{"name":"Partial","collections":[{"collectionId":%q,"access":"read"},{"collectionId":%q,"access":"read"}]}`,
		first, foreign), http.StatusForbidden)
	list := cloudJSONRequest(t, router, http.MethodGet, appKeyManagementPath, session.Raw, uuid.Nil, "", http.StatusOK)
	require.JSONEq(t, `[]`, list.Body.String())
	require.Zero(t, status.calls.Load(), "collection validation fails before issue")

	for name, body := range map[string]string{
		"no collections":     `{"name":"Bad","collections":[]}`,
		"duplicate":          fmt.Sprintf(`{"name":"Bad","collections":[{"collectionId":%q,"access":"read"},{"collectionId":%q,"access":"write"}]}`, first, first),
		"invalid access":     fmt.Sprintf(`{"name":"Bad","collections":[{"collectionId":%q,"access":"admin"}]}`, first),
		"past expiration":    fmt.Sprintf(`{"name":"Bad","expiresAt":%q,"collections":[{"collectionId":%q,"access":"read"}]}`, clock.Now().Add(-time.Hour).Format(time.RFC3339), first),
		"conflicting expiry": fmt.Sprintf(`{"name":"Bad","expiresAt":%q,"noExpiration":true,"collections":[{"collectionId":%q,"access":"read"}]}`, clock.Now().Add(time.Hour).Format(time.RFC3339), first),
	} {
		t.Run(name, func(t *testing.T) {
			cloudJSONRequest(t, router, http.MethodPost, appKeyManagementPath, session.Raw, uuid.Nil, body, http.StatusBadRequest)
		})
	}

	goodBody := fmt.Sprintf(`{"name":"Valid","collections":[{"collectionId":%q,"access":"read"}]}`, first)
	createAppKey(t, router, session.Raw, goodBody, http.StatusCreated)
	require.Equal(t, int64(1), status.calls.Load())

	// Issuance bypasses the positive cache and rejects a now-denied account.
	status.allowed.Store(false)
	createAppKey(t, router, session.Raw, goodBody, http.StatusForbidden)
	require.Equal(t, int64(2), status.calls.Load(), "issuance must recheck the authoritative account status")
	keyList := cloudJSONRequest(t, router, http.MethodGet, appKeyManagementPath, session.Raw, uuid.Nil, "", http.StatusOK)
	var afterDenied []repo.AppKeyOut
	require.NoError(t, json.Unmarshal(keyList.Body.Bytes(), &afterDenied))
	require.Len(t, afterDenied, 1, "a denied attempt must not issue a key")

	// Explicit no-expiration and custom expiration are accepted.
	status.allowed.Store(true)
	noExpiry := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Forever","noExpiration":true,"collections":[{"collectionId":%q,"access":"write"}]}`, first),
		http.StatusCreated)
	require.Nil(t, noExpiry.ExpiresAt)
	nullExpiry := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Null expiry","expiresAt":null,"collections":[{"collectionId":%q,"access":"read"}]}`, first),
		http.StatusCreated)
	require.Nil(t, nullExpiry.ExpiresAt)
	customExpiry := clock.Now().Add(48 * time.Hour).Truncate(time.Second)
	explicit := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Timed","expiresAt":%q,"collections":[{"collectionId":%q,"access":"read"}]}`, customExpiry.Format(time.RFC3339), first),
		http.StatusCreated)
	require.NotNil(t, explicit.ExpiresAt)
	require.WithinDuration(t, customExpiry, *explicit.ExpiresAt, time.Second)

	// An unavailable status dependency refuses issuance without creating a key.
	status.mode.Store(1)
	createAppKey(t, router, session.Raw, goodBody, http.StatusServiceUnavailable)
	keyList = cloudJSONRequest(t, router, http.MethodGet, appKeyManagementPath, session.Raw, uuid.Nil, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(keyList.Body.Bytes(), &afterDenied))
	require.Len(t, afterDenied, 4)
}

func TestCloudAppKeyAccountDenialAndOutageKeepKey(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantCommercialRight(t, a, subject, 1, 5, true)
	collection := createHostedCollectionHTTP(t, router, session.Raw, "Household", http.StatusCreated)

	clock := newTestClock()
	status := newAppKeyStatus(t, a, clock, 60*time.Second)
	key := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Key","collections":[{"collectionId":%q,"access":"read"}]}`, collection), http.StatusCreated)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusOK)

	// Confirmed denial closes working access, keeps the key, and is not hidden
	// by the previous positive lease.
	status.allowed.Store(false)
	clock.Advance(61 * time.Second)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusForbidden)
	list := cloudJSONRequest(t, router, http.MethodGet, appKeyManagementPath, session.Raw, uuid.Nil, "", http.StatusOK)
	require.Contains(t, list.Body.String(), key.ID.String(), "denial must not revoke the key")
	require.Equal(t, int64(2), status.calls.Load())

	// After unblock, a fresh positive status restores the same key.
	status.allowed.Store(true)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusOK)
	require.Equal(t, int64(3), status.calls.Load(), "a confirmed denial leaves no stale positive answer")

	// Dependency outage after the lease closes access without revoking the key.
	status.mode.Store(1)
	clock.Advance(61 * time.Second)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusServiceUnavailable)
	list = cloudJSONRequest(t, router, http.MethodGet, appKeyManagementPath, session.Raw, uuid.Nil, "", http.StatusOK)
	require.Contains(t, list.Body.String(), key.ID.String())
	status.mode.Store(0)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusOK)
}

func TestCloudAppKeyExpiryLogoutAndMembershipChanges(t *testing.T) {
	f := newCloudMembershipFixture(t)
	owner := f.app.repos
	collection := createHostedCollectionHTTP(t, f.router, f.existing, "Shared", http.StatusCreated)
	second := createHostedCollectionHTTP(t, f.router, f.existing, "Other", http.StatusCreated)

	clock := newTestClock()
	status := newAppKeyStatus(t, f.app, clock, time.Minute)
	guest, guestSubject := newHostedProfile(t, f.app)
	require.NotEmpty(t, guestSubject)
	for _, id := range []uuid.UUID{collection, second} {
		_, err := f.app.db.UserGroup.Create().SetUserID(guest.ID).SetGroupID(id).SetRole(usergroup.RoleUser).Save(context.Background())
		require.NoError(t, err)
	}
	guestToken := loginHosted(t, f.app, guest)
	key := createAppKey(t, f.router, guestToken,
		fmt.Sprintf(`{"name":"Guest key","collections":[{"collectionId":%q,"access":"read"},{"collectionId":%q,"access":"read"}]}`,
			collection, second), http.StatusCreated)
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusOK)
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", key.Token, second, "", http.StatusOK)

	// Losing membership closes only that collection immediately; the other
	// collection and the key remain usable.
	_, err := f.app.db.UserGroup.Delete().
		Where(usergroup.UserID(guest.ID), usergroup.GroupID(collection)).Exec(context.Background())
	require.NoError(t, err)
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusForbidden)
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", key.Token, second, "", http.StatusOK)

	// Inviting the same user back restores the existing key permission in the
	// new membership incarnation.
	_, err = f.app.db.UserGroup.Create().SetUserID(guest.ID).SetGroupID(collection).SetRole(usergroup.RoleUser).Save(context.Background())
	require.NoError(t, err)
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusOK)

	// Browser logout and logout-all do not revoke the App key.
	cloudJSONRequest(t, f.router, http.MethodPost, "/api/v1/users/logout", guestToken, uuid.Nil, "", http.StatusNoContent)
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusOK)
	guestToken = loginHosted(t, f.app, guest)
	cloudJSONRequest(t, f.router, http.MethodPost, "/api/v1/users/logout/all", guestToken, uuid.Nil, "", http.StatusNoContent)
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusOK)

	// Provider-wide session revocation closes browser sessions but is not a
	// revocation of the App key.
	_, err = f.app.services.HostedSessions.RevokeBySubject(context.Background(), testCloudIssuer, guestSubject,
		time.Now().Add(time.Second), "provider_global_logout")
	require.NoError(t, err)
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusOK)

	// Expiry is irreversible and an expired key does not initiate an IdP check.
	expiring := createAppKey(t, f.router, loginHosted(t, f.app, guest),
		fmt.Sprintf(`{"name":"Expiring","expiresAt":%q,"collections":[{"collectionId":%q,"access":"read"}]}`,
			clock.Now().Add(time.Hour).Format(time.RFC3339), collection), http.StatusCreated)
	callsBefore := status.calls.Load()
	clock.Advance(2 * time.Hour)
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", expiring.Token, collection, "", http.StatusUnauthorized)
	require.Equal(t, callsBefore, status.calls.Load(), "an expired key must not initiate an IdP check")

	// A deleted profile and a new subject with the same email cannot use old keys.
	guestProfile, err := owner.Users.GetOneID(context.Background(), guest.ID)
	require.NoError(t, err)
	require.NoError(t, owner.Users.Delete(context.Background(), guest.ID))
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusUnauthorized)
	replacement, err := owner.Users.CreateHostedProfile(context.Background(), "Replacement", guestProfile.Email, testCloudIssuer, uuid.NewString())
	require.NoError(t, err)
	require.NotEqual(t, guest.ID, replacement.ID)
	cloudJSONRequest(t, f.router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusUnauthorized)
}

func TestCloudAppKeyConsentGateAllowsOnlyInteractiveRevoke(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantCommercialRight(t, a, subject, 1, 5, true)
	collection := createHostedCollectionHTTP(t, router, session.Raw, "Household", http.StatusCreated)
	clock := newTestClock()
	newAppKeyStatus(t, a, clock, time.Minute)
	key := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Key","collections":[{"collectionId":%q,"access":"read"}]}`, collection), http.StatusCreated)

	server := consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`)
	consentGateFor(t, a, server.URL)

	// Issuance, listing and working routes keep the consent gate.
	for _, route := range []struct {
		method, path, token string
		tenant              uuid.UUID
	}{
		{http.MethodGet, appKeyManagementPath, session.Raw, uuid.Nil},
		{http.MethodPost, appKeyManagementPath, session.Raw, uuid.Nil},
		{http.MethodGet, entities, key.Token, collection},
	} {
		response := cloudJSONRequest(t, router, route.method, route.path, route.token, route.tenant,
			fmt.Sprintf(`{"name":"Blocked","collections":[{"collectionId":%q,"access":"read"}]}`, collection),
			http.StatusForbidden)
		_, code, _ := consentRefusal(t, response)
		assert.Equal(t, personalDataConsentRequiredCode, code)
	}

	// The narrow exception lets an interactive session revoke a known key.
	cloudJSONRequest(t, router, http.MethodDelete, "/api/v1/users/self/app-keys/"+key.ID.String(), session.Raw, uuid.Nil, "", http.StatusNoContent)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusUnauthorized)
}

func TestCloudAppKeyRestoreDeletesKeys(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	now := time.Now()
	body := snapshotBody(testCloudInstanceID, subject, 1, 5, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	collection := createHostedCollectionHTTP(t, router, session.Raw, "Restore", http.StatusCreated)
	clock := newTestClock()
	status := newAppKeyStatus(t, a, clock, time.Minute)
	key := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Key","collections":[{"collectionId":%q,"access":"read"}]}`, collection), http.StatusCreated)
	legacy, err := a.repos.APIKeys.Create(ctx, profile.ID, "self-hosted key", []byte("legacy-api-key-hash"), nil)
	require.NoError(t, err)

	callsBefore := status.calls.Load()
	require.NoError(t, a.services.Restore.Start(ctx, "daily-app-key", now.Add(-24*time.Hour)))
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self", key.Token, uuid.Nil, "", http.StatusUnauthorized)
	require.Equal(t, callsBefore, status.calls.Load(), "a deleted restored key must not initiate an IdP check")
	remaining, err := a.repos.APIKeys.GetByUser(ctx, profile.ID)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	require.Equal(t, legacy.ID, remaining[0].ID, "self-hosted API keys keep their existing restore rules")
}
