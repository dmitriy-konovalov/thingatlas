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

// TestSQLiteCollectionClosureMigration applies the closure migration to an
// existing collection and checks that an open collection keeps null closure
// fields while a closed one can store its notification, deadline, and
// cancellation timestamps.
func TestSQLiteCollectionClosureMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeClosure = 20261205000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeClosure))

	ctx := context.Background()
	const gid = "11111111-1111-1111-1111-111111111111"
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES (?, ?, datetime('now'), datetime('now'))`,
		gid, "closure-migration")
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))

	var requested, notified, deadline, cancelled sql.NullString
	var revision int64
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT closure_requested_at, closure_notified_at, closure_deadline_at, closure_cancelled_at, closure_revision
		FROM groups WHERE id = ?`, gid).Scan(&requested, &notified, &deadline, &cancelled, &revision))
	require.False(t, requested.Valid, "existing collections must not look closed")
	require.False(t, notified.Valid)
	require.False(t, deadline.Valid)
	require.False(t, cancelled.Valid)
	require.Zero(t, revision)

	_, err = db.ExecContext(ctx, `
		UPDATE groups
		SET closure_requested_at = datetime('now'),
		    closure_notified_at = datetime('now'),
		    closure_deadline_at = datetime('now', '+30 days')
		WHERE id = ?`, gid)
	require.NoError(t, err)

	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT closure_notified_at, closure_deadline_at
		FROM groups WHERE id = ?`, gid).Scan(&notified, &deadline))
	require.True(t, notified.Valid)
	require.True(t, deadline.Valid)
}
