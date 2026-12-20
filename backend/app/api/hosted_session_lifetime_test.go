package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/authtokens"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

const hostedSessionLifetime = 90 * 24 * time.Hour

const longLivedAccessSeconds = int64(200 * 24 * 60 * 60)

func hostedCookies(t *testing.T, response *httptest.ResponseRecorder) map[string]*http.Cookie {
	t.Helper()
	out := make(map[string]*http.Cookie)
	for _, cookie := range response.Result().Cookies() {
		out[cookie.Name] = cookie
	}
	return out
}

func requireHostedSessionCookies(t *testing.T, response *httptest.ResponseRecorder, deadline time.Time) {
	t.Helper()
	cookies := hostedCookies(t, response)
	for _, name := range []string{
		"hb.auth.token",
		"hb.auth.remember",
		"hb.auth.session",
		"hb.auth.attachment_token",
	} {
		cookie, ok := cookies[name]
		require.Truef(t, ok, "response must set %s", name)
		assert.False(t, cookie.Expires.IsZero(), "%s must be persistent with Expires", name)
		assert.WithinDurationf(t, deadline, cookie.Expires, time.Second,
			"%s Expires must match the hosted session deadline", name)
		assert.Equal(t, "/", cookie.Path, name)
		assert.Equal(t, "pilot.example.test", cookie.Domain, name)
		assert.True(t, cookie.Secure, name)
		assert.Equal(t, http.SameSiteLaxMode, cookie.SameSite, name)
		wantHTTPOnly := name != "hb.auth.session" && name != "hb.auth.attachment_token"
		assert.Equal(t, wantHTTPOnly, cookie.HttpOnly, name)
	}
	assert.Equal(t, "true", cookies["hb.auth.remember"].Value)
}

func requireHostedTokenPairExpireAt(t *testing.T, h *hostedOIDCTestApp, sessionID uuid.UUID, rawToken, attachmentToken string, deadline time.Time) {
	t.Helper()
	require.NotEmpty(t, rawToken)
	require.NotEmpty(t, attachmentToken)
	for _, raw := range []string{rawToken, attachmentToken} {
		row, err := h.db.AuthTokens.Query().
			Where(authtokens.Token(hasher.HashToken(raw))).
			Only(context.Background())
		require.NoError(t, err)
		require.NotNil(t, row.SessionID, "the token must stay bound to the hosted session")
		assert.Equal(t, sessionID, *row.SessionID)
		assert.WithinDurationf(t, deadline, row.ExpiresAt, time.Millisecond,
			"token %s must share the hosted session deadline", row.ID)
	}
}

func TestHostedCallbackIssuesTokensAndCookiesAtAbsoluteDeadline(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.provider.setAccessTokenExpiries(longLivedAccessSeconds, longLivedAccessSeconds)
	h.provider.setNextSID(browserA)

	beforeLogin := clock.Now()
	response := h.login(t, nil)
	require.Equal(t, http.StatusFound, response.Code, response.Body.String())
	require.NotEmpty(t, authTokenFrom(response))

	sessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sessions, 1)
	session := sessions[0]
	deadline := session.CreatedAt.Add(hostedSessionLifetime)
	assert.WithinDuration(t, beforeLogin.Add(hostedSessionLifetime), deadline, 2*time.Second,
		"the callback must use the 90-day deadline from session creation")
	requireHostedSessionCookies(t, response, deadline)
	cookies := hostedCookies(t, response)
	requireHostedTokenPairExpireAt(t, h, session.ID,
		cookies["hb.auth.token"].Value, cookies["hb.auth.attachment_token"].Value, deadline)
}

func TestHostedRenewKeepsAbsoluteDeadlineAndHostedCookies(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.provider.setAccessTokenExpiries(longLivedAccessSeconds, longLivedAccessSeconds)
	h.provider.setNextSID(browserA)

	loginResponse := h.login(t, nil)
	require.Equal(t, http.StatusFound, loginResponse.Code, loginResponse.Body.String())
	oldToken := authTokenFrom(loginResponse)
	require.NotEmpty(t, oldToken)

	sessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sessions, 1)
	session := sessions[0]
	clock.Set(session.CreatedAt)
	deadline := clock.Now().Add(hostedSessionLifetime)

	// Renew days before the deadline, after the 300-second lease has lapsed.
	clock.Advance(5 * 24 * time.Hour)
	response := h.refresh(oldToken)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	var body struct {
		Raw             string    `json:"raw"`
		AttachmentToken string    `json:"attachmentToken"`
		ExpiresAt       time.Time `json:"expiresAt"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.NotEmpty(t, body.Raw)
	require.NotEmpty(t, body.AttachmentToken)
	assert.WithinDuration(t, deadline, body.ExpiresAt, time.Millisecond)
	requireHostedSessionCookies(t, response, deadline)
	requireHostedTokenPairExpireAt(t, h, session.ID, body.Raw, body.AttachmentToken, deadline)

	updated := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, updated, 1)
	assert.Equal(t, session.ID, updated[0].ID, "renew must keep the same hosted session")
	assert.Equal(t, session.CreatedAt, updated[0].CreatedAt, "renew must not rewrite CreatedAt")

	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", body.Raw).Code)
	oldCount, err := h.db.AuthTokens.Query().
		Where(authtokens.Token(hasher.HashToken(oldToken))).
		Count(context.Background())
	require.NoError(t, err)
	assert.Zero(t, oldCount, "renew must remove the rotated token")
}

func TestHostedRenewAtDeadlineBoundary(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.provider.setAccessTokenExpiries(longLivedAccessSeconds, longLivedAccessSeconds)
	h.provider.setNextSID(browserA)

	loginResponse := h.login(t, nil)
	require.Equal(t, http.StatusFound, loginResponse.Code, loginResponse.Body.String())
	token := authTokenFrom(loginResponse)
	require.NotEmpty(t, token)

	session := h.sessionsFor(t, "hosted-user-1")[0]
	clock.Set(session.CreatedAt)
	deadline := clock.Now().Add(hostedSessionLifetime)

	// One second before the absolute deadline renewal still succeeds and keeps
	// the same deadline.
	clock.Advance(deadline.Sub(clock.Now()) - time.Second)
	response := h.refresh(token)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	requireHostedSessionCookies(t, response, deadline)

	var body struct {
		Raw             string    `json:"raw"`
		AttachmentToken string    `json:"attachmentToken"`
		ExpiresAt       time.Time `json:"expiresAt"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.NotEmpty(t, body.Raw)
	assert.WithinDuration(t, deadline, body.ExpiresAt, time.Millisecond)
	requireHostedTokenPairExpireAt(t, h, session.ID, body.Raw, body.AttachmentToken, deadline)
	sessions := h.sessionsFor(t, "hosted-user-1")
	require.Len(t, sessions, 1)
	assert.False(t, sessions[0].LeaseUntil.After(deadline), "the access lease must not extend past the local deadline")

	// At the deadline protected access is refused even though the last lease
	// was requested one second earlier.
	clock.Advance(time.Second)
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", body.Raw).Code)
}

func TestHostedRenewRefusedAtDeadline(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.provider.setAccessTokenExpiries(longLivedAccessSeconds, longLivedAccessSeconds)
	h.provider.setNextSID(browserA)

	loginResponse := h.login(t, nil)
	require.Equal(t, http.StatusFound, loginResponse.Code, loginResponse.Body.String())
	token := authTokenFrom(loginResponse)
	require.NotEmpty(t, token)

	session := h.sessionsFor(t, "hosted-user-1")[0]
	clock.Set(session.CreatedAt)
	deadline := clock.Now().Add(hostedSessionLifetime)
	clock.Advance(deadline.Sub(clock.Now()))
	assert.Equal(t, http.StatusUnauthorized, h.refresh(token).Code)
}

func TestHostedDeadlineStopsDirectAttachment(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.provider.setAccessTokenExpiries(longLivedAccessSeconds, longLivedAccessSeconds)
	h.provider.setNextSID(browserA)

	response := h.login(t, nil)
	require.Equal(t, http.StatusFound, response.Code, response.Body.String())
	cookies := hostedCookies(t, response)
	attachmentToken := cookies["hb.auth.attachment_token"].Value
	require.NotEmpty(t, attachmentToken)

	session := h.sessionsFor(t, "hosted-user-1")[0]
	clock.Set(session.CreatedAt)
	clock.Advance(hostedSessionLifetime)

	path := "/api/v1/entities/" + uuid.NewString() + "/attachments/" + uuid.NewString() +
		"?access_token=" + url.QueryEscape(attachmentToken)
	request := httptest.NewRequest(http.MethodGet, hostedTestOrigin+path, nil)
	assert.Equal(t, http.StatusUnauthorized, h.serve(request).Code)
}

func TestHostedSessionLeaseRenewsAfterDaysIdleWhileProviderIsActive(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.provider.setAccessTokenExpiries(longLivedAccessSeconds, longLivedAccessSeconds)
	h.provider.setNextSID(browserA)

	response := h.login(t, nil)
	require.Equal(t, http.StatusFound, response.Code, response.Body.String())
	token := authTokenFrom(response)
	require.NotEmpty(t, token)

	require.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
	before, _, _ := h.provider.stats()
	require.Equal(t, 1, before)

	// Simulate days without requests; the lease is long expired while the
	// provider SSO session is still active.
	clock.Advance(7 * 24 * time.Hour)
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
	after, _, _ := h.provider.stats()
	assert.Equal(t, before+1, after, "the expired lease must be re-established by introspection")
}

func TestHostedSessionStartedBeforeUpgradeAdoptsDeadlineOnRenew(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.provider.setAccessTokenExpiries(longLivedAccessSeconds, longLivedAccessSeconds)
	h.provider.setNextSID(browserA)

	loginResponse := h.login(t, nil)
	require.Equal(t, http.StatusFound, loginResponse.Code, loginResponse.Body.String())
	token := authTokenFrom(loginResponse)
	require.NotEmpty(t, token)

	session := h.sessionsFor(t, "hosted-user-1")[0]
	clock.Set(session.CreatedAt)
	deadline := clock.Now().Add(hostedSessionLifetime)
	// Model an existing pre-upgrade token row issued with the old four-week TTL.
	_, err := h.db.AuthTokens.Update().
		Where(authtokens.SessionID(session.ID)).
		SetExpiresAt(clock.Now().Add(28 * 24 * time.Hour)).
		Save(context.Background())
	require.NoError(t, err)

	// The session was already 27 days old; renewal adopts the absolute deadline.
	clock.Advance(27 * 24 * time.Hour)
	response := h.refresh(token)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		Raw             string `json:"raw"`
		AttachmentToken string `json:"attachmentToken"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	requireHostedSessionCookies(t, response, deadline)
	requireHostedTokenPairExpireAt(t, h, session.ID, body.Raw, body.AttachmentToken, deadline)
}

func TestHostedSessionDeadlineRestrictsPreviouslyIssuedLongToken(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	clock := h.useClock(t)
	h.provider.setAccessTokenExpiries(longLivedAccessSeconds, longLivedAccessSeconds)
	h.provider.setNextSID(browserA)

	loginResponse := h.login(t, nil)
	require.Equal(t, http.StatusFound, loginResponse.Code, loginResponse.Body.String())
	token := authTokenFrom(loginResponse)
	require.NotEmpty(t, token)

	session := h.sessionsFor(t, "hosted-user-1")[0]
	clock.Set(session.CreatedAt)
	deadline := clock.Now().Add(hostedSessionLifetime)
	// Model a pre-upgrade token whose stored expiry is longer than the
	// session's absolute local deadline.
	_, err := h.db.AuthTokens.Update().
		Where(authtokens.SessionID(session.ID)).
		SetExpiresAt(deadline.Add(30 * 24 * time.Hour)).
		Save(context.Background())
	require.NoError(t, err)

	clock.Advance(deadline.Sub(clock.Now()) - time.Second)
	assert.Equal(t, http.StatusOK, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)

	clock.Advance(time.Second)
	assert.Equal(t, http.StatusUnauthorized, h.authorized(http.MethodGet, "/api/v1/users/self", token).Code)
}
