package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

const (
	testCloudInstanceID      = "c303d421-421b-4c4a-964a-586ffb0ddb9a"
	testCloudIssuer          = "https://identity.example.test"
	testCloudServiceToken    = "thingatlas_test_service_token_0123456789abcdef"
	testCloudCommercialToken = "thingatlas_test_commercial_token_0123456789abcdef"
	testCloudUsageToken      = "thingatlas_test_usage_token_0123456789abcdef"
	testCloudMCPChannelToken = "thingatlas_test_mcp_channel_token_0123456789abcdef"
)

func newCloudTestApp(t *testing.T) (*app, *chi.Mux, services.UserAuthTokenDetail) {
	t.Helper()
	if !hasher.APIKeyPepperConfigured() {
		hasher.SetAPIKeyPepper([]byte("test-api-key-pepper-0123456789abcdef"))
	}
	a, session := newAuthTestApp(t)
	a.conf.Cloud.Enabled = true
	a.conf.Cloud.InstanceID = testCloudInstanceID
	a.conf.Cloud.ServiceToken = testCloudServiceToken
	a.conf.Cloud.CommercialToken = testCloudCommercialToken
	a.conf.Cloud.UsageToken = testCloudUsageToken
	a.conf.Cloud.MCPChannelToken = testCloudMCPChannelToken
	a.conf.Options.AllowLocalLogin = true
	a.conf.Options.Hostname = "https://pilot.example.test"

	router := chi.NewRouter()
	a.mountRoutes(router, errchain.New(mid.Errors(zerolog.Nop())), a.repos)
	return a, router, session
}

func newRouterForTest(a *app) http.Handler {
	router := chi.NewRouter()
	a.mountRoutes(router, errchain.New(mid.Errors(zerolog.Nop())), a.repos)
	return router
}

// hostedIdentityFor gives an existing profile a hosted identity key so it can
// match a commercial snapshot.
func hostedIdentityFor(t *testing.T, a *app, userID uuid.UUID) string {
	t.Helper()
	subject := uuid.NewString()
	require.NoError(t, a.repos.Users.SetOIDCIdentity(context.Background(), userID, testCloudIssuer, subject))
	return subject
}

func newHostedProfile(t *testing.T, a *app) (repo.UserOut, string) {
	t.Helper()
	subject := uuid.NewString()
	user, err := a.repos.Users.CreateHostedProfile(context.Background(), "Hosted Owner",
		uuid.NewString()+"@example.test", testCloudIssuer, subject)
	require.NoError(t, err)
	return user, subject
}

func loginHosted(t *testing.T, a *app, user repo.UserOut) string {
	t.Helper()
	require.NotNil(t, user.OidcIssuer)
	require.NotNil(t, user.OidcSubject)
	tokens, err := a.services.User.LoginHostedIdentity(context.Background(), *user.OidcIssuer, *user.OidcSubject, user.Email, user.Name)
	require.NoError(t, err)
	require.NotEmpty(t, tokens.Raw)
	return tokens.Raw
}

// grantCommercialRight records a snapshot directly for a fixture. HTTP
// delivery semantics are covered by TestCloudCommercialSnapshotDelivery.
func grantCommercialRight(t *testing.T, a *app, subject string, revision, slots int64, active bool) {
	t.Helper()
	grantCommercialRightAt(t, a, subject, revision, slots, active, time.Now())
}

func grantCommercialRightAt(t *testing.T, a *app, subject string, revision, slots int64, active bool, now time.Time) {
	t.Helper()
	grantCommercialRightWithLimitsAt(t, a, subject, revision, slots, 1000, 1<<30, active, now)
}

// grantCommercialRightWithLimits records a snapshot with explicit usage limits
// for tests that exercise the owner-wide item and attachment allowances.
func grantCommercialRightWithLimits(t *testing.T, a *app, subject string, revision, slots, items, attachmentBytes int64, active bool) {
	t.Helper()
	recordCommercialRight(t, a, subject, revision, slots, items, attachmentBytes, nil, active, time.Now())
}

// grantCommercialRightWithGuests records a snapshot with the optional distinct
// guest allowance for acceptance tests.
func grantCommercialRightWithGuests(t *testing.T, a *app, subject string, revision, slots int64, guests *int64, active bool) {
	t.Helper()
	recordCommercialRight(t, a, subject, revision, slots, 1000, 1<<30, guests, active, time.Now())
}

func grantCommercialRightWithLimitsAt(t *testing.T, a *app, subject string, revision, slots, items, attachmentBytes int64, active bool, now time.Time) {
	t.Helper()
	recordCommercialRight(t, a, subject, revision, slots, items, attachmentBytes, nil, active, now)
}

func recordCommercialRight(t *testing.T, a *app, subject string, revision, slots, items, attachmentBytes int64, guests *int64, active bool, now time.Time) {
	t.Helper()
	status := repo.CommercialEnabled
	if !active {
		status = repo.CommercialDisabled
	}
	guestMarker := "none"
	if guests != nil {
		guestMarker = fmt.Sprintf("%d", *guests)
	}
	_, _, err := a.repos.Commercial.RecordCommercialSnapshot(context.Background(), repo.CommercialSnapshot{
		InstanceID:           testCloudInstanceID,
		Issuer:               testCloudIssuer,
		Subject:              subject,
		Version:              1,
		Revision:             revision,
		IssuedAt:             now.Add(-time.Minute),
		ExpiresAt:            now.Add(time.Hour),
		ReceivedAt:           now,
		OwnedStatus:          status,
		PersonalStatus:       repo.CommercialEnabled,
		PersonalFeatures:     []string{"mcp"},
		CollectionSlots:      slots,
		ItemsLimit:           items,
		AttachmentBytesLimit: attachmentBytes,
		GuestsLimit:          guests,
		CanonicalContent:     fmt.Sprintf("%s|%d|%d|%d|%d|%t|%s", subject, revision, slots, items, attachmentBytes, active, guestMarker),
	})
	require.NoError(t, err)
}

func collectionOwner(t *testing.T, a *app, collectionID uuid.UUID) repo.UserOut {
	t.Helper()
	owner, err := a.db.UserGroup.Query().
		Where(usergroup.GroupID(collectionID), usergroup.RoleEQ(usergroup.RoleOwner)).
		QueryUser().
		Only(context.Background())
	require.NoError(t, err)
	return repo.UserOut{ID: owner.ID, OidcIssuer: owner.OidcIssuer, OidcSubject: owner.OidcSubject}
}

// setOwnerRights changes the owner's commercial scope for fixtures that used to
// switch a status per collection.
func setOwnerRights(t *testing.T, a *app, collectionID uuid.UUID, revision int64, active bool) {
	t.Helper()
	owner := collectionOwner(t, a, collectionID)
	require.NotNil(t, owner.OidcSubject)
	grantCommercialRight(t, a, *owner.OidcSubject, revision, 100, active)
}

func createHostedCollectionHTTP(t *testing.T, router http.Handler, token, name string, status int) uuid.UUID {
	t.Helper()
	w := createHostedCollectionResponse(t, router, token, name, status)
	if status != http.StatusCreated {
		return uuid.Nil
	}
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.ID)
	return created.ID
}

func createHostedCollectionResponse(t *testing.T, router http.Handler, token, name string, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "https://pilot.example.test/api/v1/groups", strings.NewReader(fmt.Sprintf(`{"name":%q}`, name)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	require.Equal(t, status, w.Code, w.Body.String())
	return w
}

// snapshotBody is one valid v1 delivery. Tests change single properties to
// exercise acknowledgement and validation outcomes.
func snapshotBody(instanceID, subject string, revision int64, slots int64, issuedAt, expiresAt time.Time) string {
	return fmt.Sprintf(`{
		"version": 1,
		"instanceId": %q,
		"customerKey": {"iss": %q, "sub": %q},
		"revision": %d,
		"issuedAt": %q,
		"expiresAt": %q,
		"ownedCollections": {
			"status": "enabled",
			"features": [],
			"requiredRestrictions": {},
			"collectionSlots": %d,
			"limits": {"items": 5000, "attachmentBytes": 3221225472}
		},
		"personalCapabilities": {
			"status": "enabled",
			"features": ["mcp", "example-optional-channel"],
			"requiredRestrictions": {}
		}
	}`, instanceID, testCloudIssuer, subject, revision,
		issuedAt.UTC().Format("2006-01-02T15:04:05Z"),
		expiresAt.UTC().Format("2006-01-02T15:04:05Z"), slots)
}

func deliverCommercial(t *testing.T, router http.Handler, credential, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPut, "https://pilot.example.test/api/service/v1/commercial-snapshots", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if credential != "" {
		r.Header.Set("Authorization", "Bearer "+credential)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	require.Equal(t, status, w.Code, w.Body.String())
	return w
}

// ownedStatusBody changes the ownedCollections status of a valid v1 delivery.
func ownedStatusBody(body, status string) string {
	return strings.Replace(body, `"status": "enabled",
			"features": [],
			"requiredRestrictions": {},
			"collectionSlots"`, `"status": "`+status+`",
			"features": [],
			"requiredRestrictions": {},
			"collectionSlots"`, 1)
}
