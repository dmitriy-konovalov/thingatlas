package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// appKeyRoutePolicy describes what one approved App-key route may access.
type appKeyRoutePolicy struct {
	access           repo.AppKeyAccess
	collectionScoped bool
	labelmaker       bool
	// mcpExcluded keeps public-REST-only routes out of the trusted MCP channel.
	mcpExcluded bool
}

func appKeyAPIParts(path string) ([]string, bool) {
	const prefix = "/api/v1/"
	if !strings.HasPrefix(path, prefix) {
		return nil, false
	}
	rest := strings.TrimPrefix(path, prefix)
	if rest == "" {
		return nil, false
	}
	parts := strings.Split(rest, "/")
	for _, part := range parts {
		if part == "" {
			return nil, false
		}
	}
	return parts, true
}

type appKeyRoutePattern struct {
	method string
	parts  []string
	policy appKeyRoutePolicy
}

func appKeyRoute(method, pattern string, policy appKeyRoutePolicy) appKeyRoutePattern {
	return appKeyRoutePattern{
		method: method,
		parts:  strings.Split(pattern, "/"),
		policy: policy,
	}
}

var (
	appKeyReadRoute  = appKeyRoutePolicy{access: repo.AppKeyAccessRead, collectionScoped: true}
	appKeyWriteRoute = appKeyRoutePolicy{access: repo.AppKeyAccessWrite, collectionScoped: true}
	appKeyLabelRoute = appKeyRoutePolicy{access: repo.AppKeyAccessRead, collectionScoped: true, labelmaker: true}
	// Collection import is available to App keys only over public REST; the
	// internal MCP proxy and MCP admission never expose or accept it.
	appKeyImportRoute = appKeyRoutePolicy{access: repo.AppKeyAccessWrite, collectionScoped: true, mcpExcluded: true}

	// appKeyRouteTable is the exact allowlist. Entries with '*' match one
	// non-empty path segment; no other method/path pair is accepted.
	appKeyRouteTable = []appKeyRoutePattern{
		appKeyRoute(http.MethodGet, "groups/all", appKeyRoutePolicy{}),
		appKeyRoute(http.MethodGet, "users/self", appKeyRoutePolicy{}),
		appKeyRoute(http.MethodGet, "users/self/commercial-usage", appKeyRoutePolicy{}),
		appKeyRoute(http.MethodGet, "users/self/subscription", appKeyRoutePolicy{}),

		appKeyRoute(http.MethodGet, "groups", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "entities", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "tags", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "entity-types", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "templates", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "maintenance", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "qrcode", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "groups/statistics", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "entities/export", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "entities/fields", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "entities/tree", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "reporting/bill-of-materials", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "group/exports", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "groups/statistics/purchase-price", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "groups/statistics/locations", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "groups/statistics/tags", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "entities/fields/values", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "entities/*", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "tags/*", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "templates/*", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "assets/*", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "entities/*/path", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "entities/*/history", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "entities/*/maintenance", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "group/exports/*", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "labelmaker/entity/*", appKeyLabelRoute),
		appKeyRoute(http.MethodGet, "labelmaker/location/*", appKeyLabelRoute),
		appKeyRoute(http.MethodGet, "labelmaker/item/*", appKeyLabelRoute),
		appKeyRoute(http.MethodGet, "labelmaker/asset/*", appKeyLabelRoute),
		appKeyRoute(http.MethodGet, "entities/*/attachments/*", appKeyReadRoute),
		appKeyRoute(http.MethodGet, "group/exports/*/download", appKeyReadRoute),

		appKeyRoute(http.MethodPost, "entities", appKeyWriteRoute),
		appKeyRoute(http.MethodPost, "entities/import", appKeyImportRoute),
		appKeyRoute(http.MethodPost, "tags", appKeyWriteRoute),
		appKeyRoute(http.MethodPost, "entity-types", appKeyWriteRoute),
		appKeyRoute(http.MethodPost, "templates", appKeyWriteRoute),
		// Preparing an archive is listed with read access and is limited to an
		// open collection by the active-collection middleware.
		appKeyRoute(http.MethodPost, "group/exports", appKeyReadRoute),
		appKeyRoute(http.MethodPost, "group/import", appKeyImportRoute),
		appKeyRoute(http.MethodPost, "entities/*/duplicate", appKeyWriteRoute),
		appKeyRoute(http.MethodPost, "entities/*/maintenance", appKeyWriteRoute),
		appKeyRoute(http.MethodPost, "entities/*/attachments", appKeyWriteRoute),
		appKeyRoute(http.MethodPost, "templates/*/create-item", appKeyWriteRoute),
		appKeyRoute(http.MethodPost, "entities/*/attachments/external", appKeyWriteRoute),

		appKeyRoute(http.MethodPut, "entities/*", appKeyWriteRoute),
		appKeyRoute(http.MethodPut, "tags/*", appKeyWriteRoute),
		appKeyRoute(http.MethodPut, "entity-types/*", appKeyWriteRoute),
		appKeyRoute(http.MethodPut, "templates/*", appKeyWriteRoute),
		appKeyRoute(http.MethodPut, "maintenance/*", appKeyWriteRoute),
		appKeyRoute(http.MethodPut, "entities/*/attachments/*", appKeyWriteRoute),

		appKeyRoute(http.MethodPatch, "entities/*", appKeyWriteRoute),

		appKeyRoute(http.MethodDelete, "entities/*", appKeyWriteRoute),
		appKeyRoute(http.MethodDelete, "tags/*", appKeyWriteRoute),
		appKeyRoute(http.MethodDelete, "entity-types/*", appKeyWriteRoute),
		appKeyRoute(http.MethodDelete, "templates/*", appKeyWriteRoute),
		appKeyRoute(http.MethodDelete, "maintenance/*", appKeyWriteRoute),
		appKeyRoute(http.MethodDelete, "group/exports/*", appKeyWriteRoute),
		appKeyRoute(http.MethodDelete, "entities/*/attachments/*", appKeyWriteRoute),
	}
)

// appKeyPolicyFor is the exact allowlist of method/path pairs available to a
// hosted App key on the public REST listener. Every other route, including key
// management, profile changes, subscription changes, sessions, membership,
// invitations, collection settings, actions, printing, WebSocket and service
// API, is refused. Collection import routes are public-REST-only and are
// excluded from MCP by appKeyMCPPolicyFor.
func appKeyPolicyFor(method, path string) (appKeyRoutePolicy, bool) {
	parts, ok := appKeyAPIParts(path)
	if !ok {
		return appKeyRoutePolicy{}, false
	}
	for _, route := range appKeyRouteTable {
		if route.method != method || len(route.parts) != len(parts) {
			continue
		}
		matched := true
		for i, segment := range route.parts {
			if segment != "*" && segment != parts[i] {
				matched = false
				break
			}
		}
		if matched {
			return route.policy, true
		}
	}
	return appKeyRoutePolicy{}, false
}

// appKeyMCPPolicyFor is the App-key policy for the trusted internal MCP
// channel. It narrows the public REST allowlist by refusing routes that exist
// only on public REST, such as collection import.
func appKeyMCPPolicyFor(method, path string) (appKeyRoutePolicy, bool) {
	policy, ok := appKeyPolicyFor(method, path)
	if !ok || policy.mcpExcluded {
		return appKeyRoutePolicy{}, false
	}
	return policy, true
}

func appKeyQueryBool(raw string) bool {
	value, err := strconv.ParseBool(raw)
	return err == nil && value
}

func (a *app) requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return a.conf.Options.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https"
}

func appKeyError(err error) error {
	switch {
	case errors.Is(err, services.ErrAppKeyUnavailable):
		return validate.NewRequestErrorCode(errors.New("app key authentication is unavailable"), http.StatusServiceUnavailable, "app_key_unavailable")
	case errors.Is(err, services.ErrAppKeyInvalid):
		return validate.NewRequestError(errors.New("valid authorization token is required"), http.StatusUnauthorized)
	case errors.Is(err, services.ErrAppKeyRevoked), errors.Is(err, services.ErrAppKeyExpired):
		return validate.NewRequestError(errors.New("valid authorization token is required"), http.StatusUnauthorized)
	case errors.Is(err, services.ErrAppKeyForbidden):
		return validate.NewRequestErrorCode(errors.New("app key is not allowed for this route or collection"), http.StatusForbidden, "app_key_forbidden")
	case errors.Is(err, services.ErrAppKeyAccountDenied):
		return validate.NewRequestErrorCode(errors.New("hosted account is not allowed"), http.StatusForbidden, "app_key_account_denied")
	case errors.Is(err, services.ErrHostedAccountStatusUnavailable):
		return validate.NewRequestErrorCode(errors.New("hosted account status is unavailable"), http.StatusServiceUnavailable, "app_key_account_unavailable")
	default:
		return err
	}
}

func (a *app) authenticateAppKey(r *http.Request, token string, span trace.Span) (repo.UserOut, *services.AppKeyAuth, uuid.UUID, error) {
	if !a.requestIsHTTPS(r) || a.services.AppKeys == nil {
		if a.services.AppKeys == nil {
			return repo.UserOut{}, nil, uuid.Nil, appKeyError(services.ErrAppKeyUnavailable)
		}
		logAppKeyAuth(r, "insecure_transport", uuid.Nil, nil)
		span.SetAttributes(attribute.String("auth.outcome", "app_key_insecure"))
		return repo.UserOut{}, nil, uuid.Nil, validate.NewRequestError(errors.New("valid authorization token is required"), http.StatusUnauthorized)
	}
	key, keyErr := a.services.AppKeys.Lookup(r.Context(), token)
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
		return repo.UserOut{}, nil, uuid.Nil, appKeyError(keyErr)
	}

	policy, allowed := appKeyPolicyFor(r.Method, r.URL.Path)
	if !allowed {
		logAppKeyAuth(r, "route_forbidden", key.ID, nil)
		span.SetAttributes(attribute.String("auth.outcome", "app_key_route_forbidden"))
		return repo.UserOut{}, nil, uuid.Nil, appKeyError(services.ErrAppKeyForbidden)
	}
	if policy.labelmaker && appKeyQueryBool(r.URL.Query().Get("print")) {
		logAppKeyAuth(r, "print_forbidden", key.ID, nil)
		span.SetAttributes(attribute.String("auth.outcome", "app_key_print_forbidden"))
		return repo.UserOut{}, nil, uuid.Nil, appKeyError(services.ErrAppKeyForbidden)
	}
	tenantID, accessErr := a.appKeyTenantAccess(r, key, policy, span)
	if accessErr != nil {
		return repo.UserOut{}, nil, uuid.Nil, accessErr
	}

	profile, profileErr := a.services.AppKeys.LoadProfile(r.Context(), key)
	if profileErr != nil {
		recordMwSpanError(span, profileErr)
		span.SetAttributes(attribute.String("auth.outcome", "app_key_profile_refused"))
		return repo.UserOut{}, nil, uuid.Nil, appKeyError(profileErr)
	}
	if statusErr := a.services.AppKeys.CheckAccount(r.Context(), key.Issuer, key.Subject, false); statusErr != nil {
		code := "account_unavailable"
		if errors.Is(statusErr, services.ErrAppKeyAccountDenied) {
			code = "account_denied"
		}
		logAppKeyAuth(r, code, key.ID, nil)
		span.SetAttributes(attribute.String("auth.outcome", "app_key_account_refused"))
		return repo.UserOut{}, nil, uuid.Nil, appKeyError(statusErr)
	}
	if touchErr := a.repos.AppKeys.TouchLastUsed(r.Context(), key.ID, time.Now()); touchErr != nil {
		oplog.Warn(r.Context(), oplog.EventHostedAppKey).Str("error_type", oplog.ErrorType(touchErr)).Str("app_key_id", key.ID.String()).Msg("failed to update app key last_used_at")
	}
	return profile, appKeyAuthFromKey(key), tenantID, nil
}

func (a *app) appKeyTenantAccess(r *http.Request, key repo.AppKeyOut, policy appKeyRoutePolicy, span trace.Span) (uuid.UUID, error) {
	if !policy.collectionScoped {
		return uuid.Nil, nil
	}
	if r.URL.Query().Get("tenant") != "" {
		span.SetAttributes(attribute.String("auth.outcome", "app_key_tenant_query_forbidden"))
		return uuid.Nil, validate.NewRequestError(errors.New("tenant query is not accepted for app keys"), http.StatusBadRequest)
	}
	tenantHeader := r.Header.Get("X-Tenant")
	if tenantHeader == "" {
		span.SetAttributes(attribute.String("auth.outcome", "app_key_tenant_missing"))
		return uuid.Nil, validate.NewRequestError(errors.New("X-Tenant header is required for app keys"), http.StatusBadRequest)
	}
	parsedTenant, parseErr := uuid.Parse(tenantHeader)
	if parseErr != nil || parsedTenant == uuid.Nil {
		span.SetAttributes(attribute.String("auth.outcome", "app_key_tenant_invalid"))
		return uuid.Nil, validate.NewRequestError(errors.New("invalid X-Tenant header format"), http.StatusBadRequest)
	}
	if accessErr := a.services.AppKeys.CollectionAccess(r.Context(), key, parsedTenant, policy.access); accessErr != nil {
		if errors.Is(accessErr, services.ErrAppKeyForbidden) {
			logAppKeyAuth(r, "collection_forbidden", key.ID, nil)
		} else {
			recordMwSpanError(span, accessErr)
		}
		span.SetAttributes(attribute.String("auth.outcome", "app_key_collection_refused"))
		return uuid.Nil, appKeyError(accessErr)
	}
	return parsedTenant, nil
}

// appKeyAuthFromKey builds the request context value from the authenticated
// App-key metadata and its immutable collection permissions.
func appKeyAuthFromKey(key repo.AppKeyOut) *services.AppKeyAuth {
	permissions := make(map[uuid.UUID]repo.AppKeyAccess, len(key.Collections))
	for _, permission := range key.Collections {
		permissions[permission.CollectionID] = permission.Access
	}
	return &services.AppKeyAuth{
		ID:          key.ID,
		UserID:      key.UserID,
		Issuer:      key.Issuer,
		Subject:     key.Subject,
		Permissions: permissions,
	}
}

func logAppKeyAuth(r *http.Request, code string, keyID uuid.UUID, err error) {
	event := oplog.Warn(r.Context(), oplog.EventHostedAppKey).Str("code", code)
	if keyID != uuid.Nil {
		event = event.Str("app_key_id", keyID.String())
	}
	if err != nil {
		event = event.Str("error_type", oplog.ErrorType(err))
	}
	event.Msg("hosted app key access refused")
}
