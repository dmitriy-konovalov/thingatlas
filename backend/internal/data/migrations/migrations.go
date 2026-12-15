// Package migrations
package migrations

import (
	"embed"
	"fmt"

	"github.com/pressly/goose/v3"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

type safeGooseLogger struct{}

func (safeGooseLogger) Printf(string, ...any) {
	log.Info().Str("event", oplog.EventDatabaseMigration).Str("code", "progress").Msg("database migration progress")
}

func (safeGooseLogger) Fatalf(string, ...any) {
	log.Error().Str("event", oplog.EventDatabaseMigration).Str("code", "migration_failed").Msg("database migration failed")
}

// ConfigureGooseLogger routes goose output through the structured logger so
// migration progress cannot bypass the JSON stream with stdlib log lines.
func ConfigureGooseLogger() {
	goose.SetLogger(safeGooseLogger{})
}

//go:embed all:postgres
var postgresFiles embed.FS

//go:embed all:sqlite3
var sqliteFiles embed.FS

// Migrations returns the embedded file system containing the SQL migration files
// for the specified SQL dialect. It uses the "embed" package to include the
// migration files in the binary at build time. The function takes a string
// parameter "dialect" which specifies the SQL dialect to use. It returns an
// embedded file system containing the migration files for the specified dialect.
func Migrations(dialect string) (embed.FS, error) {
	switch dialect {
	case config.DriverPostgres:
		return postgresFiles, nil
	case config.DriverSqlite3:
		return sqliteFiles, nil
	default:
		log.Error().Str("event", oplog.EventDatabaseMigration).Str("dialect", dialect).Msg("unknown sql dialect")
		return embed.FS{}, fmt.Errorf("unknown sql dialect: %s", dialect)
	}
	// This should never get hit, but just in case
}
