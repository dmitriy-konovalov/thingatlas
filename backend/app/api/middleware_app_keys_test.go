package main

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func TestAppKeyRouteAllowlistExactPairs(t *testing.T) {
	id := "11111111-1111-4111-8111-111111111111"
	aid := "22222222-2222-4222-8222-222222222222"
	allowed := []struct {
		method string
		path   string
		access repo.AppKeyAccess
		scoped bool
		label  bool
	}{
		{http.MethodGet, "/api/v1/groups/all", "", false, false},
		{http.MethodGet, "/api/v1/users/self", "", false, false},
		{http.MethodGet, "/api/v1/users/self/commercial-usage", "", false, false},
		{http.MethodGet, "/api/v1/users/self/subscription", "", false, false},

		{http.MethodGet, "/api/v1/groups", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/groups/statistics", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/groups/statistics/purchase-price", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/groups/statistics/locations", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/groups/statistics/tags", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities/" + id, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities/" + id + "/path", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities/tree", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities/fields", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities/fields/values", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/tags", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/tags/" + id, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entity-types", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/templates", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/templates/" + id, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/maintenance", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities/" + id + "/maintenance", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities/" + id + "/attachments/" + aid, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/assets/" + id, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/qrcode", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/labelmaker/entity/" + id, repo.AppKeyAccessRead, true, true},
		{http.MethodGet, "/api/v1/labelmaker/location/" + id, repo.AppKeyAccessRead, true, true},
		{http.MethodGet, "/api/v1/labelmaker/item/" + id, repo.AppKeyAccessRead, true, true},
		{http.MethodGet, "/api/v1/labelmaker/asset/" + id, repo.AppKeyAccessRead, true, true},
		{http.MethodGet, "/api/v1/entities/export", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/reporting/bill-of-materials", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/group/exports", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/group/exports/" + id, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/group/exports/" + id + "/download", repo.AppKeyAccessRead, true, false},
		{http.MethodPost, "/api/v1/group/exports", repo.AppKeyAccessRead, true, false},

		{http.MethodPost, "/api/v1/entities", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/entities/" + id + "/duplicate", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/tags", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/entity-types", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/templates", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/templates/" + id + "/create-item", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/entities/" + id + "/maintenance", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/entities/" + id + "/attachments", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/entities/" + id + "/attachments/external", repo.AppKeyAccessWrite, true, false},
		{http.MethodPut, "/api/v1/entities/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodPut, "/api/v1/tags/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodPut, "/api/v1/entity-types/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodPut, "/api/v1/templates/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodPut, "/api/v1/maintenance/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodPut, "/api/v1/entities/" + id + "/attachments/" + aid, repo.AppKeyAccessWrite, true, false},
		{http.MethodPatch, "/api/v1/entities/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodDelete, "/api/v1/entities/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodDelete, "/api/v1/tags/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodDelete, "/api/v1/entity-types/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodDelete, "/api/v1/templates/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodDelete, "/api/v1/maintenance/" + id, repo.AppKeyAccessWrite, true, false},
		{http.MethodDelete, "/api/v1/entities/" + id + "/attachments/" + aid, repo.AppKeyAccessWrite, true, false},
		{http.MethodDelete, "/api/v1/group/exports/" + id, repo.AppKeyAccessWrite, true, false},
	}
	for _, tc := range allowed {
		policy, ok := appKeyPolicyFor(tc.method, tc.path)
		require.True(t, ok, "%s %s must be allowed", tc.method, tc.path)
		require.Equal(t, tc.access, policy.access, "%s %s access", tc.method, tc.path)
		require.Equal(t, tc.scoped, policy.collectionScoped, "%s %s collection scope", tc.method, tc.path)
		require.Equal(t, tc.label, policy.labelmaker, "%s %s labelmaker", tc.method, tc.path)
	}

	denied := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/users/self/app-keys"},
		{http.MethodPost, "/api/v1/users/self/app-keys"},
		{http.MethodDelete, "/api/v1/users/self/app-keys/" + id},
		{http.MethodGet, "/api/v1/users/self/api-keys"},
		{http.MethodPost, "/api/v1/users/self/api-keys"},
		{http.MethodGet, "/api/v1/users/self/settings"},
		{http.MethodPut, "/api/v1/users/self/settings"},
		{http.MethodPut, "/api/v1/users/self"},
		{http.MethodDelete, "/api/v1/users/self"},
		{http.MethodPut, "/api/v1/users/self/change-password"},
		{http.MethodPost, "/api/v1/users/logout"},
		{http.MethodPost, "/api/v1/users/logout/all"},
		{http.MethodGet, "/api/v1/users/refresh"},
		{http.MethodPut, "/api/v1/groups"},
		{http.MethodPost, "/api/v1/groups"},
		{http.MethodDelete, "/api/v1/groups"},
		{http.MethodPost, "/api/v1/groups/closure"},
		{http.MethodDelete, "/api/v1/groups/closure"},
		{http.MethodPost, "/api/v1/groups/deletion-confirmation"},
		{http.MethodGet, "/api/v1/groups/members"},
		{http.MethodDelete, "/api/v1/groups/members/" + id},
		{http.MethodGet, "/api/v1/groups/invitations"},
		{http.MethodPost, "/api/v1/groups/invitations"},
		{http.MethodDelete, "/api/v1/groups/invitations/" + id},
		{http.MethodPost, "/api/v1/groups/invitations/" + id + "/accept"},
		{http.MethodPost, "/api/v1/group/import"},
		{http.MethodPost, "/api/v1/entities/import"},
		{http.MethodPost, "/api/v1/actions/ensure-asset-ids"},
		{http.MethodPost, "/api/v1/actions/wipe-inventory"},
		{http.MethodPost, "/api/v1/labelmaker/entity/" + id},
		{http.MethodPost, "/api/v1/entities/" + id + "/attachments/" + aid},
		{http.MethodGet, "/api/v1/entities/" + id + "/attachments"},
		{http.MethodPut, "/api/v1/entities/" + id + "/maintenance"},
		{http.MethodPatch, "/api/v1/tags/" + id},
		{http.MethodGet, "/api/v1/ws/events"},
		{http.MethodGet, "/api/v1/telemetry"},
		{http.MethodPost, "/api/v1/telemetry"},
		{http.MethodGet, "/api/v1/notifiers"},
		{http.MethodGet, "/api/v1/groups/statistics/unknown"},
		{http.MethodGet, "/api/v1/entities/export/extra"},
		{http.MethodGet, "/api/v1/group/exports/" + id + "/download/extra"},
		{http.MethodDelete, "/api/v1/group/exports"},
	}
	for _, tc := range denied {
		_, ok := appKeyPolicyFor(tc.method, tc.path)
		require.False(t, ok, "%s %s must be refused", tc.method, tc.path)
	}
}
