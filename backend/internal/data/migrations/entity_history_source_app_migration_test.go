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

func TestSQLiteEntityHistorySourceAppMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeSourceApp = 20261230000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeSourceApp))

	groupID := uuid.NewString()
	_, err = db.Exec(`INSERT INTO groups (id, created_at, updated_at, name) VALUES (?, datetime('now'), datetime('now'), 'source-app')`, groupID)
	require.NoError(t, err)
	entityTypeID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO entity_types (id, created_at, updated_at, name, description, is_location, icon, group_entity_types)
		VALUES (?, datetime('now'), datetime('now'), 'Item', '', false, '', ?)`, entityTypeID, groupID)
	require.NoError(t, err)
	entityID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO entities (id, created_at, updated_at, name, group_entities, entity_type_entities)
		VALUES (?, datetime('now'), datetime('now'), 'Chair', ?, ?)`, entityID, groupID, entityTypeID)
	require.NoError(t, err)

	offlineEventID := uuid.NewString()
	webEventID := uuid.NewString()
	for _, row := range []struct {
		id     string
		source string
	}{
		{id: offlineEventID, source: "offline"},
		{id: webEventID, source: "web"},
	} {
		_, err = db.Exec(`
			INSERT INTO entity_history_events (
				id, group_id, entity_id, revision_id, occurred_at, kind, source,
				actor_user_id, actor_name, actor_kind, app_key_id, payload
			) VALUES (?, ?, ?, ?, datetime('now'), 'updated', ?, NULL, 'Alice', 'user', NULL, ?)`,
			row.id, groupID, entityID, uuid.NewString(), row.source,
			`{"changes":[{"key":"name","old":"Chair","new":"Armchair"}]}`)
		require.NoError(t, err)
	}

	require.NoError(t, goose.Up(db, "sqlite3"))
	assertSQLiteEntityHistorySchema(t, db)
	requireSQLiteHistorySource(t, db, offlineEventID, "app")
	requireSQLiteHistorySource(t, db, webEventID, "web")

	_, err = db.Exec(`
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES (?, ?, ?, ?, datetime('now'), 'updated', 'offline', NULL, 'Alice', 'user', NULL, '{}')`,
		uuid.NewString(), groupID, entityID, uuid.NewString())
	require.Error(t, err, "the rebuilt table must reject the retired offline source")

	appEventID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES (?, ?, ?, ?, datetime('now'), 'updated', 'app', NULL, 'Alice', 'user', NULL, '{}')`,
		appEventID, groupID, entityID, uuid.NewString())
	require.NoError(t, err, "the rebuilt table must accept the app source")

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeSourceApp))
	assertSQLiteEntityHistorySchema(t, db)
	requireSQLiteHistorySource(t, db, offlineEventID, "offline")
	requireSQLiteHistorySource(t, db, webEventID, "web")
	requireSQLiteHistorySource(t, db, appEventID, "offline")
	_, err = db.Exec(`
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES (?, ?, ?, ?, datetime('now'), 'updated', 'app', NULL, 'Alice', 'user', NULL, '{}')`,
		uuid.NewString(), groupID, entityID, uuid.NewString())
	require.Error(t, err, "rollback restores the offline check constraint")

	require.NoError(t, goose.Up(db, "sqlite3"))
	requireSQLiteHistorySource(t, db, offlineEventID, "app")
	requireSQLiteHistorySource(t, db, appEventID, "app")
	_, err = db.Exec(`DELETE FROM entities WHERE id = ?`, entityID)
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entity_history_events`).Scan(&count))
	require.Zero(t, count, "rebuilt table keeps entity cascades")
}

func requireSQLiteHistorySource(t *testing.T, db *sql.DB, eventID, want string) {
	t.Helper()
	var source string
	require.NoError(t, db.QueryRow(`SELECT source FROM entity_history_events WHERE id = ?`, eventID).Scan(&source))
	require.Equal(t, want, source)
}

func TestPostgresEntityHistorySourceAppMigration(t *testing.T) {
	db := postgresTestDB(t)
	ctx := context.Background()

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeSourceApp = 20261230000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeSourceApp))

	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `INSERT INTO groups (id, created_at, updated_at, name) VALUES ($1, now(), now(), 'source-app')`, groupID)
	require.NoError(t, err)
	entityTypeID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO entity_types (id, created_at, updated_at, name, description, is_location, icon, group_entity_types)
		VALUES ($1, now(), now(), 'Item', '', false, '', $2)`, entityTypeID, groupID)
	require.NoError(t, err)
	entityID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO entities (id, created_at, updated_at, name, group_entities, entity_type_entities)
		VALUES ($1, now(), now(), 'Chair', $2, $3)`, entityID, groupID, entityTypeID)
	require.NoError(t, err)

	offlineEventID := uuid.NewString()
	webEventID := uuid.NewString()
	for _, row := range []struct {
		id     string
		source string
	}{
		{id: offlineEventID, source: "offline"},
		{id: webEventID, source: "web"},
	} {
		_, err = db.ExecContext(ctx, `
			INSERT INTO entity_history_events (
				id, group_id, entity_id, revision_id, occurred_at, kind, source,
				actor_user_id, actor_name, actor_kind, app_key_id, payload
			) VALUES ($1, $2, $3, $4, now(), 'updated', $5, NULL, 'Alice', 'user', NULL, $6::jsonb)`,
			row.id, groupID, entityID, uuid.NewString(), row.source,
			`{"changes":[{"key":"name","old":"Chair","new":"Armchair"}]}`)
		require.NoError(t, err)
	}

	require.NoError(t, goose.Up(db, "postgres"))
	assertPostgresEntityHistorySchema(t, db)
	requirePostgresHistorySource(t, db, offlineEventID, "app")
	requirePostgresHistorySource(t, db, webEventID, "web")

	_, err = db.ExecContext(ctx, `
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES ($1, $2, $3, $4, now(), 'updated', 'offline', NULL, 'Alice', 'user', NULL, '{}'::jsonb)`,
		uuid.NewString(), groupID, entityID, uuid.NewString())
	require.Error(t, err, "the updated constraint must reject the retired offline source")

	appEventID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES ($1, $2, $3, $4, now(), 'updated', 'app', NULL, 'Alice', 'user', NULL, '{}'::jsonb)`,
		appEventID, groupID, entityID, uuid.NewString())
	require.NoError(t, err, "the updated constraint must accept the app source")

	require.NoError(t, goose.DownTo(db, "postgres", beforeSourceApp))
	assertPostgresEntityHistorySchema(t, db)
	requirePostgresHistorySource(t, db, offlineEventID, "offline")
	requirePostgresHistorySource(t, db, webEventID, "web")
	requirePostgresHistorySource(t, db, appEventID, "offline")
	_, err = db.ExecContext(ctx, `
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES ($1, $2, $3, $4, now(), 'updated', 'app', NULL, 'Alice', 'user', NULL, '{}'::jsonb)`,
		uuid.NewString(), groupID, entityID, uuid.NewString())
	require.Error(t, err, "rollback restores the offline check constraint")

	require.NoError(t, goose.Up(db, "postgres"))
	requirePostgresHistorySource(t, db, offlineEventID, "app")
	requirePostgresHistorySource(t, db, appEventID, "app")
	_, err = db.ExecContext(ctx, `DELETE FROM entities WHERE id = $1`, entityID)
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM entity_history_events`).Scan(&count))
	require.Zero(t, count, "history keeps its entity cascade after the constraint update")
}

func requirePostgresHistorySource(t *testing.T, db *sql.DB, eventID, want string) {
	t.Helper()
	var source string
	require.NoError(t, db.QueryRowContext(context.Background(),
		`SELECT source FROM entity_history_events WHERE id = $1`, eventID).Scan(&source))
	require.Equal(t, want, source)
}
