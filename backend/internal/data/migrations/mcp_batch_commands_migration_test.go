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

func TestSQLiteMCPBatchCommandsMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeBatchCommands = 20261215000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeBatchCommands))
	require.NoError(t, goose.Up(db, "sqlite3"))

	ctx := context.Background()
	userID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO users (id, created_at, updated_at, name, email)
		VALUES (?, datetime('now'), datetime('now'), 'Batch Owner', 'batch-migration@example.test')`, userID)
	require.NoError(t, err)
	groupID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO groups (id, created_at, updated_at, name)
		VALUES (?, datetime('now'), datetime('now'), 'batch-migration')`, groupID)
	require.NoError(t, err)
	keyID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO app_keys
		(id, created_at, updated_at, issuer, subject, name, token, user_id)
		VALUES (?, datetime('now'), datetime('now'), 'https://identity.example.test', 'subject-batch',
		        'Batch Key', ?, ?)`, keyID, []byte("batch-key-hash"), userID)
	require.NoError(t, err)
	commandID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO mcp_batch_commands
		(id, created_at, updated_at, app_key_id, group_id, command_id, request_hash, status,
		 selection_ids, matched, changed, unchanged, confirmation_required)
		VALUES (?, datetime('now'), datetime('now'), ?, ?, ?, 'hash', 'previewed', '[]', 1, 0, 1, false)`,
		uuid.NewString(), keyID, groupID, commandID)
	require.NoError(t, err)

	// Deleting the App key cascades its durable command records.
	_, err = db.Exec(`DELETE FROM app_keys WHERE id = ?`, keyID)
	require.NoError(t, err)
	var commands int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM mcp_batch_commands`).Scan(&commands))
	require.Zero(t, commands)

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeBatchCommands))
	var tables int
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='mcp_batch_commands'`).Scan(&tables))
	require.Zero(t, tables, "table mcp_batch_commands must be removed")
}
