package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
)

const (
	hostedTestOrigin   = "https://pilot.example.test"
	hostedTestClientID = "thingatlas-hosted-test"
	hostedTestKeyID    = "hosted-test-key"
	hostedEmailClaim   = "email"
	browserA           = "browser-a"
	browserB           = "browser-b"

	// defaultTokenLifetime is the provider's usual access-token lifetime in
	// seconds; tests shorten it to drive a session past expiry.
	defaultTokenLifetime int64 = 3600
)

type standInOIDCProvider struct {
	server   *httptest.Server
	issuer   string
	clientID string
	key      *rsa.PrivateKey

	mu       sync.Mutex
	codes    map[string]standInCode
	claims   map[string]interface{}
	omitted  map[string]bool
	nextSID  string
	nowFunc  func() time.Time
	blocked  map[string]bool
	down     bool
	delivery bool

	authorizeError string
	authorizeHits  []string
	discoveryDown  bool

	activeTokens        map[string]bool
	tokenSID            map[string]string
	tokenSubject        map[string]string
	refreshSID          map[string]string
	idTokenSID          map[string]string
	introspectionCounts map[string]int

	accessExpiresIn  int64
	refreshExpiresIn int64
	tokenDown        bool
	refreshOmitsID   bool

	droppedDeliveries  int
	deliveredLogout    int
	endSessionRequests int

	backchannel func(rawToken string)
}

type standInCode struct {
	nonce   string
	sid     string
	subject string
}

func newStandInOIDCProvider(t *testing.T, clientID string) *standInOIDCProvider {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	p := &standInOIDCProvider{
		clientID:            clientID,
		key:                 key,
		codes:               make(map[string]standInCode),
		claims:              make(map[string]interface{}),
		omitted:             make(map[string]bool),
		nextSID:             "hosted-browser-a",
		nowFunc:             time.Now,
		blocked:             make(map[string]bool),
		delivery:            true,
		activeTokens:        make(map[string]bool),
		tokenSID:            make(map[string]string),
		tokenSubject:        make(map[string]string),
		refreshSID:          make(map[string]string),
		idTokenSID:          make(map[string]string),
		introspectionCounts: make(map[string]int),

		accessExpiresIn:  defaultTokenLifetime,
		refreshExpiresIn: defaultTokenLifetime,
	}
	p.server = httptest.NewServer(http.HandlerFunc(p.handle))
	p.issuer = p.server.URL
	t.Cleanup(p.server.Close)
	return p
}

func (p *standInOIDCProvider) setClaims(claims map[string]interface{}, omitted ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.claims = claims
	p.omitted = make(map[string]bool, len(omitted))
	for _, name := range omitted {
		p.omitted[name] = true
	}
}

func (p *standInOIDCProvider) setNextSID(sid string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.nextSID = sid
}

func (p *standInOIDCProvider) setAuthorizeError(code string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.authorizeError = code
}

// authorizePrompts returns the prompt values the client sent to the provider,
// one per authorization request.
func (p *standInOIDCProvider) setDiscoveryDown(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.discoveryDown = down
}

func (p *standInOIDCProvider) authorizePrompts() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.authorizeHits...)
}

func (p *standInOIDCProvider) setDelivery(enabled bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.delivery = enabled
}

func (p *standInOIDCProvider) setIntrospectionDown(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
}

func (p *standInOIDCProvider) setBlocked(subject string, blocked bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.blocked[subject] = blocked
}

// setAccessTokenExpiries controls the lifetimes of the access tokens issued by
// the code exchange and by refreshes. A test can expire the initial access
// token while a refresh still yields a usable one.
func (p *standInOIDCProvider) setAccessTokenExpiries(initial, refreshed int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.accessExpiresIn = initial
	p.refreshExpiresIn = refreshed
}

// setRefreshOmitsIDToken makes refreshes answer without an id_token, as many
// providers do.
func (p *standInOIDCProvider) setRefreshOmitsIDToken(omit bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refreshOmitsID = omit
}

func (p *standInOIDCProvider) setTokenEndpointDown(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokenDown = down
}

// revokeRefreshTokens makes every refresh token bound to one provider browser
// session fail with invalid_grant, as an ended provider session would.
func (p *standInOIDCProvider) revokeRefreshTokens(sid string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for token, bound := range p.refreshSID {
		if bound == sid {
			delete(p.refreshSID, token)
			delete(p.tokenSubject, token)
		}
	}
}

func (p *standInOIDCProvider) introspectionCountFor(token string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.introspectionCounts[token]
}

func (p *standInOIDCProvider) setBackchannel(fn func(string)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.backchannel = fn
}

func (p *standInOIDCProvider) stats() (introspection, delivered, dropped int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, count := range p.introspectionCounts {
		introspection += count
	}
	return introspection, p.deliveredLogout, p.droppedDeliveries
}

func (p *standInOIDCProvider) defaultClaims() map[string]interface{} {
	return map[string]interface{}{
		"iss":            p.issuer,
		"sub":            "hosted-user-1",
		"aud":            p.clientID,
		"iat":            time.Now().Unix(),
		"exp":            time.Now().Add(24 * time.Hour).Unix(),
		hostedEmailClaim: "hosted@example.test",
		"email_verified": true,
		"realm_roles":    []string{"registration_complete"},
		"name":           "Hosted Test User",
	}
}

func (p *standInOIDCProvider) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		p.mu.Lock()
		down := p.discoveryDown
		p.mu.Unlock()
		if down {
			http.Error(w, "provider unavailable", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, map[string]interface{}{
			"issuer":                                p.issuer,
			"authorization_endpoint":                p.issuer + "/authorize",
			"token_endpoint":                        p.issuer + "/token",
			"jwks_uri":                              p.issuer + "/jwks",
			"introspection_endpoint":                p.issuer + "/introspect",
			"end_session_endpoint":                  p.issuer + "/end_session",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"scopes_supported":                      []string{"openid", hostedEmailClaim},
		})
	case "/jwks":
		writeJSON(w, map[string]interface{}{
			"keys": []map[string]string{{
				"kty": "RSA",
				"kid": hostedTestKeyID,
				"use": "sig",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(p.key.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(p.key.E)).Bytes()),
			}},
		})
	case "/authorize":
		query := r.URL.Query()
		redirectURI := query.Get("redirect_uri")
		if redirectURI == "" {
			http.Error(w, "missing redirect_uri", http.StatusBadRequest)
			return
		}
		p.mu.Lock()
		claims := p.defaultClaims()
		for key, value := range p.claims {
			claims[key] = value
		}
		for key := range p.omitted {
			delete(claims, key)
		}
		subject, _ := claims["sub"].(string)
		sid := p.nextSID
		blocked := p.blocked[subject]
		authorizeError := p.authorizeError
		p.authorizeHits = append(p.authorizeHits, query.Get("prompt"))
		p.mu.Unlock()

		u, err := url.Parse(redirectURI)
		if err != nil {
			http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
			return
		}
		q := u.Query()
		switch {
		case blocked:
			q.Set("error", "access_denied")
			q.Set("error_description", "identity is blocked")
		case authorizeError != "":
			q.Set("error", authorizeError)
			q.Set("error_description", "the provider requires interaction")
		default:
			code := uuid.NewString()
			p.mu.Lock()
			p.codes[code] = standInCode{nonce: query.Get("nonce"), sid: sid, subject: subject}
			p.mu.Unlock()
			q.Set("code", code)
		}
		q.Set("state", query.Get("state"))
		u.RawQuery = q.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
	case "/token":
		_ = r.ParseForm()
		if r.Form.Get("grant_type") == "refresh_token" {
			p.mu.Lock()
			sid, ok := p.refreshSID[r.Form.Get("refresh_token")]
			subject := p.tokenSubject[r.Form.Get("refresh_token")]
			blocked := p.blocked[subject]
			down := p.tokenDown
			expiresIn := p.refreshExpiresIn
			includeIDToken := !p.refreshOmitsID
			p.mu.Unlock()
			if down {
				http.Error(w, "token endpoint unavailable", http.StatusServiceUnavailable)
				return
			}
			if !ok || blocked {
				writeOAuthError(w, "invalid_grant")
				return
			}
			p.issueTokens(w, sid, subject, "", expiresIn, includeIDToken)
			return
		}
		code := r.Form.Get("code")
		p.mu.Lock()
		info, ok := p.codes[code]
		blocked := p.blocked[info.subject]
		expiresIn := p.accessExpiresIn
		if ok {
			delete(p.codes, code)
		}
		p.mu.Unlock()
		if !ok || blocked {
			writeOAuthError(w, "invalid_grant")
			return
		}
		p.issueTokens(w, info.sid, info.subject, info.nonce, expiresIn, true)
	case "/introspect":
		_ = r.ParseForm()
		p.mu.Lock()
		down := p.down
		token := r.Form.Get("token")
		active := p.activeTokens[token]
		p.introspectionCounts[token]++
		p.mu.Unlock()
		if down {
			http.Error(w, "introspection unavailable", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, map[string]interface{}{"active": active, "iss": p.issuer, "aud": p.clientID})
	case "/end_session":
		query := r.URL.Query()
		p.mu.Lock()
		p.endSessionRequests++
		sid := query.Get("logout_hint")
		if hint := query.Get("id_token_hint"); hint != "" {
			if mapped, ok := p.idTokenSID[hint]; ok {
				sid = mapped
			}
		}
		p.revokeSIDLocked(sid)
		delivery := p.delivery
		backchannel := p.backchannel
		p.mu.Unlock()
		if delivery && backchannel != nil {
			p.deliverLogout(backchannel, map[string]interface{}{
				"iss":    p.issuer,
				"aud":    p.clientID,
				"iat":    p.clock().Unix(),
				"exp":    p.clock().Add(5 * time.Minute).Unix(),
				"jti":    uuid.NewString(),
				"sid":    sid,
				"events": map[string]interface{}{"http://schemas.openid.net/event/backchannel-logout": map[string]interface{}{}},
			})
		} else if !delivery {
			p.mu.Lock()
			p.droppedDeliveries++
			p.mu.Unlock()
		}
		target := query.Get("post_logout_redirect_uri")
		if target == "" {
			target = "/"
		}
		http.Redirect(w, r, target, http.StatusFound)
	default:
		http.NotFound(w, r)
	}
}

func (p *standInOIDCProvider) issueTokens(w http.ResponseWriter, sid, subject, nonce string, expiresIn int64, includeIDToken bool) {
	access := "access-" + uuid.NewString()
	refresh := "refresh-" + uuid.NewString()
	if expiresIn <= 0 {
		expiresIn = defaultTokenLifetime
	}
	p.mu.Lock()
	p.activeTokens[access] = true
	p.tokenSID[access] = sid
	p.tokenSubject[access] = subject
	p.tokenSubject[refresh] = subject
	p.refreshSID[refresh] = sid
	claims := p.defaultClaims()
	for key, value := range p.claims {
		claims[key] = value
	}
	for key := range p.omitted {
		delete(claims, key)
	}
	if !p.omitted["sid"] {
		claims["sid"] = sid
	}
	claims["sub"] = subject
	if nonce != "" {
		claims["nonce"] = nonce
	}
	response := map[string]interface{}{
		"access_token":  access,
		"refresh_token": refresh,
		"token_type":    "Bearer",
		"expires_in":    expiresIn,
	}
	if includeIDToken {
		idToken := p.signIDToken(claims)
		p.idTokenSID[idToken] = sid
		response["id_token"] = idToken
	}
	p.mu.Unlock()

	writeJSON(w, response)
}

func (p *standInOIDCProvider) clock() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.nowFunc()
}

func (p *standInOIDCProvider) revokeSIDLocked(sid string) {
	for token, bound := range p.tokenSID {
		if bound == sid {
			p.activeTokens[token] = false
		}
	}
}

func (p *standInOIDCProvider) revokeSubject(subject string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for token, bound := range p.tokenSubject {
		if bound == subject {
			p.activeTokens[token] = false
		}
	}
}

func (p *standInOIDCProvider) deliverLogout(backchannel func(string), claims map[string]interface{}) {
	raw := p.signIDToken(claims)
	p.mu.Lock()
	p.deliveredLogout++
	delivery := p.delivery
	if !delivery {
		p.droppedDeliveries++
	}
	p.mu.Unlock()
	if delivery && backchannel != nil {
		backchannel(raw)
	}
}

func (p *standInOIDCProvider) logoutToken(claims map[string]interface{}) string {
	base := map[string]interface{}{
		"iss":    p.issuer,
		"aud":    p.clientID,
		"iat":    p.clock().Unix(),
		"exp":    p.clock().Add(5 * time.Minute).Unix(),
		"jti":    uuid.NewString(),
		"events": map[string]interface{}{"http://schemas.openid.net/event/backchannel-logout": map[string]interface{}{}},
	}
	for key, value := range claims {
		if value == nil {
			delete(base, key)
			continue
		}
		base[key] = value
	}
	return p.signIDToken(base)
}

func (p *standInOIDCProvider) signIDToken(claims map[string]interface{}) string {
	header, err := json.Marshal(map[string]string{
		"alg": "RS256",
		"typ": "JWT",
		"kid": hostedTestKeyID,
	})
	if err != nil {
		panic(err)
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		panic(err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func writeJSON(w http.ResponseWriter, value interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

// writeOAuthError mirrors a provider refusing a grant: an error response with
// a 4xx status, which clients must treat as definitive rather than transient.
func writeOAuthError(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

type hostedOIDCTestApp struct {
	*app
	router   *chi.Mux
	provider *standInOIDCProvider
}

func newHostedOIDCTestApp(t *testing.T) *hostedOIDCTestApp {
	t.Helper()

	a, _ := newAuthTestApp(t)
	provider := newStandInOIDCProvider(t, hostedTestClientID)

	a.conf.Cloud.Enabled = true
	a.conf.Options.Hostname = hostedTestOrigin
	a.conf.OIDC = config.OIDCConf{
		Enabled:        true,
		IssuerURL:      provider.issuer,
		ClientID:       hostedTestClientID,
		ClientSecret:   "hosted-test-secret",
		Scope:          "openid email",
		StateExpiry:    10 * time.Minute,
		SessionLease:   300 * time.Second,
		RequestTimeout: 5 * time.Second,
	}

	router := chi.NewRouter()
	a.mountRoutes(router, errchain.New(mid.Errors(zerolog.New(zerolog.NewTestWriter(t)))), a.repos)
	h := &hostedOIDCTestApp{app: a, router: router, provider: provider}
	provider.setBackchannel(func(raw string) {
		form := url.Values{"logout_token": {raw}}
		request := httptest.NewRequest(http.MethodPost, hostedTestOrigin+"/api/v1/users/login/oidc/backchannel-logout", strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		response := h.serve(request)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	})
	return h
}

// streamRouter mounts a non-cloud router for the stream-revocation test. The
// hosted session gate is independent of cloud collection authorization; using
// a non-cloud router keeps the stream test free of collection-commercial
// dependencies.
func (h *hostedOIDCTestApp) streamRouter(t *testing.T) *chi.Mux {
	t.Helper()
	h.conf.Cloud.Enabled = false
	router := chi.NewRouter()
	h.mountRoutes(router, errchain.New(mid.Errors(zerolog.New(zerolog.NewTestWriter(t)))), h.repos)
	return router
}

func (h *hostedOIDCTestApp) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, r)
	return w
}

func (h *hostedOIDCTestApp) login(t *testing.T, claims map[string]interface{}, omitted ...string) *httptest.ResponseRecorder {
	t.Helper()
	return h.loginPath(t, "/api/v1/users/login/oidc", claims, omitted...)
}

func (h *hostedOIDCTestApp) loginPath(t *testing.T, path string, claims map[string]interface{}, omitted ...string) *httptest.ResponseRecorder {
	t.Helper()
	h.provider.setClaims(claims, omitted...)

	initRequest := httptest.NewRequest(http.MethodGet, hostedTestOrigin+path, nil)
	initResponse := h.serve(initRequest)
	require.Equal(t, http.StatusFound, initResponse.Code)

	authURL, err := url.Parse(initResponse.Header().Get("Location"))
	require.NoError(t, err)
	require.NotEmpty(t, authURL.String())

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	authResponse, err := client.Get(authURL.String())
	require.NoError(t, err)
	defer func() { _ = authResponse.Body.Close() }()
	require.Equal(t, http.StatusFound, authResponse.StatusCode)

	callbackURL, err := url.Parse(authResponse.Header.Get("Location"))
	require.NoError(t, err)

	callbackRequest := httptest.NewRequest(http.MethodGet, hostedTestOrigin+callbackURL.RequestURI(), nil)
	for _, cookie := range initResponse.Result().Cookies() {
		callbackRequest.AddCookie(cookie)
	}
	response := h.serve(callbackRequest)
	if response.Code != http.StatusFound {
		t.Logf("callback returned %d: %s", response.Code, response.Body.String())
	}
	return response
}

func (h *hostedOIDCTestApp) authorized(method, path, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, hostedTestOrigin+path, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	return h.serve(request)
}

func authTokenFrom(response *httptest.ResponseRecorder) string {
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "hb.auth.token" {
			return cookie.Value
		}
	}
	return ""
}

type selfResponse struct {
	Item struct {
		ID             string   `json:"id"`
		Email          string   `json:"email"`
		DefaultGroupID string   `json:"defaultGroupId"`
		GroupIDs       []string `json:"groupIds"`
	} `json:"item"`
}

func (h *hostedOIDCTestApp) self(t *testing.T, token string) selfResponse {
	t.Helper()
	response := h.authorized(http.MethodGet, "/api/v1/users/self", token)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body selfResponse
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body
}

func (h *hostedOIDCTestApp) profilesForSubject(t *testing.T, subject string) []repo.UserOut {
	t.Helper()
	users, err := h.repos.Users.GetAll(context.Background())
	require.NoError(t, err)
	var matching []repo.UserOut
	for _, candidate := range users {
		if candidate.OidcSubject != nil && *candidate.OidcSubject == subject {
			matching = append(matching, candidate)
		}
	}
	return matching
}

func TestHostedIdentityLoginCreatesEmptyProfile(t *testing.T) {
	h := newHostedOIDCTestApp(t)

	statusResponse := h.serve(httptest.NewRequest(http.MethodGet, hostedTestOrigin+"/api/v1/status", nil))
	require.Equal(t, http.StatusOK, statusResponse.Code)
	var status struct {
		Cloud bool `json:"cloud"`
		OIDC  struct {
			Enabled bool `json:"enabled"`
		} `json:"oidc"`
	}
	require.NoError(t, json.Unmarshal(statusResponse.Body.Bytes(), &status))
	assert.True(t, status.Cloud)
	assert.True(t, status.OIDC.Enabled, "hosted mode must expose the hosted identity sign-in path")

	response := h.login(t, nil)
	require.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, "/home", response.Header().Get("Location"))

	token := authTokenFrom(response)
	require.NotEmpty(t, token)

	profile := h.self(t, token)
	assert.NotEmpty(t, profile.Item.ID)
	assert.Equal(t, "hosted@example.test", profile.Item.Email)
	assert.Equal(t, "00000000-0000-0000-0000-000000000000", profile.Item.DefaultGroupID)
	assert.Empty(t, profile.Item.GroupIDs)

	groups := h.authorized(http.MethodGet, "/api/v1/groups/all", token)
	require.Equal(t, http.StatusOK, groups.Code, groups.Body.String())
	var collections []interface{}
	require.NoError(t, json.Unmarshal(groups.Body.Bytes(), &collections))
	assert.Empty(t, collections, "a new hosted profile has no collections")
}

func TestHostedIdentityLoginKeepsOneProfile(t *testing.T) {
	h := newHostedOIDCTestApp(t)

	first := h.login(t, nil)
	require.Equal(t, http.StatusFound, first.Code)
	firstProfile := h.self(t, authTokenFrom(first))

	second := h.login(t, nil)
	require.Equal(t, http.StatusFound, second.Code)
	secondProfile := h.self(t, authTokenFrom(second))
	assert.Equal(t, firstProfile.Item.ID, secondProfile.Item.ID)

	changed := h.login(t, map[string]interface{}{hostedEmailClaim: "changed@example.test"})
	require.Equal(t, http.StatusFound, changed.Code)
	changedProfile := h.self(t, authTokenFrom(changed))
	assert.Equal(t, firstProfile.Item.ID, changedProfile.Item.ID, "a verified email change keeps the local UUID")

	assert.Len(t, h.profilesForSubject(t, "hosted-user-1"), 1)
}

func TestHostedIdentityLoginRejectsUnadmittedClaims(t *testing.T) {
	cases := []struct {
		name    string
		claims  map[string]interface{}
		omitted []string
	}{
		{
			name:   "foreign issuer",
			claims: map[string]interface{}{"iss": "https://operator.example.test"},
		},
		{
			name:   "foreign audience",
			claims: map[string]interface{}{"aud": "someone-else"},
		},
		{
			name:   "unverified email",
			claims: map[string]interface{}{"email_verified": false},
		},
		{
			name:   "string email verification",
			claims: map[string]interface{}{"email_verified": "true"},
		},
		{
			name:    "missing registration marker",
			omitted: []string{"realm_roles"},
		},
		{
			name:   "registration marker is not a role",
			claims: map[string]interface{}{"realm_roles": []string{"member"}},
		},
		{
			name:   "malformed registration marker",
			claims: map[string]interface{}{"realm_roles": "registration_complete"},
		},
		{
			name:    "missing email",
			omitted: []string{hostedEmailClaim},
		},
		{
			name:    "missing session identifier",
			omitted: []string{"sid"},
		},
		{
			name:   "wrong authorized party",
			claims: map[string]interface{}{"azp": "someone-else"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHostedOIDCTestApp(t)
			subject := "rejected-hosted-user-" + tc.name
			claims := map[string]interface{}{"sub": subject}
			for key, value := range tc.claims {
				claims[key] = value
			}

			response := h.login(t, claims, tc.omitted...)
			require.Equal(t, http.StatusFound, response.Code)
			assert.Equal(t, "/?oidc_error=oidc_auth_failed", response.Header().Get("Location"))
			assert.Empty(t, authTokenFrom(response), "rejected claims must not create an application session")
			assert.Empty(t, h.profilesForSubject(t, subject), "rejected claims must not create a local profile")
		})
	}
}

func TestHostedIdentityLoginDoesNotReuseProfileByEmail(t *testing.T) {
	h := newHostedOIDCTestApp(t)

	first := h.login(t, nil)
	require.Equal(t, http.StatusFound, first.Code)
	firstProfile := h.self(t, authTokenFrom(first))

	response := h.login(t, map[string]interface{}{
		"sub":            "different-hosted-identity",
		hostedEmailClaim: firstProfile.Item.Email,
	})
	require.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, "/?oidc_error=oidc_auth_failed", response.Header().Get("Location"))
	assert.Empty(t, authTokenFrom(response))
	assert.Empty(t, h.profilesForSubject(t, "different-hosted-identity"))
	assert.Len(t, h.profilesForSubject(t, "hosted-user-1"), 1)

	unchanged := h.self(t, authTokenFrom(h.login(t, nil)))
	assert.Equal(t, firstProfile.Item.ID, unchanged.Item.ID)
}

func TestHostedSilentLoginReturnsToInternalPage(t *testing.T) {
	h := newHostedOIDCTestApp(t)

	response := h.loginPath(
		t,
		"/api/v1/users/login/oidc?silent=1&redirect=%2Fitems%2Fabc%3Ftab%3Ddetails%23section",
		nil,
	)
	require.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, "/items/abc?tab=details#section", response.Header().Get("Location"))
	assert.NotEmpty(t, authTokenFrom(response), "a silent attempt with an active provider session creates the core session")
	assert.Contains(t, h.provider.authorizePrompts(), "none")
}

func TestHostedInteractiveLoginDoesNotForceAPrompt(t *testing.T) {
	h := newHostedOIDCTestApp(t)

	response := h.login(t, nil)
	require.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, "/home", response.Header().Get("Location"))
	assert.NotContains(t, h.provider.authorizePrompts(), "none")
}

func TestHostedLoginRejectsExternalReturnTargets(t *testing.T) {
	cases := map[string]string{
		"absolute":          "https://evil.example.test/steal",
		"protocol relative": "//evil.example.test/steal",
		"backslash":         `/\evil.example.test/steal`,
		"scheme":            "javascript:alert(1)",
	}

	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHostedOIDCTestApp(t)

			response := h.loginPath(
				t,
				"/api/v1/users/login/oidc?silent=1&redirect="+url.QueryEscape(target),
				nil,
			)
			require.Equal(t, http.StatusFound, response.Code)
			location := response.Header().Get("Location")
			assert.Equal(t, "/home", location, "an unsafe target must not be used")
			assert.NotContains(t, location, "evil.example.test")
			assert.NotEmpty(t, authTokenFrom(response))
		})
	}
}

func TestHostedSilentLoginFailureReturnsToTheStartingPage(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	h.provider.setAuthorizeError("login_required")

	response := h.loginPath(t, "/api/v1/users/login/oidc?silent=1&redirect=%2Fprofile", nil)
	require.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, "/profile?oidc_silent=blocked", response.Header().Get("Location"))
	assert.Empty(t, authTokenFrom(response), "a failed silent attempt must not create a session")
	assert.Empty(t, h.profilesForSubject(t, "hosted-user-1"), "a failed silent attempt must not create a profile")
}

func TestHostedSilentLoginRejectedClaimsDoNotLoopBackToTheProvider(t *testing.T) {
	h := newHostedOIDCTestApp(t)

	response := h.loginPath(t, "/api/v1/users/login/oidc?silent=1&redirect=%2Fprofile", map[string]interface{}{
		"email_verified": false,
	})
	require.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, "/profile?oidc_silent=blocked", response.Header().Get("Location"))
	assert.Empty(t, authTokenFrom(response))
	assert.Empty(t, h.profilesForSubject(t, "hosted-user-1"))
}

func TestHostedSilentLoginSkipsAnUnreachableProvider(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	h.provider.setDiscoveryDown(true)

	request := httptest.NewRequest(
		http.MethodGet,
		hostedTestOrigin+"/api/v1/users/login/oidc?silent=1&redirect=%2Fprofile",
		nil,
	)
	response := h.serve(request)
	require.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, "/profile?oidc_silent=blocked", response.Header().Get("Location"))
	assert.Empty(t, authTokenFrom(response), "an unreachable provider must not create a session")
	assert.Empty(t, h.provider.authorizePrompts(), "the browser must not be sent to an unreachable provider")
}

func TestSelfHostedOIDCLoginIgnoresHostedSilentParameters(t *testing.T) {
	h := newHostedOIDCTestApp(t)
	h.conf.Cloud.Enabled = false

	response := h.loginPath(t, "/api/v1/users/login/oidc?silent=1&redirect=%2Fprofile", nil)
	require.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, "/home", response.Header().Get("Location"), "a self-hosted sign-in keeps its existing destination")
	assert.NotContains(t, h.provider.authorizePrompts(), "none", "a self-hosted sign-in keeps its existing prompt behavior")
	assert.NotEmpty(t, authTokenFrom(response))
}

func TestHostedSilentLoginWithoutReturnTargetUsesHome(t *testing.T) {
	h := newHostedOIDCTestApp(t)

	success := h.loginPath(t, "/api/v1/users/login/oidc?silent=1", nil)
	require.Equal(t, http.StatusFound, success.Code)
	assert.Equal(t, "/home", success.Header().Get("Location"))

	h.provider.setAuthorizeError("login_required")
	failure := h.loginPath(t, "/api/v1/users/login/oidc?silent=1", nil)
	require.Equal(t, http.StatusFound, failure.Code)
	assert.Equal(t, "/?oidc_silent=blocked", failure.Header().Get("Location"))
}

func TestSelfHostedLocalLoginStillWorks(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.conf.Options.AllowLocalLogin = true
	router := chi.NewRouter()
	a.mountRoutes(router, errchain.New(mid.Errors(zerolog.Nop())), a.repos)

	request := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/users/login", strings.NewReader(`{"username":"auth-test@example.com","password":"correct horse battery staple"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
}
