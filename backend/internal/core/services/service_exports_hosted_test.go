package services

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

const hostedTestInstanceID = "c303d421-421b-4c4a-964a-586ffb0ddb9a"

// deliverHostedSnapshot records a revision through the same commercial service
// path the HTTP delivery route uses.
func deliverHostedSnapshot(t *testing.T, owner repo.UserOut, revision int64, status repo.CommercialScopeOutcome, issuedAt, expiresAt time.Time) {
	t.Helper()
	require.NotNil(t, owner.OidcSubject)
	body := fmt.Sprintf(`{
		"version": 1,
		"instanceId": %q,
		"customerKey": {"iss": %q, "sub": %q},
		"revision": %d,
		"issuedAt": %q,
		"expiresAt": %q,
		"ownedCollections": {
			"status": %q,
			"features": [],
			"requiredRestrictions": {},
			"collectionSlots": 1,
			"limits": {"items": 1000, "attachmentBytes": 1073741824}
		},
		"personalCapabilities": {
			"status": "enabled",
			"features": ["mcp"],
			"requiredRestrictions": {}
		}
	}`, hostedTestInstanceID, hostedTestIssuer, *owner.OidcSubject, revision,
		issuedAt.UTC().Format("2006-01-02T15:04:05Z"),
		expiresAt.UTC().Format("2006-01-02T15:04:05Z"),
		status)
	_, err := tSvc.Commercial.DeliverCommercialSnapshot(context.Background(), hostedTestInstanceID, []byte(body), time.Now())
	require.NoError(t, err)
}

func hostedSessionFor(t *testing.T, userID uuid.UUID) repo.HostedSessionOut {
	t.Helper()
	now := time.Now()
	session, err := tRepos.HostedSessions.Create(context.Background(), repo.HostedSessionCreate{
		UserID:          userID,
		Issuer:          hostedTestIssuer,
		Subject:         uuid.NewString(),
		SID:             uuid.NewString(),
		AccessToken:     "server-held-access-token",
		IDToken:         "server-held-id-token",
		RefreshToken:    "server-held-refresh-token",
		AccessExpiresAt: now.Add(time.Hour),
		LeaseUntil:      now.Add(time.Hour),
		LeaseCheckedAt:  now,
	})
	require.NoError(t, err)
	return session
}

// TestHostedExportStopsPublishingAfterRevocation verifies the background
// effect rule: a job started by a hosted session must not commit its artifact
// or publish a result after that session ends.
func TestHostedExportStopsPublishingAfterRevocation(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	session, err := tRepos.HostedSessions.Create(ctx, repo.HostedSessionCreate{
		UserID:          tUser.ID,
		Issuer:          hostedTestIssuer,
		Subject:         "background-export-user",
		SID:             "background-browser-a",
		AccessToken:     "server-held-access-token",
		IDToken:         "server-held-id-token",
		RefreshToken:    "server-held-refresh-token",
		AccessExpiresAt: now.Add(time.Hour),
		LeaseUntil:      now.Add(time.Hour),
		LeaseCheckedAt:  now,
	})
	require.NoError(t, err)

	row, err := tRepos.Exports.CreateForSession(ctx, tGroup.ID, &session.ID)
	require.NoError(t, err)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, tGroup.ID, row.ID))

	require.NoError(t, tSvc.HostedSessions.Revoke(ctx, session.ID, "test_revocation"))

	tSvc.Exports.runClaimedExport(ctx, tGroup.ID, row.ID)

	out, err := tRepos.Exports.Get(ctx, tGroup.ID, row.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", out.Status)
	assert.Contains(t, out.Error, "session no longer authorized")
	assert.Empty(t, out.ArtifactPath, "a revoked session must not leave a published artifact")
}

// TestHostedExportBackgroundAccessFollowsCommercialScope verifies that a
// member's queued export stops before publishing when ordinary access closes,
// while the owner's basic export remains the documented exception.
func TestHostedExportBackgroundAccessFollowsCommercialScope(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	owner, ownerCtx := hostedOwner(t)
	recordSnapshot(t, owner, 1, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	collection, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Export household")
	require.NoError(t, err)

	member, err := tRepos.Users.CreateHostedProfile(ctx, "Hosted Member", uuid.NewString()+"@example.test", hostedTestIssuer, uuid.NewString())
	require.NoError(t, err)
	_, err = tClient.UserGroup.Create().
		SetUserID(member.ID).SetGroupID(collection.ID).SetRole(usergroup.RoleUser).Save(ctx)
	require.NoError(t, err)

	ownerSession := hostedSessionFor(t, owner.ID)
	memberSession := hostedSessionFor(t, member.ID)
	run := func(sessionID uuid.UUID) repo.ExportOut {
		t.Helper()
		row, err := tRepos.Exports.CreateForSession(ctx, collection.ID, &sessionID)
		require.NoError(t, err)
		require.NoError(t, tRepos.Exports.SetRunning(ctx, collection.ID, row.ID))
		tSvc.Exports.runClaimedExport(ctx, collection.ID, row.ID)
		out, err := tRepos.Exports.Get(ctx, collection.ID, row.ID)
		require.NoError(t, err)
		return out
	}

	// Pause ordinary access for the owner's collections through the commercial
	// delivery service.
	deliverHostedSnapshot(t, owner, 2, repo.CommercialDisabled, now.Add(-time.Minute), now.Add(30*time.Minute))

	memberExport := run(memberSession.ID)
	assert.Equal(t, "failed", memberExport.Status)
	assert.Contains(t, memberExport.Error, "ordinary use")
	assert.Empty(t, memberExport.ArtifactPath, "a member must not publish an export after access closes")

	ownerExport := run(ownerSession.ID)
	assert.Equal(t, "completed", ownerExport.Status, "the owner's basic export is exempt from ordinary access")
	assert.NotEmpty(t, ownerExport.ArtifactPath)
}
