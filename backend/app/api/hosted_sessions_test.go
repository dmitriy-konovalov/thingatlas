package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "github.com/sysadminsmedia/homebox/backend/app/api/handlers/v1"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Now()}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *testClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

func (h *hostedOIDCTestApp) useClock(t *testing.T) *testClock {
	t.Helper()
	clock := newTestClock()
	h.services.HostedSessions.Now = clock.Now
	return clock
}

func (h *hostedOIDCTestApp) loginBrowser(t *testing.T, sid string) string {
	t.Helper()
	h.provider.setNextSID(sid)
	response := h.login(t, nil)
	require.Equal(t, http.StatusFound, response.Code, response.Body.String())
	require.Equal(t, "/home", response.Header().Get("Location"))
	return authTokenFrom(response)
}

// newExpiringAccessTokenSession starts a hosted session whose access token and
// lease expire 60 seconds after sign-in, while renewals stay valid much longer.
// The first protected request establishes the initial lease.
func newExpiringAccessTokenSession(t *testing.T) (*hostedOIDCTestApp, *testClock, string) {
	t.Helper()
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.services.HostedSessions.SetLease(300 * time.Second)
	h.provider.setAccessTokenExpiries(60, 3600)
	token := h.loginBrowser(t, browserA)
	require.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
	return h, clock, token
}

func (h *hostedOIDCTestApp) logout(token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, hostedTestOrigin+"/api/v1/users/logout", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	return h.serve(request)
}

func (h *hostedOIDCTestApp) refresh(token string) *httptest.ResponseRecorder {
	return h.authorized(http.MethodGet, "/api/v1/users/refresh", token)
}

func (h *hostedOIDCTestApp) postBackchannel(t *testing.T, raw string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"logout_token": {raw}}
	request := httptest.NewRequest(http.MethodPost, hostedTestOrigin+"/api/v1/users/login/oidc/backchannel-logout", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return h.serve(request)
}

func (h *hostedOIDCTestApp) sessionsFor(t *testing.T, subject string) []repo.HostedSessionOut {
	t.Helper()
	sessions, err := h.repos.HostedSessions.ListBySubject(context.Background(), h.provider.issuer, subject)
	require.NoError(t, err)
	return sessions
}

func (h *hostedOIDCTestApp) waitForEndSession(t *testing.T, endSessionURL string) {
	t.Helper()
	require.NotEmpty(t, endSessionURL)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Get(endSessionURL)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	require.Equal(t, http.StatusFound, response.StatusCode)
}

func TestHostedLogoutReturnsConfiguredPostLogoutRedirect(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	h.conf.OIDC.PostLogoutRedirectURL = "https://landing.example.test/"

	token := h.loginBrowser(t, browserA)
	response := h.logout(token)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		EndSessionURL string `json:"endSessionUrl"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))

	parsed, err := url.Parse(body.EndSessionURL)
	require.NoError(t, err)
	assert.Equal(t, "https://landing.example.test/", parsed.Query().Get("post_logout_redirect_uri"))
}

func TestHostedLogoutEndsOnlyBrowserA(t *testing.T) {
	h := newHostedOIDCTestApp(t)

	tokenA := h.loginBrowser(t, browserA)
	tokenB := h.loginBrowser(t, browserB)

	h.self(t, tokenA)
	h.self(t, tokenB)

	response := h.logout(tokenA)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		EndSessionURL string `json:"endSessionUrl"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.NotEmpty(t, body.EndSessionURL, "hosted logout must hand the browser an RP-initiated logout address")

	// Local sign-out is immediate, before the provider is contacted.
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", tokenA).Code)

	h.waitForEndSession(t, body.EndSessionURL)

	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", tokenA).Code)
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", tokenB).Code)
	assert.Equal(t, http.StatusOK, h.refresh(tokenB).Code, "browser B refresh must keep working")

	introspections, delivered, _ := h.provider.stats()
	assert.Positive(t, introspections)
	assert.Positive(t, delivered, "the provider must have delivered the sid-scoped logout token")
}

func TestHostedLogoutUsesOnlyCurrentSID(t *testing.T) {
	h := newHostedOIDCTestApp(t)

	tokenA := h.loginBrowser(t, browserA)
	tokenB := h.loginBrowser(t, browserB)

	sidA := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sidA, 2)

	// A logout notification for browser A must not end browser B even when
	// both sessions belong to the same subject.
	raw := h.provider.logoutToken(map[string]interface{}{
		"sub": "hosted-user-1",
		"sid": browserA,
	})
	response := h.postBackchannel(t, raw)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", tokenA).Code)
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", tokenB).Code)

	// Duplicate jti delivery is safe and changes nothing.
	duplicate := h.postBackchannel(t, raw)
	require.Equal(t, http.StatusOK, duplicate.Code, duplicate.Body.String())
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", tokenB).Code)

	refreshedB, _ := h.refreshWithAttachment(t, tokenB)
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", refreshedB).Code)
}

func TestHostedBackchannelRejectsInvalidTokens(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	token := h.loginBrowser(t, browserA)
	require.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

	cases := map[string]string{
		"missing event": h.provider.logoutToken(map[string]interface{}{
			"sid":    browserA,
			"events": nil,
		}),
		"missing jti": h.provider.logoutToken(map[string]interface{}{
			"sid": browserA,
			"jti": nil,
		}),
		"nonce": h.provider.logoutToken(map[string]interface{}{
			"sid":   browserA,
			"nonce": "unexpected",
		}),
		"no sid or sub": h.provider.logoutToken(map[string]interface{}{
			"sid": nil,
			"sub": nil,
		}),
	}
	badSignature := h.provider.logoutToken(map[string]interface{}{"sid": browserA}) + "x"
	cases["bad signature"] = badSignature

	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			response := h.postBackchannel(t, raw)
			assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
			assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code,
				"a rejected notification must not change the session")
		})
	}

	wrongAudience := h.provider.signIDToken(map[string]interface{}{
		"iss":    h.provider.issuer,
		"aud":    "another-client",
		"iat":    time.Now().Unix(),
		"exp":    time.Now().Add(time.Minute).Unix(),
		"jti":    uuid.NewString(),
		"sid":    browserA,
		"events": map[string]interface{}{"http://schemas.openid.net/event/backchannel-logout": map[string]interface{}{}},
	})
	response := h.postBackchannel(t, wrongAudience)
	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
}

func TestHostedSubjectLogoutDoesNotEndNewerSession(t *testing.T) {
	h := newHostedOIDCTestApp(t)

	oldToken := h.loginBrowser(t, browserA)
	oldSessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, oldSessions, 1)
	oldCreated := oldSessions[0].CreatedAt

	// Create a newer session in a later second so a notification can be
	// ordered between them.
	time.Sleep(1100 * time.Millisecond)
	newToken := h.loginBrowser(t, "browser-a2")
	newSessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, newSessions, 2)

	// The notification arrives late, after both sign-ins, but its iat is after
	// the old session and before the new one. Only the old session ends.
	h.provider.setDelivery(false)
	raw := h.provider.logoutToken(map[string]interface{}{
		"sub": "hosted-user-1",
		"iat": oldCreated.Unix() + 1,
	})
	response := h.postBackchannel(t, raw)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", oldToken).Code)
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", newToken).Code,
		"a late notification must not end a newer session")

	// A second notification issued after both sessions ends the newer one too.
	after := time.Now().Add(2 * time.Second).Unix()
	raw = h.provider.logoutToken(map[string]interface{}{
		"sub": "hosted-user-1",
		"iat": after,
	})
	response = h.postBackchannel(t, raw)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", newToken).Code)
}

func TestHostedLeaseHonorsThreeHundredSecondBoundary(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.services.HostedSessions.SetLease(300 * time.Second)

	token := h.loginBrowser(t, browserA)
	require.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
	introspections, _, _ := h.provider.stats()
	require.Equal(t, 1, introspections, "the first protected request must establish an authoritative lease")

	// The provider revokes the session without delivering a notification.
	h.provider.revokeSubject("hosted-user-1")
	h.provider.setDelivery(false)

	clock.Advance(299 * time.Second)
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code,
		"the lease is still valid just before its deadline")
	introspections, _, _ = h.provider.stats()
	assert.Equal(t, 1, introspections, "a valid lease must not be rechecked on every request")

	clock.Advance(2 * time.Second)
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code,
		"access must stop no later than 300 seconds after the last check")
	introspections, _, _ = h.provider.stats()
	assert.Equal(t, 2, introspections)
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

	// A fresh sign-in works, but the old session stays invalid.
	newToken := h.loginBrowser(t, "browser-a-new")
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", newToken).Code)
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
}

func TestHostedLeaseDeniesDuringIntrospectionOutage(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.services.HostedSessions.SetLease(10 * time.Second)

	token := h.loginBrowser(t, browserA)
	require.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

	h.provider.setIntrospectionDown(true)
	clock.Advance(11 * time.Second)
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code,
		"an unverified lease must not be extended while the outage lasts")

	// Once the provider answers again, a negative result ends the session.
	h.provider.revokeSubject("hosted-user-1")
	h.provider.setIntrospectionDown(false)
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

	sessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sessions, 1)
	require.NotNil(t, sessions[0].RevokedAt)
}

// TestHostedSessionRefreshesExpiredAccessToken covers the regression where an
// expired access token revoked a session that the provider would still renew.
func TestHostedSessionRefreshesExpiredAccessToken(t *testing.T) {
	h, clock, token := newExpiringAccessTokenSession(t)

	sessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sessions, 1)
	initialAccess := sessions[0].AccessToken
	require.NotEmpty(t, initialAccess)

	// The lease and the access token expire together; the provider session
	// itself stays alive and can renew the credentials.
	clock.Advance(61 * time.Second)

	response := h.authorized(http.MethodGet, "/api/v1/users/self", token)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	updated := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, updated, 1)
	assert.Nil(t, updated[0].RevokedAt, "a successful refresh must keep the local session")
	assert.NotEqual(t, initialAccess, updated[0].AccessToken, "the expired access token must be replaced")
	assert.True(t, updated[0].AccessExpiresAt.After(clock.Now()), "the refreshed access token must be usable")
	assert.Equal(t, 1, h.provider.introspectionCountFor(updated[0].AccessToken),
		"the refreshed access token must be verified by introspection")
}

func TestHostedSessionRefreshRejectionEndsSession(t *testing.T) {
	h, clock, token := newExpiringAccessTokenSession(t)

	h.provider.revokeRefreshTokens(browserA)
	clock.Advance(61 * time.Second)

	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

	sessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sessions, 1)
	require.NotNil(t, sessions[0].RevokedAt)
	assert.Equal(t, "refresh_rejected", sessions[0].RevokedReason)
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code,
		"a refused refresh must keep the session closed")
}

func TestHostedSessionRefreshOutageDeniesWithoutRevoking(t *testing.T) {
	h, clock, token := newExpiringAccessTokenSession(t)

	sessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sessions, 1)
	leaseBefore := sessions[0].LeaseUntil
	checkedBefore := sessions[0].LeaseCheckedAt

	h.provider.setTokenEndpointDown(true)
	clock.Advance(61 * time.Second)

	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code,
		"an unavailable refresh must keep denying access")
	sessions = h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sessions, 1)
	assert.Nil(t, sessions[0].RevokedAt, "a provider outage is not a definitive refusal")
	assert.Equal(t, leaseBefore, sessions[0].LeaseUntil, "an unavailable refresh must not extend the lease")
	assert.Equal(t, checkedBefore, sessions[0].LeaseCheckedAt, "an unavailable refresh must not record a check")

	// When the provider answers again, the same local session recovers.
	h.provider.setTokenEndpointDown(false)
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
}

func TestHostedSessionRefreshKeepsIDTokenForLogout(t *testing.T) {
	h, clock, token := newExpiringAccessTokenSession(t)

	sessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sessions, 1)
	initialIDToken := sessions[0].IDToken
	require.NotEmpty(t, initialIDToken)

	h.provider.setRefreshOmitsIDToken(true)
	clock.Advance(61 * time.Second)
	require.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

	updated := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, updated, 1)
	assert.Equal(t, initialIDToken, updated[0].IDToken,
		"a refresh without an id_token must keep the logout hint")

	response := h.logout(token)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		EndSessionURL string `json:"endSessionUrl"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.Contains(t, body.EndSessionURL, "id_token_hint=")
}

func TestHostedGlobalRevokeAndBlockAreDistinct(t *testing.T) {
	t.Run("global revoke allows a new sign-in", func(t *testing.T) {
		h := newHostedOIDCTestApp(t)
		clock := h.useClock(t)
		h.services.HostedSessions.SetLease(10 * time.Second)

		token := h.loginBrowser(t, browserA)
		require.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

		h.provider.revokeSubject("hosted-user-1")
		h.provider.setDelivery(false)
		clock.Advance(11 * time.Second)
		assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

		newToken := h.loginBrowser(t, "browser-a-new")
		assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", newToken).Code)
		assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
	})

	t.Run("block denies sign-in until unblock", func(t *testing.T) {
		h := newHostedOIDCTestApp(t)
		clock := h.useClock(t)
		h.services.HostedSessions.SetLease(10 * time.Second)

		token := h.loginBrowser(t, browserA)
		require.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

		h.provider.setBlocked("hosted-user-1", true)
		h.provider.revokeSubject("hosted-user-1")
		h.provider.setDelivery(false)
		clock.Advance(11 * time.Second)
		assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

		blocked := h.loginBrowserExpectFailure(t, "blocked")
		assert.Contains(t, blocked, "oidc_error=oidc_auth_failed")

		h.provider.setBlocked("hosted-user-1", false)
		newToken := h.loginBrowser(t, "browser-a-new")
		assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", newToken).Code)
		assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
	})
}

func (h *hostedOIDCTestApp) loginBrowserExpectFailure(t *testing.T, sid string) string {
	t.Helper()
	h.provider.setNextSID(sid)
	response := h.login(t, nil)
	require.Equal(t, http.StatusFound, response.Code, response.Body.String())
	return response.Header().Get("Location")
}

func TestHostedRevocationCoversRefreshAndAttachments(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.services.HostedSessions.SetLease(10 * time.Second)

	token := h.loginBrowser(t, browserA)
	refreshed, attachmentToken := h.refreshWithAttachment(t, token)
	require.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", refreshed).Code)

	// The attachment token is a derived credential of the same session; a
	// direct attachment route must stop at authentication after revocation.
	attachmentPath := "/api/v1/entities/" + uuid.NewString() + "/attachments/" + uuid.NewString() + "?access_token=" + url.QueryEscape(attachmentToken)

	h.provider.revokeSubject("hosted-user-1")
	h.provider.setDelivery(false)
	clock.Advance(11 * time.Second)

	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", refreshed).Code)
	assert.Equal(t, http.StatusUnauthorized, h.refresh(refreshed).Code)
	assert.Equal(t, http.StatusUnauthorized, h.serve(httptest.NewRequest(http.MethodGet, hostedTestOrigin+attachmentPath, nil)).Code)
}

func (h *hostedOIDCTestApp) refreshWithAttachment(t *testing.T, token string) (string, string) {
	t.Helper()
	response := h.refresh(token)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		Raw             string `json:"raw"`
		AttachmentToken string `json:"attachmentToken"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.NotEmpty(t, body.AttachmentToken)
	require.NotEmpty(t, body.Raw)
	return body.Raw, body.AttachmentToken
}

func TestHostedRevocationCoversOpenStream(t *testing.T) {
	// Set the recheck interval before any stream goroutine exists. The value
	// stays short for the rest of this package's tests; no other test opens a
	// stream, and restoring it would race with a detached ticker goroutine.
	v1.HostedStreamInterval = 50 * time.Millisecond

	h := newHostedOIDCTestApp(t)
	token := h.loginBrowser(t, browserA)
	users := h.profilesForSubject(t, "hosted-user-1")
	require.Len(t, users, 1)
	provisionStreamCollection(t, h, users[0].ID)

	sessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sessions, 1)
	sessionID := sessions[0].ID

	server := httptest.NewServer(h.streamRouter(t))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/v1/ws/events?access_token=" + url.QueryEscape(token)
	conn := dialTestWebSocket(t, wsURL)
	t.Cleanup(func() { _ = conn.Close() })

	// Wait for a first frame so the connection is subscribed before revoking.
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err := conn.ReadMessage()
	require.NoError(t, err, "the stream must deliver a frame before revocation")
	require.NoError(t, h.services.HostedSessions.Revoke(context.Background(), sessionID, "test_revoke"))

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, _, err := conn.ReadMessage()
		if err != nil {
			return
		}
	}
}

func provisionStreamCollection(t *testing.T, h *hostedOIDCTestApp, userID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	// The stream test needs an ordinary collection for tenant selection only.
	// It deliberately avoids the hosted-collection and commercial-snapshot
	// paths: this test exercises session revocation on an open stream.
	group, err := h.repos.Groups.GroupCreate(ctx, "Stream test collection", userID)
	require.NoError(t, err)
	require.NoError(t, h.repos.Users.UpdateDefaultGroup(ctx, userID, group.ID))
}

func dialTestWebSocket(t *testing.T, rawURL string) *websocket.Conn {
	t.Helper()
	dialer := websocket.Dialer{Subprotocols: []string{"hb-auth"}}
	conn, response, err := dialer.Dial(rawURL, nil)
	if err != nil {
		status := 0
		if response != nil {
			status = response.StatusCode
			_ = response.Body.Close()
		}
		t.Fatalf("websocket dial failed (status %d): %v", status, err)
	}
	return conn
}
