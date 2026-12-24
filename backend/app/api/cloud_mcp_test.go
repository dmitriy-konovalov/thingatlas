package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

type mcpCollectionResult struct {
	CollectionID    uuid.UUID `json:"collectionId"`
	Name            string    `json:"name"`
	GrantedAccess   string    `json:"grantedAccess"`
	EffectiveAccess string    `json:"effectiveAccess"`
}

func newMCPInternalForTest(a *app, public *chi.Mux) http.Handler {
	return a.mcpInternalRouter(public, errchain.New(mid.Errors(zerolog.Nop())))
}

func recordMCPCommercialSnapshot(
	t *testing.T,
	a *app,
	subject string,
	revision int64,
	owned, personal repo.CommercialScopeOutcome,
	features []string,
	issuedAt, expiresAt, receivedAt time.Time,
) {
	t.Helper()
	_, _, err := a.repos.Commercial.RecordCommercialSnapshot(context.Background(), repo.CommercialSnapshot{
		InstanceID:           testCloudInstanceID,
		Issuer:               testCloudIssuer,
		Subject:              subject,
		Version:              1,
		Revision:             revision,
		IssuedAt:             issuedAt,
		ExpiresAt:            expiresAt,
		ReceivedAt:           receivedAt,
		OwnedStatus:          owned,
		PersonalStatus:       personal,
		PersonalFeatures:     features,
		CollectionSlots:      10,
		ItemsLimit:           1000,
		AttachmentBytesLimit: 1 << 30,
		CanonicalContent:     fmt.Sprintf("mcp-test|%s|%d|%s|%s|%d|%s|%s|%s", subject, revision, owned, personal, len(features), strings.Join(features, ","), issuedAt.UTC().Format(time.RFC3339Nano), expiresAt.UTC().Format(time.RFC3339Nano)),
	})
	require.NoError(t, err)
}

func grantMCPRights(t *testing.T, a *app, subject string, revision int64) {
	t.Helper()
	now := time.Now().UTC()
	recordMCPCommercialSnapshot(t, a, subject, revision,
		repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
		now.Add(-time.Minute), now.Add(time.Hour), now)
}

func mcpTestRequest(
	t *testing.T,
	handler http.Handler,
	method, path, token string,
	tenant uuid.UUID,
	channelToken, body string,
	status int,
) *httptest.ResponseRecorder {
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
	if channelToken != "" {
		r.Header.Set("X-ThingAtlas-MCP-Channel-Token", channelToken)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	require.Equal(t, status, w.Code, "%s %s: %s", method, path, w.Body.String())
	return w
}

func responseCode(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body.Code
}

func mcpCollectionsFromResponse(t *testing.T, response *httptest.ResponseRecorder) []mcpCollectionResult {
	t.Helper()
	var body struct {
		Collections []mcpCollectionResult `json:"collections"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body.Collections
}

// TestCloudMCPDiscoveryAdmission covers the separate discovery check, the
// trusted channel boundary, existing keys gaining or lacking the personal mcp
// grant, and key-level refusals.
func TestCloudMCPDiscoveryAdmission(t *testing.T) {
	a, public, session := newCloudTestApp(t)
	internal := newMCPInternalForTest(a, public)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	now := time.Now().UTC()
	recordMCPCommercialSnapshot(t, a, subject, 1,
		repo.CommercialEnabled, repo.CommercialDisabled, []string{"mcp"},
		now.Add(-time.Minute), now.Add(time.Hour), now)
	collection := createHostedCollectionHTTP(t, public, session.Raw, "MCP household", http.StatusCreated)

	clock := newTestClock()
	status := newAppKeyStatus(t, a, clock, time.Minute)
	key := createAppKey(t, public, session.Raw,
		fmt.Sprintf(`{"name":"MCP key","collections":[{"collectionId":%q,"access":"read"}]}`, collection),
		http.StatusCreated)

	// The same issued key keeps its public REST behavior without mcp.
	cloudJSONRequest(t, public, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusOK)
	cloudJSONRequest(t, public, http.MethodPost, "/api/v1/entities", key.Token, collection, `{"name":"public"}`, http.StatusForbidden)
	publicWithHeader := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/entities", nil)
	publicWithHeader.Header.Set("Authorization", "Bearer "+key.Token)
	publicWithHeader.Header.Set("X-Tenant", collection.String())
	publicWithHeader.Header.Set("X-ThingAtlas-MCP-Channel-Token", testCloudMCPChannelToken)
	publicResponse := httptest.NewRecorder()
	public.ServeHTTP(publicResponse, publicWithHeader)
	require.Equal(t, http.StatusOK, publicResponse.Code, publicResponse.Body.String())

	// MCP refuses the same key until the personal grant contains mcp.
	refused := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
		key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusForbidden)
	require.Equal(t, "mcp_not_enabled", responseCode(t, refused))
	refusedWorking := mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities",
		key.Token, collection, testCloudMCPChannelToken, "", http.StatusForbidden)
	require.Equal(t, "mcp_not_enabled", responseCode(t, refusedWorking))

	// The channel is trusted only through a valid channel credential.
	for _, channel := range []string{"", "wrong-channel-token"} {
		channelResponse := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			key.Token, uuid.Nil, channel, "", http.StatusUnauthorized)
		require.Equal(t, "invalid_mcp_channel", responseCode(t, channelResponse))
	}

	// The public listener does not expose internal MCP paths at all.
	mcpTestRequest(t, public, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
		key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNotFound)
	mcpTestRequest(t, public, http.MethodPost, "/api/internal/mcp/v1/collections",
		key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNotFound)

	// Enabling mcp for the already issued key admits discovery and working calls.
	grantMCPRights(t, a, subject, 2)
	mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
		key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNoContent)
	mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
		key.Token, uuid.Nil, testCloudMCPChannelToken, `{"method":"tools/list"}`, http.StatusNoContent)
	mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities",
		key.Token, collection, testCloudMCPChannelToken, "", http.StatusOK)
	mcpTestRequest(t, internal, http.MethodGet, "/api/v1/users/self",
		key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusOK)

	// Collection import stays outside the hosted MCP route allowlist even
	// when the personal mcp capability is granted.
	for _, path := range []string{"/api/v1/group/import", "/api/v1/entities/import"} {
		refusedImport := mcpTestRequest(t, internal, http.MethodPost, path,
			key.Token, collection, testCloudMCPChannelToken, "", http.StatusForbidden)
		require.Equal(t, "app_key_forbidden", responseCode(t, refusedImport))
	}

	// Unknown keys are refused with invalid_app_key.
	unknown := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
		"hbx_app_unknown_secret_token", uuid.Nil, testCloudMCPChannelToken, "", http.StatusUnauthorized)
	require.Equal(t, "invalid_app_key", responseCode(t, unknown))

	// Interactive sessions, cookies and query tokens never authenticate the
	// internal MCP channel; only the App key in Authorization: Bearer does.
	sessionAsBearer := mcpTestRequest(t, internal, http.MethodGet, "/api/v1/users/self",
		session.Raw, uuid.Nil, testCloudMCPChannelToken, "", http.StatusUnauthorized)
	require.Equal(t, "invalid_app_key", responseCode(t, sessionAsBearer))
	cookieRequest := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/users/self", nil)
	cookieRequest.AddCookie(&http.Cookie{Name: "hb.auth.session", Value: session.Raw})
	cookieRequest.Header.Set("X-ThingAtlas-MCP-Channel-Token", testCloudMCPChannelToken)
	cookieResponse := httptest.NewRecorder()
	internal.ServeHTTP(cookieResponse, cookieRequest)
	require.Equal(t, http.StatusUnauthorized, cookieResponse.Code, cookieResponse.Body.String())
	require.Equal(t, "invalid_app_key", responseCode(t, cookieResponse))
	queryRequest := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/users/self?access_token="+session.Raw, nil)
	queryRequest.Header.Set("X-ThingAtlas-MCP-Channel-Token", testCloudMCPChannelToken)
	queryResponse := httptest.NewRecorder()
	internal.ServeHTTP(queryResponse, queryRequest)
	require.Equal(t, http.StatusUnauthorized, queryResponse.Code, queryResponse.Body.String())
	require.Equal(t, "invalid_app_key", responseCode(t, queryResponse))

	// Revoked and expired keys are refused before any account-status call.
	revoked := createAppKey(t, public, session.Raw,
		fmt.Sprintf(`{"name":"Revoked","collections":[{"collectionId":%q,"access":"read"}]}`, collection),
		http.StatusCreated)
	cloudJSONRequest(t, public, http.MethodDelete, "/api/v1/users/self/app-keys/"+revoked.ID.String(), session.Raw, uuid.Nil, "", http.StatusNoContent)
	callsBefore := status.calls.Load()
	revokedResponse := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
		revoked.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusUnauthorized)
	require.Equal(t, "invalid_app_key", responseCode(t, revokedResponse))
	require.Equal(t, callsBefore, status.calls.Load(), "a revoked key must not call the account-status dependency")

	expiring := createAppKey(t, public, session.Raw,
		fmt.Sprintf(`{"name":"Expiring","expiresAt":%q,"collections":[{"collectionId":%q,"access":"read"}]}`,
			clock.Now().Add(time.Hour).Format(time.RFC3339), collection),
		http.StatusCreated)
	callsBefore = status.calls.Load()
	clock.Advance(2 * time.Hour)
	expiredResponse := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
		expiring.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusUnauthorized)
	require.Equal(t, "invalid_app_key", responseCode(t, expiredResponse))
	require.Equal(t, callsBefore, status.calls.Load(), "an expired key must not call the account-status dependency")
}

func TestCloudMCPAdmissionFailures(t *testing.T) {
	t.Run("account status denied and unavailable", func(t *testing.T) {
		a, public, session := newCloudTestApp(t)
		internal := newMCPInternalForTest(a, public)
		profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
		require.NoError(t, err)
		subject := hostedIdentityFor(t, a, profile.ID)
		now := time.Now().UTC()
		recordMCPCommercialSnapshot(t, a, subject, 1,
			repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
			now.Add(-time.Minute), now.Add(time.Hour), now)
		collection := createHostedCollectionHTTP(t, public, session.Raw, "MCP status", http.StatusCreated)
		clock := newTestClock()
		status := newAppKeyStatus(t, a, clock, time.Minute)
		key := createAppKey(t, public, session.Raw,
			fmt.Sprintf(`{"name":"Status","collections":[{"collectionId":%q,"access":"read"}]}`, collection),
			http.StatusCreated)
		mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNoContent)

		status.allowed.Store(false)
		clock.Advance(61 * time.Second)
		denied := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusForbidden)
		require.Equal(t, "app_key_account_denied", responseCode(t, denied))

		status.allowed.Store(true)
		mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNoContent)

		status.mode.Store(1)
		clock.Advance(61 * time.Second)
		unavailable := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusServiceUnavailable)
		require.Equal(t, "app_key_account_unavailable", responseCode(t, unavailable))
		status.mode.Store(0)
		mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNoContent)
	})

	t.Run("repeat consent required and unavailable", func(t *testing.T) {
		a, public, session := newCloudTestApp(t)
		internal := newMCPInternalForTest(a, public)
		profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
		require.NoError(t, err)
		subject := hostedIdentityFor(t, a, profile.ID)
		now := time.Now().UTC()
		recordMCPCommercialSnapshot(t, a, subject, 1,
			repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
			now.Add(-time.Minute), now.Add(time.Hour), now)
		collection := createHostedCollectionHTTP(t, public, session.Raw, "MCP consent", http.StatusCreated)
		clock := newTestClock()
		newAppKeyStatus(t, a, clock, time.Minute)
		key := createAppKey(t, public, session.Raw,
			fmt.Sprintf(`{"name":"Consent","collections":[{"collectionId":%q,"access":"read"}]}`, collection),
			http.StatusCreated)

		consentGateFor(t, a, consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`).URL)
		required := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusForbidden)
		require.Equal(t, personalDataConsentRequiredCode, responseCode(t, required))
		require.Equal(t, testConsentURL, required.Header().Get(personalDataConsentURLHeader))

		consentGateFor(t, a, consentTestServer(t, http.StatusServiceUnavailable, `{"error":"unavailable"}`).URL)
		unavailable := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusServiceUnavailable)
		require.Equal(t, personalDataConsentUnavailableCode, responseCode(t, unavailable))
	})

	t.Run("personal capability states", func(t *testing.T) {
		a, public, session := newCloudTestApp(t)
		internal := newMCPInternalForTest(a, public)
		profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
		require.NoError(t, err)
		subject := hostedIdentityFor(t, a, profile.ID)
		now := time.Now().UTC()
		recordMCPCommercialSnapshot(t, a, subject, 1,
			repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
			now.Add(-time.Minute), now.Add(time.Hour), now)
		collection := createHostedCollectionHTTP(t, public, session.Raw, "MCP capability", http.StatusCreated)
		clock := newTestClock()
		newAppKeyStatus(t, a, clock, time.Minute)
		key := createAppKey(t, public, session.Raw,
			fmt.Sprintf(`{"name":"Capability","collections":[{"collectionId":%q,"access":"read"}]}`, collection),
			http.StatusCreated)
		mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNoContent)

		refuse := func(revision int64) {
			t.Helper()
			response := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
				key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusForbidden)
			require.Equal(t, "mcp_not_enabled", responseCode(t, response), "revision %d", revision)
		}
		recordMCPCommercialSnapshot(t, a, subject, 2,
			repo.CommercialEnabled, repo.CommercialDisabled, []string{"mcp"},
			now.Add(-time.Minute), now.Add(time.Hour), now)
		refuse(2)
		recordMCPCommercialSnapshot(t, a, subject, 3,
			repo.CommercialEnabled, repo.CommercialUnsupported, []string{"mcp"},
			now.Add(-time.Minute), now.Add(time.Hour), now)
		refuse(3)
		recordMCPCommercialSnapshot(t, a, subject, 4,
			repo.CommercialEnabled, repo.CommercialEnabled, []string{"other"},
			now.Add(-time.Minute), now.Add(time.Hour), now)
		refuse(4)
		recordMCPCommercialSnapshot(t, a, subject, 5,
			repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
			now.Add(-2*time.Hour), now.Add(-time.Hour), now)
		refuse(5)
		recordMCPCommercialSnapshot(t, a, subject, 6,
			repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
			now.Add(time.Minute), now.Add(30*time.Minute), now)
		refuse(6)
		recordMCPCommercialSnapshot(t, a, subject, 7,
			repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
			now.Add(-time.Minute), now.Add(time.Hour), now)
		mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNoContent)
	})

	t.Run("pre-restore snapshot and restored key", func(t *testing.T) {
		a, public, session := newCloudTestApp(t)
		internal := newMCPInternalForTest(a, public)
		profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
		require.NoError(t, err)
		subject := hostedIdentityFor(t, a, profile.ID)
		now := time.Now().UTC()
		recordMCPCommercialSnapshot(t, a, subject, 1,
			repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
			now.Add(-2*time.Minute), now.Add(time.Hour), now.Add(-time.Minute))
		collection := createHostedCollectionHTTP(t, public, session.Raw, "MCP pre-restore", http.StatusCreated)
		clock := newTestClock()
		status := newAppKeyStatus(t, a, clock, time.Minute)
		oldKey := createAppKey(t, public, session.Raw,
			fmt.Sprintf(`{"name":"Old","collections":[{"collectionId":%q,"access":"read"}]}`, collection),
			http.StatusCreated)

		require.NoError(t, a.services.Restore.Start(context.Background(), "mcp-pre-restore", now.Add(-time.Hour)))
		callsBefore := status.calls.Load()
		restored := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			oldKey.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusUnauthorized)
		require.Equal(t, "invalid_app_key", responseCode(t, restored))
		require.Equal(t, callsBefore, status.calls.Load())

		// A key issued after the restore still cannot use a snapshot copied
		// from before the restore boundary.
		raw := "hbx_app_post_restore_snapshot_test"
		_, err = a.repos.AppKeys.Create(context.Background(), repo.AppKeyCreate{
			UserID:    profile.ID,
			Issuer:    testCloudIssuer,
			Subject:   subject,
			Name:      "Post restore",
			TokenHash: hasher.HashAPIKey(raw),
			Collections: []repo.AppKeyCollectionCreate{
				{CollectionID: collection, Access: repo.AppKeyAccessRead},
			},
		})
		require.NoError(t, err)
		refused := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
			raw, uuid.Nil, testCloudMCPChannelToken, "", http.StatusForbidden)
		require.Equal(t, "mcp_not_enabled", responseCode(t, refused))
		refusedList := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/collections",
			raw, uuid.Nil, testCloudMCPChannelToken, "", http.StatusForbidden)
		require.Equal(t, "mcp_not_enabled", responseCode(t, refusedList))
	})
}

// TestCloudMCPWorkingCallsProjectionAndIsolation covers collection projection,
// read/write limits, guest access to an active owner collection, membership
// loss and both isolation directions.
func TestCloudMCPWorkingCallsProjectionAndIsolation(t *testing.T) {
	a, public, session := newCloudTestApp(t)
	internal := newMCPInternalForTest(a, public)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantMCPRights(t, a, subject, 1)
	alpha := createHostedCollectionHTTP(t, public, session.Raw, "Alpha", http.StatusCreated)
	beta := createHostedCollectionHTTP(t, public, session.Raw, "Beta", http.StatusCreated)
	hidden := createHostedCollectionHTTP(t, public, session.Raw, "Hidden", http.StatusCreated)
	clock := newTestClock()
	newAppKeyStatus(t, a, clock, time.Minute)
	key := createAppKey(t, public, session.Raw,
		fmt.Sprintf(`{"name":"Mixed","collections":[{"collectionId":%q,"access":"read"},{"collectionId":%q,"access":"write"}]}`, alpha, beta),
		http.StatusCreated)

	// The key can read Alpha and write Beta; Hidden is outside the key.
	mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities", key.Token, alpha, testCloudMCPChannelToken, "", http.StatusOK)
	deniedWriteAlpha := mcpTestRequest(t, internal, http.MethodPost, "/api/v1/entities", key.Token, alpha, testCloudMCPChannelToken, `{"name":"denied"}`, http.StatusForbidden)
	require.Equal(t, "app_key_forbidden", responseCode(t, deniedWriteAlpha))
	deniedHidden := mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities", key.Token, hidden, testCloudMCPChannelToken, "", http.StatusForbidden)
	require.Equal(t, "app_key_forbidden", responseCode(t, deniedHidden))
	mcpTestRequest(t, internal, http.MethodPost, "/api/v1/entities", key.Token, beta, testCloudMCPChannelToken, `{"name":"allowed"}`, http.StatusCreated)

	// Public REST import routes stay closed through the MCP channel even for
	// the owner's write key and a personal mcp grant.
	for _, path := range []string{"/api/v1/group/import", "/api/v1/entities/import"} {
		refusedImport := mcpTestRequest(t, internal, http.MethodPost, path,
			key.Token, beta, testCloudMCPChannelToken, "", http.StatusForbidden)
		require.Equal(t, "app_key_forbidden", responseCode(t, refusedImport))
	}

	// Routes outside the App-key allowlist and the service API stay closed on
	// the private MCP interface.
	outsideAllowlist := mcpTestRequest(t, internal, http.MethodGet, "/api/v1/users/self/settings",
		key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusForbidden)
	require.Equal(t, "app_key_forbidden", responseCode(t, outsideAllowlist))
	mcpTestRequest(t, internal, http.MethodPost, "/api/service/v1/commercial-usage",
		key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNotFound)
	// Interactive-session-only routes are never exposed even with the channel
	// credential alone.
	loginExposed := mcpTestRequest(t, internal, http.MethodPost, "/api/v1/users/login",
		"", uuid.Nil, testCloudMCPChannelToken, `{"username":"a","password":"b"}`, http.StatusForbidden)
	require.Equal(t, "app_key_forbidden", responseCode(t, loginExposed))
	statusExposed := mcpTestRequest(t, internal, http.MethodGet, "/api/v1/status",
		"", uuid.Nil, testCloudMCPChannelToken, "", http.StatusForbidden)
	require.Equal(t, "app_key_forbidden", responseCode(t, statusExposed))

	// Explicit tenant is required and tenant query switching is refused.
	missingTenant := mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities", key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusBadRequest)
	require.Equal(t, "tenant_required", responseCode(t, missingTenant))
	tenantRequest := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/entities?tenant="+alpha.String(), nil)
	tenantRequest.Header.Set("Authorization", "Bearer "+key.Token)
	tenantRequest.Header.Set("X-Tenant", alpha.String())
	tenantRequest.Header.Set("X-ThingAtlas-MCP-Channel-Token", testCloudMCPChannelToken)
	tenantResponse := httptest.NewRecorder()
	internal.ServeHTTP(tenantResponse, tenantRequest)
	require.Equal(t, http.StatusBadRequest, tenantResponse.Code, tenantResponse.Body.String())
	require.Equal(t, "tenant_invalid", responseCode(t, tenantResponse))

	// Account routes work without a collection even when every permitted
	// collection later becomes inaccessible.
	self := mcpTestRequest(t, internal, http.MethodGet, "/api/v1/users/self", key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusOK)
	require.Contains(t, self.Body.String(), `"email"`)

	// The public GET /groups/all contract stays the ordinary Group[] shape.
	publicGroups := cloudJSONRequest(t, public, http.MethodGet, "/api/v1/groups/all", key.Token, uuid.Nil, "", http.StatusOK)
	var groups []repo.Group
	require.NoError(t, json.Unmarshal(publicGroups.Body.Bytes(), &groups))
	require.Len(t, groups, 2)
	require.Contains(t, publicGroups.Body.String(), `"commercialStatus"`)

	// Projection returns only ID, name, granted and effective access, sorted by
	// collectionId, and never exposes Hidden or key internals.
	list := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/collections",
		key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusOK)
	collections := mcpCollectionsFromResponse(t, list)
	require.Len(t, collections, 2)
	byID := map[uuid.UUID]mcpCollectionResult{}
	for _, item := range collections {
		byID[item.CollectionID] = item
	}
	require.Equal(t, "Alpha", byID[alpha].Name)
	require.Equal(t, "read", byID[alpha].GrantedAccess)
	require.Equal(t, "read", byID[alpha].EffectiveAccess)
	require.Equal(t, "Beta", byID[beta].Name)
	require.Equal(t, "write", byID[beta].GrantedAccess)
	require.Equal(t, "write", byID[beta].EffectiveAccess)
	require.NotContains(t, byID, hidden)
	require.NotContains(t, list.Body.String(), hidden.String())
	require.NotContains(t, list.Body.String(), key.ID.String())
	require.NotContains(t, list.Body.String(), key.Token)
	expectedOrder := []uuid.UUID{alpha, beta}
	sort.Slice(expectedOrder, func(i, j int) bool {
		return expectedOrder[i].String() < expectedOrder[j].String()
	})
	require.Equal(t, expectedOrder, []uuid.UUID{collections[0].CollectionID, collections[1].CollectionID},
		"projection must be sorted by collectionId")
	var rawBody struct {
		Collections []map[string]any `json:"collections"`
	}
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &rawBody))
	for _, item := range rawBody.Collections {
		keys := make([]string, 0, len(item))
		for name := range item {
			keys = append(keys, name)
		}
		sort.Strings(keys)
		require.Equal(t, []string{"collectionId", "effectiveAccess", "grantedAccess", "name"}, keys)
	}

	// A guest with their own personal mcp grant works in the owner's active
	// collection, with the key's read access preserved.
	guest, guestSubject := newHostedProfile(t, a)
	guestNow := time.Now().UTC()
	recordMCPCommercialSnapshot(t, a, guestSubject, 1,
		repo.CommercialDisabled, repo.CommercialEnabled, []string{"mcp"},
		guestNow.Add(-time.Minute), guestNow.Add(time.Hour), guestNow)
	_, err = a.db.UserGroup.Create().SetUserID(guest.ID).SetGroupID(alpha).SetRole(usergroup.RoleUser).Save(context.Background())
	require.NoError(t, err)
	guestToken := loginHosted(t, a, guest)
	guestKey := createAppKey(t, public, guestToken,
		fmt.Sprintf(`{"name":"Guest","collections":[{"collectionId":%q,"access":"read"}]}`, alpha),
		http.StatusCreated)
	mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
		guestKey.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNoContent)
	mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities", guestKey.Token, alpha, testCloudMCPChannelToken, "", http.StatusOK)
	guestWrite := mcpTestRequest(t, internal, http.MethodPost, "/api/v1/entities", guestKey.Token, alpha, testCloudMCPChannelToken, `{"name":"denied"}`, http.StatusForbidden)
	require.Equal(t, "app_key_forbidden", responseCode(t, guestWrite))
	mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities", guestKey.Token, beta, testCloudMCPChannelToken, "", http.StatusForbidden)
	guestList := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/collections",
		guestKey.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusOK)
	guestCollections := mcpCollectionsFromResponse(t, guestList)
	require.Len(t, guestCollections, 1)
	require.Equal(t, alpha, guestCollections[0].CollectionID)
	require.Equal(t, "Alpha", guestCollections[0].Name)

	// Membership loss removes the collection from the list and closes the call.
	_, err = a.db.UserGroup.Delete().Where(usergroup.UserID(guest.ID), usergroup.GroupID(alpha)).Exec(context.Background())
	require.NoError(t, err)
	mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities", guestKey.Token, alpha, testCloudMCPChannelToken, "", http.StatusForbidden)
	emptyList := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/collections",
		guestKey.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusOK)
	require.JSONEq(t, `{"collections":[]}`, emptyList.Body.String())
	mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/discovery-check",
		guestKey.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusNoContent)

	// Isolation holds in both directions between two owners.
	other, otherSubject := newHostedProfile(t, a)
	grantMCPRights(t, a, otherSubject, 1)
	otherToken := loginHosted(t, a, other)
	otherCollection := createHostedCollectionHTTP(t, public, otherToken, "Other", http.StatusCreated)
	otherKey := createAppKey(t, public, otherToken,
		fmt.Sprintf(`{"name":"Other","collections":[{"collectionId":%q,"access":"write"}]}`, otherCollection),
		http.StatusCreated)
	mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities", key.Token, otherCollection, testCloudMCPChannelToken, "", http.StatusForbidden)
	mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities", otherKey.Token, alpha, testCloudMCPChannelToken, "", http.StatusForbidden)
	mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities", otherKey.Token, otherCollection, testCloudMCPChannelToken, "", http.StatusOK)
}

// TestCloudMCPRestoreWriteGateProjectsReadAndRefusesWrites covers the restore
// gate: granted write stays write, effective access becomes read, mutating
// calls including export enqueue fail with restore_writes_closed, and
// reconciliation restores write access without reissuing the key.
func TestCloudMCPRestoreWriteGateProjectsReadAndRefusesWrites(t *testing.T) {
	a, public, session := newCloudTestApp(t)
	internal := newMCPInternalForTest(a, public)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantMCPRights(t, a, subject, 1)
	alpha := createHostedCollectionHTTP(t, public, session.Raw, "Restore read", http.StatusCreated)
	beta := createHostedCollectionHTTP(t, public, session.Raw, "Restore write", http.StatusCreated)
	clock := newTestClock()
	newAppKeyStatus(t, a, clock, time.Minute)

	require.NoError(t, a.services.Restore.Start(ctx, "mcp-restore-gate", time.Now().UTC().Add(-time.Hour)))
	// Redeliver the snapshot after the restore boundary; the producer may
	// refresh receivedAt only for a current revision.
	now := time.Now().UTC()
	recordMCPCommercialSnapshot(t, a, subject, 2,
		repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
		now.Add(-time.Minute), now.Add(time.Hour), now.Add(time.Second))
	restoredProfile, err := a.repos.Users.GetOneID(ctx, profile.ID)
	require.NoError(t, err)
	restoredSession := loginHosted(t, a, restoredProfile)
	key := createAppKey(t, public, restoredSession,
		fmt.Sprintf(`{"name":"After restore","collections":[{"collectionId":%q,"access":"read"},{"collectionId":%q,"access":"write"}]}`, alpha, beta),
		http.StatusCreated)

	closedList := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/collections",
		key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusOK)
	closed := mcpCollectionsFromResponse(t, closedList)
	require.Len(t, closed, 2)
	byID := map[uuid.UUID]mcpCollectionResult{}
	for _, item := range closed {
		byID[item.CollectionID] = item
	}
	require.Equal(t, "write", byID[beta].GrantedAccess)
	require.Equal(t, "read", byID[beta].EffectiveAccess)
	require.Equal(t, "read", byID[alpha].EffectiveAccess)

	// Reads stay open; writes and export enqueue (read but mutating) close.
	mcpTestRequest(t, internal, http.MethodGet, "/api/v1/entities", key.Token, beta, testCloudMCPChannelToken, "", http.StatusOK)
	blockedWrite := mcpTestRequest(t, internal, http.MethodPost, "/api/v1/entities", key.Token, beta, testCloudMCPChannelToken, `{"name":"blocked"}`, http.StatusServiceUnavailable)
	require.Equal(t, "restore_writes_closed", responseCode(t, blockedWrite))
	blockedExport := mcpTestRequest(t, internal, http.MethodPost, "/api/v1/group/exports", key.Token, beta, testCloudMCPChannelToken, "", http.StatusServiceUnavailable)
	require.Equal(t, "restore_writes_closed", responseCode(t, blockedExport))

	_, err = a.services.Restore.Reconcile(ctx, "mcp-restore-gate")
	require.NoError(t, err)
	reopenedList := mcpTestRequest(t, internal, http.MethodPost, "/api/internal/mcp/v1/collections",
		key.Token, uuid.Nil, testCloudMCPChannelToken, "", http.StatusOK)
	reopened := mcpCollectionsFromResponse(t, reopenedList)
	for _, item := range reopened {
		if item.CollectionID == beta {
			require.Equal(t, "write", item.GrantedAccess)
			require.Equal(t, "write", item.EffectiveAccess)
		}
	}
	mcpTestRequest(t, internal, http.MethodPost, "/api/v1/entities", key.Token, beta, testCloudMCPChannelToken, `{"name":"allowed"}`, http.StatusCreated)
}
