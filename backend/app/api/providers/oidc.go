package providers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/samber/lo"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"golang.org/x/oauth2"
)

type OIDCProvider struct {
	service        *services.UserService
	hostedSessions *services.HostedSessionService
	config         *config.OIDCConf
	options        *config.Options
	cookieSecure   bool
	hostedIdentity bool
	provider       *oidc.Provider
	verifier       *oidc.IDTokenVerifier
	endpoint       oauth2.Endpoint

	introspectionEndpoint string
	endSessionEndpoint    string
	httpClient            *http.Client
}

const (
	hostedRegistrationRole = "registration_complete"
	// oidcInvitationCookie binds an addressed invitation to the OIDC
	// transaction started for it. It holds an invitation ID, not the raw
	// invitation credential, and is never placed in the OAuth state.
	oidcInvitationCookie = "oidc_invitation"
	// oidcReturnToCookie keeps the internal page that started this OIDC
	// transaction. It is validated again on return so a browser parameter
	// cannot turn the callback into an open redirect.
	oidcReturnToCookie = "oidc_return_to"
	// oidcSilentCookie marks a non-interactive attempt so a callback failure
	// returns to the app login screen instead of a generic error page.
	oidcSilentCookie = "oidc_silent"
	// oidcReturnToLimit bounds the stored return path.
	oidcReturnToLimit = 2048
)

// OIDCFlowOptions carries the per-transaction behavior for an OIDC flow.
type OIDCFlowOptions struct {
	// InvitationID binds the transaction to one addressed invitation.
	InvitationID uuid.UUID
	// Silent asks the provider not to prompt, so an existing provider browser
	// session can complete the transaction without interaction.
	Silent bool
	// ReturnTo is the same-origin path to open after a successful sign-in.
	ReturnTo string
}

// SafeReturnPath accepts only a same-origin path as a post-authentication
// redirect target. Absolute and protocol-relative addresses, backslashes and
// control characters are rejected so the callback cannot send the browser to
// another origin.
func SafeReturnPath(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > oidcReturnToLimit {
		return "", false
	}
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "", false
	}
	if strings.ContainsAny(raw, "\\\r\n\t") {
		return "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.User != nil {
		return "", false
	}
	if !strings.HasPrefix(parsed.Path, "/") {
		return "", false
	}
	target := parsed.EscapedPath()
	if parsed.RawQuery != "" {
		target += "?" + parsed.RawQuery
	}
	if parsed.Fragment != "" {
		target += "#" + parsed.EscapedFragment()
	}
	return target, true
}

// CookieDomain returns the Domain attribute for an auth cookie. Browsers
// reject the attribute for a bare host such as localhost or an IP literal,
// so those cookies must stay host-only.
func CookieDomain(host string) string {
	host = noPort(host)
	if host == "localhost" || net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		return ""
	}
	return host
}

type OIDCClaims struct {
	Email         string
	Groups        []string
	Name          string
	Subject       string
	Issuer        string
	SessionID     string
	EmailVerified *bool
}

func NewOIDCProvider(service *services.UserService, hostedSessions *services.HostedSessionService, config *config.OIDCConf, options *config.Options, cookieSecure bool, hostedIdentity bool) (*OIDCProvider, error) {
	if !config.Enabled {
		return nil, fmt.Errorf("OIDC is not enabled")
	}

	// Validate required configuration
	if config.ClientID == "" {
		return nil, fmt.Errorf("OIDC client ID is required when OIDC is enabled (set HBOX_OIDC_CLIENT_ID)")
	}
	if config.ClientSecret == "" {
		return nil, fmt.Errorf("OIDC client secret is required when OIDC is enabled (set HBOX_OIDC_CLIENT_SECRET)")
	}
	if config.IssuerURL == "" {
		return nil, fmt.Errorf("OIDC issuer URL is required when OIDC is enabled (set HBOX_OIDC_ISSUER_URL)")
	}

	// Attempt to create OIDC provider with retry logic for Docker Compose environments
	// Retries up to 4 times with exponential backoff delays
	var provider *oidc.Provider
	var err error
	maxRetries := 4
	delays := []time.Duration{0, 500 * time.Millisecond, 2 * time.Second, 5 * time.Second}

	for attempt := 1; attempt <= maxRetries; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), config.RequestTimeout)
		provider, err = oidc.NewProvider(ctx, config.IssuerURL)
		cancel()

		if err == nil {
			// Success on this attempt
			if attempt > 1 {
				log.Info().Str("event", oplog.EventHostedOIDC).Int("attempt", attempt).Msg("OIDC provider initialized successfully after retry")
			}
			break
		}

		// Log the error and prepare for retry if we have more attempts
		if attempt < maxRetries {
			delay := delays[attempt-1]
			log.Warn().Str("event", oplog.EventHostedOIDC).
				Str("error_type", oplog.ErrorType(err)).
				Int("attempt", attempt).
				Str("code", "discovery_retry").
				Msg("failed to create OIDC provider, retrying...")
			time.Sleep(delay)
		}
	}

	if err != nil {
		return nil, fmt.Errorf("failed to create OIDC provider from issuer URL after %d attempts: %w", maxRetries, err)
	}

	// Create ID token verifier
	verifier := provider.Verifier(&oidc.Config{
		ClientID: config.ClientID,
	})

	log.Info().Str("event", oplog.EventHostedOIDC).
		Str("code", "initialized").
		Msg("OIDC provider initialized successfully with discovery")

	p := &OIDCProvider{
		service:        service,
		hostedSessions: hostedSessions,
		config:         config,
		options:        options,
		cookieSecure:   cookieSecure,
		hostedIdentity: hostedIdentity,
		provider:       provider,
		verifier:       verifier,
		endpoint:       provider.Endpoint(),
		httpClient:     &http.Client{Timeout: config.RequestTimeout},
	}

	var metadata struct {
		IntrospectionEndpoint string `json:"introspection_endpoint"`
		EndSessionEndpoint    string `json:"end_session_endpoint"`
	}
	if err := provider.Claims(&metadata); err == nil {
		p.introspectionEndpoint = metadata.IntrospectionEndpoint
		p.endSessionEndpoint = metadata.EndSessionEndpoint
	}

	if hostedIdentity && hostedSessions != nil {
		hostedSessions.SetIntrospector(p)
		hostedSessions.SetRefresher(p)
		hostedSessions.SetLease(config.SessionLease)
		if p.introspectionEndpoint == "" {
			log.Warn().Str("event", oplog.EventHostedOIDC).Msg("hosted identity: provider discovery has no introspection_endpoint; hosted sessions cannot be verified")
		}
		if p.endSessionEndpoint == "" {
			log.Warn().Str("event", oplog.EventHostedOIDC).Msg("hosted identity: provider discovery has no end_session_endpoint; RP-initiated logout cannot end the provider session")
		}
	}

	log.Info().Str("event", oplog.EventHostedOIDC).
		Bool("hosted", hostedIdentity).
		Str("code", "metadata_loaded").
		Msg("OIDC provider metadata loaded")

	return p, nil
}

func (p *OIDCProvider) Name() string {
	return "oidc"
}

// Authenticate implements the AuthProvider interface but is not used for OIDC
// OIDC uses dedicated endpoints: GET /api/v1/users/login/oidc and GET /api/v1/users/login/oidc/callback
func (p *OIDCProvider) Authenticate(w http.ResponseWriter, r *http.Request) (services.UserAuthTokenDetail, error) {
	_ = w
	_ = r
	return services.UserAuthTokenDetail{}, fmt.Errorf("OIDC authentication uses dedicated endpoints: /api/v1/users/login/oidc")
}

// AuthenticateWithBaseURL is the main authentication method that requires baseURL
// Called from handleCallback after state, nonce, and PKCE verification
func (p *OIDCProvider) AuthenticateWithBaseURL(baseURL, expectedNonce, pkceVerifier string, _ http.ResponseWriter, r *http.Request) (services.UserAuthTokenDetail, error) {
	return p.authenticateWithInvitation(baseURL, expectedNonce, pkceVerifier, uuid.Nil, r)
}

func (p *OIDCProvider) authenticateWithInvitation(baseURL, expectedNonce, pkceVerifier string, invitationID uuid.UUID, r *http.Request) (services.UserAuthTokenDetail, error) {
	code := r.URL.Query().Get("code")
	if code == "" {
		return services.UserAuthTokenDetail{}, fmt.Errorf("missing authorization code")
	}

	// Get OAuth2 config for this request
	oauth2Config := p.getOAuth2Config(baseURL)

	// Exchange code for token with timeout and PKCE verifier
	ctx, cancel := context.WithTimeout(r.Context(), p.config.RequestTimeout)
	defer cancel()

	token, err := oauth2Config.Exchange(ctx, code, oauth2.SetAuthURLParam("code_verifier", pkceVerifier))
	if err != nil {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "code_exchange_failed").
			Msg("OIDC code exchange failed")
		return services.UserAuthTokenDetail{}, fmt.Errorf("failed to exchange code for token")
	}

	// Extract ID token
	idToken, ok := token.Extra("id_token").(string)
	if !ok {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "missing_id_token").
			Msg("OIDC response has no id_token")
		return services.UserAuthTokenDetail{}, fmt.Errorf("no id_token in response")
	}

	// Parse and validate the ID token using the library's verifier with timeout
	verifyCtx, verifyCancel := context.WithTimeout(r.Context(), p.config.RequestTimeout)
	defer verifyCancel()

	idTokenStruct, err := p.verifier.Verify(verifyCtx, idToken)
	if err != nil {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "id_token_verify_failed").
			Msg("OIDC id_token verification failed")
		return services.UserAuthTokenDetail{}, fmt.Errorf("failed to verify ID token")
	}

	// Extract claims from the verified token using dynamic parsing
	var rawClaims map[string]interface{}
	if err := idTokenStruct.Claims(&rawClaims); err != nil {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "claims_extract_failed").
			Msg("OIDC id_token claims could not be read")
		return services.UserAuthTokenDetail{}, fmt.Errorf("failed to extract claims from ID token")
	}

	// The nonce is only meaningful when it comes from the ID token itself.
	if err := verifyOIDCNonce(r.Context(), rawClaims, expectedNonce); err != nil {
		return services.UserAuthTokenDetail{}, err
	}

	if p.hostedIdentity {
		claims, err := p.parseHostedClaims(rawClaims, idTokenStruct)
		if err != nil {
			oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "claims_rejected").
				Msg("hosted OIDC claims rejected")
			return services.UserAuthTokenDetail{}, err
		}

		expiresAt := token.Expiry
		if expiresAt.IsZero() {
			expiresAt = time.Now().Add(5 * time.Minute)
		}
		sessionToken, err := p.service.LoginHostedIdentityWithSession(
			r.Context(),
			claims.Issuer,
			claims.Subject,
			claims.Email,
			claims.Name,
			claims.SessionID,
			token.AccessToken,
			token.RefreshToken,
			idToken,
			expiresAt,
		)
		if err != nil {
			oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "login_failed").
				Msg("hosted OIDC login failed")
			return services.UserAuthTokenDetail{}, fmt.Errorf("hosted OIDC login failed: %w", err)
		}
		if invitationID != uuid.Nil && sessionToken.HostedSessionID != uuid.Nil {
			emailVerified := claims.EmailVerified != nil && *claims.EmailVerified
			if bindErr := p.bindInvitation(r.Context(), sessionToken.HostedSessionID, invitationID, claims.Email, emailVerified); bindErr != nil {
				// The user is already signed in. Do not turn a failed binding
				// into a sign-in failure; acceptance will simply be refused.
				oplog.Warn(r.Context(), oplog.EventHostedInvitation).Str("code", "binding_failed").
					Msg("hosted invitation could not be bound to the session")
				sessionToken.InvitationBindingFailed = true
			} else {
				oplog.Info(r.Context(), oplog.EventHostedInvitation).Str("code", "bound").
					Msg("hosted invitation bound to the session")
				sessionToken.InvitationID = invitationID
			}
		}
		oplog.Info(r.Context(), oplog.EventHostedOIDC).Str("code", "success").
			Msg("hosted OIDC sign-in completed")
		return sessionToken, nil
	}

	// Attempt to retrieve UserInfo claims; use them as primary, fallback to ID token claims.
	finalClaims := rawClaims
	userInfoCtx, uiCancel := context.WithTimeout(r.Context(), p.config.RequestTimeout)
	defer uiCancel()

	userInfo, uiErr := p.provider.UserInfo(userInfoCtx, oauth2.StaticTokenSource(token))
	if uiErr != nil {
		oplog.Debug(r.Context(), oplog.EventHostedOIDC).Str("code", "userinfo_fallback").
			Msg("OIDC UserInfo fetch failed; falling back to ID token claims")
	} else {
		var uiClaims map[string]interface{}
		if err := userInfo.Claims(&uiClaims); err != nil {
			oplog.Debug(r.Context(), oplog.EventHostedOIDC).Str("code", "userinfo_decode_fallback").
				Msg("failed to decode UserInfo claims; falling back to ID token claims")
		} else {
			finalClaims = mergeOIDCClaims(uiClaims, rawClaims) // UserInfo first, then fill gaps from ID token
			oplog.Debug(r.Context(), oplog.EventHostedOIDC).Str("code", "claims_merged").
				Int("userinfo_claims", len(uiClaims)).Int("id_token_claims", len(rawClaims)).Int("merged_claims", len(finalClaims)).
				Msg("merged UserInfo and ID token claims")
		}
	}

	// Parse claims using configurable claim names (after merge)
	claims, err := p.parseOIDCClaims(finalClaims)
	if err != nil {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "claims_parse_failed").
			Msg("failed to parse OIDC claims")
		return services.UserAuthTokenDetail{}, fmt.Errorf("failed to parse OIDC claims: %w", err)
	}

	// Check if email is verified
	if p.config.VerifyEmail {
		if claims.EmailVerified == nil {
			return services.UserAuthTokenDetail{}, fmt.Errorf("email verification status not found in token claims")
		}

		if !*claims.EmailVerified {
			return services.UserAuthTokenDetail{}, fmt.Errorf("email not verified")
		}
	}

	// Check group authorization if configured
	if p.config.AllowedGroups != "" {
		allowedGroups := strings.Split(p.config.AllowedGroups, ",")
		if !p.hasAllowedGroup(claims.Groups, allowedGroups) {
			oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "not_in_allowed_groups").
				Msg("OIDC user is not in the allowed groups")
			return services.UserAuthTokenDetail{}, fmt.Errorf("user not in allowed groups")
		}
	}

	// Determine username from claims
	email := claims.Email
	if email == "" {
		return services.UserAuthTokenDetail{}, fmt.Errorf("no email found in token claims")
	}
	if claims.Subject == "" {
		return services.UserAuthTokenDetail{}, fmt.Errorf("no subject (sub) claim present")
	}
	if claims.Issuer == "" {
		claims.Issuer = p.config.IssuerURL // fallback to configured issuer, though spec requires 'iss'
	}

	// Use the dedicated OIDC login method (issuer + subject identity)
	sessionToken, err := p.service.LoginOIDC(r.Context(), claims.Issuer, claims.Subject, email, claims.Name)
	if err != nil {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "login_failed").
			Msg("OIDC login failed")
		return services.UserAuthTokenDetail{}, fmt.Errorf("OIDC login failed: %w", err)
	}

	oplog.Info(r.Context(), oplog.EventHostedOIDC).Str("code", "success").
		Msg("OIDC sign-in completed")
	return sessionToken, nil
}

func (p *OIDCProvider) parseOIDCClaims(rawClaims map[string]interface{}) (OIDCClaims, error) {
	var claims OIDCClaims

	// Parse email claim
	key := p.config.EmailClaim
	if key == "" {
		key = "email"
	}
	if emailValue, exists := rawClaims[key]; exists {
		if email, ok := emailValue.(string); ok {
			claims.Email = email
		}
	}

	// Parse email_verified claim
	if p.config.VerifyEmail {
		key = p.config.EmailVerifiedClaim
		if key == "" {
			key = "email_verified"
		}
		if emailVerifiedValue, exists := rawClaims[key]; exists {
			switch v := emailVerifiedValue.(type) {
			case bool:
				claims.EmailVerified = &v
			case string:
				if b, err := strconv.ParseBool(v); err == nil {
					claims.EmailVerified = &b
				}
			}
		}
	}

	// Parse name claim
	key = p.config.NameClaim
	if key == "" {
		key = "name"
	}
	if nameValue, exists := rawClaims[key]; exists {
		if name, ok := nameValue.(string); ok {
			claims.Name = name
		}
	}

	// Parse groups claim
	key = p.config.GroupClaim
	if key == "" {
		key = "groups"
	}
	if groupsValue, exists := rawClaims[key]; exists {
		switch groups := groupsValue.(type) {
		case []interface{}:
			claims.Groups = lo.FilterMap(groups, func(group interface{}, _ int) (string, bool) {
				groupStr, ok := group.(string)
				return groupStr, ok
			})
		case []string:
			claims.Groups = groups
		case string:
			// Single group as string
			claims.Groups = []string{groups}
		}
	}

	// Parse subject claim (always "sub")
	if subValue, exists := rawClaims["sub"]; exists {
		if subject, ok := subValue.(string); ok {
			claims.Subject = subject
		}
	}
	// Parse issuer claim ("iss")
	if issValue, exists := rawClaims["iss"]; exists {
		if iss, ok := issValue.(string); ok {
			claims.Issuer = iss
		}
	}

	return claims, nil
}

// parseHostedClaims enforces the hosted identity contract v1 on the ID token
// itself. UserInfo is deliberately not consulted: the registration marker,
// verified email, audience and session binding must come from the validated
// ID token that established this application session.
func (p *OIDCProvider) parseHostedClaims(rawClaims map[string]interface{}, token *oidc.IDToken) (OIDCClaims, error) {
	claims := OIDCClaims{
		Issuer:  token.Issuer,
		Subject: token.Subject,
	}

	if token.Issuer != p.config.IssuerURL {
		return OIDCClaims{}, fmt.Errorf("unexpected issuer")
	}
	if token.Subject == "" {
		return OIDCClaims{}, fmt.Errorf("missing subject")
	}
	if !lo.Contains(token.Audience, p.config.ClientID) {
		return OIDCClaims{}, fmt.Errorf("unexpected audience")
	}

	authorizedParty, _ := rawClaims["azp"].(string)
	if authorizedParty != "" && authorizedParty != p.config.ClientID {
		return OIDCClaims{}, fmt.Errorf("unexpected authorized party")
	}
	if len(token.Audience) > 1 && authorizedParty != p.config.ClientID {
		return OIDCClaims{}, fmt.Errorf("multiple audiences require this client as authorized party")
	}

	email, ok := rawClaims["email"].(string)
	if !ok || strings.TrimSpace(email) == "" {
		return OIDCClaims{}, fmt.Errorf("missing email claim")
	}
	emailVerified, ok := rawClaims["email_verified"].(bool)
	if !ok || !emailVerified {
		return OIDCClaims{}, fmt.Errorf("email is not verified")
	}
	claims.EmailVerified = &emailVerified

	roles, ok := stringSliceClaim(rawClaims["realm_roles"])
	if !ok {
		return OIDCClaims{}, fmt.Errorf("missing or malformed realm_roles claim")
	}
	if !lo.Contains(roles, hostedRegistrationRole) {
		return OIDCClaims{}, fmt.Errorf("registration is not complete")
	}

	sessionID, ok := rawClaims["sid"].(string)
	if !ok || strings.TrimSpace(sessionID) == "" {
		return OIDCClaims{}, fmt.Errorf("missing session identifier")
	}

	name, _ := rawClaims["name"].(string)
	claims.Email = strings.TrimSpace(email)
	claims.Name = strings.TrimSpace(name)
	claims.SessionID = sessionID
	return claims, nil
}

func (p *OIDCProvider) bindInvitation(ctx context.Context, sessionID, invitationID uuid.UUID, email string, emailVerified bool) error {
	_, err := p.service.BindHostedInvitation(services.NewContext(ctx), sessionID, invitationID, email, emailVerified)
	return err
}

func stringSliceClaim(value interface{}) ([]string, bool) {
	switch typed := value.(type) {
	case []string:
		return typed, true
	case []interface{}:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

func verifyOIDCNonce(ctx context.Context, rawClaims map[string]interface{}, expectedNonce string) error {
	tokenNonce, exists := rawClaims["nonce"]
	if !exists {
		oplog.Warn(ctx, oplog.EventHostedOIDC).Str("code", "nonce_missing").
			Msg("nonce claim missing from ID token - possible replay attack")
		return fmt.Errorf("nonce claim missing from token")
	}

	tokenNonceStr, ok := tokenNonce.(string)
	if !ok {
		oplog.Warn(ctx, oplog.EventHostedOIDC).Str("code", "nonce_malformed").
			Msg("nonce claim is not a string in ID token")
		return fmt.Errorf("invalid nonce claim format")
	}

	if tokenNonceStr != expectedNonce {
		oplog.Warn(ctx, oplog.EventHostedOIDC).Str("code", "nonce_mismatch").
			Msg("OIDC nonce mismatch - possible replay attack")
		return fmt.Errorf("nonce parameter mismatch")
	}
	return nil
}

func (p *OIDCProvider) hasAllowedGroup(userGroups, allowedGroups []string) bool {
	if len(allowedGroups) == 0 {
		return true
	}

	allowedSet := lo.SliceToMap(allowedGroups, func(group string) (string, bool) {
		return strings.TrimSpace(group), true
	})

	return lo.SomeBy(userGroups, func(userGroup string) bool {
		return allowedSet[userGroup]
	})
}

func (p *OIDCProvider) GetAuthURL(baseURL, state, nonce, pkceVerifier string, silent bool) string {
	oauth2Config := p.getOAuth2Config(baseURL)
	pkceChallenge := generatePKCEChallenge(pkceVerifier)
	params := []oauth2.AuthCodeOption{
		oidc.Nonce(nonce),
		oauth2.SetAuthURLParam("code_challenge", pkceChallenge),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
	}
	if silent {
		// prompt=none lets an existing provider browser session finish the
		// transaction without a form. A provider that needs interaction
		// returns an error to the callback instead of prompting.
		params = append(params, oauth2.SetAuthURLParam("prompt", "none"))
	}
	return oauth2Config.AuthCodeURL(state, params...)
}

func safeProviderCode(code string) string {
	if len(code) < 1 || len(code) > 64 {
		return "unknown"
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '.', c == '_', c == '-':
		default:
			return "unknown"
		}
	}
	return code
}

func (p *OIDCProvider) getOAuth2Config(baseURL string) oauth2.Config {
	// Construct full redirect URL with dedicated callback endpoint
	redirectURL, err := url.JoinPath(baseURL, "/api/v1/users/login/oidc/callback")
	if err != nil {
		log.Error().Str("event", oplog.EventHostedOIDC).Str("error_type", oplog.ErrorType(err)).Msg("failed to construct redirect URL")
		return oauth2.Config{}
	}

	return oauth2.Config{
		ClientID:     p.config.ClientID,
		ClientSecret: p.config.ClientSecret,
		RedirectURL:  redirectURL,
		Endpoint:     p.endpoint,
		Scopes:       strings.Fields(p.config.Scope),
	}
}

// initiateOIDCFlow handles the initial OIDC authentication request by redirecting to the provider
func (p *OIDCProvider) initiateOIDCFlow(w http.ResponseWriter, r *http.Request, options OIDCFlowOptions) (services.UserAuthTokenDetail, error) {
	// Generate state parameter for CSRF protection
	state, err := generateSecureToken()
	if err != nil {
		log.Error().Str("event", oplog.EventHostedOIDC).Str("error_type", oplog.ErrorType(err)).Msg("failed to generate OIDC state parameter")
		return services.UserAuthTokenDetail{}, fmt.Errorf("internal server error")
	}

	// Generate nonce parameter for replay attack protection
	nonce, err := generateSecureToken()
	if err != nil {
		log.Error().Str("event", oplog.EventHostedOIDC).Str("error_type", oplog.ErrorType(err)).Msg("failed to generate OIDC nonce parameter")
		return services.UserAuthTokenDetail{}, fmt.Errorf("internal server error")
	}

	// Generate PKCE verifier for code interception protection
	pkceVerifier, err := generatePKCEVerifier()
	if err != nil {
		log.Error().Str("event", oplog.EventHostedOIDC).Str("error_type", oplog.ErrorType(err)).Msg("failed to generate OIDC PKCE verifier")
		return services.UserAuthTokenDetail{}, fmt.Errorf("internal server error")
	}

	// Get base URL from request
	baseURL := p.getBaseURL(r)
	u, _ := url.Parse(baseURL)
	domain := u.Hostname()
	if domain == "" {
		domain = noPort(r.Host)
	}
	domain = CookieDomain(domain)

	expires := time.Now().Add(p.config.StateExpiry)
	secure := p.isSecure(r)

	// Store state, nonce and PKCE verifier in session cookies for validation.
	setOIDCCookie(w, "oidc_state", state, expires, domain, secure)
	setOIDCCookie(w, "oidc_nonce", nonce, expires, domain, secure)
	setOIDCCookie(w, "oidc_pkce_verifier", pkceVerifier, expires, domain, secure)

	// Bind an addressed invitation to this OIDC transaction without putting
	// the invitation credential or its handle into OAuth state.
	if options.InvitationID != uuid.Nil {
		setOIDCCookie(w, oidcInvitationCookie, options.InvitationID.String(), expires, domain, secure)
	} else {
		clearOIDCCookie(w, oidcInvitationCookie, domain, secure)
	}

	// Keep the internal return target and the silence flag with the
	// transaction, not in OAuth state. The callback validates the target
	// again before redirecting.
	if returnTo, ok := SafeReturnPath(options.ReturnTo); ok {
		setOIDCCookie(w, oidcReturnToCookie, returnTo, expires, domain, secure)
	} else {
		clearOIDCCookie(w, oidcReturnToCookie, domain, secure)
	}
	if options.Silent {
		setOIDCCookie(w, oidcSilentCookie, "1", expires, domain, secure)
	} else {
		clearOIDCCookie(w, oidcSilentCookie, domain, secure)
	}

	// Generate auth URL and redirect
	authURL := p.GetAuthURL(baseURL, state, nonce, pkceVerifier, options.Silent)
	http.Redirect(w, r, authURL, http.StatusFound)

	// Return empty token since this is a redirect response
	return services.UserAuthTokenDetail{}, nil
}

// handleCallback processes the OAuth2 callback from the OIDC provider
func (p *OIDCProvider) handleCallback(w http.ResponseWriter, r *http.Request) (services.UserAuthTokenDetail, error) {
	// Helper to clear state cookie using computed domain
	baseURL := p.getBaseURL(r)
	u, _ := url.Parse(baseURL)
	domain := u.Hostname()
	if domain == "" {
		domain = noPort(r.Host)
	}
	domain = CookieDomain(domain)
	clearCookies := func() {
		http.SetCookie(w, &http.Cookie{
			Name:     "oidc_state",
			Value:    "",
			Expires:  time.Unix(0, 0),
			Domain:   domain,
			MaxAge:   -1,
			Secure:   p.isSecure(r),
			HttpOnly: true,
			Path:     "/",
			SameSite: http.SameSiteLaxMode,
		})
		http.SetCookie(w, &http.Cookie{
			Name:     "oidc_nonce",
			Value:    "",
			Expires:  time.Unix(0, 0),
			Domain:   domain,
			MaxAge:   -1,
			Secure:   p.isSecure(r),
			HttpOnly: true,
			Path:     "/",
			SameSite: http.SameSiteLaxMode,
		})
		http.SetCookie(w, &http.Cookie{
			Name:     "oidc_pkce_verifier",
			Value:    "",
			Expires:  time.Unix(0, 0),
			Domain:   domain,
			MaxAge:   -1,
			Secure:   p.isSecure(r),
			HttpOnly: true,
			Path:     "/",
			SameSite: http.SameSiteLaxMode,
		})
		clearOIDCCookie(w, oidcInvitationCookie, domain, p.isSecure(r))
		clearOIDCCookie(w, oidcReturnToCookie, domain, p.isSecure(r))
		clearOIDCCookie(w, oidcSilentCookie, domain, p.isSecure(r))
	}

	// Check for OAuth error responses first
	if errCode := r.URL.Query().Get("error"); errCode != "" {
		// The provider's error_description is free text and can echo request
		// data; only the fixed error code is safe to record.
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "provider_error").
			Str("provider_code", safeProviderCode(errCode)).Msg("OIDC provider returned an error")
		clearCookies()
		return services.UserAuthTokenDetail{}, fmt.Errorf("OIDC provider error: %s", errCode)
	}

	// Verify state parameter
	stateCookie, err := r.Cookie("oidc_state")
	if err != nil {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "state_cookie_missing").
			Msg("OIDC state cookie not found - possible CSRF attack or expired session")
		clearCookies()
		return services.UserAuthTokenDetail{}, fmt.Errorf("state cookie not found")
	}

	stateParam := r.URL.Query().Get("state")
	if stateParam == "" {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "state_missing").
			Msg("OIDC state parameter missing from callback")
		clearCookies()
		return services.UserAuthTokenDetail{}, fmt.Errorf("state parameter missing")
	}

	if stateParam != stateCookie.Value {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "state_mismatch").
			Msg("OIDC state mismatch - possible CSRF attack")
		clearCookies()
		return services.UserAuthTokenDetail{}, fmt.Errorf("state parameter mismatch")
	}

	// Verify nonce parameter
	nonceCookie, err := r.Cookie("oidc_nonce")
	if err != nil {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "nonce_cookie_missing").
			Msg("OIDC nonce cookie not found - possible replay attack or expired session")
		clearCookies()
		return services.UserAuthTokenDetail{}, fmt.Errorf("nonce cookie not found")
	}

	// Verify PKCE verifier parameter
	pkceCookie, err := r.Cookie("oidc_pkce_verifier")
	if err != nil {
		oplog.Warn(r.Context(), oplog.EventHostedOIDC).Str("code", "pkce_cookie_missing").
			Msg("OIDC PKCE verifier cookie not found - possible code interception attack or expired session")
		clearCookies()
		return services.UserAuthTokenDetail{}, fmt.Errorf("PKCE verifier cookie not found")
	}

	invitationID := uuid.Nil
	if invitationCookie, cookieErr := r.Cookie(oidcInvitationCookie); cookieErr == nil {
		if parsed, parseErr := uuid.Parse(invitationCookie.Value); parseErr == nil {
			invitationID = parsed
		}
	}

	// Clear cookies before proceeding to token verification
	clearCookies()

	// Use the existing callback logic but return the token instead of redirecting
	return p.authenticateWithInvitation(baseURL, nonceCookie.Value, pkceCookie.Value, invitationID, r)
}

// Helper functions
func generateSecureToken() (string, error) {
	// Generate 32 bytes of cryptographically secure random data
	bytes := make([]byte, 32)
	_, err := rand.Read(bytes)
	if err != nil {
		return "", fmt.Errorf("failed to generate secure random token: %w", err)
	}
	// Use URL-safe base64 encoding without padding for clean URLs
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

// generatePKCEVerifier generates a cryptographically secure code verifier for PKCE
func generatePKCEVerifier() (string, error) {
	// PKCE verifier must be 43-128 characters, we'll use 43 for efficiency
	// 32 bytes = 43 characters when base64url encoded without padding
	bytes := make([]byte, 32)
	_, err := rand.Read(bytes)
	if err != nil {
		return "", fmt.Errorf("failed to generate PKCE verifier: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

// generatePKCEChallenge generates a code challenge from a verifier using S256 method
func generatePKCEChallenge(verifier string) string {
	hash := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(hash[:])
}

func noPort(host string) string {
	return strings.Split(host, ":")[0]
}

func (p *OIDCProvider) getBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if p.options.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}

	host := r.Host
	if configured := strings.TrimSpace(p.options.Hostname); configured != "" {
		// Cloud deployments configure a full HTTPS origin; self-hosted
		// installations historically used a bare host here. Accept both.
		if parsed, err := url.Parse(configured); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			scheme = parsed.Scheme
			host = parsed.Host
		} else {
			host = configured
		}
	} else if p.options.TrustProxy {
		if xfHost := r.Header.Get("X-Forwarded-Host"); xfHost != "" {
			host = xfHost
		}
	}

	return scheme + "://" + host
}

func (p *OIDCProvider) isSecure(r *http.Request) bool {
	_ = r
	return p.cookieSecure
}

// InitiateOIDCFlow starts the OIDC authentication flow by redirecting to the provider
func (p *OIDCProvider) InitiateOIDCFlow(w http.ResponseWriter, r *http.Request) (services.UserAuthTokenDetail, error) {
	return p.initiateOIDCFlow(w, r, OIDCFlowOptions{})
}

// InitiateOIDCFlowForInvitation starts an OIDC transaction bound to one
// addressed invitation. The invitation ID is carried in an HttpOnly cookie,
// never in OAuth state or a URL parameter.
func (p *OIDCProvider) InitiateOIDCFlowForInvitation(w http.ResponseWriter, r *http.Request, invitationID uuid.UUID) (services.UserAuthTokenDetail, error) {
	return p.initiateOIDCFlow(w, r, OIDCFlowOptions{InvitationID: invitationID})
}

// InitiateOIDCFlowWithOptions starts an OIDC transaction with the given
// per-transaction behavior, such as a silent attempt with an internal return
// target.
func (p *OIDCProvider) InitiateOIDCFlowWithOptions(w http.ResponseWriter, r *http.Request, options OIDCFlowOptions) (services.UserAuthTokenDetail, error) {
	return p.initiateOIDCFlow(w, r, options)
}

// CabinetRegistrationURL returns the configured cabinet registration entry
// point, or an empty string when the cabinet round trip is not configured.
func (p *OIDCProvider) CabinetRegistrationURL() string {
	return strings.TrimSpace(p.config.CabinetRegistrationURL)
}

// ResumeURLMatches reports whether the incoming resume request reaches the
// configured ThingAtlas resume address. A deployment that configures the
// cabinet round trip therefore refuses the handle on any other host or path.
func (p *OIDCProvider) ResumeURLMatches(r *http.Request) bool {
	configured := strings.TrimSpace(p.config.InvitationResumeURL)
	if configured == "" {
		return true
	}
	expected, err := url.Parse(configured)
	if err != nil {
		return false
	}
	actual, err := url.Parse(strings.TrimSuffix(p.getBaseURL(r), "/") + r.URL.Path)
	if err != nil {
		return false
	}
	return expected.Scheme == actual.Scheme &&
		expected.Host == actual.Host &&
		expected.EscapedPath() == actual.EscapedPath()
}

// HandleCallback processes the OIDC callback and returns the authenticated user token
func (p *OIDCProvider) HandleCallback(w http.ResponseWriter, r *http.Request) (services.UserAuthTokenDetail, error) {
	return p.handleCallback(w, r)
}

// ReturnPath reports the validated internal page that started this OIDC
// transaction, or an empty string when the transaction has no return target.
// The callback validates the stored value again, so a forged cookie cannot
// redirect the browser to another origin.
func (p *OIDCProvider) ReturnPath(r *http.Request) string {
	cookie, err := r.Cookie(oidcReturnToCookie)
	if err != nil {
		return ""
	}
	path, ok := SafeReturnPath(cookie.Value)
	if !ok {
		return ""
	}
	return path
}

// SilentAttempt reports whether this callback belongs to a non-interactive
// attempt that started without a user click.
func (p *OIDCProvider) SilentAttempt(r *http.Request) bool {
	cookie, err := r.Cookie(oidcSilentCookie)
	return err == nil && cookie.Value == "1"
}

func setOIDCCookie(w http.ResponseWriter, name, value string, expires time.Time, domain string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Expires:  expires,
		Domain:   domain,
		Secure:   secure,
		HttpOnly: true,
		Path:     "/",
		SameSite: http.SameSiteLaxMode,
	})
}

func clearOIDCCookie(w http.ResponseWriter, name, domain string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Expires:  time.Unix(0, 0),
		Domain:   domain,
		MaxAge:   -1,
		Secure:   secure,
		HttpOnly: true,
		Path:     "/",
		SameSite: http.SameSiteLaxMode,
	})
}

func mergeOIDCClaims(primary, secondary map[string]interface{}) map[string]interface{} {
	// primary has precedence; fill missing/empty values from secondary.
	merged := make(map[string]interface{}, len(primary)+len(secondary))
	for k, v := range primary {
		merged[k] = v
	}
	for k, v := range secondary {
		if existing, ok := merged[k]; !ok || isEmptyClaim(existing) {
			merged[k] = v
		}
	}
	return merged
}

func isEmptyClaim(v interface{}) bool {
	if v == nil {
		return true
	}
	switch val := v.(type) {
	case string:
		return val == ""
	case []interface{}:
		return len(val) == 0
	case []string:
		return len(val) == 0
	default:
		return false
	}
}

// Reachable checks that the provider's discovery document is currently
// reachable. A silent attempt uses it to avoid sending the browser to an
// unavailable provider; the browser still performs its own navigation.
func (p *OIDCProvider) Reachable(ctx context.Context) bool {
	discoveryURL := strings.TrimSuffix(p.config.IssuerURL, "/") + "/.well-known/openid-configuration"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, discoveryURL, nil)
	if err != nil {
		return false
	}
	response, err := p.httpClient.Do(request)
	if err != nil {
		return false
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	return response.StatusCode == http.StatusOK
}

// IntrospectToken asks the provider about the server-held access token bound
// to one hosted session. Only a definitive active/inactive answer is useful;
// transport and server errors are indeterminate.
func (p *OIDCProvider) IntrospectToken(ctx context.Context, token string) (bool, error) {
	if p.introspectionEndpoint == "" {
		return false, errors.New("provider does not advertise an introspection endpoint")
	}
	form := url.Values{
		"token":           {token},
		"token_type_hint": {"access_token"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.introspectionEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(p.config.ClientID, p.config.ClientSecret)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, err
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("introspection returned status %d", resp.StatusCode)
	}
	var payload struct {
		Active *bool `json:"active"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return false, err
	}
	if payload.Active == nil {
		return false, errors.New("introspection response has no active member")
	}
	return *payload.Active, nil
}

// RefreshHostedToken renews the provider credentials for one hosted session.
// A definitive refusal ends the local session; other failures stay
// indeterminate.
func (p *OIDCProvider) RefreshHostedToken(ctx context.Context, refreshToken string) (string, string, string, time.Time, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {p.config.ClientID},
		"client_secret": {p.config.ClientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", "", "", time.Time{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", "", time.Time{}, err
	}
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
		return "", "", "", time.Time{}, services.ErrHostedRefreshRejected
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", "", time.Time{}, fmt.Errorf("refresh returned status %d", resp.StatusCode)
	}
	var payload struct {
		AccessToken  string `json:"access_token"`
		IDToken      string `json:"id_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", "", "", time.Time{}, err
	}
	if payload.AccessToken == "" {
		return "", "", "", time.Time{}, errors.New("refresh response has no access_token")
	}
	expiresAt := time.Now().Add(5 * time.Minute)
	if payload.ExpiresIn > 0 {
		expiresAt = time.Now().Add(time.Duration(payload.ExpiresIn) * time.Second)
	}
	if payload.RefreshToken == "" {
		payload.RefreshToken = refreshToken
	}
	return payload.AccessToken, payload.IDToken, payload.RefreshToken, expiresAt, nil
}

// LogoutTokenClaims carries the validated members of an OIDC back-channel
// logout token.
type LogoutTokenClaims struct {
	Issuer    string
	Subject   string
	SessionID string
	JTI       string
	IssuedAt  time.Time
}

// ValidateLogoutToken verifies the signature, issuer, audience, lifetime and
// the back-channel logout event, then requires exactly the session or subject
// scoping the contract permits.
func (p *OIDCProvider) ValidateLogoutToken(ctx context.Context, raw string) (LogoutTokenClaims, error) {
	token, err := p.verifier.Verify(ctx, raw)
	if err != nil {
		return LogoutTokenClaims{}, err
	}
	var claims map[string]interface{}
	if err := token.Claims(&claims); err != nil {
		return LogoutTokenClaims{}, err
	}
	if token.IssuedAt.IsZero() {
		return LogoutTokenClaims{}, errors.New("logout token has no iat")
	}
	if token.IssuedAt.After(time.Now().Add(5 * time.Minute)) {
		return LogoutTokenClaims{}, errors.New("logout token iat is in the future")
	}
	if _, present := claims["nonce"]; present {
		return LogoutTokenClaims{}, errors.New("logout token must not contain nonce")
	}
	events, ok := claims["events"].(map[string]interface{})
	if !ok {
		return LogoutTokenClaims{}, errors.New("logout token has no events claim")
	}
	if _, ok := events["http://schemas.openid.net/event/backchannel-logout"]; !ok {
		return LogoutTokenClaims{}, errors.New("logout token lacks the back-channel logout event")
	}
	sid, _ := claims["sid"].(string)
	jti, _ := claims["jti"].(string)
	if strings.TrimSpace(jti) == "" {
		return LogoutTokenClaims{}, errors.New("logout token has no jti")
	}
	if strings.TrimSpace(sid) == "" && strings.TrimSpace(token.Subject) == "" {
		return LogoutTokenClaims{}, errors.New("logout token has neither sid nor sub")
	}
	return LogoutTokenClaims{
		Issuer:    token.Issuer,
		Subject:   token.Subject,
		SessionID: strings.TrimSpace(sid),
		JTI:       jti,
		IssuedAt:  token.IssuedAt,
	}, nil
}

// logoutRedirectURL selects the configured browser destination after logout,
// falling back to the app origin root when none is configured.
func (p *OIDCProvider) logoutRedirectURL(baseURL string) string {
	if p.config != nil {
		if configured := strings.TrimSpace(p.config.PostLogoutRedirectURL); configured != "" {
			return configured
		}
	}
	return strings.TrimSuffix(baseURL, "/") + "/"
}

// EndSessionURL builds the RP-initiated logout request for one browser
// session. The browser must follow it so its provider cookie participates; a
// server-side request would not end the right SSO session.
func (p *OIDCProvider) EndSessionURL(baseURL, idToken, sid string) string {
	if p.endSessionEndpoint == "" {
		return ""
	}
	u, err := url.Parse(p.endSessionEndpoint)
	if err != nil {
		return ""
	}
	q := u.Query()
	q.Set("client_id", p.config.ClientID)
	q.Set("post_logout_redirect_uri", p.logoutRedirectURL(baseURL))
	if idToken != "" {
		q.Set("id_token_hint", idToken)
	} else if sid != "" {
		q.Set("logout_hint", sid)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// HostedIdentityEnabled reports whether this provider uses the hosted
// contract rather than optional self-hosted OIDC.
func (p *OIDCProvider) HostedIdentityEnabled() bool {
	return p.hostedIdentity
}
