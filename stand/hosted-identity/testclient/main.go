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
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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
}

func main() {
	cfg := config{
		issuer:       mustEnv("ISSUER"),
		clientID:     mustEnv("CLIENT_ID"),
		clientSecret: mustEnv("CLIENT_SECRET"),
		publicURL:    strings.TrimSuffix(mustEnv("PUBLIC_URL"), "/"),
		cookieName:   env("COOKIE_NAME", "thingatlas_test_session"),
		port:         env("PORT", "8080"),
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
