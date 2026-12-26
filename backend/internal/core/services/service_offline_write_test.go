package services

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func TestOfflineWriteBasisCSVImportChangesVersions(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "csv-write-basis-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)

	beforeGroup, err := tRepos.Groups.GroupByID(ctx, group.ID)
	require.NoError(t, err)
	before, err := tRepos.Entities.OfflineSnapshot(ctx, group.ID)
	require.NoError(t, err)
	assert.Empty(t, before.Entities)

	imported, err := tSvc.Entities.CsvImport(ctx, group.ID, strings.NewReader(
		"HB.location,HB.name,HB.quantity\nloc,Imported item,1\n",
	))
	require.NoError(t, err)
	assert.Positive(t, imported)

	afterGroup, err := tRepos.Groups.GroupByID(ctx, group.ID)
	require.NoError(t, err)
	assert.Greater(t, afterGroup.StateRevision, beforeGroup.StateRevision)
	after, err := tRepos.Entities.OfflineSnapshot(ctx, group.ID)
	require.NoError(t, err)
	require.NotEmpty(t, after.Entities)
	for _, entity := range after.Entities {
		assert.Contains(t, entity.Version, "ver_")
	}
}

func TestOfflineWriteBasisZipImportChangesVersions(t *testing.T) {
	ctx := context.Background()
	dst, err := tRepos.Groups.GroupCreate(ctx, "zip-write-basis-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)

	beforeGroup, err := tRepos.Groups.GroupByID(ctx, dst.ID)
	require.NoError(t, err)
	before, err := tRepos.Entities.OfflineSnapshot(ctx, dst.ID)
	require.NoError(t, err)
	assert.Empty(t, before.Entities)

	importHomeBoxFixtureForTest(t, ctx, tRepos, tSvc.Exports, dst.ID, tUser.ID, "sqlite3", false)

	afterGroup, err := tRepos.Groups.GroupByID(ctx, dst.ID)
	require.NoError(t, err)
	assert.Greater(t, afterGroup.StateRevision, beforeGroup.StateRevision)
	after, err := tRepos.Entities.OfflineSnapshot(ctx, dst.ID)
	require.NoError(t, err)
	require.NotEmpty(t, after.Entities)
	for _, entity := range after.Entities {
		assert.Contains(t, entity.Version, "ver_")
	}
	require.NotEmpty(t, after.Templates)
	for _, template := range after.Templates {
		assert.Contains(t, template.Version, "ver_")
	}
	require.NotEmpty(t, after.MaintenanceEntries)
	for _, entry := range after.MaintenanceEntries {
		assert.Contains(t, entry.Version, "ver_")
	}
}

// TestOfflineWriteImportCompatibilitySQLite checks that the #204/#207/#208/#218
// HomeBox archive import composes with the offline write slice: preserved IDs,
// legacy label origins, record versions, templates, maintenance and attachments
// are present in a write-prepared snapshot, and an offline command mutates the
// imported record under its preserved ID.
func TestOfflineWriteImportCompatibilitySQLite(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "import-write-basis-"+fk.Str(6), tUser.ID)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(context.Background(), tClient.Sql(), "sqlite3", group.ID))
	})

	runOfflineImportCompatibility(t, ctx, tRepos, tSvc.Exports, group.ID, tUser.ID, "sqlite3")
}

func TestPostgresOfflineWriteImportCompatibility(t *testing.T) {
	ctx := context.Background()
	client, repos, svc := newPostgresImportTestEnv(t)
	sandbox, err := repos.Groups.GroupCreate(ctx, "pg-import-sandbox", uuid.Nil)
	require.NoError(t, err)
	user, err := repos.Users.Create(ctx, repo.UserCreate{
		Name:           "PostgreSQL Offline Import User",
		Email:          "pg-offline-import-" + uuid.NewString() + "@example.test",
		DefaultGroupID: sandbox.ID,
	})
	require.NoError(t, err)
	group, err := repos.Groups.GroupCreate(ctx, "pg-import-write-basis-"+fk.Str(6), user.ID)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(context.Background(), client.Sql(), "postgres", group.ID))
	})

	runOfflineImportCompatibility(t, ctx, repos, svc, group.ID, user.ID, "postgres")
}

func runOfflineImportCompatibility(
	t *testing.T,
	ctx context.Context,
	repos *repo.AllRepos,
	importService *ExportService,
	gid, userID uuid.UUID,
	dialect string,
) {
	t.Helper()
	importHomeBoxFixtureForTest(t, ctx, repos, importService, gid, userID, dialect, true)

	legacyOrigins := []string{"https://homebox.tazik.pro"}
	current, err := repos.Groups.GroupByID(ctx, gid)
	require.NoError(t, err)
	_, err = repos.Groups.GroupUpdate(ctx, gid, repo.GroupUpdate{
		Name:               current.Name,
		Currency:           current.Currency,
		LegacyLabelOrigins: legacyOrigins,
	})
	require.NoError(t, err)

	state, err := repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	require.NotEmpty(t, state.InstanceEpoch)

	snapshot, err := repos.Entities.OfflineSnapshotWithWrite(ctx, gid, userID, state.InstanceEpoch)
	require.NoError(t, err)
	require.NotNil(t, snapshot.Write)
	assert.Equal(t, legacyOrigins, snapshot.Collection.LegacyLabelOrigins)
	assert.NotEmpty(t, snapshot.Write.MembershipID)

	var drill *repo.OfflineSnapshotEntity
	for index := range snapshot.Entities {
		if snapshot.Entities[index].Name == "Cordless Drill" {
			drill = &snapshot.Entities[index]
			break
		}
	}
	require.NotNil(t, drill, "imported fixture item must be in the write-prepared snapshot")
	require.NotEmpty(t, drill.Version)
	require.NotEmpty(t, drill.Attachments)
	for _, attachment := range drill.Attachments {
		assert.NotEmpty(t, attachment.Version)
	}
	require.NotEmpty(t, snapshot.Templates)
	require.NotEmpty(t, snapshot.MaintenanceEntries)
	for _, template := range snapshot.Templates {
		assert.NotEmpty(t, template.Version)
	}
	for _, entry := range snapshot.MaintenanceEntries {
		assert.NotEmpty(t, entry.Version)
	}

	commandID := uuid.New()
	raw, err := json.Marshal(map[string]any{
		"contractVersion": 1,
		"commandId":       commandID.String(),
		"collectionId":    gid.String(),
		"instanceEpoch":   state.InstanceEpoch,
		"membershipId":    snapshot.Write.MembershipID,
		"type":            "entity.update",
		"payload": map[string]any{
			serviceOfflineEntityIDField: drill.ID.String(),
			"scalars": map[string]any{
				"set":      map[string]any{"name": "Cordless Drill offline"},
				"expected": map[string]any{"name": "Cordless Drill"},
			},
		},
		"preconditions": map[string]any{serviceOfflineEntityExistsField: true},
	})
	require.NoError(t, err)
	envelope, err := repo.ParseOfflineCommandEnvelope(raw)
	require.NoError(t, err)
	response, err := repos.Entities.ExecuteOfflineCommand(ctx, gid, userID, envelope, state.InstanceEpoch, repo.OfflineCommandOptions{
		AutoIncrementAssetID: true,
	})
	require.NoError(t, err)
	var result repo.OfflineCommandResult
	require.NoError(t, json.Unmarshal(response.Body, &result))
	require.Equal(t, "applied", result.Status, string(response.Body))
	require.NotNil(t, result.Records)
	require.Len(t, result.Records.Entities, 1)
	assert.Equal(t, drill.ID, result.Records.Entities[0].ID)
	assert.Equal(t, "Cordless Drill offline", result.Records.Entities[0].Name)
	assert.NotEqual(t, drill.Version, result.Records.Entities[0].Version)

	after, err := repos.Entities.OfflineSnapshotWithWrite(ctx, gid, userID, state.InstanceEpoch)
	require.NoError(t, err)
	assert.Equal(t, legacyOrigins, after.Collection.LegacyLabelOrigins)
	updated := findOfflineSnapshotEntity(after.Entities, drill.ID)
	require.NotNil(t, updated)
	assert.Equal(t, "Cordless Drill offline", updated.Name)
	assert.Equal(t, result.Records.Entities[0].Version, updated.Version)
}

func findOfflineSnapshotEntity(entities []repo.OfflineSnapshotEntity, id uuid.UUID) *repo.OfflineSnapshotEntity {
	for index := range entities {
		if entities[index].ID == id {
			return &entities[index]
		}
	}
	return nil
}
