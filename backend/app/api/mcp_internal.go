package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	mcpChannelHeader = "X-ThingAtlas-MCP-Channel-Token"

	mcpInvalidChannelCode         = "invalid_mcp_channel"
	mcpInvalidAppKeyCode          = "invalid_app_key"
	mcpNotEnabledCode             = "mcp_not_enabled"
	mcpEntitlementUnavailableCode = "mcp_entitlement_unavailable"
	mcpPermissionsUnavailableCode = "permissions_unavailable"
)

// matchesMCPChannelToken verifies the dedicated internal channel credential.
// The credential identifies the adapter service only; the App key still
// authenticates the acting user and is checked separately.
func (a *app) matchesMCPChannelToken(r *http.Request) bool {
	if !a.conf.Cloud.Enabled || a.conf.Cloud.MCPChannelToken == "" {
		return false
	}
	values := r.Header.Values(mcpChannelHeader)
	if len(values) != 1 {
		return false
	}
	got, want := sha256.Sum256([]byte(values[0])), sha256.Sum256([]byte(a.conf.Cloud.MCPChannelToken))
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

// mwMCPChannel is the trusted boundary of the private MCP listener. Only after
// the dedicated channel credential matches does it mark the request as MCP;
// public routes never mount it and therefore never establish this channel.
func (a *app) mwMCPChannel(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("Cache-Control", "no-store")
		if !a.matchesMCPChannelToken(r) {
			oplog.Warn(r.Context(), oplog.EventHostedAppKey).Str("code", "invalid_mcp_channel").Msg("hosted MCP channel credential refused")
			return validate.NewRequestErrorCode(errors.New("valid MCP channel credential is required"), http.StatusUnauthorized, mcpInvalidChannelCode)
		}
		// Update the request in place so the outer error handler (which keeps
		// the original *http.Request pointer) also sees the verified MCP
		// channel and emits the stable MCP error codes.
		*r = *r.WithContext(services.SetMCPChannelCtx(r.Context()))
		return next.ServeHTTP(w, r)
	})
}

// mountMCPInternalRoutes builds the private listener surface: the dedicated
// discovery check and collection projection plus the existing /api/v1 routes
// for the App-key allowlist. The public router never exposes these paths.
func (a *app) mountMCPInternalRoutes(mux *chi.Mux, public http.Handler, chain *errchain.ErrChain) {
	mux.NotFound(http.NotFound)
	mux.MethodNotAllowed(http.NotFound)
	mux.Post("/api/internal/mcp/v1/discovery-check", chain.ToHandlerFunc(a.handleMCPDiscoveryCheck, a.mwMCPChannel))
	mux.Post("/api/internal/mcp/v1/collections", chain.ToHandlerFunc(a.handleMCPCollections, a.mwMCPChannel))
	mux.Post("/api/internal/mcp/v1/entities/batch", chain.ToHandlerFunc(a.handleMCPBatchEntities, a.mwMCPChannel))
	mux.Handle("/api/v1/*", chain.ToHandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		// Only the exact App-key allowlist reaches the REST handlers. Routes
		// without App-key authentication (login, registration, OIDC, status)
		// are never exposed through the trusted MCP channel.
		if _, allowed := appKeyPolicyFor(r.Method, r.URL.Path); !allowed {
			return mcpAppKeyServiceError(services.ErrAppKeyForbidden)
		}
		public.ServeHTTP(w, r)
		return nil
	}, a.mwMCPChannel))
}

// mcpInternalRouter is the standalone private handler used by API tests.
func (a *app) mcpInternalRouter(public http.Handler, chain *errchain.ErrChain) *chi.Mux {
	mux := chi.NewMux()
	a.mountMCPInternalRoutes(mux, public, chain)
	return mux
}

func mcpBearerToken(r *http.Request) (string, bool) {
	auth := r.Header.Get("Authorization")
	token, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}

// mcpAppKeyServiceError maps the service-level admission errors to the stable
// codes of the internal MCP interface.
func mcpAppKeyServiceError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, services.ErrMCPNotEnabled):
		return validate.NewRequestErrorCode(errors.New("MCP is not enabled for this account"), http.StatusForbidden, mcpNotEnabledCode)
	case errors.Is(err, services.ErrMCPEntitlementUnavailable):
		return validate.NewRequestErrorCode(errors.New("MCP entitlement is unavailable"), http.StatusServiceUnavailable, mcpEntitlementUnavailableCode)
	case errors.Is(err, services.ErrAppKeyInvalid), errors.Is(err, services.ErrAppKeyRevoked), errors.Is(err, services.ErrAppKeyExpired):
		return validate.NewRequestErrorCode(errors.New("valid authorization token is required"), http.StatusUnauthorized, mcpInvalidAppKeyCode)
	case errors.Is(err, services.ErrAppKeyUnavailable):
		return validate.NewRequestErrorCode(errors.New("app key authentication is unavailable"), http.StatusServiceUnavailable, "app_key_unavailable")
	case errors.Is(err, services.ErrAppKeyForbidden):
		return validate.NewRequestErrorCode(errors.New("app key is not allowed for this route or collection"), http.StatusForbidden, "app_key_forbidden")
	case errors.Is(err, services.ErrAppKeyAccountDenied):
		return validate.NewRequestErrorCode(errors.New("hosted account is not allowed"), http.StatusForbidden, "app_key_account_denied")
	case errors.Is(err, services.ErrHostedAccountStatusUnavailable):
		return validate.NewRequestErrorCode(errors.New("hosted account status is unavailable"), http.StatusServiceUnavailable, "app_key_account_unavailable")
	default:
		return validate.NewRequestErrorCode(errors.New("app key authentication is unavailable"), http.StatusServiceUnavailable, "app_key_unavailable")
	}
}

// normalizeMCPAppKeyError completes a legacy public middleware refusal with
// the MCP interface's stable codes without changing public REST responses.
func normalizeMCPAppKeyError(r *http.Request, err error) error {
	if err == nil {
		return nil
	}
	var reqErr *validate.RequestError
	if !errors.As(err, &reqErr) {
		// Collection access can fail on a storage or dependency error; keep
		// access closed as an unavailable dependency rather than an internal
		// error.
		return validate.NewRequestErrorCode(errors.New("app key access is unavailable"), http.StatusServiceUnavailable, "mcp_unavailable")
	}
	if reqErr.Code != "" {
		return err
	}
	switch reqErr.Status {
	case http.StatusUnauthorized:
		return validate.NewRequestErrorCode(errors.New("valid authorization token is required"), http.StatusUnauthorized, mcpInvalidAppKeyCode)
	case http.StatusBadRequest:
		queryTenant := r.URL.Query().Get("tenant") != ""
		headerTenant := strings.TrimSpace(r.Header.Get("X-Tenant"))
		var code string
		switch {
		case queryTenant:
			code = "tenant_invalid"
		case headerTenant == "":
			code = "tenant_required"
		default:
			if _, parseErr := uuid.Parse(headerTenant); parseErr != nil {
				code = "tenant_invalid"
			} else {
				code = "invalid_params"
			}
		}
		return validate.NewRequestErrorCode(reqErr.Err, http.StatusBadRequest, code)
	case http.StatusServiceUnavailable:
		return validate.NewRequestErrorCode(errors.New("app key access is unavailable"), http.StatusServiceUnavailable, "mcp_unavailable")
	default:
		return err
	}
}

type mcpAppKeyAdmission struct {
	Profile repo.UserOut
	Key     repo.AppKeyOut
}

// mcpAdmitToken performs the shared route-independent admission for MCP
// discovery and working calls: HTTPS, App-key lookup and profile binding,
// bounded account status, repeat personal-data consent, the acting user's
// fresh personal mcp capability and last-used tracking.
func (a *app) mcpAdmitToken(w http.ResponseWriter, r *http.Request, token string) (mcpAppKeyAdmission, error) {
	if a.services.AppKeys == nil {
		return mcpAppKeyAdmission{}, validate.NewRequestErrorCode(errors.New("app key authentication is unavailable"), http.StatusServiceUnavailable, "app_key_unavailable")
	}
	if !a.requestIsHTTPS(r) {
		logAppKeyAuth(r, "insecure_transport", uuid.Nil, nil)
		return mcpAppKeyAdmission{}, validate.NewRequestErrorCode(errors.New("valid authorization token is required"), http.StatusUnauthorized, mcpInvalidAppKeyCode)
	}
	key, err := a.services.AppKeys.Lookup(r.Context(), token)
	if err != nil {
		return mcpAppKeyAdmission{}, mcpAppKeyServiceError(err)
	}
	profile, err := a.services.AppKeys.LoadProfile(r.Context(), key)
	if err != nil {
		return mcpAppKeyAdmission{}, mcpAppKeyServiceError(err)
	}
	if err := a.services.AppKeys.CheckAccount(r.Context(), key.Issuer, key.Subject, false); err != nil {
		return mcpAppKeyAdmission{}, mcpAppKeyServiceError(err)
	}
	if err := a.personalDataConsentGate(w, r, profile); err != nil {
		return mcpAppKeyAdmission{}, err
	}
	if err := a.services.AppKeys.CheckMCP(r.Context(), key.Issuer, key.Subject); err != nil {
		return mcpAppKeyAdmission{}, mcpAppKeyServiceError(err)
	}
	if touchErr := a.repos.AppKeys.TouchLastUsed(r.Context(), key.ID, time.Now()); touchErr != nil {
		oplog.Warn(r.Context(), oplog.EventHostedAppKey).Str("error_type", oplog.ErrorType(touchErr)).Str("app_key_id", key.ID.String()).Msg("failed to update app key last_used_at")
	}
	return mcpAppKeyAdmission{Profile: profile, Key: key}, nil
}

// mwAuthMCPToken authenticates only hosted App keys for requests arriving on
// the trusted MCP channel. Cookies, query tokens, interactive sessions and
// self-hosted API keys are deliberately not considered. Admission runs before
// route, tenant and collection checks: channel, App-key lookup/profile,
// account status, consent, personal mcp, then the existing REST allowlist and
// collection rules.
func (a *app) mwAuthMCPToken(next errchain.Handler, w http.ResponseWriter, r *http.Request, span trace.Span) error {
	token, ok := mcpBearerToken(r)
	if !ok {
		span.SetAttributes(attribute.String("auth.outcome", "no_token"))
		return validate.NewRequestErrorCode(errors.New("valid authorization token is required"), http.StatusUnauthorized, mcpInvalidAppKeyCode)
	}
	span.SetAttributes(
		attribute.String("auth.token.source", "bearer"),
		attribute.Bool("auth.token.present", true),
	)
	r = r.WithContext(context.WithValue(r.Context(), hashedToken, token))
	admission, err := a.mcpAdmitToken(w, r, token)
	if err != nil {
		span.SetAttributes(attribute.String("auth.outcome", "mcp_refused"))
		return err
	}
	key, usr := admission.Key, admission.Profile

	policy, allowed := appKeyPolicyFor(r.Method, r.URL.Path)
	if !allowed {
		logAppKeyAuth(r, "route_forbidden", key.ID, nil)
		span.SetAttributes(attribute.String("auth.outcome", "app_key_route_forbidden"))
		return mcpAppKeyServiceError(services.ErrAppKeyForbidden)
	}
	if policy.labelmaker && appKeyQueryBool(r.URL.Query().Get("print")) {
		logAppKeyAuth(r, "print_forbidden", key.ID, nil)
		span.SetAttributes(attribute.String("auth.outcome", "app_key_print_forbidden"))
		return mcpAppKeyServiceError(services.ErrAppKeyForbidden)
	}
	tenantID, accessErr := a.appKeyTenantAccess(r, key, policy, span)
	if accessErr != nil {
		return normalizeMCPAppKeyError(r, accessErr)
	}

	ctxOut := services.SetUserCtx(r.Context(), &usr, "")
	ctxOut = services.SetAppKeyCtx(ctxOut, appKeyAuthFromKey(key))
	if tenantID != uuid.Nil {
		ctxOut = services.SetTenantCtx(ctxOut, tenantID)
	}
	r = r.WithContext(ctxOut)
	span.SetAttributes(
		attribute.String("auth.outcome", "authenticated"),
		attribute.String("auth.method", "app_key"),
		attribute.String("user.default_group_id", usr.DefaultGroupID.String()),
		attribute.Int("user.groups.count", len(usr.GroupIDs)),
		attribute.Bool("user.is_superuser", usr.IsSuperuser),
	)
	return next.ServeHTTP(w, r)
}

// mcpAdmit performs the route-independent admission for the two dedicated
// internal MCP endpoints and attaches the authenticated identity to the
// request context.
func (a *app) mcpAdmit(w http.ResponseWriter, r *http.Request) (*http.Request, mcpAppKeyAdmission, error) {
	token, ok := mcpBearerToken(r)
	if !ok {
		return r, mcpAppKeyAdmission{}, validate.NewRequestErrorCode(errors.New("valid authorization token is required"), http.StatusUnauthorized, mcpInvalidAppKeyCode)
	}
	admission, err := a.mcpAdmitToken(w, r, token)
	if err != nil {
		return r, mcpAppKeyAdmission{}, err
	}
	ctxOut := services.SetUserCtx(r.Context(), &admission.Profile, "")
	ctxOut = services.SetAppKeyCtx(ctxOut, appKeyAuthFromKey(admission.Key))
	return r.WithContext(ctxOut), admission, nil
}

func validMCPDiscoveryBody(body []byte) bool {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return true
	}
	var method string
	if err := json.Unmarshal(body, &method); err == nil {
		return method == "server/discover" || method == "tools/list"
	}
	var object struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(body, &object); err != nil {
		return false
	}
	return object.Method == "server/discover" || object.Method == "tools/list"
}

// handleMCPDiscoveryCheck is the separate core admission check for MCP
// discovery. It requires no collection or tenant.
func (a *app) handleMCPDiscoveryCheck(w http.ResponseWriter, r *http.Request) error {
	r, _, err := a.mcpAdmit(w, r)
	if err != nil {
		return err
	}
	if r.Body != nil {
		body, readErr := io.ReadAll(io.LimitReader(r.Body, 4097))
		if readErr != nil || len(body) > 4096 || !validMCPDiscoveryBody(body) {
			return validate.NewRequestErrorCode(errors.New("invalid discovery request"), http.StatusBadRequest, "invalid_params")
		}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleMCPCollections returns the core-computed collection projection for the
// authenticated App key. A failed permission check is an error, never an empty
// list.
func (a *app) handleMCPCollections(w http.ResponseWriter, r *http.Request) error {
	r, _, err := a.mcpAdmit(w, r)
	if err != nil {
		return err
	}
	collections, err := a.services.Group.MCPCollections(services.NewContext(r.Context()))
	if err != nil {
		oplog.Warn(r.Context(), oplog.EventHostedAppKey).Str("code", mcpPermissionsUnavailableCode).Msg("hosted MCP collection permission check failed")
		return validate.NewRequestErrorCode(errors.New("collection permissions are unavailable"), http.StatusServiceUnavailable, mcpPermissionsUnavailableCode)
	}
	return server.JSON(w, http.StatusOK, struct {
		Collections []services.MCPCollection `json:"collections"`
	}{Collections: collections})
}
