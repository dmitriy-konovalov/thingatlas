// Package revocations stores hosted membership revocations outside the working database.
package revocations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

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
	//
	// Version 2 adds the collection lifecycle stream for confirmed closure and
	// cancellation plus one-time invitation revocation and use. Version 3
	// records why a final collection deletion was confirmed. Version 4 records
	// the offline replay epoch outside the working database.
	journalSchemaVersion = 4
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
	// Version 1 journals predate the lifecycle stream. The upgrade is
	// idempotent and happens before the version check so an older binary then
	// refuses the newer layout instead of reading it incorrectly.
	version, err = upgradeJournalSchema(ctx, tx, version)
	if err != nil {
		return nil, err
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
	for _, statement := range lifecycleSchema {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return nil, err
		}
	}
	for _, statement := range offlineEpochSchema {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO offline_replay_epoch (singleton, epoch, rotated_at) VALUES (true, $1, $2) ON CONFLICT DO NOTHING`,
		NewEpoch(), time.Now().UTC()); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Journal{db: db, generation: generation}, nil
}

func upgradeJournalSchema(ctx context.Context, tx *sql.Tx, version int) (int, error) {
	upgrade := func(from, to int, statements []string) (int, error) {
		if version != from {
			return version, nil
		}
		for _, statement := range statements {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return version, err
			}
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE membership_revocation_schema SET version = $1 WHERE singleton AND version = $2`, to, from); err != nil {
			return version, err
		}
		return to, nil
	}
	var err error
	if version, err = upgrade(1, 2, lifecycleSchema); err != nil {
		return version, err
	}
	if version, err = upgrade(2, 3, deletionSchema); err != nil {
		return version, err
	}
	if version, err = upgrade(3, 4, offlineEpochSchema); err != nil {
		return version, err
	}
	if version != journalSchemaVersion {
		return version, fmt.Errorf("%w: %d", ErrSchemaVersion, version)
	}
	return version, nil
}

// NewEpoch returns a fresh opaque replay epoch token.
func NewEpoch() string {
	return "epoch_" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))
}

// Epoch returns the current replay epoch recorded in the independent journal.
func (j *Journal) Epoch(ctx context.Context) (string, error) {
	var epoch string
	err := j.db.QueryRowContext(ctx, `SELECT epoch FROM offline_replay_epoch WHERE singleton`).Scan(&epoch)
	return epoch, err
}

// RotateEpoch records a fresh replay epoch and closes all older generations.
// Repeating the same operation ID returns the originally recorded epoch.
func (j *Journal) RotateEpoch(ctx context.Context, operationID uuid.UUID) (string, time.Time, error) {
	if operationID == uuid.Nil {
		operationID = uuid.New()
	}
	var epoch string
	var rotatedAt time.Time
	err := j.transaction(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx,
			`SELECT epoch, rotated_at FROM offline_replay_epoch_rotations WHERE operation_id = $1`,
			operationID).Scan(&epoch, &rotatedAt)
		if err == nil {
			return tx.Commit()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		epoch = NewEpoch()
		// PostgreSQL timestamptz stores microseconds; truncate so an exact
		// replay returns the same server timestamp value.
		rotatedAt = time.Now().UTC().Truncate(time.Microsecond)
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO offline_replay_epoch_rotations (operation_id, epoch, rotated_at) VALUES ($1, $2, $3)`,
			operationID, epoch, rotatedAt); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO offline_replay_epoch (singleton, epoch, rotated_at) VALUES (true, $1, $2)
			 ON CONFLICT (singleton) DO UPDATE SET epoch = EXCLUDED.epoch, rotated_at = EXCLUDED.rotated_at`,
			epoch, rotatedAt); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return epoch, rotatedAt.UTC(), nil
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

var lifecycleSchema = []string{
	`CREATE TABLE IF NOT EXISTS collection_lifecycle (
		position bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
		generation bigint NOT NULL CHECK (generation > 0),
		operation_id uuid UNIQUE NOT NULL,
		collection_id uuid NOT NULL,
		kind text NOT NULL,
		revision bigint NOT NULL DEFAULT 0,
		invitation_id uuid NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
		user_id uuid NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
		membership_id uuid NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000',
		role text NOT NULL DEFAULT '',
		requested_at timestamptz NOT NULL DEFAULT 'epoch',
		notified_at timestamptz NOT NULL DEFAULT 'epoch',
		deadline_at timestamptz NOT NULL DEFAULT 'epoch',
		cancelled_at timestamptz NOT NULL DEFAULT 'epoch',
		recorded_at timestamptz NOT NULL,
		reason text NOT NULL DEFAULT ''
	)`,
	`CREATE INDEX IF NOT EXISTS collection_lifecycle_collection_position ON collection_lifecycle (collection_id, position)`,
	`CREATE INDEX IF NOT EXISTS collection_lifecycle_invitation ON collection_lifecycle (invitation_id)`,
	// Closure revisions order close and cancel as one action stream. The same
	// revision cannot describe two actions or two notifications.
	`CREATE UNIQUE INDEX IF NOT EXISTS collection_lifecycle_closure_revision
		ON collection_lifecycle (collection_id, revision) WHERE kind LIKE 'closure.%'`,
}

// deletionSchema upgrades an existing lifecycle stream for final deletion.
// The reason distinguishes a deletion after the export window from an owner's
// confirmed early deletion and is replayed with the ban.
var deletionSchema = []string{
	`ALTER TABLE collection_lifecycle ADD COLUMN IF NOT EXISTS reason text NOT NULL DEFAULT ''`,
}

// offlineEpochSchema records the replay generation used by offline writes
// outside the working database, together with idempotent operator rotations.
var offlineEpochSchema = []string{
	`CREATE TABLE IF NOT EXISTS offline_replay_epoch (
		singleton boolean PRIMARY KEY CHECK (singleton),
		epoch text NOT NULL,
		rotated_at timestamptz NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS offline_replay_epoch_rotations (
		operation_id uuid PRIMARY KEY,
		epoch text NOT NULL,
		rotated_at timestamptz NOT NULL
	)`,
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
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT collection_id FROM membership_revocations
			UNION SELECT DISTINCT collection_id FROM collection_lifecycle`)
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
