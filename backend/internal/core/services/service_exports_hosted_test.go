package services

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/testutil/homeboxfixture"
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

// TestHostedImportWorkerExecutesJobAndRechecksSession verifies that the hosted
// import worker applies an owner's archive job, records its hosted session,
// and refuses the archive after that session is revoked.
func TestHostedImportWorkerExecutesJobAndRechecksSession(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	owner, ownerCtx := hostedOwner(t)
	recordSnapshot(t, owner, 1, 5, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)

	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	bucket, err := blob.OpenBucket(ctx, tRepos.Attachments.GetConnString())
	require.NoError(t, err)
	t.Cleanup(func() { _ = bucket.Close() })
	stage := func(collectionID uuid.UUID) string {
		t.Helper()
		key := collectionID.String() + "/imports/" + uuid.NewString() + ".zip"
		require.NoError(t, bucket.WriteAll(ctx, tRepos.Attachments.GetFullPath(key), archive, nil))
		return key
	}

	collection, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Hosted import household "+uuid.NewString()[:8])
	require.NoError(t, err)
	session := hostedSessionFor(t, owner.ID)
	queued, err := tSvc.Exports.EnqueueImport(
		SetHostedSessionCtx(ctx, session.ID), collection.ID, owner.ID, stage(collection.ID), int64(len(archive)), false)
	require.NoError(t, err)
	require.NotNil(t, queued.SessionID)
	require.Equal(t, session.ID, *queued.SessionID)

	tSvc.Exports.RunImport(ctx, collection.ID, owner.ID, queued.ID)
	completed, err := tRepos.Exports.Get(ctx, collection.ID, queued.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", completed.Status, "hosted import failed: %s", completed.Error)
	imported, err := tClient.Entity.Query().Where(entity.HasGroupWith(group.ID(collection.ID))).Count(ctx)
	require.NoError(t, err)
	require.Equal(t, 4, imported, "the fixture archive must be restored into the hosted collection")

	revokedCollection, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Hosted import revoked "+uuid.NewString()[:8])
	require.NoError(t, err)
	revokedSession := hostedSessionFor(t, owner.ID)
	blocked, err := tSvc.Exports.EnqueueImport(
		SetHostedSessionCtx(ctx, revokedSession.ID), revokedCollection.ID, owner.ID,
		stage(revokedCollection.ID), int64(len(archive)), false)
	require.NoError(t, err)
	require.NoError(t, tSvc.HostedSessions.Revoke(ctx, revokedSession.ID, "test_revocation"))
	tSvc.Exports.RunImport(ctx, revokedCollection.ID, owner.ID, blocked.ID)
	failed, err := tRepos.Exports.Get(ctx, revokedCollection.ID, blocked.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", failed.Status)
	assert.Contains(t, failed.Error, "session no longer authorized")
	remaining, err := tClient.Entity.Query().Where(entity.HasGroupWith(group.ID(revokedCollection.ID))).Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, remaining, "a revoked session must not apply the archived data")

	// A hosted import row without a recorded session still rechecks the
	// collection role: a member's queued archive is refused.
	member, err := tRepos.Users.CreateHostedProfile(ctx, "Hosted Member", uuid.NewString()+"@example.test", hostedTestIssuer, uuid.NewString())
	require.NoError(t, err)
	sessionlessCollection, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Hosted import sessionless "+uuid.NewString()[:8])
	require.NoError(t, err)
	_, err = tClient.UserGroup.Create().
		SetUserID(member.ID).SetGroupID(sessionlessCollection.ID).SetRole(usergroup.RoleUser).Save(ctx)
	require.NoError(t, err)
	sessionless, err := tRepos.Exports.CreateImport(
		ctx, sessionlessCollection.ID, stage(sessionlessCollection.ID), int64(len(archive)), false)
	require.NoError(t, err)
	tSvc.Exports.RunImport(ctx, sessionlessCollection.ID, member.ID, sessionless.ID)
	refused, err := tRepos.Exports.Get(ctx, sessionlessCollection.ID, sessionless.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", refused.Status)
	assert.Contains(t, refused.Error, "only group owners can import")
	remaining, err = tClient.Entity.Query().Where(entity.HasGroupWith(group.ID(sessionlessCollection.ID))).Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, remaining)
}
