package migrations_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/sysadminsmedia/homebox/backend/internal/data/migrations"
	_ "github.com/sysadminsmedia/homebox/backend/internal/data/migrations/postgres"
)

func TestPostgresMCPBatchCommandsMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeBatchCommands = 20261215000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeBatchCommands))
	require.NoError(t, goose.Up(db, "postgres"))

	ctx := context.Background()
	userID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO users (id, created_at, updated_at, name, email)
		VALUES ($1, now(), now(), 'Batch Owner', 'batch-migration@example.test')`, userID)
	require.NoError(t, err)
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO groups (id, created_at, updated_at, name)
		VALUES ($1, now(), now(), 'batch-migration')`, groupID)
	require.NoError(t, err)
	keyID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO app_keys
		(id, created_at, updated_at, issuer, subject, name, token, user_id)
		VALUES ($1, now(), now(), 'https://identity.example.test', 'subject-batch',
		        'Batch Key', $2, $3)`, keyID, []byte("batch-key-hash"), userID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO mcp_batch_commands
		(id, created_at, updated_at, app_key_id, group_id, command_id, request_hash, status,
		 selection_ids, matched, changed, unchanged, confirmation_required)
		VALUES ($1, now(), now(), $2, $3, $4, 'hash', 'previewed', '[]', 1, 0, 1, false)`,
		uuid.NewString(), keyID, groupID, uuid.NewString())
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `DELETE FROM app_keys WHERE id = $1`, keyID)
	require.NoError(t, err)
	var commands int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM mcp_batch_commands`).Scan(&commands))
	require.Zero(t, commands)

	require.NoError(t, goose.DownTo(db, "postgres", beforeBatchCommands))
	var tables int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name = 'mcp_batch_commands'`).Scan(&tables))
	require.Zero(t, tables, "table mcp_batch_commands must be removed")
}
