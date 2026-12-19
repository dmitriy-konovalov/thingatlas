package services

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

type mcpExportFixture struct {
	svc        *AllServices
	owner      repo.UserOut
	collection repo.Group
	key        repo.AppKeyOut
	now        time.Time
}

func newMCPExportFixture(t *testing.T) *mcpExportFixture {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	owner, ownerCtx := hostedOwner(t)
	recordSnapshot(t, owner, 1, 5, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	collection, err := tSvc.Group.CreateHostedCollection(ownerCtx, "MCP export household")
	require.NoError(t, err)

	key, err := tRepos.AppKeys.Create(context.Background(), repo.AppKeyCreate{
		UserID:    owner.ID,
		Issuer:    hostedTestIssuer,
		Subject:   *owner.OidcSubject,
		Name:      "MCP export key",
		TokenHash: []byte(uuid.NewString()),
		Collections: []repo.AppKeyCollectionCreate{
			{CollectionID: collection.ID, Access: repo.AppKeyAccessRead},
		},
	})
	require.NoError(t, err)

	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"allowed":true}`))
	}))
	t.Cleanup(status.Close)
	svc := New(tRepos,
		WithExportPlumbing(tbus, tClient, config.Storage{
			PrefixPath: "/",
			ConnString: "file://" + t.TempDir(),
		}, "mem://{{ .Topic }}", "sqlite3"),
		WithExportQueue(config.ExportQueueConfig{Running: 1, Waiting: 10}),
	)
	svc.AppKeys.AccountStatus = NewHostedAccountStatusService(HostedAccountStatusSettings{
		StatusURL: status.URL,
		Token:     accountStatusTestToken,
		Lease:     time.Hour,
		Now:       func() time.Time { return now },
	})
	svc.AppKeys.Now = func() time.Time { return now }
	return &mcpExportFixture{
		svc:        svc,
		owner:      owner,
		collection: collection,
		key:        key,
		now:        now,
	}
}

func (f *mcpExportFixture) appKeyContext() context.Context {
	return SetAppKeyCtx(context.Background(), &AppKeyAuth{
		ID:      f.key.ID,
		UserID:  f.owner.ID,
		Issuer:  hostedTestIssuer,
		Subject: *f.owner.OidcSubject,
		Permissions: map[uuid.UUID]repo.AppKeyAccess{
			f.collection.ID: repo.AppKeyAccessRead,
		},
	})
}

func (f *mcpExportFixture) mcpContext() context.Context {
	return SetMCPChannelCtx(f.appKeyContext())
}

func requireNoExportBlobs(t *testing.T, gid uuid.UUID) {
	t.Helper()
	bucket, err := blob.OpenBucket(context.Background(), tRepos.Attachments.GetConnString())
	require.NoError(t, err)
	t.Cleanup(func() { _ = bucket.Close() })
	prefix := tRepos.Attachments.GetFullPath(gid.String() + "/exports/")
	list := bucket.List(&blob.ListOptions{Prefix: prefix})
	for {
		_, err := list.Next(context.Background())
		if errors.Is(err, io.EOF) {
			return
		}
		require.NoError(t, err)
		require.Fail(t, "an export refused after access closed must not leave an archive")
	}
}

func TestMCPExportStopsBeforeBuildWhenMCPCloses(t *testing.T) {
	f := newMCPExportFixture(t)
	ctx := context.Background()
	queued, err := f.svc.Exports.Enqueue(f.mcpContext(), f.collection.ID)
	require.NoError(t, err)

	recordMCPTestSnapshot(t, hostedTestIssuer, *f.owner.OidcSubject, f.now,
		repo.CommercialDisabled, []string{"mcp"}, repo.CommercialEnabled)
	f.svc.Exports.processPending(ctx)

	failed, err := tRepos.Exports.Get(ctx, f.collection.ID, queued.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", failed.Status)
	assert.Contains(t, failed.Error, "MCP is not enabled")
	assert.Empty(t, failed.ArtifactPath)
	requireNoExportBlobs(t, f.collection.ID)
}

func TestMCPExportRecoveryRemovesOrphanedArchiveOnRestart(t *testing.T) {
	f := newMCPExportFixture(t)
	ctx := context.Background()
	queued, err := f.svc.Exports.Enqueue(f.mcpContext(), f.collection.ID)
	require.NoError(t, err)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, f.collection.ID, queued.ID))

	// Simulate a worker that uploaded its archive and then stopped before
	// CompleteRunning could publish the row.
	bucket, err := blob.OpenBucket(ctx, tRepos.Attachments.GetConnString())
	require.NoError(t, err)
	artifactKey := exportArtifactPath(f.collection.ID, queued.ID)
	require.NoError(t, bucket.WriteAll(ctx, tRepos.Attachments.GetFullPath(artifactKey), []byte("orphan"), nil))
	require.NoError(t, bucket.Close())
	_, err = tClient.Export.UpdateOneID(queued.ID).
		SetUpdatedAt(time.Now().Add(-time.Hour)).
		Save(ctx)
	require.NoError(t, err)

	recovered, err := f.svc.Exports.recoverInterrupted(ctx)
	require.NoError(t, err)
	require.GreaterOrEqual(t, recovered, 1)

	failed, err := tRepos.Exports.Get(ctx, f.collection.ID, queued.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", failed.Status)
	assert.Contains(t, failed.Error, "interrupted")
	assert.Empty(t, failed.ArtifactPath)
	requireNoExportBlobs(t, f.collection.ID)
}

func TestMCPExportDeletesBuiltArtifactWhenMCPExpiresDuringBuild(t *testing.T) {
	f := newMCPExportFixture(t)
	ctx := context.Background()
	queued, err := f.svc.Exports.Enqueue(f.mcpContext(), f.collection.ID)
	require.NoError(t, err)

	calls := 0
	f.svc.AppKeys.Now = func() time.Time {
		calls++
		if calls <= 2 {
			return f.now
		}
		return f.now.Add(2 * time.Hour)
	}
	require.NoError(t, tRepos.Exports.SetRunning(ctx, f.collection.ID, queued.ID))
	f.svc.Exports.runClaimedExport(ctx, f.collection.ID, queued.ID)

	failed, err := tRepos.Exports.Get(ctx, f.collection.ID, queued.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", failed.Status, "the post-build check must refuse an expired MCP snapshot")
	assert.Contains(t, failed.Error, "MCP is not enabled")
	assert.Empty(t, failed.ArtifactPath)
	requireNoExportBlobs(t, f.collection.ID)
}

func TestExportOriginPersistsAndKeepsDirectRESTAndLegacySemantics(t *testing.T) {
	f := newMCPExportFixture(t)
	ctx := context.Background()

	// With MCP disabled, direct REST and a pre-migration row (undefined origin)
	// still complete under the previous App-key semantics.
	recordMCPTestSnapshot(t, hostedTestIssuer, *f.owner.OidcSubject, f.now,
		repo.CommercialDisabled, []string{"mcp"}, repo.CommercialEnabled)

	direct, err := f.svc.Exports.Enqueue(f.appKeyContext(), f.collection.ID)
	require.NoError(t, err)
	assert.Equal(t, repo.ExportOriginREST, direct.Origin)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, f.collection.ID, direct.ID))
	f.svc.Exports.runClaimedExport(ctx, f.collection.ID, direct.ID)
	completed, err := tRepos.Exports.Get(ctx, f.collection.ID, direct.ID)
	require.NoError(t, err)
	assert.Equal(t, "completed", completed.Status)
	assert.NotEmpty(t, completed.ArtifactPath)

	legacy, err := tRepos.Exports.CreateForOrigin(ctx, f.collection.ID, nil, &f.key.ID)
	require.NoError(t, err)
	assert.Empty(t, legacy.Origin, "a row without recorded origin keeps the legacy semantics")
	require.NoError(t, tRepos.Exports.SetRunning(ctx, f.collection.ID, legacy.ID))
	f.svc.Exports.runClaimedExport(ctx, f.collection.ID, legacy.ID)
	legacyDone, err := tRepos.Exports.Get(ctx, f.collection.ID, legacy.ID)
	require.NoError(t, err)
	assert.Equal(t, "completed", legacyDone.Status)
	assert.NotEmpty(t, legacyDone.ArtifactPath)
}

func TestMCPExportOriginRequiresAppKeyAndMCPCapability(t *testing.T) {
	f := newMCPExportFixture(t)
	ctx := context.Background()

	queued, err := f.svc.Exports.Enqueue(f.mcpContext(), f.collection.ID)
	require.NoError(t, err)
	assert.Equal(t, repo.ExportOriginMCP, queued.Origin)
	_, err = tRepos.Exports.Delete(ctx, f.collection.ID, queued.ID)
	require.NoError(t, err)

	// An MCP-origin row without an authorization key must fail closed rather
	// than fall back to the legacy semantics.
	missingKey, err := tRepos.Exports.CreateForOrigin(ctx, f.collection.ID, nil, nil, repo.ExportOriginMCP)
	require.NoError(t, err)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, f.collection.ID, missingKey.ID))
	f.svc.Exports.runClaimedExport(ctx, f.collection.ID, missingKey.ID)
	failed, err := tRepos.Exports.Get(ctx, f.collection.ID, missingKey.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", failed.Status)
	assert.Contains(t, failed.Error, "no app key")
	assert.Empty(t, failed.ArtifactPath)
	requireNoExportBlobs(t, f.collection.ID)
}

func TestMCPExportStopsWhenKeyRevoked(t *testing.T) {
	f := newMCPExportFixture(t)
	ctx := context.Background()
	queued, err := f.svc.Exports.Enqueue(f.mcpContext(), f.collection.ID)
	require.NoError(t, err)
	require.NoError(t, tRepos.AppKeys.Revoke(ctx, f.owner.ID, f.key.ID, f.now, "user_revoked"))
	require.NoError(t, tRepos.Exports.SetRunning(ctx, f.collection.ID, queued.ID))
	f.svc.Exports.runClaimedExport(ctx, f.collection.ID, queued.ID)
	failed, err := tRepos.Exports.Get(ctx, f.collection.ID, queued.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", failed.Status)
	assert.Contains(t, failed.Error, "app key is no longer authorized")
	assert.Empty(t, failed.ArtifactPath)
	requireNoExportBlobs(t, f.collection.ID)
}

func TestMCPExportStopsWhenMembershipLost(t *testing.T) {
	f := newMCPExportFixture(t)
	ctx := context.Background()
	queued, err := f.svc.Exports.Enqueue(f.mcpContext(), f.collection.ID)
	require.NoError(t, err)
	_, err = tClient.UserGroup.Delete().
		Where(usergroup.GroupID(f.collection.ID), usergroup.UserID(f.owner.ID)).
		Exec(ctx)
	require.NoError(t, err)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, f.collection.ID, queued.ID))
	f.svc.Exports.runClaimedExport(ctx, f.collection.ID, queued.ID)
	failed, err := tRepos.Exports.Get(ctx, f.collection.ID, queued.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", failed.Status)
	assert.Contains(t, failed.Error, "app key is no longer authorized")
	assert.Empty(t, failed.ArtifactPath)
	requireNoExportBlobs(t, f.collection.ID)
}
