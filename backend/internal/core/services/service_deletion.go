package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

var (
	// ErrCollectionCleanupPending reports that the durable ban is recorded but
	// working data or blobs still need a retry. The operator sees the same
	// operation state on an exact retry.
	ErrCollectionCleanupPending = errors.New("collection cleanup is pending")
	// ErrCollectionDeletionRequest is returned for a malformed deletion
	// request. The HTTP handler chooses the status.
	ErrCollectionDeletionRequest = errors.New("valid collection and operation IDs are required")
)

// FinalizeHostedCollection confirms the final collection ban and runs the
// cleanup. The operator supplies an operation UUID so a retry after a lost
// response or a partial cleanup resolves to the same operation. The ban is
// durable in the independent journal before success is reported; cleanup can
// still be pending and retried.
func (svc *GroupService) FinalizeHostedCollection(ctx context.Context, collectionID, operationID uuid.UUID) (repo.CollectionDeletionOut, error) {
	if collectionID == uuid.Nil || operationID == uuid.Nil {
		return repo.CollectionDeletionOut{}, ErrCollectionDeletionRequest
	}
	current, err := svc.repos.Groups.GroupByID(ctx, collectionID)
	if err != nil {
		if ent.IsNotFound(err) {
			if recorded, lookupErr := svc.repos.Groups.CollectionDeletionByOperation(ctx, operationID); lookupErr == nil {
				if recorded.CollectionID != collectionID {
					return repo.CollectionDeletionOut{}, repo.ErrCollectionDeletionConflict
				}
				return recorded, nil
			}
			if recorded, lookupErr := svc.repos.Groups.CollectionDeletionByCollection(ctx, collectionID); lookupErr == nil {
				return recorded, nil
			}
		}
		return repo.CollectionDeletionOut{}, err
	}
	if !current.Hosted {
		return repo.CollectionDeletionOut{}, &ent.NotFoundError{}
	}

	// Resolve an existing operation before recomputing eligibility. A retry
	// after the deadline or after an automatic finalization must return the
	// recorded state, not conflict because the reason changed.
	if existing, lookupErr := svc.repos.Groups.CollectionDeletionByOperation(ctx, operationID); lookupErr == nil {
		if existing.CollectionID != collectionID {
			return repo.CollectionDeletionOut{}, repo.ErrCollectionDeletionConflict
		}
		return svc.retryCollectionCleanup(ctx, existing)
	} else if !ent.IsNotFound(lookupErr) {
		return repo.CollectionDeletionOut{}, lookupErr
	}
	if existing, lookupErr := svc.repos.Groups.CollectionDeletionByCollection(ctx, collectionID); lookupErr == nil {
		// A different ID for the same collection resolves to the recorded
		// operation. The collection has only one final deletion.
		return svc.retryCollectionCleanup(ctx, existing)
	} else if !ent.IsNotFound(lookupErr) {
		return repo.CollectionDeletionOut{}, lookupErr
	}

	reason, eligible := collectionDeletionReason(current.Closure, current.DeletionConfirmedAt, time.Now())
	if !eligible {
		return repo.CollectionDeletionOut{}, repo.ErrCollectionDeletionNotEligible
	}

	now := time.Now().UTC()
	request := revocations.LifecycleRequest{
		ID:          operationID,
		Collection:  collectionID,
		Kind:        revocations.LifecycleCollectionDelete,
		RequestedAt: now,
		RecordedAt:  now,
		Reason:      reason,
	}
	if current.Closure != nil {
		request.NotifiedAt = derefTime(current.Closure.NotifiedAt)
		request.DeadlineAt = derefTime(current.Closure.DeadlineAt)
	}
	if svc.revocations == nil {
		record, err := svc.repos.Groups.ConfirmCollectionDeletion(ctx, collectionID, operationID, reason, now, now)
		if err != nil {
			return repo.CollectionDeletionOut{}, err
		}
		return svc.retryCollectionCleanup(ctx, record)
	}
	if err := svc.recordAndApplyLifecycle(ctx, request, func(revocations.LifecycleOperation, bool) error {
		return nil
	}); err != nil {
		if errors.Is(err, revocations.ErrConflict) {
			return repo.CollectionDeletionOut{}, repo.ErrCollectionDeletionConflict
		}
		return repo.CollectionDeletionOut{}, err
	}
	record, err := svc.repos.Groups.CollectionDeletionByOperation(ctx, operationID)
	if err != nil {
		return repo.CollectionDeletionOut{}, err
	}
	return svc.retryCollectionCleanup(ctx, record)
}

// ConfirmEarlyCollectionDeletion lets the collection owner give up the rest of
// the export window. The confirmation closes every path immediately and is
// durable before this returns. The background cleanup sweep then finalizes the
// collection, so no operator request is required.
func (svc *GroupService) ConfirmEarlyCollectionDeletion(ctx Context) (repo.CollectionDeletionOut, error) {
	if err := svc.CheckVerifiedCollection(ctx.Context, ctx.GID); err != nil {
		return repo.CollectionDeletionOut{}, err
	}
	if err := svc.requireOwner(ctx); err != nil {
		return repo.CollectionDeletionOut{}, err
	}
	// The write journals with the exclusive issuance fence. Verify first so an
	// unverified collection cannot skip the journal check, and so the read
	// fence is released before recording.
	if err := svc.CheckVerifiedCollection(ctx.Context, ctx.GID); err != nil {
		return repo.CollectionDeletionOut{}, err
	}
	current, err := svc.repos.Groups.GroupByID(ctx.Context, ctx.GID)
	if err != nil {
		return repo.CollectionDeletionOut{}, err
	}
	if !current.Hosted {
		return repo.CollectionDeletionOut{}, repo.ErrCollectionDeletionNotEligible
	}
	now := time.Now().UTC()
	if current.DeletionConfirmedAt != nil {
		// An exact repeat is safe. A final deletion may already have a record.
		if recorded, lookupErr := svc.repos.Groups.CollectionDeletionByCollection(ctx.Context, ctx.GID); lookupErr == nil {
			return recorded, nil
		}
		return repo.CollectionDeletionOut{
			CollectionID: ctx.GID,
			Status:       repo.CollectionDeletionPending,
			ConfirmedAt:  *current.DeletionConfirmedAt,
		}, nil
	}
	closure := current.Closure
	if closure == nil || closure.State != repo.ClosureOpen || closure.DeadlineAt == nil || !now.Before(*closure.DeadlineAt) {
		return repo.CollectionDeletionOut{}, repo.ErrCollectionDeletionNotEligible
	}

	request := revocations.LifecycleRequest{
		ID:          uuid.NewSHA1(uuid.NameSpaceOID, []byte("deletion.confirm:"+ctx.GID.String())),
		Collection:  ctx.GID,
		Kind:        revocations.LifecycleEarlyDeletionConfirm,
		RequestedAt: now,
		RecordedAt:  now,
		NotifiedAt:  derefTime(closure.NotifiedAt),
		DeadlineAt:  derefTime(closure.DeadlineAt),
		Reason:      repo.CollectionDeletionOwnerConfirmed,
	}
	if svc.revocations == nil {
		if err := svc.repos.Groups.ConfirmEarlyCollectionDeletion(ctx.Context, ctx.GID, now); err != nil {
			return repo.CollectionDeletionOut{}, err
		}
	} else if err := svc.recordAndApplyLifecycle(ctx.Context, request, func(revocations.LifecycleOperation, bool) error {
		return nil
	}); err != nil {
		return repo.CollectionDeletionOut{}, err
	}
	confirmed, err := svc.repos.Groups.GroupByID(ctx.Context, ctx.GID)
	if err != nil {
		return repo.CollectionDeletionOut{}, err
	}
	out := repo.CollectionDeletionOut{
		CollectionID: ctx.GID,
		Reason:       repo.CollectionDeletionOwnerConfirmed,
		Status:       repo.CollectionDeletionPending,
		ConfirmedAt:  now,
	}
	if confirmed.DeletionConfirmedAt != nil {
		out.ConfirmedAt = *confirmed.DeletionConfirmedAt
	}
	return out, nil
}

// retryCollectionCleanup removes the collection's working rows and every blob
// under its prefix. A failure stays pending and visible to the operator, and
// the next retry or sweep resumes without recreating data.
func (svc *GroupService) retryCollectionCleanup(ctx context.Context, record repo.CollectionDeletionOut) (repo.CollectionDeletionOut, error) {
	if err := svc.deleteCollectionArtifacts(ctx, record.CollectionID); err != nil {
		_ = svc.repos.Groups.RecordCollectionDeletionFailure(ctx, record.OperationID, err)
		return svc.collectionDeletionState(ctx, record.OperationID, err)
	}
	if err := svc.repos.Groups.GroupDelete(ctx, record.CollectionID); err != nil && !ent.IsNotFound(err) {
		_ = svc.repos.Groups.RecordCollectionDeletionFailure(ctx, record.OperationID, err)
		return svc.collectionDeletionState(ctx, record.OperationID, err)
	}
	if err := svc.repos.Attachments.PurgeCollectionStorage(ctx, record.CollectionID); err != nil {
		_ = svc.repos.Groups.RecordCollectionDeletionFailure(ctx, record.OperationID, err)
		return svc.collectionDeletionState(ctx, record.OperationID, err)
	}
	if err := svc.repos.Groups.MarkCollectionDeletionCompleted(ctx, record.OperationID, time.Now().UTC()); err != nil {
		return repo.CollectionDeletionOut{}, err
	}
	record.Status = repo.CollectionDeletionCompleted
	completed := time.Now().UTC()
	record.CompletedAt = &completed
	record.LastError = ""
	log.Info().Str("event", oplog.EventHostedCollection).Str("collection_id", record.CollectionID.String()).
		Str("operation_id", record.OperationID.String()).
		Str("reason_code", record.Reason).Msg("hosted collection deletion completed")
	return record, nil
}

// deleteCollectionArtifacts removes export archives and staged imports by the
// paths recorded in their rows. The prefix purge afterwards also catches
// orphans, but some remote stores cannot list, so referenced files are deleted
// explicitly first.
func (svc *GroupService) deleteCollectionArtifacts(ctx context.Context, collectionID uuid.UUID) error {
	rows, err := svc.repos.Exports.ListByGroup(ctx, collectionID)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := svc.repos.Attachments.DeleteBlob(ctx, row.ArtifactPath); err != nil {
			return err
		}
	}
	return nil
}

func (svc *GroupService) collectionDeletionState(ctx context.Context, operationID uuid.UUID, failure error) (repo.CollectionDeletionOut, error) {
	record, err := svc.repos.Groups.CollectionDeletionByOperation(ctx, operationID)
	if err != nil {
		return repo.CollectionDeletionOut{}, err
	}
	return record, fmt.Errorf("%w: %w", ErrCollectionCleanupPending, failure)
}

// RunCollectionDeletionSweep finalizes collections whose export window ended
// or whose owner confirmed early, then retries every pending cleanup. It runs
// at startup and periodically, so the cleanup bound holds without an operator
// call and stale background work cannot leave data behind.
func (svc *GroupService) RunCollectionDeletionSweep(ctx context.Context) error {
	var errs []error
	due, err := svc.repos.Groups.HostedCollectionsAwaitingFinalDeletion(ctx, time.Now())
	if err != nil {
		errs = append(errs, err)
	}
	for _, collectionID := range due {
		operationID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("collection.delete:"+collectionID.String()))
		if _, err := svc.FinalizeHostedCollection(ctx, collectionID, operationID); err != nil {
			errs = append(errs, fmt.Errorf("finalize collection %s: %w", collectionID, err))
		}
	}
	records, err := svc.repos.Groups.PendingCollectionDeletions(ctx, 100)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, record := range records {
		if _, err := svc.retryCollectionCleanup(ctx, record); err != nil {
			errs = append(errs, fmt.Errorf("collection %s: %w", record.CollectionID, err))
		}
	}
	return errors.Join(errs...)
}

// collectionDeletionReason decides whether the final deletion is allowed and
// records why. A window that ended is the normal path; an explicit owner
// confirmation is the early path. Without either, deletion is refused.
func collectionDeletionReason(closure *repo.GroupClosure, confirmedAt *time.Time, now time.Time) (string, bool) {
	if confirmedAt != nil {
		if closure != nil && closure.DeadlineAt != nil && !now.Before(*closure.DeadlineAt) {
			return repo.CollectionDeletionWindowEnded, true
		}
		return repo.CollectionDeletionOwnerConfirmed, true
	}
	if closure == nil || closure.State == repo.ClosureCancelled || closure.DeadlineAt == nil {
		return "", false
	}
	if now.Before(*closure.DeadlineAt) {
		return "", false
	}
	return repo.CollectionDeletionWindowEnded, true
}
