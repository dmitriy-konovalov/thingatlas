package services

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"
	"gocloud.dev/gcerrors"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/testutil/homeboxfixture"
)

const fixtureAttachmentLimit = 100

func newSQLiteAccountingTestEnv(t *testing.T, limit int64) (*repo.AllRepos, *ExportService) {
	t.Helper()
	storage := config.Storage{
		PrefixPath: "/",
		ConnString: "file://" + t.TempDir(),
	}
	repos := repo.New(tClient, tbus, storage, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	repos.Attachments.SetSizeLimit(limit)
	svc := New(repos,
		WithExportPlumbing(tbus, tClient, storage, "mem://{{ .Topic }}", "sqlite3"),
	).Exports
	return repos, svc
}

func fixtureAttachmentSizes(t *testing.T) (map[string]int64, int64) {
	t.Helper()
	fixtureTables, entries := loadHomeBoxFixtureTables(t)
	byTitle := make(map[string]int64)
	blobs := make(map[string]int64)
	for _, row := range fixtureTables["attachments"] {
		id := importValueString(row["id"])
		path := importValueString(row["path"])
		size := int64(len(entries["attachments/"+id]))
		byTitle[importValueString(row["title"])] = size
		if size > blobs[path] {
			blobs[path] = size
		}
	}
	var total int64
	for _, size := range blobs {
		total += size
	}
	return byTitle, total
}

// TestImportHomeBoxV0271FixtureAttachmentAccountingSQLite checks that a
// v0.27.1 archive (no size_bytes column) gets measured sizes and an exact
// collection counter, that the import is allowed over the quota, and that
// reading/deleting still work while new growth is refused.
func TestImportHomeBoxV0271FixtureAttachmentAccountingSQLite(t *testing.T) {
	ctx := context.Background()
	repos, svc := newSQLiteAccountingTestEnv(t, fixtureAttachmentLimit)

	dst, err := repos.Groups.GroupCreate(ctx, "fixture-accounting-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(ctx, tClient.Sql(), "sqlite3", dst.ID))
	})

	importHomeBoxFixtureForTest(t, ctx, repos, svc, dst.ID, tUser.ID, "sqlite3", false)
	assertFixtureAttachmentAccountingAndQuota(t, ctx, tClient, repos, dst.ID, fixtureAttachmentLimit)
}

// TestPostgresImportHomeBoxV0271FixtureAttachmentAccounting runs the same
// accounting and quota checks against PostgreSQL using a disposable database.
func TestPostgresImportHomeBoxV0271FixtureAttachmentAccounting(t *testing.T) {
	ctx := context.Background()
	client, repos, svc := newPostgresImportTestEnv(t)
	repos.Attachments.SetSizeLimit(fixtureAttachmentLimit)

	dst, err := repos.Groups.GroupCreate(ctx, "pg-fixture-accounting-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	password := "postgres-fixture-test"
	user, err := repos.Users.Create(ctx, repo.UserCreate{
		Name:           "PostgreSQL Accounting User",
		Email:          "pg-accounting-" + uuid.NewString() + "@example.test",
		Password:       &password,
		DefaultGroupID: dst.ID,
	})
	require.NoError(t, err)

	importHomeBoxFixtureForTest(t, ctx, repos, svc, dst.ID, user.ID, "postgres", false)
	assertFixtureAttachmentAccountingAndQuota(t, ctx, client, repos, dst.ID, fixtureAttachmentLimit)
}

func assertFixtureAttachmentAccountingAndQuota(
	t *testing.T,
	ctx context.Context,
	client *ent.Client,
	repos *repo.AllRepos,
	gid uuid.UUID,
	limit int64,
) {
	t.Helper()
	expectedSizes, expectedTotal := fixtureAttachmentSizes(t)
	require.Greater(t, expectedTotal, limit, "fixture must exceed the test limit")

	rows, err := client.Attachment.Query().
		Where(attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid)))).
		WithThumbnail().
		All(ctx)
	require.NoError(t, err)
	allRows := make([]*ent.Attachment, 0, len(expectedSizes))
	for _, row := range rows {
		allRows = append(allRows, row)
		if row.Edges.Thumbnail != nil {
			allRows = append(allRows, row.Edges.Thumbnail)
		}
	}
	require.Len(t, allRows, len(expectedSizes))

	var photo *ent.Attachment
	var manual *ent.Attachment
	var thumbnail *ent.Attachment
	for _, row := range allRows {
		expectedSize, ok := expectedSizes[row.Title]
		require.True(t, ok, "unexpected attachment %q", row.Title)
		assert.Equal(t, expectedSize, row.SizeBytes, "attachment %q must record its actual blob size", row.Title)
		switch row.Title {
		case "Cordless Drill Photo":
			photo = row
			thumbnail = row.Edges.Thumbnail
		case "Cordless Drill Manual":
			manual = row
		case "Cordless Drill Photo Thumbnail":
			thumbnail = row
		}
	}
	require.NotNil(t, photo)
	require.NotNil(t, manual)
	require.NotNil(t, thumbnail, "photo thumbnail row must be linked")
	assert.Equal(t, expectedSizes["Cordless Drill Photo Thumbnail"], thumbnail.SizeBytes)

	groupRow, err := client.Group.Get(ctx, gid)
	require.NoError(t, err)
	assert.Equal(t, expectedTotal, groupRow.AttachmentBytes,
		"groups.attachment_bytes must match unique restored blob paths including thumbnails")
	assert.Greater(t, groupRow.AttachmentBytes, limit, "import must not be rejected by the limit")

	// Reading works while the collection is over its ceiling.
	got, err := repos.Attachments.Get(ctx, gid, photo.ID)
	require.NoError(t, err)
	assert.Equal(t, photo.Path, got.Path)

	entityRow, err := client.Entity.Query().
		Where(entity.HasGroupWith(group.ID(gid)), entity.Name("Cordless Drill")).
		Only(ctx)
	require.NoError(t, err)

	// New growth is refused by the existing quota check.
	_, err = repos.Attachments.Create(ctx, entityRow.ID, repo.ItemCreateAttachment{
		Title:   "over-limit.txt",
		Content: strings.NewReader("x"),
	}, attachment.TypeAttachment, false)
	require.ErrorIs(t, err, repo.ErrAttachmentQuotaExceeded)
	groupRow, err = client.Group.Get(ctx, gid)
	require.NoError(t, err)
	assert.Equal(t, expectedTotal, groupRow.AttachmentBytes, "rejected upload must not change accounting")

	// Deleting the photo releases both its blob and its thumbnail while over
	// the ceiling.
	require.NoError(t, repos.Attachments.Delete(ctx, gid, photo.ID))
	groupRow, err = client.Group.Get(ctx, gid)
	require.NoError(t, err)
	assert.Equal(t, expectedSizes["Cordless Drill Manual"], groupRow.AttachmentBytes,
		"deleting the photo must release its bytes and its thumbnail bytes")
	_, err = client.Attachment.Get(ctx, thumbnail.ID)
	require.Error(t, err, "deleted thumbnail row must be gone")

	// The freed space allows a fitting upload and still refuses growth past
	// the limit.
	const fitting = 5
	_, err = repos.Attachments.Create(ctx, entityRow.ID, repo.ItemCreateAttachment{
		Title:   "fits.txt",
		Content: strings.NewReader("12345"),
	}, attachment.TypeAttachment, false)
	require.NoError(t, err)
	groupRow, err = client.Group.Get(ctx, gid)
	require.NoError(t, err)
	assert.Equal(t, expectedSizes["Cordless Drill Manual"]+fitting, groupRow.AttachmentBytes)

	_, err = repos.Attachments.Create(ctx, entityRow.ID, repo.ItemCreateAttachment{
		Title:   "too-big.txt",
		Content: strings.NewReader(strings.Repeat("z", int(limit-groupRow.AttachmentBytes)+1)),
	}, attachment.TypeAttachment, false)
	require.ErrorIs(t, err, repo.ErrAttachmentQuotaExceeded)
}

// TestImportHomeBoxV0271FixtureMissingBlobLeavesZeroSize verifies that an
// archive missing a blob still imports, leaves that row at size 0 and excludes
// it from the collection counter.
func TestImportHomeBoxV0271FixtureMissingBlobLeavesZeroSize(t *testing.T) {
	ctx := context.Background()
	repos, svc := newSQLiteAccountingTestEnv(t, 0)

	dst, err := repos.Groups.GroupCreate(ctx, "fixture-missing-blob-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(ctx, tClient.Sql(), "sqlite3", dst.ID))
	})

	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	missingID := "99999999-9999-4999-8999-000000000002"
	archive = archiveWithoutBlob(t, archive, missingID)
	row := stageAndRunFixtureArchive(t, ctx, repos, svc, dst.ID, tUser.ID, archive)
	require.Equal(t, "completed", row.Status, "missing blob must not fail the import: %s", row.Error)

	expectedSizes, _ := fixtureAttachmentSizes(t)

	rows, err := tClient.Attachment.Query().
		Where(attachment.HasEntityWith(entity.HasGroupWith(group.ID(dst.ID)))).
		WithThumbnail().
		All(ctx)
	require.NoError(t, err)
	allRows := make([]*ent.Attachment, 0, len(expectedSizes))
	for _, row := range rows {
		allRows = append(allRows, row)
		if row.Edges.Thumbnail != nil {
			allRows = append(allRows, row.Edges.Thumbnail)
		}
	}
	require.Len(t, allRows, 3)
	var total int64
	for _, attachmentRow := range allRows {
		if attachmentRow.Title == "Cordless Drill Manual" {
			assert.Zero(t, attachmentRow.SizeBytes, "missing blob must leave size_bytes at zero")
			continue
		}
		assert.Equal(t, expectedSizes[attachmentRow.Title], attachmentRow.SizeBytes)
		total += attachmentRow.SizeBytes
	}
	groupRow, err := tClient.Group.Get(ctx, dst.ID)
	require.NoError(t, err)
	assert.Equal(t, total, groupRow.AttachmentBytes)
	assert.Equal(t, expectedSizes["Cordless Drill Photo"]+expectedSizes["Cordless Drill Photo Thumbnail"],
		groupRow.AttachmentBytes, "missing blob %s must not be counted", missingID)
}

// TestImportHomeBoxV0271FixtureAccountingFailureRollsBack simulates an
// accounting write failure and verifies that the imported rows are wiped and
// the staged upload is removed, matching the blob restore failure path.
func TestImportHomeBoxV0271FixtureAccountingFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	repos, svc := newSQLiteAccountingTestEnv(t, 0)

	dst, err := repos.Groups.GroupCreate(ctx, "fixture-accounting-fail-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(ctx, tClient.Sql(), "sqlite3", dst.ID))
	})

	trigger := "fail_import_accounting_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = tClient.Sql().ExecContext(ctx, fmt.Sprintf(`
		CREATE TRIGGER %s BEFORE UPDATE OF size_bytes ON attachments
		BEGIN
			SELECT RAISE(ABORT, 'accounting write failed');
		END`, trigger))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = tClient.Sql().ExecContext(context.Background(), "DROP TRIGGER IF EXISTS "+trigger)
	})

	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	importKey := dst.ID.String() + "/imports/" + uuid.NewString() + ".zip"
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	require.NoError(t, bucket.WriteAll(ctx, repos.Attachments.GetFullPath(importKey), archive, nil))
	require.NoError(t, bucket.Close())

	row, err := repos.Exports.CreateImport(ctx, dst.ID, importKey, int64(len(archive)), false)
	require.NoError(t, err)
	svc.RunImport(ctx, dst.ID, tUser.ID, row.ID)

	finished, err := repos.Exports.Get(ctx, dst.ID, row.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", finished.Status)
	assert.Contains(t, finished.Error, "accounting")

	entities := queryImportScopedRows(t, ctx, tClient.Sql(), "sqlite3", dst.ID, tableSpecByExportName(t, entitiesTable))
	assert.Empty(t, entities, "accounting failure must roll back imported rows")
	attachments := queryImportScopedRows(t, ctx, tClient.Sql(), "sqlite3", dst.ID, tableSpecByExportName(t, "attachments"))
	assert.Empty(t, attachments, "accounting failure must roll back imported attachment rows")

	groupRow, err := tClient.Group.Get(ctx, dst.ID)
	require.NoError(t, err)
	assert.Zero(t, groupRow.AttachmentBytes, "rolled back import must leave the counter unchanged")

	bucket, err = blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	_, err = bucket.ReadAll(ctx, repos.Attachments.GetFullPath(importKey))
	require.Error(t, err)
	assert.Equal(t, gcerrors.NotFound, gcerrors.Code(err), "staged upload must be removed after accounting failure")
}

func stageAndRunFixtureArchive(
	t *testing.T,
	ctx context.Context,
	repos *repo.AllRepos,
	svc *ExportService,
	gid, userID uuid.UUID,
	archive []byte,
) repo.ExportOut {
	t.Helper()
	importKey := gid.String() + "/imports/" + uuid.NewString() + ".zip"
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	require.NoError(t, bucket.WriteAll(ctx, repos.Attachments.GetFullPath(importKey), archive, nil))
	require.NoError(t, bucket.Close())

	row, err := repos.Exports.CreateImport(ctx, gid, importKey, int64(len(archive)), false)
	require.NoError(t, err)
	svc.RunImport(ctx, gid, userID, row.ID)
	finished, err := repos.Exports.Get(ctx, gid, row.ID)
	require.NoError(t, err)
	return finished
}

func archiveWithoutBlob(t *testing.T, archive []byte, blobID string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	require.NoError(t, err)
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range zr.File {
		if f.Name == attachmentsDir+blobID {
			continue
		}
		rc, err := f.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(rc)
		require.NoError(t, rc.Close())
		require.NoError(t, err)
		w, err := zw.Create(f.Name)
		require.NoError(t, err)
		_, err = w.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return out.Bytes()
}
