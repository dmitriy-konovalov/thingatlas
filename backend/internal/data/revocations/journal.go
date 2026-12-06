// Package revocations stores hosted membership revocations outside the working database.
package revocations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

var (
	ErrFenced        = errors.New("revocation journal writer generation is no longer current")
	ErrConflict      = errors.New("revocation operation ID already identifies different content")
	ErrSchemaVersion = errors.New("revocation journal schema version is not supported")
)

const (
	// journalSchemaVersion is the only layout this binary understands. A layout
	// change must add an idempotent upgrade in Claim before the version check
	// and bump this value; see ADR 0008.
	journalSchemaVersion = 1
	claimLockNamespace   = 784568
	claimLockKey         = 1
	sequenceLockKey      = 2
)

type Request struct {
	ID, Collection, Actor, Member uuid.UUID
}

type Operation struct {
	Request
	Position, Generation int64
	Membership           uuid.UUID
}

// Journal owns one configured writer generation in an independent PostgreSQL database.
type Journal struct {
	db         *sql.DB
	generation int64
}

// Claim registers a strictly newer generation. A restart or switchover requires
// a new generation; an old process cannot reclaim its generation by restarting.
func Claim(ctx context.Context, db *sql.DB, generation int64) (*Journal, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `SET LOCAL synchronous_commit = on`); err != nil {
		return nil, err
	}
	// Serialize the bootstrap as well as concurrent claims.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, claimLockNamespace, claimLockKey); err != nil {
		return nil, err
	}
	var workingDB bool
	if err := tx.QueryRowContext(ctx, `SELECT to_regclass('public.user_groups') IS NOT NULL OR to_regclass('user_groups') IS NOT NULL`).Scan(&workingDB); err != nil {
		return nil, err
	}
	if workingDB {
		return nil, errors.New("revocation journal must use a separate PostgreSQL database")
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS membership_revocation_schema (
		singleton boolean PRIMARY KEY CHECK (singleton), version integer NOT NULL CHECK (version > 0)
	)`); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO membership_revocation_schema (singleton, version) VALUES (true, $1) ON CONFLICT DO NOTHING`, journalSchemaVersion); err != nil {
		return nil, err
	}
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT version FROM membership_revocation_schema WHERE singleton`).Scan(&version); err != nil {
		return nil, err
	}
	if version != journalSchemaVersion {
		return nil, fmt.Errorf("%w: %d", ErrSchemaVersion, version)
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS membership_revocation_writer (
		singleton boolean PRIMARY KEY CHECK (singleton), generation bigint NOT NULL CHECK (generation >= 0)
	)`); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO membership_revocation_writer (singleton, generation) VALUES (true, 0) ON CONFLICT DO NOTHING`); err != nil {
		return nil, err
	}
	// Acquire the exclusive writer fence before DDL that could lock the
	// operations table. Record and Apply always take the fence first, too.
	result, err := tx.ExecContext(ctx, `UPDATE membership_revocation_writer SET generation = $1 WHERE singleton AND generation < $1`, generation)
	if err != nil {
		return nil, err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return nil, errors.Join(ErrFenced, err)
	}
	for _, statement := range operationSchema {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Journal{db: db, generation: generation}, nil
}

var operationSchema = []string{
	`CREATE TABLE IF NOT EXISTS membership_revocations (
		position bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		generation bigint NOT NULL CHECK (generation > 0),
		operation_id uuid UNIQUE NOT NULL,
		collection_id uuid NOT NULL,
		actor_id uuid NOT NULL,
		member_id uuid NOT NULL,
		membership_id uuid NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS membership_revocations_collection_position ON membership_revocations (collection_id, position)`,
}

// transaction holds the generation fence for the caller's whole operation.
// Distinct collections can hold the fence concurrently.
func (j *Journal) transaction(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := j.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var generation int64
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '8s'`); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, `SELECT generation FROM membership_revocation_writer WHERE singleton FOR SHARE`).Scan(&generation); err != nil {
		return err
	}
	if generation != j.generation {
		return ErrFenced
	}
	return fn(tx)
}

func lockCollection(ctx context.Context, tx *sql.Tx, collection uuid.UUID, exclusive bool) error {
	lock := `SELECT pg_advisory_xact_lock_shared(hashtextextended($1, 0))`
	if exclusive {
		lock = `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`
	}
	_, err := tx.ExecContext(ctx, lock, collection.String())
	return err
}

const operationColumns = `operation_id, collection_id, actor_id, member_id, membership_id, position, generation`

type scanner interface{ Scan(...any) error }

func scanOperation(row scanner) (Operation, error) {
	var op Operation
	err := row.Scan(&op.ID, &op.Collection, &op.Actor, &op.Member, &op.Membership, &op.Position, &op.Generation)
	return op, err
}

// Record resolves retries by operation ID before consulting the working
// membership. An uncertain commit can be resolved by calling Record again with
// the original request. Sequence allocation is serialized to keep positions
// ordered by durable commit, including across collections.
func (j *Journal) Record(ctx context.Context, request Request, membership func() (uuid.UUID, error)) (Operation, bool, error) {
	var recorded Operation
	var replay bool
	err := j.transaction(ctx, func(tx *sql.Tx) error {
		if err := lockCollection(ctx, tx, request.Collection, true); err != nil {
			return err
		}
		lookup := func() (Operation, error) {
			return scanOperation(tx.QueryRowContext(ctx, `SELECT `+operationColumns+` FROM membership_revocations WHERE operation_id = $1`, request.ID))
		}
		match := func(existing Operation) error {
			if existing.Request != request {
				return ErrConflict
			}
			return nil
		}
		existing, err := lookup()
		if !errors.Is(err, sql.ErrNoRows) {
			if err != nil {
				return err
			}
			recorded, replay = existing, true
			return match(existing)
		}

		incarnation, err := membership()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `SET LOCAL synchronous_commit = on`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, claimLockNamespace, sequenceLockKey); err != nil {
			return err
		}
		recorded, err = scanOperation(tx.QueryRowContext(ctx, `
			INSERT INTO membership_revocations (operation_id, collection_id, actor_id, member_id, membership_id, generation)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (operation_id) DO NOTHING RETURNING `+operationColumns,
			request.ID, request.Collection, request.Actor, request.Member, incarnation, j.generation))
		if errors.Is(err, sql.ErrNoRows) {
			existing, err = lookup()
			if err == nil {
				recorded, replay = existing, true
				return match(existing)
			}
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	})
	return recorded, replay, err
}

func (j *Journal) Collections(ctx context.Context) ([]uuid.UUID, error) {
	var collections []uuid.UUID
	err := j.transaction(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT collection_id FROM membership_revocations`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				return err
			}
			collections = append(collections, id)
		}
		return rows.Err()
	})
	return collections, err
}

// Apply replays committed operations while the writer generation is held.
func (j *Journal) Apply(ctx context.Context, collection uuid.UUID, after int64, apply func(Operation) error) error {
	return j.transaction(ctx, func(tx *sql.Tx) error {
		if err := lockCollection(ctx, tx, collection, true); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+operationColumns+`
			FROM membership_revocations WHERE collection_id = $1 AND position > $2 ORDER BY position`, collection, after)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			op, err := scanOperation(rows)
			if err != nil {
				return err
			}
			if err := apply(op); err != nil {
				return fmt.Errorf("apply revocation at position %d: %w", op.Position, err)
			}
		}
		return rows.Err()
	})
}

// Read locks the specified collections for the duration of issuance. The
// caller can only serve scopes whose durable positions it has applied.
func (j *Journal) Read(ctx context.Context, collections []uuid.UUID, serve func(map[uuid.UUID]int64) error) error {
	return j.transaction(ctx, func(tx *sql.Tx) error {
		positions := make(map[uuid.UUID]int64, len(collections))
		for _, collection := range collections {
			if err := lockCollection(ctx, tx, collection, false); err != nil {
				return err
			}
			var position int64
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position), 0) FROM membership_revocations WHERE collection_id = $1`, collection).Scan(&position); err != nil {
				return err
			}
			positions[collection] = position
		}
		return serve(positions)
	})
}
