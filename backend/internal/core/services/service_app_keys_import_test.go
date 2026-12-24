package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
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
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/testutil/homeboxfixture"
)

func newAppKeyImportTestService(t *testing.T, allowed *atomic.Bool) *AllServices {
	t.Helper()
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if allowed.Load() {
			_, _ = w.Write([]byte(`{"allowed":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"allowed":false}`))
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
	})
	return svc
}

func newAppKeyImportOwnerCollection(t *testing.T, svc *AllServices) (repo.UserOut, Context, repo.Group) {
	t.Helper()
	owner, ownerCtx := hostedOwner(t)
	now := time.Now()
	recordSnapshot(t, owner, 1, 10, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	collection, err := svc.Group.CreateHostedCollection(ownerCtx, "App key import "+uuid.NewString()[:8])
	require.NoError(t, err)
	return owner, ownerCtx, collection
}

func createImportAppKey(t *testing.T, user repo.UserOut, collectionID uuid.UUID, access repo.AppKeyAccess, expiresAt *time.Time) repo.AppKeyOut {
	t.Helper()
	require.NotNil(t, user.OidcSubject)
	key, err := tRepos.AppKeys.Create(context.Background(), repo.AppKeyCreate{
		UserID:      user.ID,
		Issuer:      hostedTestIssuer,
		Subject:     *user.OidcSubject,
		Name:        "import key",
		TokenHash:   []byte(uuid.NewString()),
		ExpiresAt:   expiresAt,
		Collections: []repo.AppKeyCollectionCreate{{CollectionID: collectionID, Access: access}},
	})
	require.NoError(t, err)
	return key
}

func stageAppKeyImportArchive(t *testing.T, collectionID uuid.UUID) (string, int64) {
	t.Helper()
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	bucket, err := blob.OpenBucket(context.Background(), tRepos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { require.NoError(t, bucket.Close()) }()
	key := collectionID.String() + "/imports/" + uuid.NewString() + ".zip"
	require.NoError(t, bucket.WriteAll(context.Background(), tRepos.Attachments.GetFullPath(key), archive, nil))
	return key, int64(len(archive))
}

func appKeyImportContext(ctx context.Context, key repo.AppKeyOut, collectionID uuid.UUID, access repo.AppKeyAccess) context.Context {
	return SetAppKeyCtx(ctx, &AppKeyAuth{
		ID:      key.ID,
		UserID:  key.UserID,
		Issuer:  key.Issuer,
		Subject: key.Subject,
		Permissions: map[uuid.UUID]repo.AppKeyAccess{
			collectionID: access,
		},
	})
}

func countImportedEntities(t *testing.T, collectionID uuid.UUID) int {
	t.Helper()
	count, err := tClient.Entity.Query().
		Where(entity.HasGroupWith(group.ID(collectionID))).
		Count(context.Background())
	require.NoError(t, err)
	return count
}

func TestAppKeyImportWorkerRecordsProvenanceAndExecutesOwnerArchive(t *testing.T) {
	ctx := context.Background()
	var allowed atomic.Bool
	allowed.Store(true)
	svc := newAppKeyImportTestService(t, &allowed)
	owner, _, collection := newAppKeyImportOwnerCollection(t, svc)
	key := createImportAppKey(t, owner, collection.ID, repo.AppKeyAccessWrite, nil)
	uploadKey, sizeBytes := stageAppKeyImportArchive(t, collection.ID)

	queued, err := svc.Exports.EnqueueImport(
		appKeyImportContext(ctx, key, collection.ID, repo.AppKeyAccessWrite),
		collection.ID, owner.ID, uploadKey, sizeBytes, false)
	require.NoError(t, err)
	require.NotNil(t, queued.AppKeyID)
	require.Equal(t, key.ID, *queued.AppKeyID)
	require.Equal(t, repo.ExportOriginREST, queued.Origin)
	require.Nil(t, queued.SessionID)

	stored, err := tRepos.Exports.Get(ctx, collection.ID, queued.ID)
	require.NoError(t, err)
	require.NotNil(t, stored.AppKeyID)
	require.Equal(t, key.ID, *stored.AppKeyID)
	require.Equal(t, repo.ExportOriginREST, stored.Origin)

	svc.Exports.RunImport(ctx, collection.ID, owner.ID, queued.ID)
	completed, err := tRepos.Exports.Get(ctx, collection.ID, queued.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", completed.Status, completed.Error)
	require.Equal(t, 4, countImportedEntities(t, collection.ID))
}

func TestAppKeyImportWorkerRefusesInactiveOrUnauthorizedKey(t *testing.T) {
	ctx := context.Background()
	var allowed atomic.Bool
	allowed.Store(true)
	svc := newAppKeyImportTestService(t, &allowed)

	runRefused := func(t *testing.T, configure func(t *testing.T, owner repo.UserOut, collection repo.Group, key *repo.AppKeyOut)) string {
		t.Helper()
		owner, _, collection := newAppKeyImportOwnerCollection(t, svc)
		expiresAt := time.Now().Add(time.Hour)
		key := createImportAppKey(t, owner, collection.ID, repo.AppKeyAccessWrite, &expiresAt)
		uploadKey, sizeBytes := stageAppKeyImportArchive(t, collection.ID)
		queued, err := svc.Exports.EnqueueImport(
			appKeyImportContext(ctx, key, collection.ID, repo.AppKeyAccessWrite),
			collection.ID, owner.ID, uploadKey, sizeBytes, false)
		require.NoError(t, err)

		configure(t, owner, collection, &key)
		svc.Exports.RunImport(ctx, collection.ID, owner.ID, queued.ID)
		failed, err := tRepos.Exports.Get(ctx, collection.ID, queued.ID)
		require.NoError(t, err)
		assert.Equal(t, "failed", failed.Status)
		assert.Zero(t, countImportedEntities(t, collection.ID), "a refused key must not apply archive data")
		return failed.Error
	}

	t.Run("revoked", func(t *testing.T) {
		message := runRefused(t, func(t *testing.T, owner repo.UserOut, _ repo.Group, key *repo.AppKeyOut) {
			require.NoError(t, tRepos.AppKeys.Revoke(ctx, owner.ID, key.ID, time.Now(), "test_revocation"))
		})
		assert.Contains(t, message, "app key is no longer authorized")
	})

	t.Run("expired", func(t *testing.T) {
		message := runRefused(t, func(t *testing.T, _ repo.UserOut, _ repo.Group, key *repo.AppKeyOut) {
			// Recreate the row with an already-past expiry so the worker's
			// independent clock check, not a cached request lookup, refuses it.
			expired := time.Now().Add(-time.Minute)
			updated, err := tClient.AppKey.UpdateOneID(key.ID).SetExpiresAt(expired).Save(ctx)
			require.NoError(t, err)
			require.NotNil(t, updated.ExpiresAt)
		})
		assert.Contains(t, message, "app key is no longer authorized")
	})

	t.Run("account denied", func(t *testing.T) {
		allowed.Store(false)
		t.Cleanup(func() { allowed.Store(true) })
		message := runRefused(t, func(t *testing.T, _ repo.UserOut, _ repo.Group, _ *repo.AppKeyOut) {})
		assert.Contains(t, message, "app key is no longer authorized")
	})
}

func TestAppKeyImportWorkerRefusesMCPOriginAndNonOwnerMember(t *testing.T) {
	ctx := context.Background()
	var allowed atomic.Bool
	allowed.Store(true)
	svc := newAppKeyImportTestService(t, &allowed)

	t.Run("MCP origin", func(t *testing.T) {
		owner, _, collection := newAppKeyImportOwnerCollection(t, svc)
		key := createImportAppKey(t, owner, collection.ID, repo.AppKeyAccessWrite, nil)
		uploadKey, sizeBytes := stageAppKeyImportArchive(t, collection.ID)
		queued, err := svc.Exports.EnqueueImport(
			SetMCPChannelCtx(appKeyImportContext(ctx, key, collection.ID, repo.AppKeyAccessWrite)),
			collection.ID, owner.ID, uploadKey, sizeBytes, false)
		require.NoError(t, err)
		require.NotNil(t, queued.AppKeyID)
		require.Equal(t, key.ID, *queued.AppKeyID)
		require.Equal(t, repo.ExportOriginMCP, queued.Origin)

		svc.Exports.RunImport(ctx, collection.ID, owner.ID, queued.ID)
		failed, err := tRepos.Exports.Get(ctx, collection.ID, queued.ID)
		require.NoError(t, err)
		assert.Equal(t, "failed", failed.Status)
		assert.Contains(t, failed.Error, "MCP import is not enabled")
		assert.Zero(t, countImportedEntities(t, collection.ID))
	})

	t.Run("non-owner member key", func(t *testing.T) {
		_, _, collection := newAppKeyImportOwnerCollection(t, svc)
		member, err := tRepos.Users.CreateHostedProfile(ctx, "Import member",
			uuid.NewString()+"@example.test", hostedTestIssuer, uuid.NewString())
		require.NoError(t, err)
		_, err = tClient.UserGroup.Create().
			SetUserID(member.ID).
			SetGroupID(collection.ID).
			SetRole(usergroup.RoleUser).
			Save(ctx)
		require.NoError(t, err)
		key := createImportAppKey(t, member, collection.ID, repo.AppKeyAccessWrite, nil)
		uploadKey, sizeBytes := stageAppKeyImportArchive(t, collection.ID)
		queued, err := svc.Exports.EnqueueImport(
			appKeyImportContext(ctx, key, collection.ID, repo.AppKeyAccessWrite),
			collection.ID, member.ID, uploadKey, sizeBytes, false)
		require.NoError(t, err)

		svc.Exports.RunImport(ctx, collection.ID, member.ID, queued.ID)
		failed, err := tRepos.Exports.Get(ctx, collection.ID, queued.ID)
		require.NoError(t, err)
		assert.Equal(t, "failed", failed.Status)
		assert.Contains(t, failed.Error, "only group owners can import")
		assert.Zero(t, countImportedEntities(t, collection.ID))
	})
}
