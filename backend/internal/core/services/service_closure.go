package services

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
)

// errNoLifecycleJournal distinguishes a self-hosted or journal-less service
// from a journal that is configured but unavailable.
var errNoLifecycleJournal = errors.New("no lifecycle journal is configured")

// SetHostedClosure records an operator-confirmed closure in the independent
// journal before applying it, so a restore from an older working copy can
// recover the operation without moving the export deadline. Without a journal
// the repository remains authoritative.
func (svc *GroupService) SetHostedClosure(ctx context.Context, id uuid.UUID, revision int64, notifiedAt time.Time) (*repo.GroupClosure, error) {
	if svc.revocations == nil {
		return svc.repos.Groups.SetHostedClosure(ctx, id, revision, notifiedAt)
	}
	current, err := svc.repos.Groups.GroupByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.DeletionConfirmedAt != nil {
		return nil, repo.ErrCollectionDeletionNotEligible
	}
	now := time.Now()
	if closure := current.Closure; closure != nil {
		if revision < closure.Revision {
			return closure, nil
		}
		if revision == closure.Revision {
			if closure.State != repo.ClosureCancelled && closure.NotifiedAt != nil &&
				closure.NotifiedAt.Equal(notifiedAt.UTC()) {
				return closure, nil
			}
			return nil, repo.ErrClosureConflict
		}
	}
	if closureWindowEnded(current.Closure, now) {
		return nil, repo.ErrClosureWindowEnded
	}

	notifiedAt = notifiedAt.UTC()
	request := revocations.LifecycleRequest{
		ID:          closureOperationID(revocations.LifecycleClosureClose, id, revision),
		Collection:  id,
		Kind:        revocations.LifecycleClosureClose,
		Revision:    revision,
		RequestedAt: now.UTC(),
		NotifiedAt:  notifiedAt,
		DeadlineAt:  notifiedAt.AddDate(0, 0, repo.CollectionClosureWindowDays),
		RecordedAt:  now.UTC(),
	}
	if err := svc.recordAndApplyLifecycle(ctx, request, func(revocations.LifecycleOperation, bool) error {
		return nil
	}); err != nil {
		return nil, closureJournalError(err)
	}
	updated, err := svc.repos.Groups.GroupByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return updated.Closure, nil
}

// CancelHostedClosure journals an explicit cancellation before applying it.
func (svc *GroupService) CancelHostedClosure(ctx context.Context, id uuid.UUID, revision int64) (*repo.GroupClosure, error) {
	if svc.revocations == nil {
		return svc.repos.Groups.CancelHostedClosure(ctx, id, revision)
	}
	current, err := svc.repos.Groups.GroupByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.DeletionConfirmedAt != nil {
		return nil, repo.ErrCollectionDeletionNotEligible
	}
	now := time.Now()
	if closure := current.Closure; closure != nil {
		if revision < closure.Revision {
			return closure, nil
		}
		if revision == closure.Revision {
			if closure.State == repo.ClosureCancelled {
				return closure, nil
			}
			return nil, repo.ErrClosureConflict
		}
	}
	if closureWindowEnded(current.Closure, now) {
		return nil, repo.ErrClosureWindowEnded
	}
	closed := current.Closure != nil && current.Closure.State == repo.ClosureOpen
	request := revocations.LifecycleRequest{
		ID:          closureOperationID(revocations.LifecycleClosureCancel, id, revision),
		Collection:  id,
		Kind:        revocations.LifecycleClosureCancel,
		Revision:    revision,
		CancelledAt: now.UTC(),
		RecordedAt:  now.UTC(),
	}
	if closed {
		request.RequestedAt = derefTime(current.Closure.RequestedAt)
		request.NotifiedAt = derefTime(current.Closure.NotifiedAt)
		request.DeadlineAt = derefTime(current.Closure.DeadlineAt)
	}
	if err := svc.recordAndApplyLifecycle(ctx, request, func(revocations.LifecycleOperation, bool) error {
		return nil
	}); err != nil {
		return nil, closureJournalError(err)
	}
	updated, err := svc.repos.Groups.GroupByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return updated.Closure, nil
}

func closureWindowEnded(closure *repo.GroupClosure, now time.Time) bool {
	if closure == nil || closure.State == repo.ClosureCancelled || closure.RequestedAt == nil {
		return false
	}
	return closure.DeadlineAt == nil || !now.Before(*closure.DeadlineAt)
}

func closureOperationID(kind revocations.LifecycleKind, id uuid.UUID, revision int64) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(string(kind)+":"+id.String()+":"+strconv.FormatInt(revision, 10)))
}

func derefTime(value *time.Time) time.Time {
	if value == nil {
		return time.Time{}
	}
	return *value
}

func closureJournalError(err error) error {
	if errors.Is(err, revocations.ErrConflict) {
		return repo.ErrClosureConflict
	}
	return err
}

// recordAndApplyLifecycle writes one lifecycle operation to the independent
// journal and then applies it while holding the collection's exclusive
// issuance fence, so an in-flight response cannot be issued between the two.
// A failed apply keeps the collection closed until a repair replays the
// committed operation.
func (svc *GroupService) recordAndApplyLifecycle(ctx context.Context, request revocations.LifecycleRequest, apply func(revocations.LifecycleOperation, bool) error) error {
	r := svc.revocations
	if r == nil {
		return errNoLifecycleJournal
	}
	if request.RecordedAt.IsZero() {
		request.RecordedAt = time.Now().UTC()
	}
	scope := r.scope(request.Collection)
	scope.writer.Lock()
	defer scope.writer.Unlock()
	scope.blocked.Store(true)

	journalCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := scope.issuance.Acquire(journalCtx, exclusiveIssuanceFence); err != nil {
		// Nothing was written, so the collection can reopen.
		log.Warn().Err(err).Str("collection_id", request.Collection.String()).
			Msg("lifecycle operation could not take the issuance fence")
		scope.blocked.Store(false)
		return revocationUnavailable()
	}
	defer scope.issuance.Release(exclusiveIssuanceFence)

	operation, replay, err := r.journal.RecordLifecycle(journalCtx, request)
	if err != nil {
		if errors.Is(err, revocations.ErrConflict) {
			scope.blocked.Store(false)
			return err
		}
		// The commit may have landed even though the response was lost. Keep
		// the collection closed and let the next access resolve the stream.
		scope.needsReplay.Store(true)
		return err
	}
	if err := apply(operation, replay); err != nil {
		log.Error().Err(err).Str("collection_id", request.Collection.String()).
			Str("kind", string(request.Kind)).Int64("position", operation.Position).
			Msg("lifecycle operation callback failed")
		scope.needsReplay.Store(true)
		return revocationUnavailable()
	}
	if err := svc.applyLifecycleOperation(journalCtx, operation); err != nil {
		log.Error().Err(err).Str("collection_id", request.Collection.String()).
			Str("kind", string(request.Kind)).Int64("position", operation.Position).
			Msg("lifecycle operation could not be applied locally")
		scope.needsReplay.Store(true)
		return revocationUnavailable()
	}
	scope.lifecycle.Store(operation.Position)
	scope.needsReplay.Store(false)
	scope.blocked.Store(false)
	return nil
}
