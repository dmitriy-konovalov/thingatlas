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

func TestSQLiteLabelSettingsMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeLabelSettings = 20261227000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeLabelSettings))
	groupID := uuid.NewString()
	_, err = db.Exec(`INSERT INTO groups (id, created_at, updated_at, name) VALUES (?, datetime('now'), datetime('now'), 'labels')`, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))

	requireGroupLabelSettings(t, db, groupID, false, false, true)
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT state_revision FROM groups WHERE id = ?`, groupID).Scan(&revision))
	require.Zero(t, revision)

	_, err = db.Exec(`UPDATE groups SET label_show_description = true WHERE id = ?`, groupID)
	require.NoError(t, err)
	requireGroupLabelSettings(t, db, groupID, true, false, true)
	require.NoError(t, db.QueryRow(`SELECT state_revision FROM groups WHERE id = ?`, groupID).Scan(&revision))
	require.Equal(t, int64(1), revision, "changing only the description switch advances state_revision")

	_, err = db.Exec(`UPDATE groups SET label_show_tags = true, label_show_location = false WHERE id = ?`, groupID)
	require.NoError(t, err)
	requireGroupLabelSettings(t, db, groupID, true, true, false)
	require.NoError(t, db.QueryRow(`SELECT state_revision FROM groups WHERE id = ?`, groupID).Scan(&revision))
	require.Equal(t, int64(2), revision, "changing only tag/location switches advances state_revision")

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeLabelSettings))
	var columns int
	require.NoError(t, db.QueryRow(`
		SELECT count(*) FROM pragma_table_info('groups')
		WHERE name IN ('label_show_description', 'label_show_tags', 'label_show_location')`).Scan(&columns))
	require.Zero(t, columns, "label settings columns must be removed on rollback")

	require.NoError(t, goose.Up(db, "sqlite3"))
}

func requireGroupLabelSettings(t *testing.T, db *sql.DB, groupID string, description, tags, location bool) {
	t.Helper()
	var gotDescription, gotTags, gotLocation bool
	require.NoError(t, db.QueryRow(`
		SELECT label_show_description, label_show_tags, label_show_location
		FROM groups WHERE id = ?`, groupID).Scan(&gotDescription, &gotTags, &gotLocation))
	require.Equal(t, description, gotDescription)
	require.Equal(t, tags, gotTags)
	require.Equal(t, location, gotLocation)
}

func TestPostgresLabelSettingsMigration(t *testing.T) {
	db := postgresTestDB(t)
	ctx := context.Background()

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeLabelSettings = 20261227000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeLabelSettings))
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `INSERT INTO groups (id, created_at, updated_at, name) VALUES ($1, now(), now(), 'labels')`, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))

	var description, tags, location bool
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT label_show_description, label_show_tags, label_show_location
		FROM groups WHERE id = $1`, groupID).Scan(&description, &tags, &location))
	require.False(t, description)
	require.False(t, tags)
	require.True(t, location)

	var revision int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT state_revision FROM groups WHERE id = $1`, groupID).Scan(&revision))
	require.Zero(t, revision)
	_, err = db.ExecContext(ctx, `UPDATE groups SET label_show_description = true WHERE id = $1`, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT state_revision FROM groups WHERE id = $1`, groupID).Scan(&revision))
	require.Equal(t, int64(1), revision, "changing only the description switch advances state_revision")

	_, err = db.ExecContext(ctx, `UPDATE groups SET label_show_tags = true, label_show_location = false WHERE id = $1`, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT state_revision FROM groups WHERE id = $1`, groupID).Scan(&revision))
	require.Equal(t, int64(2), revision, "changing only tag/location switches advances state_revision")

	require.NoError(t, goose.DownTo(db, "postgres", beforeLabelSettings))
	var columns int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'groups'
		AND column_name IN ('label_show_description', 'label_show_tags', 'label_show_location')`).Scan(&columns))
	require.Zero(t, columns, "label settings columns must be removed on rollback")
}
