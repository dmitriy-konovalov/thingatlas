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

func TestSQLiteHostedAppKeyMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeAppKeys = 20261213000001
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeAppKeys))
	require.NoError(t, goose.Up(db, "sqlite3"))

	ctx := context.Background()
	userID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO users (id, created_at, updated_at, name, email)
		VALUES (?, datetime('now'), datetime('now'), 'Key Owner', 'app-key@example.test')`, userID)
	require.NoError(t, err)

	groupID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO groups (id, created_at, updated_at, name)
		VALUES (?, datetime('now'), datetime('now'), 'app-key-migration')`, groupID)
	require.NoError(t, err)

	keyID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO app_keys
		(id, created_at, updated_at, issuer, subject, name, token, expires_at, last_used_at, user_id)
		VALUES (?, datetime('now'), datetime('now'), 'https://identity.example.test', 'subject-1',
		        'Automation', ?, datetime('now', '+30 days'), NULL, ?)`,
		keyID, []byte("app-key-hash"), userID)
	require.NoError(t, err)

	_, err = db.Exec(`
		INSERT INTO app_key_collections (id, created_at, updated_at, access, app_key_id, group_id)
		VALUES (?, datetime('now'), datetime('now'), 'read', ?, ?)`,
		uuid.NewString(), keyID, groupID)
	require.NoError(t, err)

	_, err = db.Exec(`
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes, app_key_id)
		VALUES (?, datetime('now'), datetime('now'), ?, 'export', 'pending', 0, 0, ?)`,
		uuid.NewString(), groupID, keyID)
	require.NoError(t, err)

	// Deleting the key cascades its fixed collection permissions but leaves the
	// export row available to record that its origin key is gone.
	_, err = db.Exec(`DELETE FROM app_keys WHERE id = ?`, keyID)
	require.NoError(t, err)
	var collections int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM app_key_collections`).Scan(&collections))
	require.Zero(t, collections)

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeAppKeys))
	for table, column := range map[string]string{
		"app_keys":            "",
		"app_key_collections": "",
		"exports":             "app_key_id",
	} {
		if column == "" {
			var tables int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&tables))
			require.Zero(t, tables, "table %s must be removed", table)
			continue
		}
		var columns int
		require.NoError(t, db.QueryRowContext(ctx, `
			SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&columns))
		require.Zero(t, columns, "column %s.%s must be removed", table, column)
	}
}
