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

// TestSQLiteExportOriginMigration keeps pre-migration export rows readable
// with an undefined origin and removes the column again on rollback.
func TestSQLiteExportOriginMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeExportOrigin = 20261214000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeExportOrigin))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO groups (id, created_at, updated_at, name)
		VALUES (?, datetime('now'), datetime('now'), 'export-origin-migration')`, groupID)
	require.NoError(t, err)
	oldID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes)
		VALUES (?, datetime('now'), datetime('now'), ?, 'export', 'pending', 0, 0)`, oldID, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))

	var undefined int
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT count(*) FROM exports WHERE id = ? AND origin IS NULL`, oldID).Scan(&undefined))
	require.Equal(t, 1, undefined, "an old row must keep an undefined origin")

	newID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes, origin)
		VALUES (?, datetime('now'), datetime('now'), ?, 'export', 'completed', 100, 0, 'mcp')`, newID, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeExportOrigin))
	var columns int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM pragma_table_info('exports') WHERE name = 'origin'`).Scan(&columns))
	require.Zero(t, columns, "column exports.origin must be removed")
}
