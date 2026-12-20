package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func TestCloudHostedNotificationSettingsOwnerScoped(t *testing.T) {
	f := newCloudIsolationFixture(t)
	path := "/api/v1/groups/notifications"

	f.request("GET", path, "", f.first, "", http.StatusUnauthorized)
	f.request("PUT", path, "", f.first, `{"maintenanceRemindersEnabled":true}`, http.StatusUnauthorized)

	var settings repo.GroupNotificationSettings
	response := f.request("GET", path, f.shared, f.first, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &settings))
	require.False(t, settings.MaintenanceRemindersEnabled, "the hosted setting is off by default")

	// The other collection owner sees the setting off for their own collection.
	response = f.request("GET", path, f.otherOwner, f.second, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &settings))
	require.False(t, settings.MaintenanceRemindersEnabled)

	// A member of the collection cannot read or change its setting even
	// though they have ordinary access.
	f.request("GET", path, f.shared, f.second, "", http.StatusForbidden)
	f.request("PUT", path, f.shared, f.second, `{"maintenanceRemindersEnabled":true}`, http.StatusForbidden)

	// Ownership of another collection does not grant access to this one.
	f.request("GET", path, f.otherOwner, f.first, "", http.StatusForbidden)
	f.request("PUT", path, f.otherOwner, f.first, `{"maintenanceRemindersEnabled":true}`, http.StatusForbidden)

	// A member invited into the first collection is refused as well.
	member, memberSubject := newHostedProfile(t, f.app)
	memberToken := loginHosted(t, f.app, member)
	invite := f.request("POST", "/api/v1/groups/invitations", f.shared, f.first,
		fmt.Sprintf(`{"uses":1,"expiresAt":%q,"recipientIssuer":%q,"recipientSubject":%q}`,
			time.Now().Add(time.Hour).UTC().Format(time.RFC3339), testCloudIssuer, memberSubject), http.StatusCreated)
	var invitation struct{ Token string }
	require.NoError(t, json.Unmarshal(invite.Body.Bytes(), &invitation))
	f.request("POST", "/api/v1/groups/invitations/"+invitation.Token, memberToken, uuid.Nil, "", http.StatusOK)
	f.request("GET", path, memberToken, f.first, "", http.StatusForbidden)
	f.request("PUT", path, memberToken, f.first, `{"maintenanceRemindersEnabled":true}`, http.StatusForbidden)

	// The owner toggles only the first collection.
	response = f.request("PUT", path, f.shared, f.first, `{"maintenanceRemindersEnabled":true}`, http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &settings))
	require.True(t, settings.MaintenanceRemindersEnabled)
	response = f.request("GET", path, f.shared, f.first, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &settings))
	require.True(t, settings.MaintenanceRemindersEnabled)

	// The other collection stayed off, and the other owner still sees only it.
	response = f.request("GET", path, f.otherOwner, f.second, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &settings))
	require.False(t, settings.MaintenanceRemindersEnabled)

	// Disabling the setting turns it off again.
	response = f.request("PUT", path, f.shared, f.first, `{"maintenanceRemindersEnabled":false}`, http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &settings))
	require.False(t, settings.MaintenanceRemindersEnabled)
	response = f.request("GET", path, f.shared, f.first, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &settings))
	require.False(t, settings.MaintenanceRemindersEnabled)

	// Loss of ordinary access closes the setting to the owner too.
	f.activity(f.first, 2, false)
	f.request("GET", path, f.shared, f.first, "", http.StatusForbidden)
	f.request("PUT", path, f.shared, f.first, `{"maintenanceRemindersEnabled":true}`, http.StatusForbidden)
	f.activity(f.first, 3, true)
	f.request("GET", path, f.shared, f.first, "", http.StatusOK)
}

func TestCloudHostedNotificationSettingsTwoOwnedCollectionsAreIndependent(t *testing.T) {
	f := newCloudIsolationFixture(t)
	path := "/api/v1/groups/notifications"
	second := createHostedCollectionHTTP(t, f.router, f.shared, "Second owned household", http.StatusCreated)

	var firstSettings, secondSettings repo.GroupNotificationSettings
	response := f.request("GET", path, f.shared, f.first, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &firstSettings))
	response = f.request("GET", path, f.shared, second, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &secondSettings))
	require.False(t, firstSettings.MaintenanceRemindersEnabled)
	require.False(t, secondSettings.MaintenanceRemindersEnabled)

	f.request("PUT", path, f.shared, f.first, `{"maintenanceRemindersEnabled":true}`, http.StatusOK)
	response = f.request("GET", path, f.shared, f.first, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &firstSettings))
	require.True(t, firstSettings.MaintenanceRemindersEnabled)
	response = f.request("GET", path, f.shared, second, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &secondSettings))
	require.False(t, secondSettings.MaintenanceRemindersEnabled, "enabling one collection must not affect another owned collection")

	f.request("PUT", path, f.shared, second, `{"maintenanceRemindersEnabled":true}`, http.StatusOK)
	f.request("PUT", path, f.shared, f.first, `{"maintenanceRemindersEnabled":false}`, http.StatusOK)
	response = f.request("GET", path, f.shared, second, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &secondSettings))
	require.True(t, secondSettings.MaintenanceRemindersEnabled)
	response = f.request("GET", path, f.shared, f.first, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &firstSettings))
	require.False(t, firstSettings.MaintenanceRemindersEnabled)
}

func TestSelfHostHasNoHostedNotificationSettingsRoute(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	r := httptest.NewRequest(http.MethodGet, "http://localhost:7745/api/v1/groups/notifications", nil)
	r.Header.Set("Authorization", "Bearer "+session.Raw)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 in self-hosted mode, got %d: %s", w.Code, strings.TrimSpace(w.Body.String()))
	}
}
