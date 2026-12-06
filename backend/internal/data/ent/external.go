package ent

import (
	"context"
	"database/sql"

	entsql "entgo.io/ent/dialect/sql"
)

// Sql exposes the underlying database connection in the ent client
// so that we can use it to perform custom queries.
func (c *Client) Sql() *sql.DB {
	return c.driver.(*entsql.Driver).DB()
}

// Dialect returns the dialect name of the underlying database driver
// (dialect.SQLite or dialect.Postgres).
func (c *Client) Dialect() string {
	return c.driver.Dialect()
}

// ExecContext executes a statement on the transaction. It is used for
// statements such as row locks that the generated builders cannot express
// without changing unrelated columns.
func (tx *Tx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	var result sql.Result
	if err := tx.config.driver.(*txDriver).tx.Exec(ctx, query, args, &result); err != nil {
		return nil, err
	}
	return result, nil
}
