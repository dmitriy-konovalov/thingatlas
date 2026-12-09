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

const beforeCollectionDeletion = 20261211000000

func TestSQLiteCollectionDeletionMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeCollectionDeletion))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES (?, ?, datetime('now'), datetime('now'))`,
		groupID, "legacy collection")
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))
	require.Equal(t, 1, sqliteColumnCount(t, db, "groups", "deletion_confirmed_at"))
	require.Equal(t, 1, sqliteColumnCount(t, db, "collection_deletions", "operation_id"))
	require.Equal(t, 1, sqliteColumnCount(t, db, "account_deletions", "issuer"))

	var name string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT name FROM groups WHERE id = ?`, groupID).Scan(&name))
	require.Equal(t, "legacy collection", name)

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeCollectionDeletion))
	require.Zero(t, sqliteColumnCount(t, db, "groups", "deletion_confirmed_at"))
}

func TestPostgresCollectionDeletionMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))
	const beforePostgres = 20261211000001
	require.NoError(t, goose.UpTo(db, "postgres", beforePostgres))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())`,
		groupID, "legacy collection")
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))
	require.Equal(t, 1, postgresColumnCount(t, db, "groups", "deletion_confirmed_at"))
	require.Equal(t, 1, postgresColumnCount(t, db, "collection_deletions", "operation_id"))
	require.Equal(t, 1, postgresColumnCount(t, db, "account_deletions", "issuer"))

	var name string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT name FROM groups WHERE id = $1`, groupID).Scan(&name))
	require.Equal(t, "legacy collection", name)

	require.NoError(t, goose.DownTo(db, "postgres", beforePostgres))
	require.Zero(t, postgresColumnCount(t, db, "groups", "deletion_confirmed_at"))
}
