package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	v1 "github.com/sysadminsmedia/homebox/backend/app/api/handlers/v1"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/authroles"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
	"github.com/sysadminsmedia/homebox/backend/pkgs/set"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

func mwTracer() trace.Tracer {
	return otel.Tracer("middleware")
}

func recordMwSpanError(span trace.Span, err error) {
	if err == nil {
		return
	}
	span.SetStatus(codes.Error, "")
}

type tokenHasKey struct {
	key string
}

var hashedToken = tokenHasKey{key: "hashedToken"}

// allowQuerySessionToken marks routes that may receive a full session token via
// the access_token query parameter. See mwAllowQuerySessionToken.
var allowQuerySessionToken = tokenHasKey{key: "allowQuerySessionToken"}

// mwAllowQuerySessionToken lets mwAuthToken accept a session token from the
// access_token query parameter on this route. Use it only for WebSocket
// upgrades: browsers cannot set an Authorization header on a WebSocket, and
// non-cookie clients (and clients older than the Sec-WebSocket-Protocol auth)
// rely on the query parameter. It must run before mwAuthToken.
func (a *app) mwAllowQuerySessionToken(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		return next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), allowQuerySessionToken, true)))
	})
}

type RoleMode int

const (
	RoleModeOr  RoleMode = 0
	RoleModeAnd RoleMode = 1
)

// mwRoles is a middleware that will validate the required roles are met. All roles
// are required to be met for the request to be allowed. If the user does not have
// the required roles, a 403 Forbidden will be returned.
//
// WARNING: This middleware _MUST_ be called after mwAuthToken or else it will panic
func (a *app) mwRoles(rm RoleMode, required ...string) errchain.Middleware {
	return func(next errchain.Handler) errchain.Handler {
		return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
			spanCtx, span := mwTracer().Start(r.Context(), "middleware.mwRoles",
				trace.WithAttributes(
					attribute.Int("roles.required.count", len(required)),
					attribute.StringSlice("roles.required", required),
					attribute.Int("roles.mode", int(rm)),
				))
			defer span.End()

			maybeToken := spanCtx.Value(hashedToken)
			if maybeToken == nil {
				panic("mwRoles: token not found in context, you must call mwAuthToken before mwRoles")
			}

			token := maybeToken.(string)

			// API keys grant the same access as the owning user. Hosted App
			// keys also live outside the auth_roles table, so we synthesize the
			// "user" role here rather than querying the DB.
			var roles *set.Set[string]
			if services.IsAPIKeyAuth(spanCtx) || services.IsAppKeyAuth(spanCtx) {
				s := set.New("user")
				roles = &s
				span.SetAttributes(attribute.Bool("roles.api_key", services.IsAPIKeyAuth(spanCtx)))
				span.SetAttributes(attribute.Bool("roles.app_key", services.IsAppKeyAuth(spanCtx)))
			} else {
				r, err := a.repos.AuthTokens.GetRoles(spanCtx, token)
				if err != nil {
					recordMwSpanError(span, err)
					return err
				}
				roles = r
			}
			span.SetAttributes(attribute.Int("roles.actual.count", roles.Len()))

		outer:
			switch rm {
			case RoleModeOr:
				for _, role := range required {
					if roles.Contains(role) {
						span.SetAttributes(attribute.String("roles.outcome", "ok_or"))
						break outer
					}
				}
				span.SetAttributes(attribute.String("roles.outcome", "forbidden_or"))
				return validate.NewRequestError(errors.New("Forbidden"), http.StatusForbidden)
			case RoleModeAnd:
				for _, req := range required {
					if !roles.Contains(req) {
						span.SetAttributes(
							attribute.String("roles.outcome", "forbidden_and"),
							attribute.String("roles.missing", req),
						)
						return validate.NewRequestError(errors.New("Unauthorized"), http.StatusForbidden)
					}
				}
				span.SetAttributes(attribute.String("roles.outcome", "ok_and"))
			}

			return next.ServeHTTP(w, r.WithContext(spanCtx))
		})
	}
}

type KeyFunc func(r *http.Request) (string, error)

func getBearer(r *http.Request) (string, error) {
	auth := r.Header.Get("Authorization")
	if auth == "" {
		return "", errors.New("authorization header is required")
	}

	return auth, nil
}

func getQuery(r *http.Request) (string, error) {
	token := r.URL.Query().Get("access_token")
	if token == "" {
		return "", errors.New("access_token query is required")
	}

	token, err := url.QueryUnescape(token)
	if err != nil {
		return "", errors.New("access_token query is required")
	}

	return token, nil
}

func getWebSocketProtocolToken(r *http.Request) (string, error) {
	raw := r.Header.Get("Sec-WebSocket-Protocol")
	if raw == "" {
		return "", errors.New("websocket protocol token is required")
	}

	parts := strings.Split(raw, ",")
	if len(parts) < 2 {
		return "", errors.New("websocket protocol token is required")
	}

	token := strings.TrimSpace(parts[1])
	if token == "" {
		return "", errors.New("websocket protocol token is required")
	}

	return token, nil
}

// mwAuthToken is a middleware that will check the database for a stateful token
// and attach it's user to the request context, or return an appropriate error.
// Authorization support is by token via Headers or Query Parameter. The query
// parameter only accepts attachment-scoped tokens; session tokens are rejected
// unless the route opts in with mwAllowQuerySessionToken, and API keys are
// never accepted that way.
//
// Example:
//   - header = "Bearer 1234567890"
//   - query = "?access_token=<attachment token>"
func (a *app) mwAuthToken(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := mwTracer().Start(r.Context(), "middleware.mwAuthToken",
			trace.WithAttributes(
				attribute.String("http.method", r.Method),
			))
		defer span.End()

		var requestToken string
		tokenSource := "none"

		{
			cookies, _ := v1.GetCookies(r)
			if cookies != nil {
				requestToken = cookies.Token
				tokenSource = "cookie"
			}
		}

		if requestToken == "" {
			keyFuncs := [...]struct {
				name string
				fn   KeyFunc
			}{
				{"bearer", getBearer},
				{"ws_protocol", getWebSocketProtocolToken},
				{"query", getQuery},
			}

			for _, kf := range keyFuncs {
				token, err := kf.fn(r)
				if err == nil {
					requestToken = token
					tokenSource = kf.name
					break
				}
			}
		}

		span.SetAttributes(
			attribute.String("auth.token.source", tokenSource),
			attribute.Bool("auth.token.present", requestToken != ""),
		)

		if requestToken == "" {
			span.SetAttributes(attribute.String("auth.outcome", "no_token"))
			return validate.NewRequestError(errors.New("authorization header or query is required"), http.StatusUnauthorized)
		}

		hadBearerPrefix := strings.HasPrefix(requestToken, "Bearer ")
		requestToken = strings.TrimPrefix(requestToken, "Bearer ")
		span.SetAttributes(
			attribute.Bool("auth.token.had_bearer_prefix", hadBearerPrefix),
			attribute.Int("auth.token.length", len(requestToken)),
		)

		r = r.WithContext(context.WithValue(spanCtx, hashedToken, requestToken))

		usr, hostedSessionID, err := a.repos.AuthTokens.GetUserFromTokenWithSession(r.Context(), hasher.HashToken(requestToken))
		if err != nil && !ent.IsNotFound(err) {
			recordMwSpanError(span, err)
			span.SetAttributes(attribute.String("auth.outcome", "lookup_error"))
			return err
		}

		// Query-string tokens end up in browser history, proxy logs, and shared
		// links, so they are only accepted for the attachment-scoped token the
		// frontend embeds in <img>/download URLs. Full session tokens must be
		// sent via cookie or the Authorization header, except on routes that
		// opt in with mwAllowQuerySessionToken (WebSocket upgrades).
		if err == nil && tokenSource == "query" && r.Context().Value(allowQuerySessionToken) == nil {
			roles, rolesErr := a.repos.AuthTokens.GetRoles(r.Context(), requestToken)
			if rolesErr != nil {
				recordMwSpanError(span, rolesErr)
				span.SetAttributes(attribute.String("auth.outcome", "lookup_error"))
				return rolesErr
			}
			if roles.Contains(authroles.RoleUser.String()) {
				span.SetAttributes(attribute.String("auth.outcome", "session_token_in_query"))
				return validate.NewRequestError(errors.New("session tokens are not accepted in the query string"), http.StatusUnauthorized)
			}
		}

		isAPIKey := false
		isAppKey := false
		var appKeyAuth *services.AppKeyAuth
		var appKeyTenantID uuid.UUID
		if err != nil {
			// Session-token lookup missed. Static user API keys are only
			// accepted via the Authorization header in self-hosted mode. In
			// hosted mode they are disabled; hosted App keys use the same
			// header over HTTPS and are checked against their own table.
			if tokenSource != "bearer" {
				span.SetAttributes(attribute.String("auth.outcome", "token_not_found"))
				return validate.NewRequestError(errors.New("valid authorization token is required"), http.StatusUnauthorized)
			}
			if !a.conf.Cloud.Enabled {
				tokenHash := hasher.HashAPIKey(requestToken)
				keyUsr, keyID, keyErr := a.repos.APIKeys.GetUserFromToken(r.Context(), tokenHash)
				if keyErr != nil {
					if ent.IsNotFound(keyErr) {
						span.SetAttributes(attribute.String("auth.outcome", "token_not_found"))
						return validate.NewRequestError(errors.New("valid authorization token is required"), http.StatusUnauthorized)
					}
					recordMwSpanError(span, keyErr)
					span.SetAttributes(attribute.String("auth.outcome", "lookup_error"))
					return keyErr
				}
				usr = keyUsr
				isAPIKey = true

				// Best-effort last_used_at update; failure must not break the
				// request, but we want it surfaced in logs.
				if touchErr := a.repos.APIKeys.TouchLastUsed(r.Context(), keyID, time.Now()); touchErr != nil {
					log.Warn().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(touchErr)).Str("api_key_id", keyID.String()).Msg("failed to update api key last_used_at")
				}
			} else {
				if !a.requestIsHTTPS(r) || a.services.AppKeys == nil {
					if a.services.AppKeys == nil {
						return appKeyError(services.ErrAppKeyUnavailable)
					}
					logAppKeyAuth(r, "insecure_transport", uuid.Nil, nil)
					span.SetAttributes(attribute.String("auth.outcome", "app_key_insecure"))
					return validate.NewRequestError(errors.New("valid authorization token is required"), http.StatusUnauthorized)
				}
				key, keyErr := a.services.AppKeys.Lookup(r.Context(), requestToken)
				if keyErr != nil {
					switch {
					case errors.Is(keyErr, services.ErrAppKeyInvalid):
						logAppKeyAuth(r, "invalid", uuid.Nil, nil)
					case errors.Is(keyErr, services.ErrAppKeyRevoked):
						logAppKeyAuth(r, "revoked", uuid.Nil, nil)
					case errors.Is(keyErr, services.ErrAppKeyExpired):
						logAppKeyAuth(r, "expired", uuid.Nil, nil)
					case errors.Is(keyErr, services.ErrAppKeyUnavailable):
						logAppKeyAuth(r, "unavailable", uuid.Nil, nil)
					default:
						recordMwSpanError(span, keyErr)
					}
					span.SetAttributes(attribute.String("auth.outcome", "app_key_refused"))
					return appKeyError(keyErr)
				}

				policy, allowed := appKeyPolicyFor(r.Method, r.URL.Path)
				if !allowed {
					logAppKeyAuth(r, "route_forbidden", key.ID, nil)
					span.SetAttributes(attribute.String("auth.outcome", "app_key_route_forbidden"))
					return appKeyError(services.ErrAppKeyForbidden)
				}
				if policy.labelmaker && appKeyQueryBool(r.URL.Query().Get("print")) {
					logAppKeyAuth(r, "print_forbidden", key.ID, nil)
					span.SetAttributes(attribute.String("auth.outcome", "app_key_print_forbidden"))
					return appKeyError(services.ErrAppKeyForbidden)
				}
				if policy.collectionScoped {
					if r.URL.Query().Get("tenant") != "" {
						span.SetAttributes(attribute.String("auth.outcome", "app_key_tenant_query_forbidden"))
						return validate.NewRequestError(errors.New("tenant query is not accepted for app keys"), http.StatusBadRequest)
					}
					tenantHeader := r.Header.Get("X-Tenant")
					if tenantHeader == "" {
						span.SetAttributes(attribute.String("auth.outcome", "app_key_tenant_missing"))
						return validate.NewRequestError(errors.New("X-Tenant header is required for app keys"), http.StatusBadRequest)
					}
					parsedTenant, parseErr := uuid.Parse(tenantHeader)
					if parseErr != nil || parsedTenant == uuid.Nil {
						span.SetAttributes(attribute.String("auth.outcome", "app_key_tenant_invalid"))
						return validate.NewRequestError(errors.New("invalid X-Tenant header format"), http.StatusBadRequest)
					}
					appKeyTenantID = parsedTenant
					if accessErr := a.services.AppKeys.CollectionAccess(r.Context(), key, appKeyTenantID, policy.access); accessErr != nil {
						if errors.Is(accessErr, services.ErrAppKeyForbidden) {
							logAppKeyAuth(r, "collection_forbidden", key.ID, nil)
						} else {
							recordMwSpanError(span, accessErr)
						}
						span.SetAttributes(attribute.String("auth.outcome", "app_key_collection_refused"))
						return appKeyError(accessErr)
					}
				}

				profile, profileErr := a.services.AppKeys.LoadProfile(r.Context(), key)
				if profileErr != nil {
					recordMwSpanError(span, profileErr)
					span.SetAttributes(attribute.String("auth.outcome", "app_key_profile_refused"))
					return appKeyError(profileErr)
				}
				if statusErr := a.services.AppKeys.CheckAccount(r.Context(), key.Issuer, key.Subject, false); statusErr != nil {
					code := "account_unavailable"
					if errors.Is(statusErr, services.ErrAppKeyAccountDenied) {
						code = "account_denied"
					}
					logAppKeyAuth(r, code, key.ID, nil)
					span.SetAttributes(attribute.String("auth.outcome", "app_key_account_refused"))
					return appKeyError(statusErr)
				}
				if touchErr := a.repos.AppKeys.TouchLastUsed(r.Context(), key.ID, time.Now()); touchErr != nil {
					log.Warn().Str("event", oplog.EventHostedAppKey).Str("error_type", oplog.ErrorType(touchErr)).Str("app_key_id", key.ID.String()).Msg("failed to update app key last_used_at")
				}
				usr = profile
				appKeyAuth = appKeyAuthFromKey(key)
				isAppKey = true
			}
		}

		authMethod := "session"
		if isAPIKey {
			authMethod = "api_key"
		} else if isAppKey {
			authMethod = "app_key"
		}
		span.SetAttributes(
			attribute.String("auth.outcome", "authenticated"),
			attribute.String("auth.method", authMethod),
			attribute.String("user.default_group_id", usr.DefaultGroupID.String()),
			attribute.Int("user.groups.count", len(usr.GroupIDs)),
			attribute.Bool("user.is_superuser", usr.IsSuperuser),
		)

		ctxToken := requestToken
		if isAppKey {
			// The raw App-key secret is not a session token and must not be
			// carried into handlers as one.
			ctxToken = ""
		}
		ctxOut := services.SetUserCtx(r.Context(), &usr, ctxToken)
		if isAPIKey {
			ctxOut = services.SetAPIKeyAuth(ctxOut)
		} else if isAppKey {
			ctxOut = services.SetAppKeyCtx(ctxOut, appKeyAuth)
			if appKeyTenantID != uuid.Nil {
				ctxOut = services.SetTenantCtx(ctxOut, appKeyTenantID)
			}
		} else if hostedSessionID != uuid.Nil {
			if a.services.HostedSessions == nil {
				span.SetAttributes(attribute.String("auth.outcome", "hosted_session_unavailable"))
				return validate.NewRequestError(errors.New("hosted session cannot be verified"), http.StatusUnauthorized)
			}
			if err := a.services.HostedSessions.Authorize(r.Context(), hostedSessionID); err != nil {
				recordMwSpanError(span, err)
				span.SetAttributes(
					attribute.String("auth.outcome", "hosted_session_denied"),
				)
				return validate.NewRequestError(errors.New("hosted session is no longer authorized"), http.StatusUnauthorized)
			}
			ctxOut = services.SetHostedSessionCtx(ctxOut, hostedSessionID)
		}
		r = r.WithContext(ctxOut)
		if err := a.personalDataConsentGate(w, r, usr); err != nil {
			span.SetAttributes(attribute.Bool("consent.blocked", true))
			return err
		}
		return next.ServeHTTP(w, r)
	})
}

// mwTenant is a middleware that will parse the X-Tenant header and validate the user has access
// to the requested tenant. If no header is provided, the user's default group is used.
//
// WARNING: This middleware _MUST_ be called after mwAuthToken
func (a *app) mwTenant(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := mwTracer().Start(r.Context(), "middleware.mwTenant")
		defer span.End()

		user := services.UseUserCtx(spanCtx)
		if user == nil {
			err := errors.New("user context not found")
			recordMwSpanError(span, err)
			span.SetAttributes(attribute.String("tenant.outcome", "no_user_ctx"))
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}

		tenantID := user.DefaultGroupID
		tenantSource := "default"

		tenantHeader := r.Header.Get("X-Tenant")
		if tenantHeader == "" {
			tenantHeader = r.URL.Query().Get("tenant")
			if tenantHeader != "" {
				tenantSource = "query"
			}
		} else {
			tenantSource = "header"
		}

		if tenantHeader != "" {
			parsedTenantID, err := uuid.Parse(tenantHeader)
			if err != nil {
				recordMwSpanError(span, err)
				span.SetAttributes(
					attribute.String("tenant.outcome", "parse_failed"),
					attribute.String("tenant.source", tenantSource),
				)
				return validate.NewRequestError(errors.New("invalid X-Tenant header format"), http.StatusBadRequest)
			}

			tenantID = parsedTenantID
		}

		hasAccess := false
		for _, gid := range user.GroupIDs {
			if gid == tenantID {
				hasAccess = true
				break
			}
		}

		span.SetAttributes(
			attribute.String("tenant.source", tenantSource),
			attribute.Int("user.groups.count", len(user.GroupIDs)),
			attribute.Bool("tenant.has_access", hasAccess),
		)

		if !hasAccess {
			span.SetAttributes(attribute.String("tenant.outcome", "forbidden"))
			return validate.NewRequestError(errors.New("user does not have access to the requested tenant"), http.StatusForbidden)
		}

		span.SetAttributes(attribute.String("tenant.outcome", "ok"))
		r = r.WithContext(services.SetTenantCtx(spanCtx, tenantID))
		return next.ServeHTTP(w, r)
	})
}

func (a *app) mwVerifiedCollection(next errchain.Handler) errchain.Handler {
	if !a.services.Group.HasMembershipJournal() {
		return next
	}
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		return a.services.Group.ReadVerifiedCollection(auth, auth.GID, func() error {
			// The tenant was selected from the session lookup, which can race
			// with a revocation. Recheck membership under the issuance fence.
			member, err := a.repos.Groups.IsMember(auth, auth.GID, auth.UID)
			if err != nil {
				return err
			}
			if !member {
				return validate.NewRequestError(errors.New("user does not have access to the requested tenant"), http.StatusForbidden)
			}
			return mid.FlushCollectionResponse(w, next.ServeHTTP(w, r))
		})
	})
}

func (a *app) mwVerifiedAccountCollections(next errchain.Handler) errchain.Handler {
	if !a.services.Group.HasMembershipJournal() {
		return next
	}
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		return a.services.Group.ReadVerifiedMemberships(auth, *auth.User, func(user repo.UserOut) error {
			r = r.WithContext(services.SetUserCtx(auth, &user, services.UseTokenCtx(auth)))
			return mid.FlushCollectionResponse(w, next.ServeHTTP(w, r))
		})
	})
}

// mwGroupOwner rejects requests from users who are not the owner of the tenant
// group they are acting on. Membership in a group is enough to read and mutate
// its inventory, but collection administration — renaming it, minting or
// revoking invitations, removing members, deleting the whole collection — is
// reserved for the owner. Without this, any invited member could take over or
// destroy a shared collection.
//
// WARNING: This middleware _MUST_ be called after mwAuthToken and mwTenant.
func (a *app) mwGroupOwner(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := mwTracer().Start(r.Context(), "middleware.mwGroupOwner")
		defer span.End()

		auth := services.NewContext(spanCtx)
		if auth.User == nil {
			err := errors.New("user context not found")
			recordMwSpanError(span, err)
			span.SetAttributes(attribute.String("owner.outcome", "no_user_ctx"))
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}

		isOwner, err := a.repos.Groups.IsOwnerOf(spanCtx, auth.UID, auth.GID)
		if err != nil {
			recordMwSpanError(span, err)
			span.SetAttributes(attribute.String("owner.outcome", "lookup_error"))
			return err
		}

		span.SetAttributes(
			attribute.Bool("group.is_owner", isOwner),
		)

		if !isOwner {
			span.SetAttributes(attribute.String("owner.outcome", "forbidden"))
			return validate.NewRequestError(services.ErrNotGroupOwner, http.StatusForbidden)
		}

		span.SetAttributes(attribute.String("owner.outcome", "ok"))
		return next.ServeHTTP(w, r.WithContext(spanCtx))
	})
}

// authRateLimiter tracks authentication attempts per client and applies a backoff when limits are exceeded.
type authRateLimiter struct {
	cfg         config.AuthRateLimit
	mu          sync.Mutex
	state       map[string]*authAttempt
	nowFn       func() time.Time
	stopCleanup chan struct{}
	stopOnce    sync.Once
}

// authAttempt struct represents the state of authentication attempts for a client.
type authAttempt struct {
	attempts    int
	lastAttempt time.Time
	lockedUntil time.Time
}

// newAuthRateLimiter creates a new authRateLimiter instance.
func newAuthRateLimiter(cfg config.AuthRateLimit) *authRateLimiter {
	// Sanity defaults to avoid zero values creating odd behavior.
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 5
	}
	if cfg.BaseBackoff <= 0 {
		cfg.BaseBackoff = 2 * time.Second
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = 2 * time.Minute
	}
	if cfg.Window <= 0 {
		cfg.Window = time.Minute
	}

	limiter := &authRateLimiter{
		cfg:         cfg,
		state:       make(map[string]*authAttempt),
		nowFn:       time.Now,
		stopCleanup: make(chan struct{}),
	}

	// Start background cleanup goroutine
	go limiter.cleanupLoop()

	return limiter
}

// cleanupLoop periodically removes stale entries from the state map.
func (l *authRateLimiter) cleanupLoop() {
	// Run cleanup every window period (or at least every 5 minutes)
	cleanupInterval := l.cfg.Window
	if cleanupInterval > 5*time.Minute {
		cleanupInterval = 5 * time.Minute
	}

	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			l.cleanup()
		case <-l.stopCleanup:
			return
		}
	}
}

// cleanup removes stale entries that are outside the window.
func (l *authRateLimiter) cleanup() {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowFn()
	for key, attempt := range l.state {
		// Remove entries that are:
		// 1. Outside the window AND
		// 2. No longer locked (or lock has expired)
		if now.Sub(attempt.lastAttempt) > l.cfg.Window && now.After(attempt.lockedUntil) {
			delete(l.state, key)
		}
	}
}

// Stop gracefully stops the cleanup goroutine.
func (l *authRateLimiter) Stop() {
	l.stopOnce.Do(func() {
		close(l.stopCleanup)
	})
}

// mwAuthRateLimit enforces request throttling for authentication endpoints with an exponential backoff.
func (a *app) mwAuthRateLimit(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := mwTracer().Start(r.Context(), "middleware.mwAuthRateLimit")
		defer span.End()

		limiter := a.authLimiter
		if limiter == nil || !limiter.cfg.Enabled {
			span.SetAttributes(attribute.String("rate_limit.outcome", "disabled"))
			return next.ServeHTTP(w, r.WithContext(spanCtx))
		}

		key := limiter.keyForRequest(r, a.conf.Options.TrustProxy)
		now := limiter.nowFn()
		span.SetAttributes(attribute.String("rate_limit.key", key))

		if retryAfter, allowed := limiter.shouldAllow(key, now); !allowed {
			seconds := int(retryAfter.Round(time.Second).Seconds())
			if seconds < 0 {
				seconds = 0
			}
			span.SetAttributes(
				attribute.String("rate_limit.outcome", "blocked"),
				attribute.Int("rate_limit.retry_after_seconds", seconds),
			)
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			return validate.NewRequestError(errors.New("too many authentication attempts"), http.StatusTooManyRequests)
		}

		err := next.ServeHTTP(w, r.WithContext(spanCtx))
		limiter.record(key, now, err == nil)
		span.SetAttributes(
			attribute.String("rate_limit.outcome", "allowed"),
			attribute.Bool("rate_limit.recorded_success", err == nil),
		)
		return err
	})
}

// mwRegisterRateLimit caps registration attempts per client, successful or not.
// Each registration runs a full Argon2id hash and creates a user and group, so
// unlike login it must be throttled even when every request succeeds. It is
// turned off together with the other auth limits via auth.rate_limit.enabled.
func (a *app) mwRegisterRateLimit(next errchain.Handler) errchain.Handler {
	if a.registerLimiter == nil || !a.conf.Auth.RateLimit.Enabled {
		return next
	}
	return a.registerLimiter.middleware(next)
}

// shouldAllow checks if the client should be allowed to authenticate based on the configured rate limit.
func (l *authRateLimiter) shouldAllow(key string, now time.Time) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	attempt, ok := l.state[key]
	if !ok {
		return 0, true
	}

	if now.Sub(attempt.lastAttempt) > l.cfg.Window {
		delete(l.state, key)
		return 0, true
	}

	if now.Before(attempt.lockedUntil) {
		return time.Until(attempt.lockedUntil), false
	}

	return 0, true
}

// record updates the authentication attempt state for the given client.
func (l *authRateLimiter) record(key string, now time.Time, success bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if success {
		delete(l.state, key)
		return
	}

	attempt, ok := l.state[key]
	if !ok {
		l.state[key] = &authAttempt{attempts: 1, lastAttempt: now}
		return
	}

	if now.Sub(attempt.lastAttempt) > l.cfg.Window {
		attempt.attempts = 0
		attempt.lockedUntil = time.Time{}
	}

	attempt.attempts++
	attempt.lastAttempt = now

	if attempt.attempts > l.cfg.MaxAttempts {
		over := attempt.attempts - l.cfg.MaxAttempts
		delay := l.cfg.BaseBackoff
		for i := 1; i < over; i++ {
			delay *= 2
			if delay >= l.cfg.MaxBackoff {
				delay = l.cfg.MaxBackoff
				break
			}
		}
		if delay > l.cfg.MaxBackoff {
			delay = l.cfg.MaxBackoff
		}
		attempt.lockedUntil = now.Add(delay)
	}
}

// extractClientIP extracts the client IP from the request.
// It only uses proxy headers (X-Real-IP, X-Forwarded-For) if trustProxy is enabled.
func extractClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if ip := r.Header.Get("X-Real-IP"); ip != "" {
			return ip
		}

		if ip := r.Header.Get("X-Forwarded-For"); ip != "" {
			parts := strings.Split(ip, ",")
			return strings.TrimSpace(parts[0])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}

	return r.RemoteAddr
}

// keyForRequest returns a unique key for the given request.
func (l *authRateLimiter) keyForRequest(r *http.Request, trustProxy bool) string {
	return extractClientIP(r, trustProxy) + "|" + r.URL.Path
}

// simpleRateLimiter provides token bucket rate limiting per client IP.
type simpleRateLimiter struct {
	mu          sync.Mutex
	limiters    map[string]*rateLimiterEntry
	rate        int           // requests allowed
	window      time.Duration // time window
	trustProxy  bool          // whether to trust proxy headers
	stopCleanup chan struct{}
	stopOnce    sync.Once
}

type rateLimiterEntry struct {
	tokens     int
	lastRefill time.Time
}

// newSimpleRateLimiter creates a new rate limiter with the specified rate and window.
func newSimpleRateLimiter(rate int, window time.Duration, trustProxy bool) *simpleRateLimiter {
	rl := &simpleRateLimiter{
		limiters:    make(map[string]*rateLimiterEntry),
		rate:        rate,
		window:      window,
		trustProxy:  trustProxy,
		stopCleanup: make(chan struct{}),
	}

	// Start background cleanup goroutine
	go rl.cleanupLoop()

	return rl
}

// cleanupLoop periodically removes stale entries from the limiters map.
func (rl *simpleRateLimiter) cleanupLoop() {
	// Run cleanup every 2x the window period (or at least every 5 minutes)
	cleanupInterval := rl.window * 2
	if cleanupInterval < 5*time.Minute {
		cleanupInterval = 5 * time.Minute
	}

	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			rl.cleanup()
		case <-rl.stopCleanup:
			return
		}
	}
}

// cleanup removes stale entries that haven't been accessed recently.
func (rl *simpleRateLimiter) cleanup() {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	// Remove entries that haven't been accessed in 2x the window period
	staleThreshold := rl.window * 2

	for key, entry := range rl.limiters {
		if now.Sub(entry.lastRefill) > staleThreshold {
			delete(rl.limiters, key)
		}
	}
}

// Stop gracefully stops the cleanup goroutine.
func (rl *simpleRateLimiter) Stop() {
	rl.stopOnce.Do(func() {
		close(rl.stopCleanup)
	})
}

// allow checks if the request should be allowed based on the rate limit.
func (rl *simpleRateLimiter) allow(clientIP string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	entry, exists := rl.limiters[clientIP]

	if !exists {
		// First request from this IP
		rl.limiters[clientIP] = &rateLimiterEntry{
			tokens:     rl.rate - 1,
			lastRefill: now,
		}
		return true
	}

	// Refill tokens based on elapsed time
	elapsed := now.Sub(entry.lastRefill)
	if elapsed >= rl.window {
		// Full refill
		entry.tokens = rl.rate - 1
		entry.lastRefill = now
		return true
	}

	// Check if tokens are available
	if entry.tokens > 0 {
		entry.tokens--
		return true
	}

	return false
}

// getClientIP extracts the client IP from the request.
// It only uses proxy headers (X-Real-IP, X-Forwarded-For) if trustProxy is enabled.
func (rl *simpleRateLimiter) getClientIP(r *http.Request, trustProxy bool) string {
	return extractClientIP(r, trustProxy)
}

// middleware wraps the rate limiter as an errchain middleware.
func (rl *simpleRateLimiter) middleware(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		clientIP := rl.getClientIP(r, rl.trustProxy)

		if !rl.allow(clientIP) {
			w.Header().Set("Retry-After", strconv.Itoa(int(rl.window.Seconds())))
			return validate.NewRequestError(errors.New("rate limit exceeded"), http.StatusTooManyRequests)
		}

		return next.ServeHTTP(w, r)
	})
}
