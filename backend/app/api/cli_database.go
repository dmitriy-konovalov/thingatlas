package main

import (
	"database/sql"
	"fmt"
	"strings"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/pressly/goose/v3"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/migrations"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

// openConfiguredDatabase opens the configured working database through the
// same migration path the server uses and returns the Ent client. The caller
// owns Close().
func openConfiguredDatabase(cfg *config.Config) (*ent.Client, string, error) {
	databaseURL, err := setupDatabaseURL(cfg)
	if err != nil {
		return nil, "", fmt.Errorf("setup database url: %w", err)
	}

	driver := strings.ToLower(cfg.Database.Driver)
	var driverName, dialectName string
	switch driver {
	case config.DriverPostgres:
		driverName = "pgx"
		dialectName = dialect.Postgres
	case config.DriverSqlite3, "sqlite":
		driverName = "sqlite3"
		dialectName = dialect.SQLite
	default:
		return nil, "", fmt.Errorf("unsupported driver: %s", driver)
	}

	db, err := sql.Open(driverName, databaseURL)
	if err != nil {
		return nil, "", fmt.Errorf("open db: %w", err)
	}
	drv := entsql.OpenDB(dialectName, db)
	c := ent.NewClient(ent.Driver(drv))
	closeOnError := func() { _ = c.Close() }

	migrationsFs, err := migrations.Migrations(driver)
	if err != nil {
		closeOnError()
		return nil, "", fmt.Errorf("load migrations: %w", err)
	}
	migrations.ConfigureGooseLogger()
	goose.SetBaseFS(migrationsFs)
	if err := goose.SetDialect(driver); err != nil {
		closeOnError()
		return nil, "", fmt.Errorf("set dialect: %w", err)
	}
	if err := goose.Up(c.Sql(), driver); err != nil {
		closeOnError()
		return nil, "", fmt.Errorf("apply migrations: %w", err)
	}
	return c, driver, nil
}
