package main

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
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

		{http.MethodGet, groupsCollectionPath, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/groups/statistics", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/groups/statistics/purchase-price", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/groups/statistics/locations", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/groups/statistics/tags", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, entities, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities/" + id, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities/" + id + "/path", repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/entities/" + id + "/history", repo.AppKeyAccessRead, true, false},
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
		{http.MethodGet, groupExportsPath, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/group/exports/" + id, repo.AppKeyAccessRead, true, false},
		{http.MethodGet, "/api/v1/group/exports/" + id + "/download", repo.AppKeyAccessRead, true, false},
		{http.MethodPost, groupExportsPath, repo.AppKeyAccessRead, true, false},

		{http.MethodPost, "/api/v1/entities", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, csvImportPath, repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/entities/" + id + "/duplicate", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/tags", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/entity-types", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, "/api/v1/templates", repo.AppKeyAccessWrite, true, false},
		{http.MethodPost, collectionImportPath, repo.AppKeyAccessWrite, true, false},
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
		{http.MethodGet, appKeyManagementPath},
		{http.MethodPost, appKeyManagementPath},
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
		{http.MethodPut, groupsCollectionPath},
		{http.MethodPost, groupsCollectionPath},
		{http.MethodDelete, groupsCollectionPath},
		{http.MethodPost, "/api/v1/groups/closure"},
		{http.MethodDelete, "/api/v1/groups/closure"},
		{http.MethodPost, "/api/v1/groups/deletion-confirmation"},
		{http.MethodGet, "/api/v1/groups/members"},
		{http.MethodDelete, "/api/v1/groups/members/" + id},
		{http.MethodGet, "/api/v1/groups/invitations"},
		{http.MethodPost, "/api/v1/groups/invitations"},
		{http.MethodDelete, "/api/v1/groups/invitations/" + id},
		{http.MethodPost, "/api/v1/groups/invitations/" + id + "/accept"},
		{http.MethodPost, "/api/v1/actions/ensure-asset-ids"},
		{http.MethodPost, "/api/v1/actions/wipe-inventory"},
		{http.MethodPost, "/api/v1/labelmaker/entity/" + id},
		{http.MethodPost, "/api/v1/entities/" + id + "/attachments/" + aid},
		{http.MethodGet, "/api/v1/entities/" + id + "/attachments"},
		{http.MethodPut, "/api/v1/entities/" + id + "/maintenance"},
		{http.MethodPatch, "/api/v1/tags/" + id},
		{http.MethodGet, "/api/v1/ws/events"},
		{http.MethodGet, "/api/v1/offline/collections/" + id + "/snapshot"},
		{http.MethodGet, "/api/v1/offline/collections/" + id + "/files/" + aid},
		{http.MethodGet, "/api/v1/telemetry"},
		{http.MethodPost, "/api/v1/telemetry"},
		{http.MethodGet, "/api/v1/notifiers"},
		{http.MethodGet, "/api/v1/groups/statistics/unknown"},
		{http.MethodGet, "/api/v1/entities/export/extra"},
		{http.MethodGet, "/api/v1/group/exports/" + id + "/download/extra"},
		{http.MethodDelete, groupExportsPath},
	}
	for _, tc := range denied {
		_, ok := appKeyPolicyFor(tc.method, tc.path)
		require.False(t, ok, "%s %s must be refused", tc.method, tc.path)
	}

	// Compare the policy against the routes actually mounted by the hosted
	// router: any mounted pair the policy allows must be in the explicit list,
	// and every listed pair must be mounted. This catches a newly added route
	// silently becoming available to App keys.
	_, router, _ := newCloudTestApp(t)
	normalize := func(path string) string {
		path = regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(path, "{}")
		return regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`).ReplaceAllString(path, "{}")
	}
	expected := make(map[string]bool, len(allowed))
	for _, tc := range allowed {
		expected[tc.method+" "+normalize(tc.path)] = true
	}
	mounted := make(map[string]bool)
	sample := uuid.NewString()
	err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/v1/") {
			return nil
		}
		key := method + " " + normalize(route)
		mounted[key] = true
		concrete := regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(route, sample)
		concrete = strings.ReplaceAll(concrete, "*", sample)
		if _, ok := appKeyPolicyFor(method, concrete); ok {
			require.True(t, expected[key], "%s %s is mounted and allowed but missing from the explicit allowlist test", method, route)
		}
		return nil
	})
	require.NoError(t, err)
	for key := range expected {
		require.True(t, mounted[key], "explicitly allowed route %s is not mounted", key)
	}
}

func TestAppKeyMCPPolicyExcludesPublicRESTImportRoutes(t *testing.T) {
	for _, path := range []string{csvImportPath, collectionImportPath} {
		publicPolicy, ok := appKeyPolicyFor(http.MethodPost, path)
		require.True(t, ok, "%s must be allowed on public REST", path)
		require.Equal(t, repo.AppKeyAccessWrite, publicPolicy.access)
		require.True(t, publicPolicy.collectionScoped)
		require.True(t, publicPolicy.mcpExcluded)

		_, ok = appKeyMCPPolicyFor(http.MethodPost, path)
		require.False(t, ok, "%s must stay excluded from the internal MCP channel", path)
	}

	for _, route := range []struct{ method, path string }{
		{http.MethodGet, entities},
		{http.MethodGet, "/api/v1/entities/" + uuid.NewString()},
		{http.MethodGet, "/api/v1/entities/" + uuid.NewString() + "/history"},
		{http.MethodGet, groupExportsPath},
		{http.MethodPost, groupExportsPath},
		{http.MethodPost, "/api/v1/entities"},
	} {
		policy, ok := appKeyMCPPolicyFor(route.method, route.path)
		require.True(t, ok, "%s %s must stay on the MCP App-key allowlist", route.method, route.path)
		require.False(t, policy.mcpExcluded)
	}
}
