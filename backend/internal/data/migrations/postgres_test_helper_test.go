package migrations_test

import (
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
)

// postgresTestDB gives each migration test its own database. The tests apply
// and drop real schema, so sharing TEST_POSTGRES_URL between packages would let
// their schema changes race. The caller's cleanup closes and removes it.
func postgresTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping PostgreSQL migration check")
	}
	cfg, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	root := stdlib.OpenDB(*cfg)
	name := "thingatlas_migrations_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	identifier := pgx.Identifier{name}.Sanitize()
	_, err = root.ExecContext(t.Context(), "CREATE DATABASE "+identifier)
	require.NoError(t, err)
	cfg.Database = name
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() {
		_ = db.Close()
		_, _ = root.Exec("DROP DATABASE " + identifier + " WITH (FORCE)")
		_ = root.Close()
	})
	return db
}
