package migrations_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/sysadminsmedia/homebox/backend/internal/data/migrations"
	_ "github.com/sysadminsmedia/homebox/backend/internal/data/migrations/postgres"
)

// TestPostgresAttachmentQuotaMigration mirrors the SQLite migration test on
// PostgreSQL. It is opt-in because unit tests normally run without a database
// server; point TEST_POSTGRES_URL at a disposable database. The test drops and
// recreates the public schema.
func TestPostgresAttachmentQuotaMigration(t *testing.T) {
	url := os.Getenv("TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping PostgreSQL migration check")
	}

	db, err := sql.Open("pgx", url)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	files, err := migrations.Migrations("postgres")
	require.NoError(t, err)
	goose.SetBaseFS(files)
	require.NoError(t, goose.SetDialect("postgres"))

	_, err = db.Exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public;`)
	require.NoError(t, err)

	const beforeAttachmentQuota = 20261204000001
	require.NoError(t, goose.UpTo(db, "postgres", beforeAttachmentQuota))

	ctx := context.Background()
	const gid = "11111111-1111-1111-1111-111111111111"
	const aid = "22222222-2222-2222-2222-222222222222"
	_, err = db.ExecContext(ctx,
		`INSERT INTO groups (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())`,
		gid, "migration-test")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO attachments (id, created_at, updated_at, type, "primary", title, path, mime_type)
		VALUES ($1, now(), now(), 'attachment', false, 'old.txt', $2, 'text/plain')`,
		aid, gid+"/documents/old")
	require.NoError(t, err)

	require.NoError(t, goose.Up(db, "postgres"))

	var sizeBytes int64
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT size_bytes FROM attachments WHERE id = $1`, aid).Scan(&sizeBytes))
	require.Zero(t, sizeBytes, "pre-existing attachments must keep an unknown zero size")

	var attachmentBytes int64
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT attachment_bytes FROM groups WHERE id = $1`, gid).Scan(&attachmentBytes))
	require.Zero(t, attachmentBytes, "pre-existing collections start with no accounted usage")

	_, err = db.ExecContext(ctx, `UPDATE attachments SET size_bytes = 123 WHERE id = $1`, aid)
	require.NoError(t, err)

	require.NoError(t, goose.Down(db, "postgres"))
}
