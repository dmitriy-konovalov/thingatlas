package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/sysadminsmedia/homebox/backend/internal/data/migrations"
	_ "github.com/sysadminsmedia/homebox/backend/internal/data/migrations/postgres"
)

// TestPostgresCollectionClosureMigration mirrors the SQLite closure migration
// check on PostgreSQL. It is opt-in through TEST_POSTGRES_URL and uses its own
// disposable database.
func TestPostgresCollectionClosureMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeClosure = 20261205000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeClosure))

	ctx := context.Background()
	const gid = "11111111-1111-1111-1111-111111111111"
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())`,
		gid, "closure-migration")
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))

	var requested, notified, deadline, cancelled sql.NullTime
	var revision int64
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT closure_requested_at, closure_notified_at, closure_deadline_at, closure_cancelled_at, closure_revision
		FROM groups WHERE id = $1`, gid).Scan(&requested, &notified, &deadline, &cancelled, &revision))
	require.False(t, requested.Valid, "existing collections must not look closed")
	require.False(t, notified.Valid)
	require.False(t, deadline.Valid)
	require.False(t, cancelled.Valid)
	require.Zero(t, revision)

	_, err = db.ExecContext(ctx, `
		UPDATE groups
		SET closure_requested_at = now(),
		    closure_notified_at = now(),
		    closure_deadline_at = now() + interval '30 days'
		WHERE id = $1`, gid)
	require.NoError(t, err)

	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT closure_notified_at, closure_deadline_at
		FROM groups WHERE id = $1`, gid).Scan(&notified, &deadline))
	require.True(t, notified.Valid)
	require.True(t, deadline.Valid)

	require.NoError(t, goose.DownTo(db, "postgres", beforeClosure))
}
