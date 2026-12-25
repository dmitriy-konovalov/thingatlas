package ent

import (
	"context"
	"database/sql"
	"errors"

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

// ExecContext executes a statement through the client's configured driver.
// It is used for internal bookkeeping tables that are intentionally not part of
// the public Ent/OpenAPI model.
func (c *Client) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	var result sql.Result
	if err := c.driver.Exec(ctx, query, args, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// QueryContext executes a query through the client's configured driver.
func (c *Client) QueryContext(ctx context.Context, query string, args ...any) (*entsql.Rows, error) {
	rows := &entsql.Rows{}
	if err := c.driver.Query(ctx, query, args, rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// QueryContext executes a query on the transaction connection.
func (tx *Tx) QueryContext(ctx context.Context, query string, args ...any) (*entsql.Rows, error) {
	drv, ok := tx.config.driver.(*txDriver)
	if !ok {
		return nil, errors.New("ent: not a transaction")
	}
	rows := &entsql.Rows{}
	if err := drv.tx.Query(ctx, query, args, rows); err != nil {
		return nil, err
	}
	return rows, nil
}
