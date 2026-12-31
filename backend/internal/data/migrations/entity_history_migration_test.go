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
	historyGroupIDColumn  = "group_id"
	historyEntityIDColumn = "entity_id"
)

func TestSQLiteEntityHistoryMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeEntityHistory = 20261228000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeEntityHistory))

	groupID := uuid.NewString()
	_, err = db.Exec(`INSERT INTO groups (id, created_at, updated_at, name) VALUES (?, datetime('now'), datetime('now'), 'history')`, groupID)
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

	require.NoError(t, goose.Up(db, "sqlite3"))

	assertSQLiteEntityHistorySchema(t, db)
	var entityChildrenIndexCount int
	require.NoError(t, db.QueryRow(`
		SELECT count(*) FROM sqlite_master
		WHERE type = 'index' AND name = 'idx_entities_children' AND tbl_name = 'entities'`).
		Scan(&entityChildrenIndexCount))
	require.Equal(t, 1, entityChildrenIndexCount, "parent-edge index for descendant subtree walks must exist")

	firstEventID := uuid.NewString()
	revisionID := uuid.NewString()
	actorUserID := uuid.NewString()
	appKeyID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES (?, ?, ?, ?, datetime('now'), 'updated', 'web', ?, 'Alice', 'user', ?, ?)`,
		firstEventID, groupID, entityID, revisionID, actorUserID, appKeyID,
		`{"changes":[{"key":"name","old":"Chair","new":"Armchair"}]}`)
	require.NoError(t, err)

	systemEventID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES (?, ?, ?, ?, datetime('now'), 'created', 'system', NULL, 'System', 'system', NULL, ?)`,
		systemEventID, groupID, entityID, uuid.NewString(), `{"location":null}`)
	require.NoError(t, err)

	var payload, actorName, kind, source, actorKind string
	require.NoError(t, db.QueryRow(`
		SELECT payload, actor_name, kind, source, actor_kind
		FROM entity_history_events WHERE id = ?`, firstEventID).
		Scan(&payload, &actorName, &kind, &source, &actorKind))
	require.JSONEq(t, `{"changes":[{"key":"name","old":"Chair","new":"Armchair"}]}`, payload)
	require.Equal(t, "Alice", actorName)
	require.Equal(t, "updated", kind)
	require.Equal(t, "web", source)
	require.Equal(t, "user", actorKind)

	var storedActorUserID, storedAppKeyID sql.NullString
	require.NoError(t, db.QueryRow(`
		SELECT actor_user_id, app_key_id FROM entity_history_events WHERE id = ?`, systemEventID).
		Scan(&storedActorUserID, &storedAppKeyID))
	require.False(t, storedActorUserID.Valid, "system actor has no user snapshot")
	require.False(t, storedAppKeyID.Valid, "system actor has no App key snapshot")

	_, err = db.Exec(`
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES (?, ?, ?, ?, datetime('now'), 'deleted', 'web', NULL, 'Alice', 'user', NULL, '{}')`,
		uuid.NewString(), groupID, entityID, uuid.NewString())
	require.Error(t, err, "kind check rejects values outside the journal contract")

	secondEntityID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO entities (id, created_at, updated_at, name, group_entities, entity_type_entities)
		VALUES (?, datetime('now'), datetime('now'), 'Table', ?, ?)`,
		secondEntityID, groupID, entityTypeID)
	require.NoError(t, err)
	_, err = db.Exec(`
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES (?, ?, ?, ?, datetime('now'), 'created', 'web', NULL, 'Alice', 'user', NULL, '{}')`,
		uuid.NewString(), groupID, secondEntityID, uuid.NewString())
	require.NoError(t, err)

	_, err = db.Exec(`DELETE FROM entities WHERE id = ?`, entityID)
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entity_history_events WHERE entity_id = ?`, entityID).Scan(&count))
	require.Zero(t, count, "history rows cascade with their entity")
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entity_history_events WHERE entity_id = ?`, secondEntityID).Scan(&count))
	require.Equal(t, 1, count, "another entity's history survives entity deletion")

	_, err = db.Exec(`DELETE FROM groups WHERE id = ?`, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM entity_history_events`).Scan(&count))
	require.Zero(t, count, "history rows cascade with their collection")

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeEntityHistory))
	require.NoError(t, db.QueryRow(`
		SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'entity_history_events'`).Scan(&count))
	require.Zero(t, count, "entity history table must be removed on rollback")
	require.NoError(t, db.QueryRow(`
		SELECT count(*) FROM sqlite_master
		WHERE type = 'index' AND name = 'idx_entities_children'`).Scan(&entityChildrenIndexCount))
	require.Zero(t, entityChildrenIndexCount, "parent-edge index must be removed on rollback")
}

func assertSQLiteEntityHistorySchema(t *testing.T, db *sql.DB) {
	t.Helper()

	type column struct {
		typ     string
		notNull bool
	}
	expectedColumns := map[string]column{
		"id":                  {typ: "uuid", notNull: true},
		historyGroupIDColumn:  {typ: "uuid", notNull: true},
		historyEntityIDColumn: {typ: "uuid", notNull: true},
		"revision_id":         {typ: "uuid", notNull: true},
		"occurred_at":         {typ: "datetime", notNull: true},
		"kind":                {typ: "text", notNull: true},
		"source":              {typ: "text", notNull: true},
		"actor_user_id":       {typ: "uuid", notNull: false},
		"actor_name":          {typ: "text", notNull: true},
		"actor_kind":          {typ: "text", notNull: true},
		"app_key_id":          {typ: "uuid", notNull: false},
		"payload":             {typ: "json", notNull: true},
	}
	rows, err := db.Query(`SELECT name, lower(type), "notnull" FROM pragma_table_info('entity_history_events')`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	gotColumns := make(map[string]column)
	for rows.Next() {
		var name, typ string
		var notNull int
		require.NoError(t, rows.Scan(&name, &typ, &notNull))
		gotColumns[name] = column{typ: typ, notNull: notNull != 0}
	}
	require.NoError(t, rows.Err())
	require.Equal(t, expectedColumns, gotColumns, "entity_history_events columns and nullability must match the schema")

	requireSQLiteIndexColumns(t, db, "entityhistoryevent_group_id_entity_id_occurred_at_id",
		[]string{"group_id", "entity_id", "occurred_at", "id"})
	requireSQLiteIndexColumns(t, db, "entityhistoryevent_group_id_occurred_at_id",
		[]string{"group_id", "occurred_at", "id"})

	fkRows, err := db.Query(`SELECT "from", "table", on_delete FROM pragma_foreign_key_list('entity_history_events')`)
	require.NoError(t, err)
	defer func() { _ = fkRows.Close() }()
	foreignKeys := make(map[string]string)
	for fkRows.Next() {
		var from, table, onDelete string
		require.NoError(t, fkRows.Scan(&from, &table, &onDelete))
		foreignKeys[from] = table + ":" + onDelete
	}
	require.NoError(t, fkRows.Err())
	require.Equal(t, map[string]string{
		historyGroupIDColumn:  "groups:CASCADE",
		historyEntityIDColumn: "entities:CASCADE",
	}, foreignKeys, "only collection and entity are cascading foreign keys")
}

func requireSQLiteIndexColumns(t *testing.T, db *sql.DB, index string, want []string) {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM pragma_index_info(?) ORDER BY seqno`, index)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		got = append(got, name)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, want, got, "index %s columns", index)
}

func TestPostgresEntityHistoryMigration(t *testing.T) {
	db := postgresTestDB(t)
	ctx := context.Background()

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeEntityHistory = 20261228000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeEntityHistory))

	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `INSERT INTO groups (id, created_at, updated_at, name) VALUES ($1, now(), now(), 'history')`, groupID)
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

	require.NoError(t, goose.Up(db, "postgres"))

	assertPostgresEntityHistorySchema(t, db)
	var entityChildrenIndexCount int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'entities' AND indexname = 'idx_entities_children'`).
		Scan(&entityChildrenIndexCount))
	require.Equal(t, 1, entityChildrenIndexCount, "parent-edge index for descendant subtree walks must exist")

	firstEventID := uuid.NewString()
	revisionID := uuid.NewString()
	actorUserID := uuid.NewString()
	appKeyID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES ($1, $2, $3, $4, now(), 'updated', 'web', $5, 'Alice', 'user', $6, $7::jsonb)`,
		firstEventID, groupID, entityID, revisionID, actorUserID, appKeyID,
		`{"changes":[{"key":"name","old":"Chair","new":"Armchair"}]}`)
	require.NoError(t, err)

	systemEventID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES ($1, $2, $3, $4, now(), 'created', 'system', NULL, 'System', 'system', NULL, $5::jsonb)`,
		systemEventID, groupID, entityID, uuid.NewString(), `{"location":null}`)
	require.NoError(t, err)

	var payload, actorName, kind, source, actorKind string
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT payload::text, actor_name, kind, source, actor_kind
		FROM entity_history_events WHERE id = $1`, firstEventID).
		Scan(&payload, &actorName, &kind, &source, &actorKind))
	require.JSONEq(t, `{"changes":[{"key":"name","old":"Chair","new":"Armchair"}]}`, payload)
	require.Equal(t, "Alice", actorName)
	require.Equal(t, "updated", kind)
	require.Equal(t, "web", source)
	require.Equal(t, "user", actorKind)

	var storedActorUserID, storedAppKeyID sql.NullString
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT actor_user_id, app_key_id FROM entity_history_events WHERE id = $1`, systemEventID).
		Scan(&storedActorUserID, &storedAppKeyID))
	require.False(t, storedActorUserID.Valid, "system actor has no user snapshot")
	require.False(t, storedAppKeyID.Valid, "system actor has no App key snapshot")

	_, err = db.ExecContext(ctx, `
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES ($1, $2, $3, $4, now(), 'deleted', 'web', NULL, 'Alice', 'user', NULL, '{}'::jsonb)`,
		uuid.NewString(), groupID, entityID, uuid.NewString())
	require.Error(t, err, "kind check rejects values outside the journal contract")

	secondEntityID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO entities (id, created_at, updated_at, name, group_entities, entity_type_entities)
		VALUES ($1, now(), now(), 'Table', $2, $3)`, secondEntityID, groupID, entityTypeID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO entity_history_events (
			id, group_id, entity_id, revision_id, occurred_at, kind, source,
			actor_user_id, actor_name, actor_kind, app_key_id, payload
		) VALUES ($1, $2, $3, $4, now(), 'created', 'web', NULL, 'Alice', 'user', NULL, '{}'::jsonb)`,
		uuid.NewString(), groupID, secondEntityID, uuid.NewString())
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `DELETE FROM entities WHERE id = $1`, entityID)
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM entity_history_events WHERE entity_id = $1`, entityID).Scan(&count))
	require.Zero(t, count, "history rows cascade with their entity")
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM entity_history_events WHERE entity_id = $1`, secondEntityID).Scan(&count))
	require.Equal(t, 1, count, "another entity's history survives entity deletion")

	_, err = db.ExecContext(ctx, `DELETE FROM groups WHERE id = $1`, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM entity_history_events`).Scan(&count))
	require.Zero(t, count, "history rows cascade with their collection")

	require.NoError(t, goose.DownTo(db, "postgres", beforeEntityHistory))
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name = 'entity_history_events'`).Scan(&count))
	require.Zero(t, count, "entity history table must be removed on rollback")
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'entities' AND indexname = 'idx_entities_children'`).
		Scan(&entityChildrenIndexCount))
	require.Zero(t, entityChildrenIndexCount, "parent-edge index must be removed on rollback")
}

func assertPostgresEntityHistorySchema(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()

	type column struct {
		dataType string
		nullable string
	}
	expectedColumns := map[string]column{
		"id":                  {dataType: "uuid", nullable: "NO"},
		historyGroupIDColumn:  {dataType: "uuid", nullable: "NO"},
		historyEntityIDColumn: {dataType: "uuid", nullable: "NO"},
		"revision_id":         {dataType: "uuid", nullable: "NO"},
		"occurred_at":         {dataType: "timestamp with time zone", nullable: "NO"},
		"kind":                {dataType: "character varying", nullable: "NO"},
		"source":              {dataType: "character varying", nullable: "NO"},
		"actor_user_id":       {dataType: "uuid", nullable: "YES"},
		"actor_name":          {dataType: "character varying", nullable: "NO"},
		"actor_kind":          {dataType: "character varying", nullable: "NO"},
		"app_key_id":          {dataType: "uuid", nullable: "YES"},
		"payload":             {dataType: "jsonb", nullable: "NO"},
	}
	rows, err := db.QueryContext(ctx, `
		SELECT column_name, data_type, is_nullable
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'entity_history_events'`)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	gotColumns := make(map[string]column)
	for rows.Next() {
		var name string
		var c column
		require.NoError(t, rows.Scan(&name, &c.dataType, &c.nullable))
		gotColumns[name] = c
	}
	require.NoError(t, rows.Err())
	require.Equal(t, expectedColumns, gotColumns, "entity_history_events columns and types must match the schema")

	indexRows, err := db.QueryContext(ctx, `
		SELECT indexname, indexdef
		FROM pg_indexes
		WHERE schemaname = 'public' AND tablename = 'entity_history_events'`)
	require.NoError(t, err)
	defer func() { _ = indexRows.Close() }()
	indexes := make(map[string]string)
	for indexRows.Next() {
		var name, def string
		require.NoError(t, indexRows.Scan(&name, &def))
		indexes[name] = def
	}
	require.NoError(t, indexRows.Err())
	require.Contains(t, indexes, "entityhistoryevent_group_id_entity_id_occurred_at_id")
	require.Contains(t, indexes["entityhistoryevent_group_id_entity_id_occurred_at_id"], "(group_id, entity_id, occurred_at, id)")
	require.Contains(t, indexes, "entityhistoryevent_group_id_occurred_at_id")
	require.Contains(t, indexes["entityhistoryevent_group_id_occurred_at_id"], "(group_id, occurred_at, id)")

	fkRows, err := db.QueryContext(ctx, `
		SELECT a.attname, r.relname, c.confdeltype::text
		FROM pg_constraint c
		JOIN pg_class t ON t.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = t.relnamespace
		JOIN pg_class r ON r.oid = c.confrelid
		JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS k(attnum, ord) ON true
		JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = k.attnum
		WHERE n.nspname = 'public' AND t.relname = 'entity_history_events' AND c.contype = 'f'`)
	require.NoError(t, err)
	defer func() { _ = fkRows.Close() }()
	foreignKeys := make(map[string]string)
	for fkRows.Next() {
		var from, table, onDelete string
		require.NoError(t, fkRows.Scan(&from, &table, &onDelete))
		foreignKeys[from] = table + ":" + onDelete
	}
	require.NoError(t, fkRows.Err())
	require.Equal(t, map[string]string{
		historyGroupIDColumn:  "groups:c",
		historyEntityIDColumn: "entities:c",
	}, foreignKeys, "only collection and entity are cascading foreign keys")
}
