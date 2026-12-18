package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

// appKeyRoutePolicy describes what one approved App-key route may access.
type appKeyRoutePolicy struct {
	access           repo.AppKeyAccess
	collectionScoped bool
	labelmaker       bool
	groupsAll        bool
	profileSelf      bool
	commercialUsage  bool
	subscription     bool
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

// appKeyPolicyFor is the exact allowlist of method/path pairs available to a
// hosted App key. Every other route, including key management, profile
// changes, subscription changes, sessions, membership, invitations,
// collection settings, import, actions, printing, WebSocket, service API and
// MCP, is refused.
func appKeyPolicyFor(method, path string) (appKeyRoutePolicy, bool) {
	parts, ok := appKeyAPIParts(path)
	if !ok {
		return appKeyRoutePolicy{}, false
	}
	readOnly := func() (appKeyRoutePolicy, bool) {
		return appKeyRoutePolicy{access: repo.AppKeyAccessRead, collectionScoped: true}, true
	}
	writeOnly := func() (appKeyRoutePolicy, bool) {
		return appKeyRoutePolicy{access: repo.AppKeyAccessWrite, collectionScoped: true}, true
	}

	switch method {
	case http.MethodGet:
		joined := strings.Join(parts, "/")
		switch joined {
		case "groups/all":
			return appKeyRoutePolicy{groupsAll: true}, true
		case "users/self":
			return appKeyRoutePolicy{profileSelf: true}, true
		case "users/self/commercial-usage":
			return appKeyRoutePolicy{commercialUsage: true}, true
		case "users/self/subscription":
			return appKeyRoutePolicy{subscription: true}, true
		case "groups", "entities", "tags", "entity-types", "templates", "maintenance",
			"qrcode", "groups/statistics", "entities/export", "entities/fields",
			"entities/tree", "reporting/bill-of-materials", "group/exports",
			"groups/statistics/purchase-price", "groups/statistics/locations",
			"groups/statistics/tags", "entities/fields/values":
			return readOnly()
		}
		switch len(parts) {
		case 2:
			switch parts[0] {
			case "entities", "tags", "templates", "assets":
				return readOnly()
			}
		case 3:
			if parts[0] == "entities" && (parts[2] == "path" || parts[2] == "maintenance") {
				return readOnly()
			}
			if parts[0] == "group" && parts[1] == "exports" {
				return readOnly()
			}
			if parts[0] == "labelmaker" {
				switch parts[1] {
				case "entity", "location", "item", "asset":
					policy, ok := readOnly()
					policy.labelmaker = true
					return policy, ok
				}
			}
		case 4:
			if parts[0] == "entities" && parts[2] == "attachments" {
				return readOnly()
			}
			if parts[0] == "group" && parts[1] == "exports" && parts[3] == "download" {
				return readOnly()
			}
		}
		return appKeyRoutePolicy{}, false

	case http.MethodPost:
		switch {
		case len(parts) == 1 && (parts[0] == "entities" || parts[0] == "tags" ||
			parts[0] == "entity-types" || parts[0] == "templates"):
			return writeOnly()
		case len(parts) == 2 && parts[0] == "group" && parts[1] == "exports":
			// Preparing an archive is listed with read access and is limited to
			// an open collection by the active-collection middleware.
			return readOnly()
		case len(parts) == 3 && parts[0] == "entities" &&
			(parts[2] == "duplicate" || parts[2] == "maintenance" || parts[2] == "attachments"):
			return writeOnly()
		case len(parts) == 3 && parts[0] == "templates" && parts[2] == "create-item":
			return writeOnly()
		case len(parts) == 4 && parts[0] == "entities" && parts[2] == "attachments" && parts[3] == "external":
			return writeOnly()
		}
		return appKeyRoutePolicy{}, false

	case http.MethodPut:
		switch {
		case len(parts) == 2 && (parts[0] == "entities" || parts[0] == "tags" ||
			parts[0] == "entity-types" || parts[0] == "templates" || parts[0] == "maintenance"):
			return writeOnly()
		case len(parts) == 4 && parts[0] == "entities" && parts[2] == "attachments":
			return writeOnly()
		}
		return appKeyRoutePolicy{}, false

	case http.MethodPatch:
		if len(parts) == 2 && parts[0] == "entities" {
			return writeOnly()
		}
		return appKeyRoutePolicy{}, false

	case http.MethodDelete:
		switch {
		case len(parts) == 2 && (parts[0] == "entities" || parts[0] == "tags" ||
			parts[0] == "entity-types" || parts[0] == "templates" || parts[0] == "maintenance"):
			return writeOnly()
		case len(parts) == 3 && parts[0] == "group" && parts[1] == "exports":
			return writeOnly()
		case len(parts) == 4 && parts[0] == "entities" && parts[2] == "attachments":
			return writeOnly()
		}
		return appKeyRoutePolicy{}, false
	}
	return appKeyRoutePolicy{}, false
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
