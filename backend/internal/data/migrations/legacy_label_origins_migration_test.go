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

// TestSQLiteLegacyLabelOriginsMigration verifies existing collections receive
// an empty JSON array, values can be stored and the column is removed on
// rollback.
func TestSQLiteLegacyLabelOriginsMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeLegacyLabelOrigins = 20261220000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeLegacyLabelOrigins))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO groups (id, created_at, updated_at, name)
		VALUES (?, datetime('now'), datetime('now'), 'legacy-label-origins-migration')`, groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))

	var raw string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT legacy_label_origins FROM groups WHERE id = ?`, groupID).Scan(&raw))
	require.JSONEq(t, `[]`, raw, "an existing collection must default to an empty origin list")

	const origins = `["https://homebox.example.com","http://localhost:7745"]`
	_, err = db.ExecContext(ctx,
		`UPDATE groups SET legacy_label_origins = ? WHERE id = ?`, origins, groupID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT legacy_label_origins FROM groups WHERE id = ?`, groupID).Scan(&raw))
	require.JSONEq(t, origins, raw)

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeLegacyLabelOrigins))
	var columns int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM pragma_table_info('groups') WHERE name = 'legacy_label_origins'`).Scan(&columns))
	require.Zero(t, columns, "column groups.legacy_label_origins must be removed")
}
