package revocations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// LifecycleKind names one durable collection lifecycle operation.
type LifecycleKind string

const (
	// LifecycleClosureClose confirms a collection closure and its notification.
	LifecycleClosureClose LifecycleKind = "closure.close"
	// LifecycleClosureCancel withdraws an active closure.
	LifecycleClosureCancel LifecycleKind = "closure.cancel"
	// LifecycleInvitationRevoke revokes or replaces a one-time invitation.
	LifecycleInvitationRevoke LifecycleKind = "invitation.revoke"
	// LifecycleInvitationUse consumes a one-time invitation.
	LifecycleInvitationUse LifecycleKind = "invitation.use"
	// LifecyclePreparationCancel removes an unconfirmed operator preparation
	// and frees its place.
	LifecyclePreparationCancel LifecycleKind = "preparation.cancel"
	// LifecycleEarlyDeletionConfirm records an owner's explicit confirmation
	// that a closed collection may be deleted before its export window ends.
	LifecycleEarlyDeletionConfirm LifecycleKind = "deletion.confirm"
	// LifecycleCollectionDelete records the operator's final deletion of a
	// collection. The journal is the durable authority for the ban, so a
	// restore of an older working copy cannot reopen the collection.
	LifecycleCollectionDelete LifecycleKind = "collection.delete"
)

// LifecycleRequest is one durable lifecycle operation. The operation UUID
// resolves an exact retry; the remaining fields describe the working-database
// effect that must be restored after a rollback.
type LifecycleRequest struct {
	ID           uuid.UUID
	Collection   uuid.UUID
	Kind         LifecycleKind
	Revision     int64
	InvitationID uuid.UUID
	UserID       uuid.UUID
	MembershipID uuid.UUID
	Role         string
	RequestedAt  time.Time
	NotifiedAt   time.Time
	DeadlineAt   time.Time
	CancelledAt  time.Time
	RecordedAt   time.Time
	// Reason records why a final deletion was confirmed. It is empty for
	// closure, invitation and preparation operations.
	Reason string
}

// LifecycleOperation is a committed lifecycle operation with its journal
// position.
type LifecycleOperation struct {
	LifecycleRequest
	Position   int64
	Generation int64
}

func (r LifecycleRequest) matches(other LifecycleRequest) bool {
	// RequestedAt, CancelledAt and RecordedAt are server-assigned attempt
	// times. An exact retry reuses the operation identity while recomputing
	// them, so they are not part of the conflict comparison. The notified
	// time and deadline are operator-confirmed content and must match.
	return r.ID == other.ID &&
		r.Collection == other.Collection &&
		r.Kind == other.Kind &&
		r.Revision == other.Revision &&
		r.InvitationID == other.InvitationID &&
		r.UserID == other.UserID &&
		r.MembershipID == other.MembershipID &&
		r.Role == other.Role &&
		r.NotifiedAt.Equal(other.NotifiedAt) &&
		r.DeadlineAt.Equal(other.DeadlineAt) &&
		r.Reason == other.Reason
}

const lifecycleColumns = `operation_id, collection_id, kind, revision, invitation_id,
	user_id, membership_id, role, requested_at, notified_at, deadline_at,
	cancelled_at, recorded_at, reason, position, generation`

func scanLifecycle(row scanner) (LifecycleOperation, error) {
	var op LifecycleOperation
	err := row.Scan(
		&op.ID, &op.Collection, &op.Kind, &op.Revision, &op.InvitationID,
		&op.UserID, &op.MembershipID, &op.Role, &op.RequestedAt, &op.NotifiedAt,
		&op.DeadlineAt, &op.CancelledAt, &op.RecordedAt, &op.Reason,
		&op.Position, &op.Generation,
	)
	return op, err
}

// RecordLifecycle appends one confirmed lifecycle operation. An exact retry
// resolves against the original position; the same operation UUID with
// different content is a conflict. Sequence allocation is serialized so
// positions follow durable commit order across collections.
func (j *Journal) RecordLifecycle(ctx context.Context, request LifecycleRequest) (LifecycleOperation, bool, error) {
	if request.ID == uuid.Nil || request.Collection == uuid.Nil {
		return LifecycleOperation{}, false, errors.New("lifecycle operation requires operation and collection IDs")
	}
	if request.RecordedAt.IsZero() {
		request.RecordedAt = time.Now().UTC()
	}
	var recorded LifecycleOperation
	var replay bool
	err := j.transaction(ctx, func(tx *sql.Tx) error {
		if err := lockCollection(ctx, tx, request.Collection, true); err != nil {
			return err
		}
		if request.Kind == LifecyclePreparationCancel {
			// A durable owner confirmation wins even if its local apply is
			// still pending. The collection lock makes this check atomic with
			// the cancellation insert.
			var used bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
				SELECT 1 FROM collection_lifecycle
				WHERE collection_id = $1 AND kind = $2)`,
				request.Collection, LifecycleInvitationUse).Scan(&used); err != nil {
				return err
			}
			if used {
				return ErrConflict
			}
		}
		lookup := func() (LifecycleOperation, error) {
			return scanLifecycle(tx.QueryRowContext(ctx, `SELECT `+lifecycleColumns+
				` FROM collection_lifecycle WHERE operation_id = $1`, request.ID))
		}
		match := func(existing LifecycleOperation) error {
			if !existing.matches(request) {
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

		if _, err := tx.ExecContext(ctx, `SET LOCAL synchronous_commit = on`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, claimLockNamespace, sequenceLockKey); err != nil {
			return err
		}
		recorded, err = scanLifecycle(tx.QueryRowContext(ctx, `
			INSERT INTO collection_lifecycle (
				operation_id, collection_id, kind, revision, invitation_id, user_id,
				membership_id, role, requested_at, notified_at, deadline_at,
				cancelled_at, recorded_at, reason, generation
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
			ON CONFLICT (operation_id) DO NOTHING RETURNING `+lifecycleColumns,
			request.ID, request.Collection, request.Kind, request.Revision,
			request.InvitationID, request.UserID, request.MembershipID, request.Role,
			request.RequestedAt, request.NotifiedAt, request.DeadlineAt,
			request.CancelledAt, request.RecordedAt, request.Reason, j.generation))
		if errors.Is(err, sql.ErrNoRows) {
			existing, err = lookup()
			if err == nil {
				recorded, replay = existing, true
				return match(existing)
			}
		}
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				// The same closure revision already names another action or
				// notification, or a concurrent retry won the insert.
				existing, lookupErr := lookup()
				if lookupErr == nil {
					recorded, replay = existing, true
					return match(existing)
				}
				return ErrConflict
			}
			return err
		}
		return tx.Commit()
	})
	return recorded, replay, err
}

// ApplyLifecycle replays committed lifecycle operations for one collection in
// durable position order while the writer generation is held.
func (j *Journal) ApplyLifecycle(ctx context.Context, collection uuid.UUID, after int64, apply func(LifecycleOperation) error) error {
	return j.transaction(ctx, func(tx *sql.Tx) error {
		if err := lockCollection(ctx, tx, collection, true); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+lifecycleColumns+`
			FROM collection_lifecycle WHERE collection_id = $1 AND position > $2
			ORDER BY position`, collection, after)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			op, err := scanLifecycle(rows)
			if err != nil {
				return err
			}
			if err := apply(op); err != nil {
				return fmt.Errorf("apply lifecycle operation at position %d: %w", op.Position, err)
			}
		}
		return rows.Err()
	})
}

// Positions is the applied position of each journal stream for one collection.
// The membership and lifecycle streams have independent sequences, so access
// is verified only when both match their applied positions.
type Positions struct {
	Revocation int64
	Lifecycle  int64
}

// ReadPositions locks the specified collections for the duration of issuance
// and reports the latest durable position of both streams.
func (j *Journal) ReadPositions(ctx context.Context, collections []uuid.UUID, serve func(map[uuid.UUID]Positions) error) error {
	return j.transaction(ctx, func(tx *sql.Tx) error {
		positions := make(map[uuid.UUID]Positions, len(collections))
		for _, collection := range collections {
			if err := lockCollection(ctx, tx, collection, false); err != nil {
				return err
			}
			var revocations, lifecycle int64
			if err := tx.QueryRowContext(ctx,
				`SELECT COALESCE(MAX(position), 0) FROM membership_revocations WHERE collection_id = $1`,
				collection).Scan(&revocations); err != nil {
				return err
			}
			if err := tx.QueryRowContext(ctx,
				`SELECT COALESCE(MAX(position), 0) FROM collection_lifecycle WHERE collection_id = $1`,
				collection).Scan(&lifecycle); err != nil {
				return err
			}
			positions[collection] = Positions{Revocation: revocations, Lifecycle: lifecycle}
		}
		return serve(positions)
	})
}
