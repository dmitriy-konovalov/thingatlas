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

const beforeAddressedInvitations = 20261209000000

func TestSQLiteAddressedInvitationMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeAddressedInvitations))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES (?, ?, datetime('now'), datetime('now'))`,
		groupID, "legacy invitation")
	require.NoError(t, err)
	invitationID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO group_invitation_tokens
		(id, created_at, updated_at, token, expires_at, uses, group_invitation_tokens)
		VALUES (?, datetime('now'), datetime('now'), ?, datetime('now', '+1 day'), 1, ?)`,
		invitationID, []byte("legacy-token-hash"), groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))

	var role string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT role FROM group_invitation_tokens WHERE id = ?`, invitationID).Scan(&role))
	require.Equal(t, "user", role, "legacy invitations keep the member role")
	for _, column := range []string{"recipient_issuer", "recipient_subject", "recipient_email", "revoked_at"} {
		require.Equal(t, 1, sqliteColumnCount(t, db, "group_invitation_tokens", column), column)
	}
	for _, table := range []string{"hosted_invitation_continuations", "hosted_invitation_bindings"} {
		var tables int
		require.NoError(t, db.QueryRowContext(ctx,
			`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&tables))
		require.Equal(t, 1, tables, table)
	}

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeAddressedInvitations))
	require.Zero(t, sqliteColumnCount(t, db, "group_invitation_tokens", "recipient_email"))
}

// TestPostgresAddressedInvitationMigration mirrors the SQLite check. It is
// opt-in through TEST_POSTGRES_URL.
func TestPostgresAddressedInvitationMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))
	const beforePostgres = 20261209000001
	require.NoError(t, goose.UpTo(db, "postgres", beforePostgres))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())`,
		groupID, "legacy invitation")
	require.NoError(t, err)
	invitationID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO group_invitation_tokens
		(id, created_at, updated_at, token, expires_at, uses, group_invitation_tokens)
		VALUES ($1, now(), now(), $2, now() + interval '1 day', 1, $3)`,
		invitationID, []byte("legacy-token-hash"), groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))

	var role string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT role FROM group_invitation_tokens WHERE id = $1`, invitationID).Scan(&role))
	require.Equal(t, "user", role)
	for _, column := range []string{"recipient_issuer", "recipient_subject", "recipient_email", "revoked_at"} {
		require.Equal(t, 1, postgresColumnCount(t, db, "group_invitation_tokens", column), column)
	}
	for _, table := range []string{"hosted_invitation_continuations", "hosted_invitation_bindings"} {
		var tables int
		require.NoError(t, db.QueryRowContext(ctx, `
			SELECT count(*) FROM information_schema.tables
			WHERE table_schema = current_schema() AND table_name = $1`, table).Scan(&tables))
		require.Equal(t, 1, tables, table)
	}

	require.NoError(t, goose.DownTo(db, "postgres", beforePostgres))
	require.Zero(t, postgresColumnCount(t, db, "group_invitation_tokens", "recipient_email"))
}
