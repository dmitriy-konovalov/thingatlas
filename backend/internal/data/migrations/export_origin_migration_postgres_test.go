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

func TestPostgresExportOriginMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeExportOrigin = 20261214000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeExportOrigin))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO groups (id, created_at, updated_at, name)
		VALUES ($1, now(), now(), 'export-origin-migration')`, groupID)
	require.NoError(t, err)
	oldID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes)
		VALUES ($1, now(), now(), $2, 'export', 'pending', 0, 0)`, oldID, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))

	var undefined int
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT count(*) FROM exports WHERE id = $1 AND origin IS NULL`, oldID).Scan(&undefined))
	require.Equal(t, 1, undefined, "an old row must keep an undefined origin")

	newID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes, origin)
		VALUES ($1, now(), now(), $2, 'export', 'completed', 100, 0, 'mcp')`, newID, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.DownTo(db, "postgres", beforeExportOrigin))
	var columns int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'exports' AND column_name = 'origin'`).Scan(&columns))
	require.Zero(t, columns, "column exports.origin must be removed")
}
