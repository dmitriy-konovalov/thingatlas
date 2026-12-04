package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/sysadminsmedia/homebox/backend/internal/data/migrations"
	_ "github.com/sysadminsmedia/homebox/backend/internal/data/migrations/sqlite3"
	_ "github.com/sysadminsmedia/homebox/backend/pkgs/cgofreesqlite"
)

// TestSQLiteAttachmentQuotaMigration runs the real Goose migrations up to the
// release before attachment accounting, inserts an existing attachment and
// collection, then applies the quota migration and checks the new columns
// default to zero without touching existing rows.
func TestSQLiteAttachmentQuotaMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeAttachmentQuota = 20261204000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeAttachmentQuota))

	ctx := context.Background()
	const gid = "11111111-1111-1111-1111-111111111111"
	const aid = "22222222-2222-2222-2222-222222222222"
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES (?, ?, datetime('now'), datetime('now'))`,
		gid, "migration-test")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO attachments (id, created_at, updated_at, type, "primary", title, path, mime_type)
		VALUES (?, datetime('now'), datetime('now'), 'attachment', false, 'old.txt', ?, 'text/plain')`,
		aid, gid+"/documents/old")
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))

	var sizeBytes int64
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT size_bytes FROM attachments WHERE id = ?`, aid).Scan(&sizeBytes))
	require.Zero(t, sizeBytes, "pre-existing attachments must keep an unknown zero size")

	var attachmentBytes int64
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT attachment_bytes FROM groups WHERE id = ?`, gid).Scan(&attachmentBytes))
	require.Zero(t, attachmentBytes, "pre-existing collections start with no accounted usage")

	_, err = db.ExecContext(ctx,
		`UPDATE attachments SET size_bytes = 123 WHERE id = ?`, aid)
	require.NoError(t, err)
}
