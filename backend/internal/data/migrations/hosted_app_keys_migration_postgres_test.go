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

func TestPostgresHostedAppKeyMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeAppKeys = 20261213000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeAppKeys))
	require.NoError(t, goose.Up(db, "postgres"))

	ctx := context.Background()
	userID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO users (id, created_at, updated_at, name, email)
		VALUES ($1, now(), now(), 'Key Owner', 'app-key@example.test')`, userID)
	require.NoError(t, err)

	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO groups (id, created_at, updated_at, name)
		VALUES ($1, now(), now(), 'app-key-migration')`, groupID)
	require.NoError(t, err)

	keyID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO app_keys
		(id, created_at, updated_at, issuer, subject, name, token, expires_at, last_used_at, user_id)
		VALUES ($1, now(), now(), 'https://identity.example.test', 'subject-1',
		        'Automation', $2, now() + interval '30 days', NULL, $3)`,
		keyID, []byte("app-key-hash"), userID)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO app_key_collections (id, created_at, updated_at, access, app_key_id, group_id)
		VALUES ($1, now(), now(), 'read', $2, $3)`,
		uuid.NewString(), keyID, groupID)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes, app_key_id)
		VALUES ($1, now(), now(), $2, 'export', 'pending', 0, 0, $3)`,
		uuid.NewString(), groupID, keyID)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `DELETE FROM app_keys WHERE id = $1`, keyID)
	require.NoError(t, err)
	var collections int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM app_key_collections`).Scan(&collections))
	require.Zero(t, collections)

	require.NoError(t, goose.DownTo(db, "postgres", beforeAppKeys))
	for _, table := range []string{"app_keys", "app_key_collections"} {
		var tables int
		require.NoError(t, db.QueryRowContext(ctx, `
			SELECT count(*) FROM information_schema.tables
			WHERE table_schema = 'public' AND table_name = $1`, table).Scan(&tables))
		require.Zero(t, tables, "table %s must be removed", table)
	}
	var columns int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'exports' AND column_name = 'app_key_id'`,
	).Scan(&columns))
	require.Zero(t, columns, "column exports.app_key_id must be removed")
}
