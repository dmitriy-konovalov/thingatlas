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

// TestSQLiteGuestAllowanceMigration adds the optional guests_limit column and
// keeps every already recorded snapshot unlimited by leaving the new column
// NULL. A zero allowance is therefore distinguishable from an absent one.
func TestSQLiteGuestAllowanceMigration(t *testing.T) {
	db, err := sql.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("sqlite3")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("sqlite3"))

	const beforeGuestAllowance = 20261212000000
	require.NoError(t, goose.UpTo(db, "sqlite3", beforeGuestAllowance))

	ctx := context.Background()
	snapshotID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO commercial_snapshots
		(id, created_at, updated_at, instance_id, issuer, subject, version, revision,
		 issued_at, expires_at, received_at, canonical_content, owned_status, personal_status,
		 personal_features, collection_slots, items_limit, attachment_bytes_limit)
		VALUES (?, datetime('now'), datetime('now'), ?, 'https://identity.example.test', 'subject-1',
		        1, 1, datetime('now'), datetime('now', '+1 hour'), datetime('now'), '{}', 'enabled', 'enabled',
		        '[]', 1, 100, 1000)`,
		snapshotID, uuid.NewString())
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "sqlite3"))
	require.Equal(t, 1, sqliteColumnCount(t, db, "commercial_snapshots", "guests_limit"))

	var guestsLimit sql.NullInt64
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT guests_limit FROM commercial_snapshots WHERE id = ?`, snapshotID).Scan(&guestsLimit))
	require.False(t, guestsLimit.Valid, "an existing snapshot must stay unlimited")

	require.NoError(t, goose.DownTo(db, "sqlite3", beforeGuestAllowance))
	require.Zero(t, sqliteColumnCount(t, db, "commercial_snapshots", "guests_limit"))
}

// TestPostgresGuestAllowanceMigration mirrors the SQLite guest-allowance check
// on PostgreSQL. It is opt-in through TEST_POSTGRES_URL.
func TestPostgresGuestAllowanceMigration(t *testing.T) {
	db := postgresTestDB(t)

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	const beforeGuestAllowance = 20261212000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeGuestAllowance))

	ctx := context.Background()
	snapshotID := uuid.NewString()
	_, err = db.ExecContext(ctx, `
		INSERT INTO commercial_snapshots
		(id, created_at, updated_at, instance_id, issuer, subject, version, revision,
		 issued_at, expires_at, received_at, canonical_content, owned_status, personal_status,
		 personal_features, collection_slots, items_limit, attachment_bytes_limit)
		VALUES ($1, now(), now(), $2, 'https://identity.example.test', 'subject-1',
		        1, 1, now(), now() + interval '1 hour', now(), '{}', 'enabled', 'enabled',
		        '[]', 1, 100, 1000)`,
		snapshotID, uuid.NewString())
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))
	require.Equal(t, 1, postgresColumnCount(t, db, "commercial_snapshots", "guests_limit"))

	var guestsLimit sql.NullInt64
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT guests_limit FROM commercial_snapshots WHERE id = $1`, snapshotID).Scan(&guestsLimit))
	require.False(t, guestsLimit.Valid, "an existing snapshot must stay unlimited")

	require.NoError(t, goose.DownTo(db, "postgres", beforeGuestAllowance))
	require.Zero(t, postgresColumnCount(t, db, "commercial_snapshots", "guests_limit"))
}
