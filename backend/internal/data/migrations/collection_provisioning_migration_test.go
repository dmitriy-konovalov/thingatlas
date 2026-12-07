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

const beforeCollectionProvisioning = 20261210000000

func TestSQLiteCollectionProvisioningMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeCollectionProvisioning))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES (?, ?, datetime('now'), datetime('now'))`,
		groupID, "legacy collection")
	require.NoError(t, err)
	invitationID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO group_invitation_tokens
		(id, created_at, updated_at, token, expires_at, uses, group_invitation_tokens)
		VALUES (?, datetime('now'), datetime('now'), ?, datetime('now', '+1 day'), 1, ?)`,
		invitationID, []byte("legacy-token-hash"), groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))

	for _, column := range []string{
		"provisioning_operation_id", "provisioning_issuer", "provisioning_subject",
		"provisioning_prepared_at", "preparation_confirmed_at",
	} {
		require.Equal(t, 1, sqliteColumnCount(t, db, "groups", column), column)
	}
	require.Equal(t, 1, sqliteColumnCount(t, db, "group_invitation_tokens", "purpose"))

	var purpose string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT purpose FROM group_invitation_tokens WHERE id = ?`, invitationID).Scan(&purpose))
	require.Equal(t, "member", purpose, "legacy invitations keep the member purpose")

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeCollectionProvisioning))
	require.Zero(t, sqliteColumnCount(t, db, "groups", "provisioning_issuer"))
	require.Zero(t, sqliteColumnCount(t, db, "group_invitation_tokens", "purpose"))
}

func TestPostgresCollectionProvisioningMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))
	const beforePostgres = 20261210000001
	require.NoError(t, goose.UpTo(db, "postgres", beforePostgres))

	ctx := context.Background()
	groupID := uuid.NewString()
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())`,
		groupID, "legacy collection")
	require.NoError(t, err)
	invitationID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO group_invitation_tokens
		(id, created_at, updated_at, token, expires_at, uses, group_invitation_tokens)
		VALUES ($1, now(), now(), $2, now() + interval '1 day', 1, $3)`,
		invitationID, []byte("legacy-token-hash"), groupID)
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))

	for _, column := range []string{
		"provisioning_operation_id", "provisioning_issuer", "provisioning_subject",
		"provisioning_prepared_at", "preparation_confirmed_at",
	} {
		require.Equal(t, 1, postgresColumnCount(t, db, "groups", column), column)
	}
	require.Equal(t, 1, postgresColumnCount(t, db, "group_invitation_tokens", "purpose"))

	var purpose string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT purpose FROM group_invitation_tokens WHERE id = $1`, invitationID).Scan(&purpose))
	require.Equal(t, "member", purpose, "legacy invitations keep the member purpose")

	require.NoError(t, goose.DownTo(db, "postgres", beforePostgres))
	require.Zero(t, postgresColumnCount(t, db, "groups", "provisioning_issuer"))
	require.Zero(t, postgresColumnCount(t, db, "group_invitation_tokens", "purpose"))
}
