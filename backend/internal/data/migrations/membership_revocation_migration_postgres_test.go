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
)

// TestPostgresMembershipRevocationMigration mirrors the SQLite migration check
// on PostgreSQL, including the NULL legacy incarnation and the down migration.
func TestPostgresMembershipRevocationMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeMembershipRevocation = 20261206000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeMembershipRevocation))

	ctx := context.Background()
	const legacyGroup = "11111111-1111-1111-1111-111111111111"
	const legacyUser = "22222222-2222-2222-2222-222222222222"
	insertPostgresMember(t, db, legacyGroup, legacyUser, "legacy@example.test")

	require.NoError(t, goose.Up(db, "postgres"))

	var incarnation sql.NullString
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT membership_id FROM user_groups WHERE user_id = $1 AND group_id = $2`,
		legacyUser, legacyGroup).Scan(&incarnation))
	require.False(t, incarnation.Valid, "pre-existing memberships keep a NULL incarnation")

	const newGroup = "33333333-3333-3333-3333-333333333333"
	const newUser = "44444444-4444-4444-4444-444444444444"
	insertPostgresMember(t, db, newGroup, newUser, "new@example.test")
	want := uuid.New()
	_, err = db.ExecContext(ctx, `
		UPDATE user_groups SET membership_id = $1 WHERE user_id = $2 AND group_id = $3`,
		want, newUser, newGroup)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT membership_id FROM user_groups WHERE user_id = $1 AND group_id = $2`,
		newUser, newGroup).Scan(&incarnation))
	require.True(t, incarnation.Valid)
	require.Equal(t, want.String(), incarnation.String)

	require.NoError(t, goose.DownTo(db, "postgres", beforeMembershipRevocation))
	var columns int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'user_groups' AND column_name = 'membership_id'`).Scan(&columns))
	require.Zero(t, columns)
}

func insertPostgresMember(t *testing.T, db *sql.DB, groupID, userID, email string) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())`,
		groupID, "membership-migration")
	require.NoError(t, err)
	_, err = db.Exec(`
		INSERT INTO users (id, created_at, updated_at, name, email)
		VALUES ($1, now(), now(), 'Member', $2)`,
		userID, email)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO user_groups (user_id, group_id) VALUES ($1, $2)`, userID, groupID)
	require.NoError(t, err)
}
