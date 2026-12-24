package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/sysadminsmedia/homebox/backend/internal/data/migrations"
	_ "github.com/sysadminsmedia/homebox/backend/internal/data/migrations/postgres"
	_ "github.com/sysadminsmedia/homebox/backend/internal/data/migrations/sqlite3"
	_ "github.com/sysadminsmedia/homebox/backend/pkgs/cgofreesqlite"
)

const (
	beforeSQLiteExportPreserveIDs   = 20261220000000
	beforePostgresExportPreserveIDs = 20261220000001
)

func TestSQLiteExportPreserveIDsMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeSQLiteExportPreserveIDs))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES (?, ?, datetime('now'), datetime('now'))`,
		groupID, "export-preserve-ids-migration")
	require.NoError(t, err)
	oldID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes)
		VALUES (?, datetime('now'), datetime('now'), ?, 'import', 'pending', 0, 0)`,
		oldID, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))
	require.Equal(t, 1, sqliteColumnCount(t, db, "exports", "preserve_ids"))

	var preserveIDs bool
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT preserve_ids FROM exports WHERE id = ?`, oldID).Scan(&preserveIDs))
	require.False(t, preserveIDs, "existing rows must default preserve_ids to false")

	newID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes, preserve_ids)
		VALUES (?, datetime('now'), datetime('now'), ?, 'import', 'pending', 0, 0, true)`,
		newID, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT preserve_ids FROM exports WHERE id = ?`, newID).Scan(&preserveIDs))
	require.True(t, preserveIDs, "new import rows must persist preserve_ids=true")

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeSQLiteExportPreserveIDs))
	require.Zero(t, sqliteColumnCount(t, db, "exports", "preserve_ids"))
}

func TestPostgresExportPreserveIDsMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))
	require.NoError(t, goose.UpTo(db, "postgres", beforePostgresExportPreserveIDs))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())`,
		groupID, "export-preserve-ids-migration")
	require.NoError(t, err)
	oldID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes)
		VALUES ($1, now(), now(), $2, 'import', 'pending', 0, 0)`,
		oldID, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))
	require.Equal(t, 1, postgresColumnCount(t, db, "exports", "preserve_ids"))

	var preserveIDs bool
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT preserve_ids FROM exports WHERE id = $1`, oldID).Scan(&preserveIDs))
	require.False(t, preserveIDs, "existing rows must default preserve_ids to false")

	newID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes, preserve_ids)
		VALUES ($1, now(), now(), $2, 'import', 'pending', 0, 0, true)`,
		newID, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT preserve_ids FROM exports WHERE id = $1`, newID).Scan(&preserveIDs))
	require.True(t, preserveIDs, "new import rows must persist preserve_ids=true")

	require.NoError(t, goose.DownTo(db, "postgres", beforePostgresExportPreserveIDs))
	require.Zero(t, postgresColumnCount(t, db, "exports", "preserve_ids"))
}
