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

// TestPostgresHostedSessionMigration mirrors the SQLite hosted-session check
// on PostgreSQL, including the rollback.
func TestPostgresHostedSessionMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeHostedSessions = 20261208000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeHostedSessions))
	require.NoError(t, goose.Up(db, "postgres"))

	ctx := context.Background()
	userID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO users (id, created_at, updated_at, name, email)
		VALUES ($1, now(), now(), 'Session', 'session@example.test')`, userID)
	require.NoError(t, err)

	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO groups (id, created_at, updated_at, name)
		VALUES ($1, now(), now(), 'hosted-session-migration')`, groupID)
	require.NoError(t, err)

	sessionID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO hosted_sessions
		(id, created_at, updated_at, user_id, issuer, subject, sid, access_token, id_token, refresh_token,
		 access_expires_at, lease_until, lease_checked_at)
		VALUES ($1, now(), now(), $2, 'https://identity.example.test', 'subject-1', 'sid-1',
		        'access', 'id', 'refresh', now() + interval '5 minutes', now(), now())`,
		sessionID, userID)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO auth_tokens (id, created_at, updated_at, token, expires_at, session_id, user_auth_tokens)
		VALUES ($1, now(), now(), $2, now() + interval '1 hour', $3, $4)`,
		uuid.NewString(), []byte("token-hash"), sessionID, userID)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO hosted_logout_receipts (id, created_at, updated_at, issuer, jti)
		VALUES ($1, now(), now(), 'https://identity.example.test', 'jti-1')`, uuid.NewString())
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes, session_id)
		VALUES ($1, now(), now(), $2, 'export', 'pending', 0, 0, $3)`,
		uuid.NewString(), groupID, sessionID)
	require.NoError(t, err)

	require.NoError(t, goose.DownTo(db, "postgres", beforeHostedSessions))
	for _, table := range []string{"hosted_sessions", "hosted_logout_receipts"} {
		var tables int
		require.NoError(t, db.QueryRowContext(ctx, `
			SELECT count(*) FROM information_schema.tables
			WHERE table_schema = 'public' AND table_name = $1`, table).Scan(&tables))
		require.Zero(t, tables, "table %s must be removed", table)
	}
	for _, check := range []struct{ table, column string }{
		{"auth_tokens", "session_id"},
		{"exports", "session_id"},
	} {
		var columns int
		require.NoError(t, db.QueryRowContext(ctx, `
			SELECT count(*) FROM information_schema.columns
			WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`,
			check.table, check.column).Scan(&columns))
		require.Zero(t, columns, "column %s.%s must be removed", check.table, check.column)
	}
}
