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

func TestSQLiteOfflineWriteBasisMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeOfflineWriteBasis = 20261224000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeOfflineWriteBasis))
	groupID := uuid.NewString()
	_, err = db.Exec(`INSERT INTO groups (id, created_at, updated_at, name) VALUES (?, datetime('now'), datetime('now'), 'basis')`, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))
	assertSQLiteOfflineWriteBasisMigration(t, db, groupID)

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeOfflineWriteBasis))
	var columns, triggers int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM pragma_table_info('groups') WHERE name = 'state_revision'`).Scan(&columns))
	require.Zero(t, columns)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'trigger' AND name LIKE 'offline_state_%'`).Scan(&triggers))
	require.Zero(t, triggers)
}

func assertSQLiteOfflineWriteBasisMigration(t *testing.T, db *sql.DB, groupID string) {
	t.Helper()
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT state_revision FROM groups WHERE id = ?`, groupID).Scan(&revision))
	require.Zero(t, revision)

	var epoch string
	require.NoError(t, db.QueryRow(`SELECT instance_epoch FROM offline_write_states WHERE singleton`).Scan(&epoch))
	require.NotEmpty(t, epoch)

	typeID := uuid.NewString()
	_, err := db.Exec(`
		INSERT INTO entity_types (id, created_at, updated_at, name, description, is_location, icon, group_entity_types)
		VALUES (?, datetime('now'), datetime('now'), 'Item', '', false, '', ?)`, typeID, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT state_revision FROM groups WHERE id = ?`, groupID).Scan(&revision))
	require.Positive(t, revision)

	entityTypeTriggerRevision := revision
	_, err = db.Exec(`UPDATE groups SET name = 'renamed' WHERE id = ?`, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT state_revision FROM groups WHERE id = ?`, groupID).Scan(&revision))
	require.Greater(t, revision, entityTypeTriggerRevision)
}

func TestPostgresOfflineWriteBasisMigration(t *testing.T) {
	db := postgresTestDB(t)
	ctx := context.Background()

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeOfflineWriteBasis = 20261224000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeOfflineWriteBasis))
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `INSERT INTO groups (id, created_at, updated_at, name) VALUES ($1, now(), now(), 'basis')`, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))
	var revision int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT state_revision FROM groups WHERE id = $1`, groupID).Scan(&revision))
	require.Zero(t, revision)
	var epoch string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT instance_epoch FROM offline_write_states WHERE singleton`).Scan(&epoch))
	require.NotEmpty(t, epoch)

	typeID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO entity_types (id, created_at, updated_at, name, description, is_location, icon, group_entity_types)
		VALUES ($1, now(), now(), 'Item', '', false, '', $2)`, typeID, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT state_revision FROM groups WHERE id = $1`, groupID).Scan(&revision))
	require.Positive(t, revision)
	before := revision
	_, err = db.ExecContext(ctx, `UPDATE groups SET name = 'renamed' WHERE id = $1`, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT state_revision FROM groups WHERE id = $1`, groupID).Scan(&revision))
	require.Greater(t, revision, before)

	require.NoError(t, goose.DownTo(db, "postgres", beforeOfflineWriteBasis))
	var columns, triggers int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'groups' AND column_name = 'state_revision'`).Scan(&columns))
	require.Zero(t, columns)
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM pg_trigger WHERE tgname LIKE 'offline_state_%'`).Scan(&triggers))
	require.Zero(t, triggers)
}
