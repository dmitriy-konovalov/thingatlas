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
	beforeSQLiteHostedMaintenanceReminders   = 20261216000000
	beforePostgresHostedMaintenanceReminders = 20261216000001
)

func TestSQLiteHostedMaintenanceReminderMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeSQLiteHostedMaintenanceReminders))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES (?, ?, datetime('now'), datetime('now'))`,
		groupID, "existing collection")
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))
	require.Equal(t, 1, sqliteColumnCount(t, db, "groups", "maintenance_reminders_enabled"))

	var enabled bool
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT maintenance_reminders_enabled FROM groups WHERE id = ?`, groupID).Scan(&enabled))
	require.False(t, enabled, "existing collections must keep maintenance reminders disabled")

	var tables int
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='hosted_maintenance_reminders'`).Scan(&tables))
	require.Equal(t, 1, tables)

	rowID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO hosted_maintenance_reminders
		(id, created_at, updated_at, group_id, local_date, status, attempts)
		VALUES (?, datetime('now'), datetime('now'), ?, '2026-12-20', 'sending', 1)`,
		rowID, groupID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO hosted_maintenance_reminders
		(id, created_at, updated_at, group_id, local_date, status, attempts)
		VALUES (?, datetime('now'), datetime('now'), ?, '2026-12-20', 'sending', 1)`,
		uuid.NewString(), groupID)
	require.Error(t, err, "one collection and local day must allow one reminder row")

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeSQLiteHostedMaintenanceReminders))
	require.Zero(t, sqliteColumnCount(t, db, "groups", "maintenance_reminders_enabled"))
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='hosted_maintenance_reminders'`).Scan(&tables))
	require.Zero(t, tables)
}

func TestPostgresHostedMaintenanceReminderMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))
	require.NoError(t, goose.UpTo(db, "postgres", beforePostgresHostedMaintenanceReminders))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())`,
		groupID, "existing collection")
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))
	require.Equal(t, 1, postgresColumnCount(t, db, "groups", "maintenance_reminders_enabled"))

	var enabled bool
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT maintenance_reminders_enabled FROM groups WHERE id = $1`, groupID).Scan(&enabled))
	require.False(t, enabled, "existing collections must keep maintenance reminders disabled")

	var tables int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_name = 'hosted_maintenance_reminders'`).Scan(&tables))
	require.Equal(t, 1, tables)

	rowID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO hosted_maintenance_reminders
		(id, created_at, updated_at, group_id, local_date, status, attempts)
		VALUES ($1, now(), now(), $2, '2026-12-20', 'sending', 1)`,
		rowID, groupID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO hosted_maintenance_reminders
		(id, created_at, updated_at, group_id, local_date, status, attempts)
		VALUES ($1, now(), now(), $2, '2026-12-20', 'sending', 1)`,
		uuid.NewString(), groupID)
	require.Error(t, err, "one collection and local day must allow one reminder row")

	require.NoError(t, goose.DownTo(db, "postgres", beforePostgresHostedMaintenanceReminders))
	require.Zero(t, postgresColumnCount(t, db, "groups", "maintenance_reminders_enabled"))
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_name = 'hosted_maintenance_reminders'`).Scan(&tables))
	require.Zero(t, tables)
}
