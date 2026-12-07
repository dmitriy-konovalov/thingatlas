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

// TestSQLiteHostedSessionMigration creates the hosted session tables and the
// token, receipt and export bindings, and removes them again on rollback.
func TestSQLiteHostedSessionMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeHostedSessions = 20261208000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeHostedSessions))
	require.NoError(t, goose.Up(db, "sqlite3"))

	ctx := context.Background()
	userID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO users (id, created_at, updated_at, name, email)
		VALUES (?, datetime('now'), datetime('now'), 'Session', 'session@example.test')`, userID)
	require.NoError(t, err)

	groupID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO groups (id, created_at, updated_at, name)
		VALUES (?, datetime('now'), datetime('now'), 'hosted-session-migration')`, groupID)
	require.NoError(t, err)

	sessionID := uuid.NewString()
	_, err = db.Exec(`
		INSERT INTO hosted_sessions
		(id, created_at, updated_at, user_id, issuer, subject, sid, access_token, id_token, refresh_token,
		 access_expires_at, lease_until, lease_checked_at)
		VALUES (?, datetime('now'), datetime('now'), ?, 'https://identity.example.test', 'subject-1', 'sid-1',
		        'access', 'id', 'refresh', datetime('now', '+5 minutes'), datetime('now'), datetime('now'))`,
		sessionID, userID)
	require.NoError(t, err)

	_, err = db.Exec(`
		INSERT INTO auth_tokens (id, created_at, updated_at, token, expires_at, session_id, user_auth_tokens)
		VALUES (?, datetime('now'), datetime('now'), ?, datetime('now', '+1 hour'), ?, ?)`,
		uuid.NewString(), []byte("token-hash"), sessionID, userID)
	require.NoError(t, err)

	_, err = db.Exec(`
		INSERT INTO hosted_logout_receipts (id, created_at, updated_at, issuer, jti)
		VALUES (?, datetime('now'), datetime('now'), 'https://identity.example.test', 'jti-1')`,
		uuid.NewString())
	require.NoError(t, err)

	_, err = db.Exec(`
		INSERT INTO exports (id, created_at, updated_at, group_id, kind, status, progress, size_bytes, session_id)
		VALUES (?, datetime('now'), datetime('now'), ?, 'export', 'pending', 0, 0, ?)`,
		uuid.NewString(), groupID, sessionID)
	require.NoError(t, err)

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeHostedSessions))
	for table, column := range map[string]string{
		"hosted_sessions":        "",
		"hosted_logout_receipts": "",
		"auth_tokens":            "session_id",
		"exports":                "session_id",
	} {
		if column == "" {
			var tables int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&tables))
			require.Zero(t, tables, "table %s must be removed", table)
			continue
		}
		var columns int
		require.NoError(t, db.QueryRowContext(ctx, `
			SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&columns))
		require.Zero(t, columns, "column %s.%s must be removed", table, column)
	}
}
