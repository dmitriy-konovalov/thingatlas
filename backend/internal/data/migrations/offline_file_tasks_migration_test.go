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

func TestSQLiteOfflineFileTasksMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const before = 20261226000000
	require.NoError(t, goose.UpTo(db, "sqlite3", before))
	groupID := uuid.NewString()
	_, err = db.Exec(`INSERT INTO groups (id, created_at, updated_at, name) VALUES (?, datetime('now'), datetime('now'), 'tasks')`, groupID)
	require.NoError(t, err)
	require.NoError(t, goose.Up(db, "sqlite3"))

	taskID := uuid.NewString()
	_, err = db.Exec(`INSERT INTO offline_file_tasks (
		id, created_at, updated_at, group_id, principal_id, command_id, kind, paths
	) VALUES (?, datetime('now'), datetime('now'), ?, ?, ?, 'cleanup_delete', '["collection/documents/file"]')`,
		taskID, groupID, uuid.NewString(), uuid.NewString())
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM offline_file_tasks WHERE id = ?`, taskID).Scan(&count))
	require.Equal(t, 1, count)

	_, err = db.Exec(`INSERT INTO offline_file_tasks (
		id, created_at, updated_at, group_id, principal_id, command_id, kind, paths
	) VALUES (?, datetime('now'), datetime('now'), ?, ?, ?, 'unsupported', '[]')`,
		uuid.NewString(), groupID, uuid.NewString(), uuid.NewString())
	require.Error(t, err, "unknown file task kinds are refused")

	_, err = db.Exec(`DELETE FROM groups WHERE id = ?`, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM offline_file_tasks WHERE id = ?`, taskID).Scan(&count))
	require.Zero(t, count, "file tasks cascade with their collection")

	require.NoError(t, goose.DownTo(db, "sqlite3", before))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'offline_file_tasks'`).Scan(&count))
	require.Zero(t, count)
}

func TestPostgresOfflineFileTasksMigration(t *testing.T) {
	db := postgresTestDB(t)
	ctx := context.Background()

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const before = 20261226000001
	require.NoError(t, goose.UpTo(db, "postgres", before))
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `INSERT INTO groups (id, created_at, updated_at, name) VALUES ($1, now(), now(), 'tasks')`, groupID)
	require.NoError(t, err)
	require.NoError(t, goose.Up(db, "postgres"))

	taskID := uuid.NewString()
	_, err = db.ExecContext(ctx, `INSERT INTO offline_file_tasks (
		id, created_at, updated_at, group_id, principal_id, command_id, kind, paths
	) VALUES ($1, now(), now(), $2, $3, $4, 'verify_duplicate', '["collection/documents/file"]')`,
		taskID, groupID, uuid.NewString(), uuid.NewString())
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM offline_file_tasks WHERE id = $1`, taskID).Scan(&count))
	require.Equal(t, 1, count)

	_, err = db.ExecContext(ctx, `DELETE FROM groups WHERE id = $1`, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM offline_file_tasks WHERE id = $1`, taskID).Scan(&count))
	require.Zero(t, count, "file tasks cascade with their collection")

	require.NoError(t, goose.DownTo(db, "postgres", before))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = 'offline_file_tasks'`).Scan(&count))
	require.Zero(t, count)
}
