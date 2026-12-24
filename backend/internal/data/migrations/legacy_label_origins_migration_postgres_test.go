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

// TestPostgresLegacyLabelOriginsMigration mirrors the SQLite migration test on
// PostgreSQL.
func TestPostgresLegacyLabelOriginsMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeLegacyLabelOrigins = 20261220000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeLegacyLabelOrigins))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO groups (id, created_at, updated_at, name)
		VALUES ($1, now(), now(), 'legacy-label-origins-migration')`, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))

	var raw string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT legacy_label_origins::text FROM groups WHERE id = $1`, groupID).Scan(&raw))
	require.JSONEq(t, `[]`, raw, "an existing collection must default to an empty origin list")

	var dataType string
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT data_type FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'groups' AND column_name = 'legacy_label_origins'`).Scan(&dataType))
	require.Equal(t, "jsonb", dataType, "PostgreSQL needs jsonb so DISTINCT on groups supports the column")

	// Ent eager queries select DISTINCT groups rows; the plain json type has
	// no equality operator and would fail these queries.
	var distinctCount int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM (
			SELECT DISTINCT id, legacy_label_origins FROM groups
		) AS distinct_groups`).Scan(&distinctCount))
	require.Equal(t, 1, distinctCount)

	const origins = `["https://homebox.example.com","http://localhost:7745"]`
	_, err = db.ExecContext(ctx,
		`UPDATE groups SET legacy_label_origins = $1::jsonb WHERE id = $2`, origins, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT legacy_label_origins::text FROM groups WHERE id = $1`, groupID).Scan(&raw))
	require.JSONEq(t, origins, raw)

	require.NoError(t, goose.DownTo(db, "postgres", beforeLegacyLabelOrigins))
	var columns int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'groups' AND column_name = 'legacy_label_origins'`).Scan(&columns))
	require.Zero(t, columns, "column groups.legacy_label_origins must be removed")
}
