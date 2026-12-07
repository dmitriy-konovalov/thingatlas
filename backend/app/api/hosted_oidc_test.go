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
)

type standInOIDCProvider struct {
	server   *httptest.Server
	issuer   string
	clientID string
	key      *rsa.PrivateKey

	mu      sync.Mutex
	codes   map[string]string
	claims  map[string]interface{}
	omitted map[string]bool
}

func newStandInOIDCProvider(t *testing.T, clientID string) *standInOIDCProvider {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	p := &standInOIDCProvider{
		clientID: clientID,
		key:      key,
		codes:    make(map[string]string),
		claims:   make(map[string]interface{}),
		omitted:  make(map[string]bool),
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

func (p *standInOIDCProvider) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		writeJSON(w, map[string]interface{}{
			"issuer":                                p.issuer,
			"authorization_endpoint":                p.issuer + "/authorize",
			"token_endpoint":                        p.issuer + "/token",
			"jwks_uri":                              p.issuer + "/jwks",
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
		code := uuid.NewString()
		p.mu.Lock()
		p.codes[code] = query.Get("nonce")
		p.mu.Unlock()

		u, err := url.Parse(redirectURI)
		if err != nil {
			http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
			return
		}
		q := u.Query()
		q.Set("code", code)
		q.Set("state", query.Get("state"))
		u.RawQuery = q.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
	case "/token":
		_ = r.ParseForm()
		code := r.Form.Get("code")
		p.mu.Lock()
		nonce, ok := p.codes[code]
		claims := make(map[string]interface{})
		for key, value := range p.claims {
			claims[key] = value
		}
		omitted := make(map[string]bool, len(p.omitted))
		for key, value := range p.omitted {
			omitted[key] = value
		}
		p.mu.Unlock()
		if !ok {
			writeJSON(w, map[string]interface{}{"error": "invalid_grant"})
			return
		}

		tokenClaims := map[string]interface{}{
			"iss":            p.issuer,
			"sub":            "hosted-user-1",
			"aud":            p.clientID,
			"iat":            time.Now().Unix(),
			"exp":            time.Now().Add(5 * time.Minute).Unix(),
			"nonce":          nonce,
			"sid":            "hosted-browser-a",
			hostedEmailClaim: "hosted@example.test",
			"email_verified": true,
			"realm_roles":    []string{"registration_complete"},
			"name":           "Hosted Test User",
		}
		for key, value := range claims {
			tokenClaims[key] = value
		}
		for key := range omitted {
			delete(tokenClaims, key)
		}

		writeJSON(w, map[string]interface{}{
			"access_token": "hosted-test-access-token",
			"token_type":   "Bearer",
			"expires_in":   300,
			"id_token":     p.signIDToken(tokenClaims),
		})
	default:
		http.NotFound(w, r)
	}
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
		RequestTimeout: 5 * time.Second,
	}

	router := chi.NewRouter()
	a.mountRoutes(router, errchain.New(mid.Errors(zerolog.New(zerolog.NewTestWriter(t)))), a.repos)
	return &hostedOIDCTestApp{app: a, router: router, provider: provider}
}

func (h *hostedOIDCTestApp) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, r)
	return w
}

func (h *hostedOIDCTestApp) login(t *testing.T, claims map[string]interface{}, omitted ...string) *httptest.ResponseRecorder {
	t.Helper()
	h.provider.setClaims(claims, omitted...)

	initRequest := httptest.NewRequest(http.MethodGet, hostedTestOrigin+"/api/v1/users/login/oidc", nil)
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
