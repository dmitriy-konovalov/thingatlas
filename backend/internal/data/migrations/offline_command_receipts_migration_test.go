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

func TestSQLiteOfflineCommandReceiptsMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeReceipts = 20261225000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeReceipts))
	groupID := uuid.NewString()
	_, err = db.Exec(`INSERT INTO groups (id, created_at, updated_at, name) VALUES (?, datetime('now'), datetime('now'), 'receipts')`, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))
	receiptID := uuid.NewString()
	_, err = db.Exec(`INSERT INTO offline_command_receipts (
		id, created_at, updated_at, group_id, principal_id, command_id, content_hash,
		command_type, instance_epoch, membership_id, status, accepted_at,
		replay_window_ends_at, state_revision, result_body
	) VALUES (?, datetime('now'), datetime('now'), ?, ?, ?, 'hash', 'entity.update', 'epoch', 'member', 'applied', datetime('now'), datetime('now'), 1, '{}')`,
		receiptID, groupID, uuid.NewString(), uuid.NewString())
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM offline_command_receipts WHERE id = ?`, receiptID).Scan(&count))
	require.Equal(t, 1, count)

	_, err = db.Exec(`DELETE FROM groups WHERE id = ?`, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM offline_command_receipts WHERE id = ?`, receiptID).Scan(&count))
	require.Zero(t, count, "receipts cascade with their collection")

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeReceipts))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'offline_command_receipts'`).Scan(&count))
	require.Zero(t, count)
}

func TestPostgresOfflineCommandReceiptsMigration(t *testing.T) {
	db := postgresTestDB(t)
	ctx := context.Background()

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeReceipts = 20261225000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeReceipts))
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `INSERT INTO groups (id, created_at, updated_at, name) VALUES ($1, now(), now(), 'receipts')`, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))
	receiptID := uuid.NewString()
	_, err = db.ExecContext(ctx, `INSERT INTO offline_command_receipts (
		id, created_at, updated_at, group_id, principal_id, command_id, content_hash,
		command_type, instance_epoch, membership_id, status, accepted_at,
		replay_window_ends_at, state_revision, result_body
	) VALUES ($1, now(), now(), $2, $3, $4, 'hash', 'entity.update', 'epoch', 'member', 'applied', now(), now(), 1, '{}')`,
		receiptID, groupID, uuid.NewString(), uuid.NewString())
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM offline_command_receipts WHERE id = $1`, receiptID).Scan(&count))
	require.Equal(t, 1, count)

	_, err = db.ExecContext(ctx, `DELETE FROM groups WHERE id = $1`, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM offline_command_receipts WHERE id = $1`, receiptID).Scan(&count))
	require.Zero(t, count, "receipts cascade with their collection")

	require.NoError(t, goose.DownTo(db, "postgres", beforeReceipts))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public' AND table_name = 'offline_command_receipts'`).Scan(&count))
	require.Zero(t, count)
}
