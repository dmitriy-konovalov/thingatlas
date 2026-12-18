// Command testclient is a second, independent OIDC client for the hosted
// identity stand. It stands in for the cabinet only for session and logout
// behavior: it has its own client registration, local session, back-channel
// endpoint and refresh path. It is not production code.
package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const backchannelEvent = "http://schemas.openid.net/event/backchannel-logout"

type config struct {
	issuer       string
	clientID     string
	clientSecret string
	publicURL    string
	redirectURI  string
	resumeURL    string
	cookieName   string
	port         string

	keycloakAdminUser     string
	keycloakAdminPassword string
	accountStatusToken    string
	subscriptionToken     string
	instanceID            string
}

type discovery struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
	Issuer                string `json:"issuer"`
}

type pendingAuth struct {
	nonce        string
	verifier     string
	continuation string
	expires      time.Time
}

type session struct {
	ID           string
	Subject      string
	SID          string
	Email        string
	IDToken      string
	AccessToken  string
	RefreshToken string
	CreatedAt    time.Time
	Revoked      bool
	RevokedAt    time.Time
	RevokeReason string
}

type backchannelStats struct {
	Received int `json:"received"`
	Applied  int `json:"applied"`
	Dropped  int `json:"dropped"`
	Failed   int `json:"failed"`
	Ignored  int `json:"ignored"`
}

type app struct {
	cfg config
	dis discovery

	mu       sync.Mutex
	pending  map[string]pendingAuth
	sessions map[string]*session
	jti      map[string]bool
	drop     bool
	back     backchannelStats

	jwksMu sync.Mutex
	keys   map[string]*rsa.PublicKey

	kcMu      sync.Mutex
	kcToken   string
	kcExpires time.Time
}

func main() {
	cfg := config{
		issuer:       mustEnv("ISSUER"),
		clientID:     mustEnv("CLIENT_ID"),
		clientSecret: mustEnv("CLIENT_SECRET"),
		publicURL:    strings.TrimSuffix(mustEnv("PUBLIC_URL"), "/"),
		cookieName:   env("COOKIE_NAME", "thingatlas_test_session"),
		port:         env("PORT", "8080"),

		keycloakAdminUser:     env("KEYCLOAK_ADMIN_USER", "admin"),
		keycloakAdminPassword: os.Getenv("KEYCLOAK_ADMIN_PASSWORD"),
		accountStatusToken:    os.Getenv("ACCOUNT_STATUS_SERVICE_TOKEN"),
		subscriptionToken:     os.Getenv("SUBSCRIPTION_SERVICE_TOKEN"),
		instanceID:            os.Getenv("ACCOUNT_STATUS_INSTANCE_ID"),
	}
	cfg.redirectURI = env("REDIRECT_URI", cfg.publicURL+"/callback")
	cfg.resumeURL = mustEnv("RESUME_URL")

	a := &app{
		cfg:      cfg,
		pending:  map[string]pendingAuth{},
		sessions: map[string]*session{},
		jti:      map[string]bool{},
		keys:     map[string]*rsa.PublicKey{},
	}
	// The provider may still be importing its realm when this container
	// starts. Wait for discovery instead of failing the whole stand.
	var err error
	for attempt := 1; attempt <= 90; attempt++ {
		if err = a.discover(); err == nil {
			break
		}
		log.Printf("waiting for provider discovery (attempt %d): %v", attempt, err)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		log.Fatalf("discovery failed: %v", err)
	}
	if err := a.loadKeys(); err != nil {
		log.Fatalf("jwks failed: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("/", a.handlePage)
	mux.HandleFunc("/login", a.handleLogin)
	mux.HandleFunc("/register", a.handleRegister)
	mux.HandleFunc("/account", a.handleAccount)
	mux.HandleFunc("/account/password", a.handlePassword)
	mux.HandleFunc("/callback", a.handleCallback)
	mux.HandleFunc("/logout", a.handleLogout)
	mux.HandleFunc("/backchannel-logout", a.handleBackchannel)
	mux.HandleFunc("/api/me", a.handleMe)
	mux.HandleFunc("/refresh", a.handleRefresh)
	mux.HandleFunc("/test/state", a.handleState)
	mux.HandleFunc("/test/delivery", a.handleDelivery)
	mux.HandleFunc("/api/service/v1/hosted-account/status", a.handleAccountStatus)
	mux.HandleFunc("/api/service/v1/current-subscription", a.handleCurrentSubscription)

	log.Printf("test OIDC client listening on :%s (issuer %s)", cfg.port, cfg.issuer)
	if err := http.ListenAndServe(":"+cfg.port, mux); err != nil {
		log.Fatal(err)
	}
}

func (a *app) discover() error {
	response, err := http.Get(a.cfg.issuer + "/.well-known/openid-configuration")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("discovery status %d", response.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&a.dis); err != nil {
		return err
	}
	if a.dis.JWKSURI == "" || a.dis.TokenEndpoint == "" || a.dis.AuthorizationEndpoint == "" {
		return fmt.Errorf("discovery is missing required endpoints")
	}
	return nil
}

func (a *app) loadKeys() error {
	response, err := http.Get(a.dis.JWKSURI)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var set struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&set); err != nil {
		return err
	}
	for _, key := range set.Keys {
		if key.Kty != "RSA" {
			continue
		}
		n, err := base64.RawURLEncoding.DecodeString(key.N)
		if err != nil {
			return err
		}
		e, err := base64.RawURLEncoding.DecodeString(key.E)
		if err != nil {
			return err
		}
		a.keys[key.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	if len(a.keys) == 0 {
		return fmt.Errorf("no RSA keys in JWKS")
	}
	return nil
}

func (a *app) handleLogin(w http.ResponseWriter, r *http.Request) {
	a.startLogin(w, r, "")
}

// handleRegister models the hosted cabinet registration entry point. It never
// resolves the continuation or accepts a return URL from the browser: it binds
// the handle to this registration flow and, after the cabinet's own OIDC
// sign-in, sends it back to the configured ThingAtlas resume URL.
func (a *app) handleRegister(w http.ResponseWriter, r *http.Request) {
	continuation := r.URL.Query().Get("continuation")
	if continuation == "" {
		http.Error(w, "missing continuation", http.StatusBadRequest)
		return
	}
	if a.currentSession(r) != nil {
		a.redirectToResume(w, r, continuation)
		return
	}
	a.startLogin(w, r, continuation)
}

func (a *app) redirectToResume(w http.ResponseWriter, r *http.Request, continuation string) {
	target, err := url.Parse(a.cfg.resumeURL)
	if err != nil {
		http.Error(w, "invalid resume URL", http.StatusInternalServerError)
		return
	}
	query := target.Query()
	query.Set("continuation", continuation)
	target.RawQuery = query.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func (a *app) startLogin(w http.ResponseWriter, r *http.Request, continuation string) {
	stateValue := randomID(24)
	nonce := randomID(24)
	verifier := randomID(48)
	a.mu.Lock()
	a.pending[stateValue] = pendingAuth{
		nonce:        nonce,
		verifier:     verifier,
		continuation: continuation,
		expires:      time.Now().Add(10 * time.Minute),
	}
	a.mu.Unlock()

	params := url.Values{
		"client_id":             {a.cfg.clientID},
		"response_type":         {"code"},
		"scope":                 {"openid email"},
		"redirect_uri":          {a.cfg.redirectURI},
		"state":                 {stateValue},
		"nonce":                 {nonce},
		"code_challenge":        {pkceChallenge(verifier)},
		"code_challenge_method": {"S256"},
	}
	http.Redirect(w, r, a.dis.AuthorizationEndpoint+"?"+params.Encode(), http.StatusFound)
}

func (a *app) handleCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	stateValue := query.Get("state")
	a.mu.Lock()
	pending, ok := a.pending[stateValue]
	delete(a.pending, stateValue)
	a.mu.Unlock()
	if !ok || time.Now().After(pending.expires) {
		http.Error(w, "unknown or expired login state", http.StatusBadRequest)
		return
	}
	if providerError := query.Get("error"); providerError != "" {
		http.Error(w, "provider error: "+providerError, http.StatusForbidden)
		return
	}
	code := query.Get("code")
	if code == "" {
		http.Error(w, "missing code", http.StatusBadRequest)
		return
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {a.cfg.redirectURI},
		"code_verifier": {pending.verifier},
		"client_id":     {a.cfg.clientID},
		"client_secret": {a.cfg.clientSecret},
	}
	var tokens struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
	}
	if err := postFormJSON(a.dis.TokenEndpoint, form, &tokens); err != nil {
		http.Error(w, "token exchange failed", http.StatusBadGateway)
		return
	}
	claims, err := a.verifyJWT(tokens.IDToken, pending.nonce)
	if err != nil {
		http.Error(w, "id_token rejected: "+err.Error(), http.StatusForbidden)
		return
	}
	sid, _ := claims["sid"].(string)
	subject, _ := claims["sub"].(string)
	email, _ := claims["email"].(string)
	if sid == "" || subject == "" {
		http.Error(w, "id_token lacks sid or sub", http.StatusForbidden)
		return
	}

	id := randomID(32)
	a.mu.Lock()
	a.sessions[id] = &session{
		ID: id, Subject: subject, SID: sid, Email: email,
		IDToken: tokens.IDToken, AccessToken: tokens.AccessToken, RefreshToken: tokens.RefreshToken,
		CreatedAt: time.Now(),
	}
	a.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name: a.cfg.cookieName, Value: id, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	if pending.continuation != "" {
		a.redirectToResume(w, r, pending.continuation)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

func (a *app) handleLogout(w http.ResponseWriter, r *http.Request) {
	session := a.currentSession(r)
	http.SetCookie(w, &http.Cookie{
		Name: a.cfg.cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	if session == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	a.revoke(session, "rp_initiated_logout")
	if a.dis.EndSessionEndpoint == "" {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	params := url.Values{
		"client_id":                {a.cfg.clientID},
		"post_logout_redirect_uri": {a.cfg.publicURL + "/"},
		"id_token_hint":            {session.IDToken},
	}
	http.Redirect(w, r, a.dis.EndSessionEndpoint+"?"+params.Encode(), http.StatusFound)
}

func (a *app) handleBackchannel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	a.back.Received++
	drop := a.drop
	if drop {
		a.back.Dropped++
	}
	a.mu.Unlock()
	if drop {
		http.Error(w, "controlled back-channel loss", http.StatusServiceUnavailable)
		return
	}

	raw := r.PostFormValue("logout_token")
	claims, err := a.verifyJWT(raw, "")
	if err != nil || !hasBackchannelEvent(claims) || claims["nonce"] != nil {
		a.recordBackchannelFailure()
		http.Error(w, "invalid logout token", http.StatusBadRequest)
		return
	}
	jti, _ := claims["jti"].(string)
	sid, _ := claims["sid"].(string)
	sub, _ := claims["sub"].(string)
	if jti == "" || (sid == "" && sub == "") {
		a.recordBackchannelFailure()
		http.Error(w, "logout token lacks jti or scope", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	if a.jti[jti] {
		a.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	a.jti[jti] = true
	a.mu.Unlock()

	applied := 0
	if sid != "" {
		applied = a.revokeBySID(sid, "backchannel_sid")
	} else {
		iat := unixClaim(claims["iat"])
		applied = a.revokeBySubject(sub, iat, "backchannel_subject")
	}
	a.mu.Lock()
	a.back.Applied += applied
	if applied == 0 {
		a.back.Ignored++
	}
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revoked": applied})
}

func (a *app) handleMe(w http.ResponseWriter, r *http.Request) {
	session := a.currentSession(r)
	if session == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "reason": "no session"})
		return
	}
	a.mu.Lock()
	revoked, reason := session.Revoked, session.RevokeReason
	sub, sid, email := session.Subject, session.SID, session.Email
	a.mu.Unlock()
	if revoked {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "reason": reason})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sub": sub, "sid": sid, "email": email})
}

func (a *app) handleRefresh(w http.ResponseWriter, r *http.Request) {
	session := a.currentSession(r)
	if session == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "reason": "no session"})
		return
	}
	a.mu.Lock()
	refreshToken := session.RefreshToken
	revoked := session.Revoked
	a.mu.Unlock()
	if revoked {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "reason": "revoked"})
		return
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {a.cfg.clientID},
		"client_secret": {a.cfg.clientSecret},
	}
	var tokens struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
	}
	if err := postFormJSON(a.dis.TokenEndpoint, form, &tokens); err != nil {
		a.revoke(session, "refresh_failed")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "reason": "refresh_failed"})
		return
	}
	a.mu.Lock()
	session.AccessToken = tokens.AccessToken
	if tokens.RefreshToken != "" {
		session.RefreshToken = tokens.RefreshToken
	}
	if tokens.IDToken != "" {
		session.IDToken = tokens.IDToken
	}
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "refreshed": true})
}

func (a *app) handlePage(w http.ResponseWriter, r *http.Request) {
	session := a.currentSession(r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if session == nil {
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>ThingAtlas test client</title></head>
<body><h1>ThingAtlas test client</h1><p data-testid="signed-out">Signed out.</p>
<p><a id="login" href="/login">Sign in with the test provider</a></p></body></html>`)
		return
	}
	a.mu.Lock()
	revoked, reason := session.Revoked, session.RevokeReason
	sub, sid, email := session.Subject, session.SID, session.Email
	a.mu.Unlock()
	if revoked {
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>ThingAtlas test client</title></head>
<body><h1>ThingAtlas test client</h1><p data-testid="signed-out">Signed out: %s.</p>
<p><a id="login" href="/login">Sign in again</a></p></body></html>`, html.EscapeString(reason))
		return
	}
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>ThingAtlas test client</title></head>
<body><h1>ThingAtlas test client</h1>
<p data-testid="signed-in">Signed in as %s.</p>
<p>Subject: <code id="subject">%s</code> · sid: <code id="sid">%s</code></p>
<p><a id="logout" href="/logout">Log out</a> · <a id="refresh" href="/refresh">Refresh</a> · <a id="me" href="/api/me">Protected API</a></p>
</body></html>`, html.EscapeString(email), html.EscapeString(sub), html.EscapeString(sid))
}

// handleAccount models the cabinet's account home. The core links the sidebar
// email here so a hosted user leaves the inventory for personal settings.
func (a *app) handleAccount(w http.ResponseWriter, r *http.Request) {
	a.renderCabinetPage(w, r, "cabinet-account", "Cabinet account")
}

// handlePassword models the cabinet's stable password screen. ThingAtlas links
// to it from the hosted profile; the cabinet owns the actual credential flow.
func (a *app) handlePassword(w http.ResponseWriter, r *http.Request) {
	a.renderCabinetPage(w, r, "cabinet-password", "Change password")
}

func (a *app) renderCabinetPage(w http.ResponseWriter, r *http.Request, testID, title string) {
	email := "signed-out"
	if session := a.currentSession(r); session != nil {
		email = session.Email
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>%s</title></head>
<body><h1 data-testid="%s">%s</h1>
<p data-testid="%s-email">%s</p></body></html>`,
		html.EscapeString(title), html.EscapeString(testID), html.EscapeString(title),
		html.EscapeString(testID), html.EscapeString(email))
}

func (a *app) handleState(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	sessions := make([]map[string]any, 0, len(a.sessions))
	for _, s := range a.sessions {
		sessions = append(sessions, map[string]any{
			"sub": s.Subject, "sid": s.SID, "createdAt": s.CreatedAt, "revoked": s.Revoked,
			"revokedAt": s.RevokedAt, "revokeReason": s.RevokeReason,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"backchannel": a.back, "drop": a.drop, "sessions": sessions})
}

func (a *app) handleDelivery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Drop *bool `json:"drop"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Drop == nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	a.drop = *body.Drop
	a.mu.Unlock()
	a.handleState(w, r)
}

func bearerMatches(header, expected string) bool {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || expected == "" {
		return false
	}
	gotHash := sha256.Sum256([]byte(token))
	wantHash := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) == 1
}

func decodeServiceIdentity(r *http.Request) (string, string, bool) {
	var body struct {
		Iss string `json:"iss"`
		Sub string `json:"sub"`
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		return "", "", false
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return "", "", false
	}
	if body.Iss == "" || body.Sub == "" {
		return "", "", false
	}
	return body.Iss, body.Sub, true
}

func (a *app) setServiceHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func (a *app) keycloakAdminBase() (string, string, error) {
	parsed, err := url.Parse(a.cfg.issuer)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", "", fmt.Errorf("invalid issuer")
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) < 2 || parts[0] != "realms" || parts[1] == "" {
		return "", "", fmt.Errorf("issuer has no realm")
	}
	return parsed.Scheme + "://" + parsed.Host, parts[1], nil
}

func (a *app) keycloakAdminToken() (string, error) {
	a.kcMu.Lock()
	defer a.kcMu.Unlock()
	if a.kcToken != "" && time.Now().Before(a.kcExpires) {
		return a.kcToken, nil
	}
	if a.cfg.keycloakAdminPassword == "" {
		return "", errors.New("admin credential is not configured")
	}
	base, _, err := a.keycloakAdminBase()
	if err != nil {
		return "", err
	}
	tokenEndpoint := base + "/realms/master/protocol/openid-connect/token"
	form := url.Values{
		"grant_type": {"password"},
		"client_id":  {"admin-cli"},
		"username":   {a.cfg.keycloakAdminUser},
		"password":   {a.cfg.keycloakAdminPassword},
	}
	var payload struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := postFormJSON(tokenEndpoint, form, &payload); err != nil {
		return "", err
	}
	if payload.AccessToken == "" {
		return "", errors.New("admin token response is empty")
	}
	ttl := payload.ExpiresIn - 30
	if ttl < 30 {
		ttl = 30
	}
	a.kcToken = payload.AccessToken
	a.kcExpires = time.Now().Add(time.Duration(ttl) * time.Second)
	return a.kcToken, nil
}

func (a *app) keycloakGet(url string) (int, []byte, error) {
	token, err := a.keycloakAdminToken()
	if err != nil {
		return 0, nil, err
	}
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return response.StatusCode, nil, err
	}
	return response.StatusCode, body, nil
}

func (a *app) keycloakAccountAllowed(subject string) (bool, error) {
	base, realm, err := a.keycloakAdminBase()
	if err != nil {
		return false, err
	}
	usersBase := base + "/admin/realms/" + url.PathEscape(realm) + "/users/" + url.PathEscape(subject)
	status, body, err := a.keycloakGet(usersBase)
	if err != nil {
		return false, err
	}
	if status == http.StatusNotFound {
		return false, nil
	}
	if status != http.StatusOK {
		return false, fmt.Errorf("user lookup status %d", status)
	}
	var profile struct {
		ID            string `json:"id"`
		Enabled       *bool  `json:"enabled"`
		Email         string `json:"email"`
		EmailVerified *bool  `json:"emailVerified"`
	}
	if err := json.Unmarshal(body, &profile); err != nil {
		return false, err
	}
	if profile.ID == "" || profile.ID != subject || profile.Enabled == nil ||
		profile.EmailVerified == nil || strings.TrimSpace(profile.Email) == "" {
		return false, errors.New("incomplete account representation")
	}

	status, body, err = a.keycloakGet(usersBase + "/role-mappings/realm")
	if err != nil {
		return false, err
	}
	if status != http.StatusOK {
		return false, fmt.Errorf("role mapping status %d", status)
	}
	var roles []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &roles); err != nil {
		return false, err
	}
	registered := false
	for _, role := range roles {
		if role.Name == "registration_complete" {
			registered = true
			break
		}
	}
	return *profile.Enabled && *profile.EmailVerified && registered, nil
}

func (a *app) handleAccountStatus(w http.ResponseWriter, r *http.Request) {
	a.setServiceHeaders(w)
	if a.cfg.accountStatusToken == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !bearerMatches(r.Header.Get("Authorization"), a.cfg.accountStatusToken) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	issuer, subject, ok := decodeServiceIdentity(r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	if issuer != a.cfg.issuer {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	allowed, err := a.keycloakAccountAllowed(subject)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "account_status_unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"allowed": allowed})
}

func (a *app) handleCurrentSubscription(w http.ResponseWriter, r *http.Request) {
	a.setServiceHeaders(w)
	if a.cfg.subscriptionToken == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !bearerMatches(r.Header.Get("Authorization"), a.cfg.subscriptionToken) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	issuer, _, ok := decodeServiceIdentity(r)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_customer_key"})
		return
	}
	if issuer != a.cfg.issuer || a.cfg.instanceID == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "subscription_not_found"})
		return
	}
	periodEnd := time.Now().UTC().Add(30 * 24 * time.Hour).Format("2006-01-02T15:04:05.000Z")
	writeJSON(w, http.StatusOK, map[string]any{
		"instanceId": a.cfg.instanceID,
		"plan": map[string]any{
			"planId":        "11111111-1111-4111-8111-111111111111",
			"planVersionId": "22222222-2222-4222-8222-222222222222",
			"revision":      1,
			"name":          "Stand plan",
			"description":   "Test-only plan for the hosted stand",
			"priceKopecks":  0,
			"limits": map[string]any{
				"items":           5000,
				"attachmentBytes": 3221225472,
				"collectionSlots": 10,
				"guests":          nil,
			},
			"trial": false,
		},
		"state":               "active",
		"currentPeriodEndsAt": periodEnd,
	})
}

func (a *app) currentSession(r *http.Request) *session {
	cookie, err := r.Cookie(a.cfg.cookieName)
	if err != nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.sessions[cookie.Value]
	if s == nil || s.Revoked {
		return nil
	}
	return s
}

func (a *app) revoke(session *session, reason string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if session.Revoked {
		return
	}
	session.Revoked = true
	session.RevokedAt = time.Now()
	session.RevokeReason = reason
}

func (a *app) revokeBySID(sid, reason string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	count := 0
	for _, s := range a.sessions {
		if s.SID == sid && !s.Revoked {
			s.Revoked = true
			s.RevokedAt = time.Now()
			s.RevokeReason = reason
			count++
		}
	}
	return count
}

func (a *app) revokeBySubject(subject string, iat int64, reason string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	count := 0
	for _, s := range a.sessions {
		if s.Subject == subject && !s.Revoked && s.CreatedAt.Unix() < iat {
			s.Revoked = true
			s.RevokedAt = time.Now()
			s.RevokeReason = reason
			count++
		}
	}
	return count
}

func (a *app) recordBackchannelFailure() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.back.Failed++
}

func (a *app) verifyJWT(raw, expectedNonce string) (map[string]any, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("malformed token")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, err
	}
	if header.Alg != "RS256" {
		return nil, fmt.Errorf("unsupported alg")
	}
	key := a.keys[header.Kid]
	if key == nil {
		return nil, fmt.Errorf("unknown key")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature); err != nil {
		return nil, fmt.Errorf("signature")
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var claims map[string]any
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, err
	}
	if issuer, _ := claims["iss"].(string); issuer != a.cfg.issuer {
		return nil, fmt.Errorf("issuer")
	}
	if !audienceContains(claims["aud"], a.cfg.clientID) {
		return nil, fmt.Errorf("audience")
	}
	if unixClaim(claims["exp"]) <= time.Now().Unix() {
		return nil, fmt.Errorf("expired")
	}
	if expectedNonce != "" {
		nonce, _ := claims["nonce"].(string)
		if nonce != expectedNonce {
			return nil, fmt.Errorf("nonce")
		}
	}
	return claims, nil
}

func hasBackchannelEvent(claims map[string]any) bool {
	events, ok := claims["events"].(map[string]any)
	if !ok {
		return false
	}
	_, ok = events[backchannelEvent]
	return ok
}

func audienceContains(value any, clientID string) bool {
	switch typed := value.(type) {
	case string:
		return typed == clientID
	case []any:
		for _, item := range typed {
			if text, ok := item.(string); ok && text == clientID {
				return true
			}
		}
	}
	return false
}

func unixClaim(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case int64:
		return typed
	case json.Number:
		n, _ := typed.Int64()
		return n
	default:
		return 0
	}
}

func postFormJSON(endpoint string, form url.Values, out any) error {
	response, err := http.PostForm(endpoint, form)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", response.StatusCode)
	}
	return json.Unmarshal(body, out)
}

func pkceChallenge(verifier string) string {
	digest := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func randomID(bytes int) string {
	buffer := make([]byte, bytes)
	if _, err := rand.Read(buffer); err != nil {
		panic(err)
	}
	return hex.EncodeToString(buffer)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func mustEnv(name string) string {
	value := os.Getenv(name)
	if value == "" {
		log.Fatalf("%s is required", name)
	}
	return value
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
