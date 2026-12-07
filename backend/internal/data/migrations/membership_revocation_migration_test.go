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

// TestSQLiteMembershipRevocationMigration keeps an existing membership NULL and
// stores an explicit incarnation for a membership created after the migration.
func TestSQLiteMembershipRevocationMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeMembershipRevocation = 20261206000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeMembershipRevocation))

	ctx := context.Background()
	const legacyGroup = "11111111-1111-1111-1111-111111111111"
	const legacyUser = "22222222-2222-2222-2222-222222222222"
	insertSQLiteMember(t, db, legacyGroup, legacyUser, "legacy@example.test")

	require.NoError(t, goose.Up(db, "sqlite3"))

	var incarnation sql.NullString
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT membership_id FROM user_groups WHERE user_id = ? AND group_id = ?`,
		legacyUser, legacyGroup).Scan(&incarnation))
	require.False(t, incarnation.Valid, "pre-existing memberships keep a NULL incarnation")

	const newGroup = "33333333-3333-3333-3333-333333333333"
	const newUser = "44444444-4444-4444-4444-444444444444"
	insertSQLiteMember(t, db, newGroup, newUser, "new@example.test")
	want := uuid.New()
	_, err = db.ExecContext(ctx, `
		UPDATE user_groups SET membership_id = ? WHERE user_id = ? AND group_id = ?`,
		want.String(), newUser, newGroup)
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT membership_id FROM user_groups WHERE user_id = ? AND group_id = ?`,
		newUser, newGroup).Scan(&incarnation))
	require.True(t, incarnation.Valid)
	require.Equal(t, want.String(), incarnation.String)

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeMembershipRevocation))
	var columns int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT count(*) FROM pragma_table_info('user_groups') WHERE name = 'membership_id'`).Scan(&columns))
	require.Zero(t, columns)
}

func insertSQLiteMember(t *testing.T, db *sql.DB, groupID, userID, email string) {
	t.Helper()
	_, err := db.Exec(
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES (?, ?, datetime('now'), datetime('now'))`,
		groupID, "membership-migration")
	require.NoError(t, err)
	_, err = db.Exec(`
		INSERT INTO users (id, created_at, updated_at, name, email)
		VALUES (?, datetime('now'), datetime('now'), 'Member', ?)`,
		userID, email)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO user_groups (user_id, group_id) VALUES (?, ?)`, userID, groupID)
	require.NoError(t, err)
}
