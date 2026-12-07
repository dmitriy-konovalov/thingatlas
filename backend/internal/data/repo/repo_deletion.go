package repo

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/accountdeletion"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/collectiondeletion"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/user"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

var (
	// ErrCollectionDeletionNotEligible is returned when a collection is neither
	// past its export deadline nor early-confirmed by its owner.
	ErrCollectionDeletionNotEligible = errors.New("collection is not eligible for final deletion")
	// ErrCollectionDeletionConflict is returned when an operation ID, a
	// collection or an identity is reused for a different deletion request.
	ErrCollectionDeletionConflict = errors.New("collection deletion operation conflicts with a different request")
	// ErrAccountDeletionConflict is returned when an account deletion
	// operation ID or identity is reused for a different request.
	ErrAccountDeletionConflict = errors.New("account deletion operation conflicts with a different request")
	// ErrAccountDeletionPending is returned when a hosted identity with an
	// account deletion record tries to create, prepare or confirm a collection.
	ErrAccountDeletionPending = errors.New("account deletion is in progress for this identity")
	// ErrAccountDeletionOrder is returned when the external identity is
	// reported deleted before all of the identity's own collections are gone.
	ErrAccountDeletionOrder = errors.New("all owned collections must be deleted before the identity")
)

const (
	// CollectionDeletionPending means cleanup may still be running or retried.
	CollectionDeletionPending = "pending"
	// CollectionDeletionRetryRequired means the durable ban is in force but a
	// cleanup step failed and the same operation must be retried.
	CollectionDeletionRetryRequired = "retry_required"
	// CollectionDeletionCompleted means no working row, blob or archive for the
	// collection remains.
	CollectionDeletionCompleted = "completed"

	// CollectionDeletionWindowEnded is the reason for a deletion after the
	// owner's export window ended.
	CollectionDeletionWindowEnded = "window-ended"
	// CollectionDeletionOwnerConfirmed is the reason for a deletion after the
	// owner explicitly gave up the rest of the export window.
	CollectionDeletionOwnerConfirmed = "owner-confirmed"

	// AccountDeletionCollectionsPending means at least one owned collection
	// still exists or is cleaning up.
	AccountDeletionCollectionsPending = "collections_pending"
	// AccountDeletionIdentityPending means every owned collection is gone and
	// the operator must remove the external identity.
	AccountDeletionIdentityPending = "identity_pending"
	// AccountDeletionCompleted means the local profile and memberships are
	// gone.
	AccountDeletionCompleted = "completed"
)

// CollectionDeletionOut is the operator-visible state of one final deletion.
type CollectionDeletionOut struct {
	OperationID  uuid.UUID  `json:"operationId"`
	CollectionID uuid.UUID  `json:"collectionId"`
	Reason       string     `json:"reason"`
	Status       string     `json:"status"`
	RequestedAt  time.Time  `json:"requestedAt"`
	ConfirmedAt  time.Time  `json:"confirmedAt"`
	CompletedAt  *time.Time `json:"completedAt,omitempty"`
	Attempts     int        `json:"attempts"`
	LastError    string     `json:"lastError,omitempty"`
}

// AccountDeletionOut is the operator-visible progress of one account deletion.
type AccountDeletionOut struct {
	OperationID       uuid.UUID  `json:"operationId"`
	Issuer            string     `json:"iss"`
	Subject           string     `json:"sub"`
	Status            string     `json:"status"`
	RequestedAt       time.Time  `json:"requestedAt"`
	IdentityDeletedAt *time.Time `json:"identityDeletedAt,omitempty"`
	LocalDeletedAt    *time.Time `json:"localDeletedAt,omitempty"`
	Attempts          int        `json:"attempts"`
	LastError         string     `json:"lastError,omitempty"`
}

func mapCollectionDeletion(row *ent.CollectionDeletion) CollectionDeletionOut {
	return CollectionDeletionOut{
		OperationID:  row.OperationID,
		CollectionID: row.CollectionID,
		Reason:       row.Reason,
		Status:       row.Status,
		RequestedAt:  row.RequestedAt,
		ConfirmedAt:  row.ConfirmedAt,
		CompletedAt:  row.CompletedAt,
		Attempts:     row.Attempts,
		LastError:    row.LastError,
	}
}

func mapAccountDeletion(row *ent.AccountDeletion) AccountDeletionOut {
	return AccountDeletionOut{
		OperationID:       row.OperationID,
		Issuer:            row.Issuer,
		Subject:           row.Subject,
		Status:            row.Status,
		RequestedAt:       row.RequestedAt,
		IdentityDeletedAt: row.IdentityDeletedAt,
		LocalDeletedAt:    row.LocalDeletedAt,
		Attempts:          row.Attempts,
		LastError:         row.LastError,
	}
}

// ConfirmCollectionDeletion records the durable ban in the working copy and
// the operator-visible cleanup row. The caller records the independent journal
// entry first. An exact replay keeps the original request and never regresses a
// completed cleanup.
func (r *GroupRepository) ConfirmCollectionDeletion(ctx context.Context, collectionID, operationID uuid.UUID, reason string, requestedAt, confirmedAt time.Time) (CollectionDeletionOut, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return CollectionDeletionOut{}, err
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := tx.CollectionDeletion.Query().
		Where(collectiondeletion.Or(
			collectiondeletion.OperationID(operationID),
			collectiondeletion.CollectionID(collectionID),
		)).
		Only(ctx)
	switch {
	case err == nil:
		if existing.OperationID != operationID || existing.CollectionID != collectionID {
			return CollectionDeletionOut{}, ErrCollectionDeletionConflict
		}
		if existing.Status == CollectionDeletionCompleted {
			// A restored working copy can contain the collection row after the
			// cleanup already completed. Keep the ban and schedule cleanup
			// again instead of trusting the completed marker.
			present, err := tx.Group.Query().
				Where(group.ID(collectionID), group.HostedEQ(true)).
				Exist(ctx)
			if err != nil {
				return CollectionDeletionOut{}, err
			}
			if present {
				existing, err = tx.CollectionDeletion.UpdateOneID(existing.ID).
					SetStatus(CollectionDeletionPending).
					ClearCompletedAt().
					Save(ctx)
				if err != nil {
					return CollectionDeletionOut{}, err
				}
			}
		}
	case !ent.IsNotFound(err):
		return CollectionDeletionOut{}, err
	default:
		existing, err = tx.CollectionDeletion.Create().
			SetOperationID(operationID).
			SetCollectionID(collectionID).
			SetReason(reason).
			SetRequestedAt(requestedAt.UTC()).
			SetConfirmedAt(confirmedAt.UTC()).
			Save(ctx)
		if err != nil {
			if ent.IsConstraintError(err) {
				return CollectionDeletionOut{}, ErrCollectionDeletionConflict
			}
			return CollectionDeletionOut{}, err
		}
	}

	// Take the ban even if a concurrent cleanup already removed the row. A
	// missing collection is the desired end state; a present one must stop
	// serving before this transaction commits.
	if _, err := tx.Group.Update().
		Where(group.ID(collectionID), group.HostedEQ(true), group.DeletionConfirmedAtIsNil()).
		SetDeletionConfirmedAt(confirmedAt.UTC()).
		Save(ctx); err != nil {
		return CollectionDeletionOut{}, err
	}

	if err := tx.Commit(); err != nil {
		return CollectionDeletionOut{}, err
	}
	return mapCollectionDeletion(existing), nil
}

// ConfirmEarlyCollectionDeletion records the owner's explicit early deletion
// confirmation. It closes every path immediately, including ready archives,
// while the export window would otherwise still be open.
func (r *GroupRepository) ConfirmEarlyCollectionDeletion(ctx context.Context, collectionID uuid.UUID, confirmedAt time.Time) error {
	_, err := r.db.Group.Update().
		Where(group.ID(collectionID), group.HostedEQ(true), group.DeletionConfirmedAtIsNil()).
		SetDeletionConfirmedAt(confirmedAt.UTC()).
		Save(ctx)
	return err
}

// CollectionDeletionByOperation resolves an exact operator retry.
func (r *GroupRepository) CollectionDeletionByOperation(ctx context.Context, operationID uuid.UUID) (CollectionDeletionOut, error) {
	row, err := r.db.CollectionDeletion.Query().
		Where(collectiondeletion.OperationID(operationID)).
		Only(ctx)
	if err != nil {
		return CollectionDeletionOut{}, err
	}
	return mapCollectionDeletion(row), nil
}

// CollectionDeletionByCollection returns the recorded final deletion for one
// collection, if any.
func (r *GroupRepository) CollectionDeletionByCollection(ctx context.Context, collectionID uuid.UUID) (CollectionDeletionOut, error) {
	row, err := r.db.CollectionDeletion.Query().
		Where(collectiondeletion.CollectionID(collectionID)).
		Only(ctx)
	if err != nil {
		return CollectionDeletionOut{}, err
	}
	return mapCollectionDeletion(row), nil
}

// HostedCollectionsAwaitingFinalDeletion lists collections whose access is
// already closed by an expired export window or an owner's early confirmation
// but which have no recorded final deletion yet. The cleanup sweep finalizes
// them without waiting for an operator request, so the 24-hour cleanup bound
// holds even when the operator is late.
func (r *GroupRepository) HostedCollectionsAwaitingFinalDeletion(ctx context.Context, now time.Time) ([]uuid.UUID, error) {
	rows, err := r.db.Group.Query().
		Where(
			group.HostedEQ(true),
			group.Or(
				group.DeletionConfirmedAtNotNil(),
				group.And(
					group.ClosureRequestedAtNotNil(),
					group.ClosureCancelledAtIsNil(),
					group.ClosureDeadlineAtLTE(now),
				),
			),
		).
		Select(group.FieldID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		if _, err := r.CollectionDeletionByCollection(ctx, row.ID); err == nil {
			continue
		} else if !ent.IsNotFound(err) {
			return nil, err
		}
		ids = append(ids, row.ID)
	}
	return ids, nil
}

// PendingCollectionDeletions lists cleanup rows that still need a retry,
// oldest first. A failed cleanup stays visible to the operator and is safe to
// retry.
func (r *GroupRepository) PendingCollectionDeletions(ctx context.Context, limit int) ([]CollectionDeletionOut, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := r.db.CollectionDeletion.Query().
		Where(collectiondeletion.StatusIn(CollectionDeletionPending, CollectionDeletionRetryRequired)).
		Order(ent.Asc(collectiondeletion.FieldCreatedAt)).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CollectionDeletionOut, len(rows))
	for i, row := range rows {
		out[i] = mapCollectionDeletion(row)
	}
	return out, nil
}

// MarkCollectionDeletionCompleted records that every working row and blob is
// gone. A repeat is a no-op.
func (r *GroupRepository) MarkCollectionDeletionCompleted(ctx context.Context, operationID uuid.UUID, completedAt time.Time) error {
	_, err := r.db.CollectionDeletion.Update().
		Where(collectiondeletion.OperationID(operationID)).
		SetStatus(CollectionDeletionCompleted).
		SetCompletedAt(completedAt.UTC()).
		SetLastError("").
		Save(ctx)
	return err
}

// RecordCollectionDeletionFailure keeps a failed cleanup pending and visible
// with the error the operator can act on.
func (r *GroupRepository) RecordCollectionDeletionFailure(ctx context.Context, operationID uuid.UUID, failure error) error {
	_, err := r.db.CollectionDeletion.Update().
		Where(collectiondeletion.OperationID(operationID)).
		SetStatus(CollectionDeletionRetryRequired).
		AddAttempts(1).
		SetLastError(truncateError(failure.Error())).
		Save(ctx)
	return err
}

// RecordAccountDeletionRequest creates or resolves one account deletion
// request. The identity key and operation ID stay bound to the first request,
// so an exact retry resolves and a different request conflicts.
func (r *CommercialRepository) RecordAccountDeletionRequest(ctx context.Context, operationID uuid.UUID, issuer, subject string, requestedAt time.Time) (AccountDeletionOut, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return AccountDeletionOut{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Serialize with self-service collection creation for the same identity.
	// Creation holds this row while it inserts a collection; taking it here
	// means the owned-collection count later cannot miss a creation that
	// started before the deletion record was durable. An identity without a
	// snapshot cannot create a collection at all.
	if err := lockHostedIdentity(ctx, tx, issuer, subject); err != nil &&
		!errors.Is(err, errCommercialIdentityNotFound) {
		return AccountDeletionOut{}, err
	}

	existing, err := tx.AccountDeletion.Query().
		Where(accountdeletion.Or(
			accountdeletion.OperationID(operationID),
			accountdeletion.And(
				accountdeletion.IssuerEQ(issuer),
				accountdeletion.SubjectEQ(subject),
			),
		)).
		Only(ctx)
	switch {
	case err == nil:
		if existing.OperationID != operationID || existing.Issuer != issuer || existing.Subject != subject {
			return AccountDeletionOut{}, ErrAccountDeletionConflict
		}
	case !ent.IsNotFound(err):
		return AccountDeletionOut{}, err
	default:
		existing, err = tx.AccountDeletion.Create().
			SetOperationID(operationID).
			SetIssuer(issuer).
			SetSubject(subject).
			SetRequestedAt(requestedAt.UTC()).
			Save(ctx)
		if err != nil {
			if ent.IsConstraintError(err) {
				return AccountDeletionOut{}, ErrAccountDeletionConflict
			}
			return AccountDeletionOut{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return AccountDeletionOut{}, err
	}
	return mapAccountDeletion(existing), nil
}

// AccountDeletionByOperation returns the progress of one operation.
func (r *CommercialRepository) AccountDeletionByOperation(ctx context.Context, operationID uuid.UUID) (AccountDeletionOut, error) {
	row, err := r.db.AccountDeletion.Query().
		Where(accountdeletion.OperationID(operationID)).
		Only(ctx)
	if err != nil {
		return AccountDeletionOut{}, err
	}
	return mapAccountDeletion(row), nil
}

// accountDeletionExists reports whether an identity has an account deletion
// procedure in progress. The helper is shared by the working client, a
// transaction and invitation acceptance so every path applies the same block.
func accountDeletionExists(ctx context.Context, q *ent.AccountDeletionClient, issuer, subject string) (bool, error) {
	return q.Query().
		Where(
			accountdeletion.IssuerEQ(issuer),
			accountdeletion.SubjectEQ(subject),
			// Only an in-progress procedure blocks. A completed deletion stops
			// blocking so a corrected or genuinely returning identity is not
			// permanently suspended by a mistyped key.
			accountdeletion.StatusNEQ(AccountDeletionCompleted),
		).
		Exist(ctx)
}

// AccountDeletionBlocks reports whether an account deletion procedure is in
// progress for the identity.
func (r *CommercialRepository) AccountDeletionBlocks(ctx context.Context, issuer, subject string) (bool, error) {
	return accountDeletionExists(ctx, r.db.AccountDeletion, issuer, subject)
}

// MarkAccountDeletionIdentityDeleted records that the external identity was
// removed. It becomes eligible only after every owned collection is gone.
func (r *CommercialRepository) MarkAccountDeletionIdentityDeleted(ctx context.Context, operationID uuid.UUID, at time.Time) error {
	_, err := r.db.AccountDeletion.Update().
		Where(accountdeletion.OperationID(operationID)).
		SetStatus(AccountDeletionIdentityPending).
		SetIdentityDeletedAt(at.UTC()).
		SetLastError("").
		Save(ctx)
	return err
}

// SetAccountDeletionStatus moves a request between the collection, identity
// and local phases without marking completed.
func (r *CommercialRepository) SetAccountDeletionStatus(ctx context.Context, operationID uuid.UUID, status string) error {
	_, err := r.db.AccountDeletion.Update().
		Where(accountdeletion.OperationID(operationID)).
		SetStatus(status).
		SetLastError("").
		Save(ctx)
	return err
}

// MarkAccountDeletionCompleted records that the local profile and memberships
// are gone. A repeat is a no-op.
func (r *CommercialRepository) MarkAccountDeletionCompleted(ctx context.Context, operationID uuid.UUID, at time.Time) error {
	_, err := r.db.AccountDeletion.Update().
		Where(accountdeletion.OperationID(operationID)).
		SetStatus(AccountDeletionCompleted).
		SetLocalDeletedAt(at.UTC()).
		SetLastError("").
		Save(ctx)
	return err
}

// RecordAccountDeletionFailure keeps the current phase and the error for a
// safe retry.
func (r *CommercialRepository) RecordAccountDeletionFailure(ctx context.Context, operationID uuid.UUID, failure error) error {
	_, err := r.db.AccountDeletion.Update().
		Where(accountdeletion.OperationID(operationID)).
		AddAttempts(1).
		SetLastError(truncateError(failure.Error())).
		Save(ctx)
	return err
}

// accountDeletionBlocked rejects new owned collections for an identity whose
// account deletion is in progress or completed.
func accountDeletionBlocked(ctx context.Context, tx *ent.Tx, issuer, subject string) error {
	blocked, err := accountDeletionExists(ctx, tx.AccountDeletion, issuer, subject)
	if err != nil {
		return err
	}
	if blocked {
		return ErrAccountDeletionPending
	}
	return nil
}

// OwnedCollectionIDsForIdentity returns the identity's own hosted collections,
// including prepared ones. Another person's collections are never included.
func (r *CommercialRepository) OwnedCollectionIDsForIdentity(ctx context.Context, issuer, subject string) ([]uuid.UUID, error) {
	rows, err := r.db.UserGroup.Query().
		Where(
			usergroup.RoleEQ(usergroup.RoleOwner),
			usergroup.HasUserWith(
				user.OidcIssuerEQ(issuer),
				user.OidcSubjectEQ(subject),
			),
		).
		Select(usergroup.FieldGroupID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.GroupID)
	}
	return ids, nil
}

// PendingPreparationIDsForIdentity lists unconfirmed operator preparations for
// one identity so an account deletion can release their places.
func (r *CommercialRepository) PendingPreparationIDsForIdentity(ctx context.Context, issuer, subject string) ([]uuid.UUID, error) {
	rows, err := r.db.Group.Query().
		Where(
			group.HostedEQ(true),
			group.ProvisioningIssuerEQ(issuer),
			group.ProvisioningSubjectEQ(subject),
			group.ProvisioningPreparedAtNotNil(),
			group.PreparationConfirmedAtIsNil(),
			group.Not(group.HasUserGroupsWith(usergroup.RoleEQ(usergroup.RoleOwner))),
		).
		Select(group.FieldID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids, nil
}
