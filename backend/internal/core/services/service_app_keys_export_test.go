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
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

func appKeyWithStatus(t *testing.T, svc *AllServices, owner repo.UserOut, collectionID uuid.UUID) repo.AppKeyOut {
	t.Helper()
	key, err := tRepos.AppKeys.Create(context.Background(), repo.AppKeyCreate{
		UserID:    owner.ID,
		Issuer:    hostedTestIssuer,
		Subject:   *owner.OidcSubject,
		Name:      "background export",
		TokenHash: []byte(uuid.NewString()),
		Collections: []repo.AppKeyCollectionCreate{
			{CollectionID: collectionID, Access: repo.AppKeyAccessRead},
		},
	})
	require.NoError(t, err)
	return key
}

func TestAppKeyExportRecordsOriginAndChecksAccessBeforePublishing(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	owner, ownerCtx := hostedOwner(t)
	recordSnapshot(t, owner, 1, 5, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	collection, err := tSvc.Group.CreateHostedCollection(ownerCtx, "App key export household")
	require.NoError(t, err)

	var calls atomic.Int64
	var mode atomic.Int32 // 0 allowed, 1 denied
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		if mode.Load() == 0 {
			_, _ = w.Write([]byte(`{"allowed":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"allowed":false}`))
	}))
	t.Cleanup(status.Close)
	statusSvc := NewHostedAccountStatusService(HostedAccountStatusSettings{
		StatusURL: status.URL,
		Token:     accountStatusTestToken,
		Lease:     time.Hour,
	})
	svc := New(tRepos,
		WithExportPlumbing(tbus, tClient, config.Storage{
			PrefixPath: "/",
			ConnString: "file://" + t.TempDir(),
		}, "mem://{{ .Topic }}", "sqlite3"),
		WithExportQueue(config.ExportQueueConfig{Running: 1, Waiting: 10}),
	)
	svc.AppKeys.AccountStatus = statusSvc
	key := appKeyWithStatus(t, svc, owner, collection.ID)

	// Enqueue from App-key context remembers the key ID without storing a secret.
	appCtx := SetAppKeyCtx(ctx, &AppKeyAuth{
		ID:      key.ID,
		UserID:  owner.ID,
		Issuer:  hostedTestIssuer,
		Subject: *owner.OidcSubject,
		Permissions: map[uuid.UUID]repo.AppKeyAccess{
			collection.ID: repo.AppKeyAccessRead,
		},
	})
	queued, err := svc.Exports.Enqueue(appCtx, collection.ID)
	require.NoError(t, err)
	require.NotNil(t, queued.AppKeyID)
	require.Equal(t, key.ID, *queued.AppKeyID)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, collection.ID, queued.ID))
	svc.Exports.runClaimedExport(ctx, collection.ID, queued.ID)
	completed, err := tRepos.Exports.Get(ctx, collection.ID, queued.ID)
	require.NoError(t, err)
	assert.Equal(t, "completed", completed.Status)
	assert.NotEmpty(t, completed.ArtifactPath)

	// A revoked key prevents even the pre-build work and publishes nothing.
	require.NoError(t, tRepos.AppKeys.Revoke(ctx, owner.ID, key.ID, time.Now(), "user_revoked"))
	blocked, err := tRepos.Exports.CreateForOrigin(ctx, collection.ID, nil, &key.ID)
	require.NoError(t, err)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, collection.ID, blocked.ID))
	svc.Exports.runClaimedExport(ctx, collection.ID, blocked.ID)
	failed, err := tRepos.Exports.Get(ctx, collection.ID, blocked.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", failed.Status)
	assert.Contains(t, failed.Error, "app key is no longer authorized")
	assert.Empty(t, failed.ArtifactPath)

	// A key that becomes denied between the pre-check and publication has its
	// built artifact deleted rather than published.
	secondKey := appKeyWithStatus(t, svc, owner, collection.ID)
	var secondCalls atomic.Int64
	status2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if secondCalls.Add(1) == 1 {
			_, _ = w.Write([]byte(`{"allowed":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"allowed":false}`))
	}))
	t.Cleanup(status2.Close)
	var nowCalls atomic.Int64
	base := time.Now()
	svc.AppKeys.AccountStatus = NewHostedAccountStatusService(HostedAccountStatusSettings{
		StatusURL: status2.URL,
		Token:     accountStatusTestToken,
		Lease:     time.Hour,
		Now: func() time.Time {
			// The pre-check uses the base time and succeeds/caches. The
			// post-build check starts beyond the lease so it reaches the
			// now-denied source.
			if nowCalls.Add(1) <= 3 {
				return base
			}
			return base.Add(2 * time.Hour)
		},
	})
	svc.AppKeys.Now = func() time.Time { return base }
	later, err := tRepos.Exports.CreateForOrigin(ctx, collection.ID, nil, &secondKey.ID)
	require.NoError(t, err)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, collection.ID, later.ID))
	svc.Exports.runClaimedExport(ctx, collection.ID, later.ID)
	rejected, err := tRepos.Exports.Get(ctx, collection.ID, later.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", rejected.Status)
	assert.Contains(t, rejected.Error, "app key is no longer authorized")
	assert.Empty(t, rejected.ArtifactPath)
}
