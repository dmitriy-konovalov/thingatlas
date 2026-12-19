package services

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func recordMCPTestSnapshot(t *testing.T, issuer, subject string, now time.Time, personal repo.CommercialScopeOutcome, features []string, owned repo.CommercialScopeOutcome) {
	t.Helper()
	_, _, err := tRepos.Commercial.RecordCommercialSnapshot(context.Background(), repo.CommercialSnapshot{
		InstanceID:           "c303d421-421b-4c4a-964a-586ffb0ddb9a",
		Issuer:               issuer,
		Subject:              subject,
		Version:              1,
		Revision:             time.Now().UnixNano(),
		IssuedAt:             now.Add(-time.Minute),
		ExpiresAt:            now.Add(time.Hour),
		ReceivedAt:           now,
		OwnedStatus:          owned,
		PersonalStatus:       personal,
		PersonalFeatures:     features,
		CollectionSlots:      1,
		ItemsLimit:           1000,
		AttachmentBytesLimit: 1 << 30,
		CanonicalContent:     uuid.NewString(),
	})
	require.NoError(t, err)
}

func TestGroupServiceMCPCollectionsPropagatesPermissionErrors(t *testing.T) {
	now := time.Now()
	owner, ownerCtx := hostedOwner(t)
	recordSnapshot(t, owner, 1, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	collection, err := tSvc.Group.CreateHostedCollection(ownerCtx, "MCP error household")
	require.NoError(t, err)

	ctx := SetAppKeyCtx(context.Background(), &AppKeyAuth{
		ID:          uuid.New(),
		UserID:      owner.ID,
		Issuer:      hostedTestIssuer,
		Subject:     *owner.OidcSubject,
		Permissions: map[uuid.UUID]repo.AppKeyAccess{collection.ID: repo.AppKeyAccessRead},
	})
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = tSvc.Group.MCPCollections(Context{Context: canceled, UID: owner.ID, User: &owner})
	require.Error(t, err, "a failed permission check must be an error, never an empty list")
}

func TestAppKeyCheckMCPUsesActingUserPersonalGrantOnly(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	svc := newAppKeyService(tRepos, tSvc.Group)
	svc.Now = func() time.Time { return now }

	issuer, subject := hostedTestIssuer, uuid.NewString()
	require.ErrorIs(t, svc.CheckMCP(ctx, issuer, subject), ErrMCPNotEnabled,
		"a missing snapshot must not become an empty or cached grant")

	// Personal mcp is usable even when ownedCollections is disabled; it does
	// not create collection access, which remains a separate rule.
	recordMCPTestSnapshot(t, issuer, subject, now, repo.CommercialEnabled, []string{"mcp"}, repo.CommercialDisabled)
	require.NoError(t, svc.CheckMCP(ctx, issuer, subject))

	for name, tc := range map[string]struct {
		personal repo.CommercialScopeOutcome
		features []string
	}{
		"disabled":    {repo.CommercialDisabled, []string{"mcp"}},
		"unsupported": {repo.CommercialUnsupported, []string{"mcp"}},
		"without mcp": {repo.CommercialEnabled, []string{"other"}},
	} {
		t.Run(name, func(t *testing.T) {
			otherSubject := uuid.NewString()
			recordMCPTestSnapshot(t, issuer, otherSubject, now, tc.personal, tc.features, repo.CommercialEnabled)
			require.ErrorIs(t, svc.CheckMCP(ctx, issuer, otherSubject), ErrMCPNotEnabled)
		})
	}

	expiredSubject := uuid.NewString()
	recordMCPTestSnapshot(t, issuer, expiredSubject, now.Add(-2*time.Hour), repo.CommercialEnabled, []string{"mcp"}, repo.CommercialEnabled)
	require.ErrorIs(t, svc.CheckMCP(ctx, issuer, expiredSubject), ErrMCPNotEnabled)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, svc.CheckMCP(canceled, issuer, subject), ErrMCPEntitlementUnavailable,
		"a failed snapshot read must stay closed as unavailable, not become a grant")
}
