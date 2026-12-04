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

// TestSQLiteExportQueueMigration runs the real Goose migrations up to the
// release before the export queue, inserts the duplicate unfinished exports
// older builds could leave behind, then applies the queue migration and checks
// the backfill and partial unique index.
func TestSQLiteExportQueueMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeExportQueue = 20261203000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeExportQueue))

	ctx := context.Background()
	const gid = "11111111-1111-1111-1111-111111111111"
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES (?, ?, datetime('now'), datetime('now'))`,
		gid, "migration-test")
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO exports (id, created_at, updated_at, kind, status, progress, size_bytes, group_id) VALUES
		('22222222-2222-2222-2222-222222222222', datetime('now'), datetime('now'), 'export', 'pending', 0, 0, ?),
		('33333333-3333-3333-3333-333333333333', datetime('now', '+1 second'), datetime('now'), 'export', 'running', 0, 0, ?),
		('44444444-4444-4444-4444-444444444444', datetime('now', '+2 seconds'), datetime('now'), 'export', 'pending', 0, 0, ?)`,
		gid, gid, gid)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))

	rows, err := db.QueryContext(ctx,
		`SELECT id, status FROM exports WHERE group_id = ? ORDER BY created_at`, gid)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()

	type exportRow struct{ id, status string }
	var got []exportRow
	for rows.Next() {
		var row exportRow
		require.NoError(t, rows.Scan(&row.id, &row.status))
		got = append(got, row)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []exportRow{
		{"22222222-2222-2222-2222-222222222222", "failed"},
		{"33333333-3333-3333-3333-333333333333", "failed"},
		{"44444444-4444-4444-4444-444444444444", "pending"},
	}, got, "the migration must keep only the newest unfinished export")

	var indexSQL string
	err = db.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'exports_one_unfinished_per_group'`).
		Scan(&indexSQL)
	require.NoError(t, err)
	require.Contains(t, indexSQL, "WHERE kind = 'export' AND status IN ('pending', 'running')")

	_, err = db.ExecContext(ctx, `
		INSERT INTO exports (id, created_at, updated_at, kind, status, progress, size_bytes, group_id)
		VALUES (?, datetime('now'), datetime('now'), 'export', 'pending', 0, 0, ?)`,
		uuid.NewString(), gid)
	require.Error(t, err, "the partial unique index must reject a second unfinished export")
}
