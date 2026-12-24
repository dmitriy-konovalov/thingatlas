package services

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/testutil/homeboxfixture"
)

const (
	fixtureEntityTypeID = "33333333-3333-4333-8333-000000000001"
	fixtureTagID        = "66666666-6666-4666-8666-000000000001"
	fixtureEntityID     = "22222222-2222-4222-8222-000000000003"
)

func TestImportPreserveIDsCollisionRepeatedArchive(t *testing.T) {
	ctx := context.Background()
	runRepeatedArchiveCollisionScenario(t, ctx, tClient.Sql(), "sqlite3", tRepos, tSvc.Exports, tUser.ID)
}

func TestImportPreserveIDsCollisionLaterTableRollsBack(t *testing.T) {
	ctx := context.Background()
	runLaterTableCollisionScenario(t, ctx, tClient.Sql(), "sqlite3", tRepos, tSvc.Exports, tUser.ID)
}

func TestImportPreserveIDsCollisionCompositeKey(t *testing.T) {
	ctx := context.Background()
	runCompositeKeyCollisionScenario(t, ctx, tClient.Sql(), "sqlite3", tRepos, tSvc.Exports, tUser.ID)
}

// TestPostgresImportPreserveIDsCollision exercises the collision checks on
// PostgreSQL in the same isolated-database pattern as the fixture test. It is
// opt-in via TEST_POSTGRES_URL and wired into the PostgreSQL CI job.
func TestPostgresImportPreserveIDsCollision(t *testing.T) {
	ctx := context.Background()
	subtests := []struct {
		name string
		run  func(*testing.T, context.Context, *sql.DB, string, *repo.AllRepos, *ExportService, uuid.UUID)
	}{
		{name: "repeated archive", run: runRepeatedArchiveCollisionScenario},
		{name: "later table rollback", run: runLaterTableCollisionScenario},
		{name: "composite key", run: runCompositeKeyCollisionScenario},
	}
	for _, tc := range subtests {
		t.Run(tc.name, func(t *testing.T) {
			client, repos, svc := newPostgresImportTestEnv(t)
			bootstrap := createImportSandboxGroup(t, ctx, client.Sql(), "postgres", repos, "postgres-collision-user-")
			user := createPostgresImportUser(t, ctx, repos, bootstrap)
			tc.run(t, ctx, client.Sql(), "postgres", repos, svc, user.ID)
		})
	}
}

func runRepeatedArchiveCollisionScenario(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	repos *repo.AllRepos,
	svc *ExportService,
	userID uuid.UUID,
) {
	t.Helper()
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)

	src := createImportSandboxGroup(t, ctx, db, dialect, repos, "preserve-collision-src-")
	importHomeBoxFixtureForTest(t, ctx, repos, svc, src, userID, dialect, true)

	dst := createImportSandboxGroup(t, ctx, db, dialect, repos, "preserve-collision-dst-")
	before := snapshotExportTables(t, ctx, db, dialect)

	failedKey, finished := runStagedImport(t, ctx, repos, svc, dst, userID, archive, true)
	require.Equal(t, "failed", finished.Status, "re-importing preserved IDs into another collection must fail")
	assert.Contains(t, finished.Error, "preserved primary key collision")
	assert.Contains(t, finished.Error, `table "entity_types"`)
	assert.Contains(t, finished.Error, fixtureEntityTypeID)
	assertImportUploadDeleted(t, ctx, repos, failedKey)
	assert.Equal(t, before, snapshotExportTables(t, ctx, db, dialect),
		"a failed collision import must not change any existing rows")
	assertCollectionReadyForImport(t, ctx, db, dialect, svc, dst)

	// A retry with default ID regeneration must still succeed: the failed
	// import left the destination collection empty and usable.
	retryKey, retried := runStagedImport(t, ctx, repos, svc, dst, userID, archive, false)
	require.Equal(t, "completed", retried.Status, "retry after failed collision import failed: %s", retried.Error)
	assertImportUploadDeleted(t, ctx, repos, retryKey)
}

func runLaterTableCollisionScenario(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	repos *repo.AllRepos,
	svc *ExportService,
	userID uuid.UUID,
) {
	t.Helper()
	fixtureTables, _ := loadHomeBoxFixtureTables(t)
	notifierID := importValueString(fixtureTables["notifiers"][0]["id"])

	blocker := createImportSandboxGroup(t, ctx, db, dialect, repos, "preserve-collision-blocker-")
	seedCollidingNotifier(t, ctx, db, dialect, fixtureTables["notifiers"][0], blocker, userID)

	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	dst := createImportSandboxGroup(t, ctx, db, dialect, repos, "preserve-collision-late-dst-")
	before := snapshotExportTables(t, ctx, db, dialect)

	failedKey, finished := runStagedImport(t, ctx, repos, svc, dst, userID, archive, true)
	require.Equal(t, "failed", finished.Status, "a collision in a later table must fail the import")
	assert.Contains(t, finished.Error, "preserved primary key collision")
	assert.Contains(t, finished.Error, `table "notifiers"`)
	assert.Contains(t, finished.Error, notifierID)
	assertImportUploadDeleted(t, ctx, repos, failedKey)
	assert.Equal(t, before, snapshotExportTables(t, ctx, db, dialect),
		"earlier table inserts and the colliding blocker row must roll back untouched")

	entityTypes := queryImportScopedRows(t, ctx, db, dialect, dst, tableSpecByExportName(t, "entity_types"))
	assert.Empty(t, entityTypes, "rows inserted before the colliding table must be rolled back")
	assertCollectionReadyForImport(t, ctx, db, dialect, svc, dst)
}

func runCompositeKeyCollisionScenario(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	repos *repo.AllRepos,
	svc *ExportService,
	userID uuid.UUID,
) {
	t.Helper()
	archive := fixtureArchiveWithDuplicateTagEntity(t)
	dst := createImportSandboxGroup(t, ctx, db, dialect, repos, "preserve-collision-composite-dst-")
	before := snapshotExportTables(t, ctx, db, dialect)

	failedKey, finished := runStagedImport(t, ctx, repos, svc, dst, userID, archive, true)
	require.Equal(t, "failed", finished.Status, "a duplicate composite primary key must fail the import")
	assert.Contains(t, finished.Error, "preserved primary key collision")
	assert.Contains(t, finished.Error, `table "tag_entities"`)
	assert.Contains(t, finished.Error, fixtureTagID)
	assert.Contains(t, finished.Error, fixtureEntityID)
	assertImportUploadDeleted(t, ctx, repos, failedKey)
	assert.Equal(t, before, snapshotExportTables(t, ctx, db, dialect),
		"a composite-key collision must roll back the entire import")
	assertCollectionReadyForImport(t, ctx, db, dialect, svc, dst)
}

func createPostgresImportUser(t *testing.T, ctx context.Context, repos *repo.AllRepos, defaultGroupID uuid.UUID) repo.UserOut {
	t.Helper()
	password := "postgres-fixture-test"
	user, err := repos.Users.Create(ctx, repo.UserCreate{
		Name:           "PostgreSQL Collision User",
		Email:          "pg-collision-" + uuid.NewString() + "@example.test",
		Password:       &password,
		DefaultGroupID: defaultGroupID,
	})
	require.NoError(t, err)
	return user
}

func createImportSandboxGroup(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	repos *repo.AllRepos,
	prefix string,
) uuid.UUID {
	t.Helper()
	group, err := repos.Groups.GroupCreate(ctx, prefix+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(context.Background(), db, dialect, group.ID))
	})
	return group.ID
}

func stageImportArchive(t *testing.T, ctx context.Context, repos *repo.AllRepos, gid uuid.UUID, archive []byte) string {
	t.Helper()
	key := gid.String() + "/imports/" + uuid.NewString() + ".zip"
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	require.NoError(t, bucket.WriteAll(ctx, repos.Attachments.GetFullPath(key), archive, nil))
	require.NoError(t, bucket.Close())
	return key
}

func runStagedImport(
	t *testing.T,
	ctx context.Context,
	repos *repo.AllRepos,
	svc *ExportService,
	gid, userID uuid.UUID,
	archive []byte,
	preserveIDs bool,
) (string, repo.ExportOut) {
	t.Helper()
	key := stageImportArchive(t, ctx, repos, gid, archive)
	row, err := repos.Exports.CreateImport(ctx, gid, key, int64(len(archive)), preserveIDs)
	require.NoError(t, err)
	svc.RunImport(ctx, gid, userID, row.ID)
	finished, err := repos.Exports.Get(ctx, gid, row.ID)
	require.NoError(t, err)
	return key, finished
}

func assertImportUploadDeleted(t *testing.T, ctx context.Context, repos *repo.AllRepos, key string) {
	t.Helper()
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { require.NoError(t, bucket.Close()) }()
	exists, err := bucket.Exists(ctx, repos.Attachments.GetFullPath(key))
	require.NoError(t, err)
	assert.False(t, exists, "import staging upload %q must be deleted", key)
}

func assertCollectionReadyForImport(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	svc *ExportService,
	gid uuid.UUID,
) {
	t.Helper()
	ready, err := svc.IsGroupReadyForImport(ctx, gid)
	require.NoError(t, err)
	assert.True(t, ready, "collection must remain ready for a retry after a failed import")
	for _, spec := range exportTables {
		rows := queryImportScopedRows(t, ctx, db, dialect, gid, spec)
		for _, row := range rows {
			if spec.pkCol == "" {
				continue
			}
			id := importValueString(row[spec.pkCol])
			assert.NotEqual(t, fixtureEntityTypeID, id)
			assert.NotEqual(t, fixtureTagID, id)
			assert.NotEqual(t, fixtureEntityID, id)
		}
	}
}

func seedCollidingNotifier(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	fixtureRow map[string]any,
	gid, userID uuid.UUID,
) {
	t.Helper()
	row := make(map[string]any, len(fixtureRow))
	for key, value := range fixtureRow {
		row[key] = value
	}
	row["group_id"] = gid.String()
	row["user_id"] = userID.String()
	boolCols, err := boolColumns(ctx, db, dialect, "notifiers")
	require.NoError(t, err)
	require.NoError(t, coerceBoolColumns(row, boolCols))
	require.NoError(t, insertRow(ctx, db, dialect, "notifiers", row))
}

func fixtureArchiveWithDuplicateTagEntity(t *testing.T) []byte {
	t.Helper()
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	require.NoError(t, err)

	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, file := range zr.File {
		rc, err := file.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		if file.Name == "tag_entities.json" {
			var rows []map[string]any
			require.NoError(t, json.Unmarshal(data, &rows))
			require.NotEmpty(t, rows)
			rows = append(rows, rows[0])
			data, err = json.Marshal(rows)
			require.NoError(t, err)
		}
		writer, err := zw.Create(file.Name)
		require.NoError(t, err)
		_, err = writer.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return out.Bytes()
}

// snapshotExportTables captures every row of every exported table in a stable
// sorted JSON form so tests can assert that failed imports did not change any
// collection's data.
func snapshotExportTables(t *testing.T, ctx context.Context, db *sql.DB, dialect string) map[string][]string {
	t.Helper()
	snapshot := make(map[string][]string, len(exportTables))
	for _, spec := range exportTables {
		snapshot[spec.name] = snapshotExportTable(t, ctx, db, dialect, spec.name)
	}
	return snapshot
}

func snapshotExportTable(t *testing.T, ctx context.Context, db *sql.DB, dialect, table string) []string {
	t.Helper()
	rows, err := db.QueryContext(ctx, "SELECT * FROM "+quoteIdent(dialect, table))
	require.NoError(t, err)
	tableRows := scanImportRows(t, rows)
	entries := make([]string, 0, len(tableRows))
	for _, row := range tableRows {
		data, err := json.Marshal(row)
		require.NoError(t, err)
		entries = append(entries, string(data))
	}
	sort.Strings(entries)
	return entries
}
