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

// TestSQLiteCommercialSnapshotMigration keeps an existing self-hosted
// collection autonomous while adding the snapshot table and removing the
// pilot's commercial columns.
func TestSQLiteCommercialSnapshotMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeSnapshot = 20261207000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeSnapshot))

	ctx := context.Background()
	const gid = "11111111-1111-1111-1111-111111111111"
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES (?, ?, datetime('now'), datetime('now'))`,
		gid, "self-hosted")
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))

	var hosted bool
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT hosted FROM groups WHERE id = ?`, gid).Scan(&hosted))
	require.False(t, hosted, "existing self-hosted collections must stay autonomous")
	require.Zero(t, sqliteColumnCount(t, db, "groups", "subscription_revision"))
	require.Zero(t, sqliteColumnCount(t, db, "groups", "owner_confirmed_at"))
	require.Zero(t, sqliteColumnCount(t, db, "groups", "provision_operation"))
	require.Equal(t, 1, sqliteColumnCount(t, db, "commercial_snapshots", "revision"))
}

func sqliteColumnCount(t *testing.T, db *sql.DB, table, column string) int {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&count))
	return count
}

// TestPostgresCommercialSnapshotMigration mirrors the SQLite check on
// PostgreSQL. It is opt-in through TEST_POSTGRES_URL and uses its own
// disposable database.
func TestPostgresCommercialSnapshotMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeSnapshot = 20261207000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeSnapshot))

	ctx := context.Background()
	const gid = "11111111-1111-1111-1111-111111111111"
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())`,
		gid, "self-hosted")
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))

	var hosted bool
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT hosted FROM groups WHERE id = $1`, gid).Scan(&hosted))
	require.False(t, hosted, "existing self-hosted collections must stay autonomous")
	require.Zero(t, postgresColumnCount(t, db, "groups", "subscription_revision"))
	require.Zero(t, postgresColumnCount(t, db, "groups", "owner_confirmed_at"))
	require.Zero(t, postgresColumnCount(t, db, "groups", "provision_operation"))
	require.Equal(t, 1, postgresColumnCount(t, db, "commercial_snapshots", "revision"))
}

func postgresColumnCount(t *testing.T, db *sql.DB, table, column string) int {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRowContext(context.Background(), `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2`,
		table, column).Scan(&count))
	return count
}
