package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

func writeOfflineMarker(t *testing.T, path, epoch string, open bool) {
	t.Helper()
	replay := "closed"
	if open {
		replay = "open"
	}
	require.NoError(t, os.WriteFile(path, []byte(fmt.Sprintf("epoch=%s\nreplay=%s\n", epoch, replay)), 0o600))
}

func decodeOfflineSnapshot(t *testing.T, response *httptest.ResponseRecorder) repo.OfflineCollectionSnapshot {
	t.Helper()
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var snapshot repo.OfflineCollectionSnapshot
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &snapshot))
	return snapshot
}

func TestOfflineSnapshotWriteBasisSelfHost(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()

	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	group, item := seedOfflineCollection(t, a, "Write basis self-host", profile.ID)
	foreignGroup, foreignItem := seedOfflineCollection(t, a, "Foreign basis secret", uuid.Nil)
	_, err = a.repos.Groups.GroupUpdate(ctx, group.ID, repo.GroupUpdate{
		Name:               group.Name,
		Currency:           group.Currency,
		LegacyLabelOrigins: []string{"https://legacy.example.com"},
	})
	require.NoError(t, err)

	state, err := a.repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	epoch := state.InstanceEpoch
	require.NotEmpty(t, epoch)

	markerPath := filepath.Join(t.TempDir(), "offline-epoch")
	t.Setenv("HBOX_OFFLINE_EPOCH_FILE", markerPath)

	// No marker means the same readable snapshot without write permission.
	readOnly := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil))
	assert.Nil(t, readOnly.Write)
	require.NotNil(t, readOnly.Templates)
	require.NotNil(t, readOnly.MaintenanceEntries)
	require.Len(t, readOnly.Entities, 1)
	assert.Contains(t, readOnly.Entities[0].Version, "ver_")

	writeOfflineMarker(t, markerPath, epoch, true)
	enabled := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil))
	require.NotNil(t, enabled.Write)
	assert.Equal(t, 1, enabled.Write.ContractVersion)
	assert.Equal(t, epoch, enabled.Write.InstanceEpoch)
	assert.Equal(t, group.ID, enabled.CollectionID)
	assert.GreaterOrEqual(t, enabled.Write.StateRevision, int64(0))
	assert.Equal(t, []string{"https://legacy.example.com"}, enabled.Collection.LegacyLabelOrigins)
	assert.NotEmpty(t, enabled.Write.MembershipID)
	incarnation, ok, err := a.repos.Groups.OfflineMembershipIncarnation(ctx, group.ID, profile.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, incarnation, enabled.Write.MembershipID)
	assert.Contains(t, enabled.Entities[0].Version, "ver_")
	assert.NotNil(t, enabled.Templates)
	assert.NotNil(t, enabled.MaintenanceEntries)

	// Closed marker, mismatched epoch and malformed marker all fail closed for
	// writes without hiding the read-only snapshot.
	writeOfflineMarker(t, markerPath, epoch, false)
	closed := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil))
	assert.Nil(t, closed.Write)
	writeOfflineMarker(t, markerPath, "epoch_other", true)
	mismatch := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil))
	assert.Nil(t, mismatch.Write)
	require.NoError(t, os.WriteFile(markerPath, []byte("garbage\n"), 0o600))
	malformed := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil))
	assert.Nil(t, malformed.Write)
	writeOfflineMarker(t, markerPath, epoch, true)

	// Legacy active memberships with a NULL incarnation keep working with a
	// stable non-empty legacy token, and a fresh incarnation changes it.
	_, err = a.db.UserGroup.Update().
		Where(usergroup.UserID(profile.ID), usergroup.GroupID(group.ID)).
		ClearMembershipID().
		Save(ctx)
	require.NoError(t, err)
	legacy := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil))
	require.NotNil(t, legacy.Write)
	assert.Equal(t, repo.OfflineLegacyMembershipID, legacy.Write.MembershipID)
	assert.NotEmpty(t, legacy.Write.MembershipID)

	newIncarnation := uuid.New()
	_, err = a.db.UserGroup.Update().
		Where(usergroup.UserID(profile.ID), usergroup.GroupID(group.ID)).
		SetMembershipID(newIncarnation).
		Save(ctx)
	require.NoError(t, err)
	fresh := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil))
	require.NotNil(t, fresh.Write)
	assert.Equal(t, newIncarnation.String(), fresh.Write.MembershipID)
	assert.NotEqual(t, legacy.Write.MembershipID, fresh.Write.MembershipID)

	// A foreign collection still gets the same generic final refusal and no
	// write basis or data from the enabled collection.
	foreign := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(foreignGroup.ID), session.Raw, nil)
	unknown := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(uuid.New()), session.Raw, nil)
	require.Equal(t, http.StatusForbidden, foreign.Code, foreign.Body.String())
	require.Equal(t, foreign.Body.String(), unknown.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreign))
	assert.NotContains(t, foreign.Body.String(), foreignItem.Name)
	assert.NotContains(t, foreign.Body.String(), group.Name)
	assert.NotContains(t, foreign.Body.String(), item.Name)

	// REST online edit changes the conflict-check versions and stateRevision.
	before := fresh
	response := httptest.NewRecorder()
	patch := httptest.NewRequest(http.MethodPatch,
		"https://pilot.example.test/api/v1/entities/"+item.ID.String(),
		strings.NewReader(`{"name":"REST edited item"}`))
	patch.Header.Set("Authorization", "Bearer "+session.Raw)
	patch.Header.Set("X-Tenant", group.ID.String())
	patch.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(response, patch)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	after := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil))
	require.NotNil(t, after.Write)
	assert.Greater(t, after.Write.StateRevision, before.Write.StateRevision)
	require.Len(t, after.Entities, 1)
	assert.NotEqual(t, before.Entities[0].Version, after.Entities[0].Version)
}

func TestOfflineSnapshotHostedRestoreWriteBasis(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()
	owner, subject := newHostedProfile(t, a)
	now := time.Now().UTC().Truncate(time.Second)
	body := snapshotBody(testCloudInstanceID, subject, 1, 10, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Write basis restore", http.StatusCreated)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, collection, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{Name: "Restored basis item", EntityTypeID: itemType.ID})
	require.NoError(t, err)

	before := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, before.Write)
	oldEpoch := before.Write.InstanceEpoch
	oldMembership := before.Write.MembershipID

	require.NoError(t, a.services.Restore.Start(ctx, "basis-restore", time.Now().UTC().Add(-time.Hour)))
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	token = loginHosted(t, a, owner)

	readOnly := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	assert.Nil(t, readOnly.Write, "restored reads stay readable while writes are closed")
	require.Len(t, readOnly.Entities, 1)
	assert.Equal(t, item.ID, readOnly.Entities[0].ID)

	_, err = a.services.Restore.Reconcile(ctx, "basis-restore")
	require.NoError(t, err)
	after := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, after.Write)
	assert.NotEqual(t, oldEpoch, after.Write.InstanceEpoch)
	assert.Equal(t, oldMembership, after.Write.MembershipID)
	assert.Equal(t, collection, after.CollectionID)
}

func TestOfflineSnapshotMCPChangeAffectsVersions(t *testing.T) {
	f := newMCPBatchFixture(t)
	item := seedBatchEntity(t, f, f.alpha, "MCP basis item", "Old Maker", "desc", "notes", false, uuid.Nil, uuid.Nil)

	before := decodeOfflineSnapshot(t, offlineRequest(t, f.public, http.MethodGet, offlineSnapshotPath(f.alpha), f.session, nil))
	require.NotNil(t, before.Write)

	response := mcpTestRequest(t, f.internal, http.MethodPatch,
		"/api/v1/entities/"+item.ID.String(), f.writeKey.Token, f.alpha, testCloudMCPChannelToken,
		`{"name":"MCP edited item"}`, http.StatusOK)
	require.NotNil(t, response)

	after := decodeOfflineSnapshot(t, offlineRequest(t, f.public, http.MethodGet, offlineSnapshotPath(f.alpha), f.session, nil))
	require.NotNil(t, after.Write)
	assert.Greater(t, after.Write.StateRevision, before.Write.StateRevision)
	var beforeVersion, afterVersion string
	for _, entity := range before.Entities {
		if entity.ID == item.ID {
			beforeVersion = entity.Version
		}
	}
	for _, entity := range after.Entities {
		if entity.ID == item.ID {
			afterVersion = entity.Version
			assert.Equal(t, "MCP edited item", entity.Name)
		}
	}
	require.NotEmpty(t, beforeVersion)
	require.NotEmpty(t, afterVersion)
	assert.NotEqual(t, beforeVersion, afterVersion)
}

func TestOfflineSnapshotHostedRestoreRotatesJournalEpoch(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	ctx := context.Background()

	var epochBefore string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT epoch FROM offline_replay_epoch WHERE singleton`).Scan(&epochBefore))
	require.NotEmpty(t, epochBefore)
	stateBefore, err := f.app.repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, stateBefore)
	require.Equal(t, epochBefore, stateBefore.InstanceEpoch, "startup synchronizes the working epoch from the journal")

	require.NoError(t, f.app.services.Restore.Start(ctx, "journal-epoch-restore", time.Now().UTC().Add(-time.Hour)))
	var epochAfter string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT epoch FROM offline_replay_epoch WHERE singleton`).Scan(&epochAfter))
	assert.NotEqual(t, epochBefore, epochAfter)
	stateAfter, err := f.app.repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, stateAfter)
	assert.Equal(t, epochAfter, stateAfter.InstanceEpoch)
	assert.False(t, stateAfter.ReplayOpen)
}

func TestOfflineEpochServiceAction(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	ctx := context.Background()

	operationID := uuid.New()
	call := func(id uuid.UUID) (int, []byte) {
		response := restoreRequest(t, f.router, http.MethodPost, "/api/service/v1/offline/epoch/rotate",
			testCloudServiceToken, "", fmt.Sprintf(`{"operationId":%q}`, id))
		return response.Code, response.Body.Bytes()
	}
	status, body := call(operationID)
	require.Equal(t, http.StatusOK, status, string(body))
	var first offlineEpochRotateResponse
	require.NoError(t, json.Unmarshal(body, &first))
	require.NotEmpty(t, first.InstanceEpoch)
	require.NotEmpty(t, first.RotatedAt)

	status, body = call(operationID)
	require.Equal(t, http.StatusOK, status, string(body))
	var repeated offlineEpochRotateResponse
	require.NoError(t, json.Unmarshal(body, &repeated))
	assert.Equal(t, first, repeated)

	status, body = call(uuid.New())
	require.Equal(t, http.StatusOK, status, string(body))
	var second offlineEpochRotateResponse
	require.NoError(t, json.Unmarshal(body, &second))
	assert.NotEqual(t, first.InstanceEpoch, second.InstanceEpoch)

	var journalEpoch string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT epoch FROM offline_replay_epoch WHERE singleton`).Scan(&journalEpoch))
	assert.Equal(t, second.InstanceEpoch, journalEpoch)
	state, err := f.app.repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Equal(t, second.InstanceEpoch, state.InstanceEpoch)

	// The fresh epoch is immediately visible in a write-prepared snapshot.
	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.shared, nil))
	require.NotNil(t, snapshot.Write)
	assert.Equal(t, second.InstanceEpoch, snapshot.Write.InstanceEpoch)
}

func TestSelfHostOfflineEpochRotateCLI(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	cfg := &config.Config{
		Database: config.Database{
			Driver:           "sqlite3",
			SqlitePath:       "file:" + filepath.Join(tmp, "epoch.db") + "?_pragma=busy_timeout=5000&_pragma=journal_mode(WAL)&_fk=1&_time_format=sqlite",
			PubSubConnString: "mem://{{ .Topic }}",
		},
		Storage: config.Storage{PrefixPath: "/", ConnString: "file://" + filepath.Join(tmp, "files")},
	}
	markerPath := filepath.Join(tmp, "offline-epoch")
	response, err := rotateSelfHostOfflineEpoch(ctx, cfg, markerPath)
	require.NoError(t, err)
	require.NotEmpty(t, response.InstanceEpoch)
	require.NotEmpty(t, response.RotatedAt)

	marker, err := config.ReadOfflineEpochMarker(markerPath)
	require.NoError(t, err)
	assert.True(t, marker.Open)
	assert.Equal(t, response.InstanceEpoch, marker.Epoch)

	client, _, err := openConfiguredDatabase(cfg)
	require.NoError(t, err)
	defer func() { _ = client.Close() }()
	repos := repo.New(client, eventbus.New(), cfg.Storage, cfg.Database.PubSubConnString, config.Thumbnail{}, nil)
	state, err := repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	assert.Equal(t, response.InstanceEpoch, state.InstanceEpoch)
	assert.True(t, state.ReplayOpen)
}
