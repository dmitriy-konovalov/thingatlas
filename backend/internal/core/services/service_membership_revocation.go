package services

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"golang.org/x/sync/semaphore"
)

var (
	errRevocationUnavailable = errors.New("collection access could not be verified against the revocation journal")
	ErrMembershipRegranted   = errors.New("membership was granted again after the original revocation; start a new removal")
)

// exclusiveIssuanceFence is the whole capacity of a scope's semaphore.
// Acquiring all of it takes the issuance lock exclusively; each ordinary read
// acquires one unit. The size only needs to exceed the maximum number of
// concurrent reads in one process.
const exclusiveIssuanceFence = 1 << 32

type membershipRevocations struct {
	journal *revocations.Journal
	scopes  sync.Map // collection ID -> *revocationScope
}

type revocationScope struct {
	writer      sync.Mutex
	issuance    *semaphore.Weighted
	pending     revocations.Request // protected by writer
	unconfirmed atomic.Bool         // an in-memory pending request needs resolution
	blocked     atomic.Bool
	needsReplay atomic.Bool
	position    atomic.Int64
	lifecycle   atomic.Int64
}

// setPending records an unconfirmed operation. The caller must hold writer.
func (s *revocationScope) setPending(request revocations.Request) {
	s.pending = request
	s.unconfirmed.Store(true)
}

// clearPending forgets an operation that is either durable or no longer
// relevant. The caller must hold writer.
func (s *revocationScope) clearPending() {
	s.pending = revocations.Request{}
	s.unconfirmed.Store(false)
}

func (r *membershipRevocations) scope(id uuid.UUID) *revocationScope {
	if value, ok := r.scopes.Load(id); ok {
		return value.(*revocationScope)
	}
	value, _ := r.scopes.LoadOrStore(id, &revocationScope{
		issuance: semaphore.NewWeighted(exclusiveIssuanceFence),
	})
	return value.(*revocationScope)
}

// StartMembershipRevocations reconciles the working database with the
// independent journal before the server handles requests. A collection that
// cannot be reconciled remains closed; if we cannot enumerate the journal at
// all, startup fails.
func (svc *GroupService) StartMembershipRevocations(ctx context.Context, journal *revocations.Journal) error {
	r := &membershipRevocations{journal: journal}
	collections, err := journal.Collections(ctx)
	if err != nil {
		return err
	}
	for _, id := range collections {
		if err := svc.applyCollectionRevocations(ctx, r, id); err != nil {
			scope := r.scope(id)
			scope.blocked.Store(true)
			scope.needsReplay.Store(true)
			log.Error().Str("event", oplog.EventHostedMembershipRevocation).Str("error_type", oplog.ErrorType(err)).Str("collection_id", id.String()).Msg("membership revocation replay left the collection closed")
		}
	}
	svc.revocations = r
	if svc.restore != nil {
		svc.restore.SetOfflineJournal(journal)
	}
	if epoch, epochErr := journal.Epoch(ctx); epochErr == nil && epoch != "" {
		if err := svc.repos.Offline.SyncEpoch(ctx, epoch); err != nil {
			log.Warn().Str("event", oplog.EventHostedMembershipRevocation).
				Str("error_type", oplog.ErrorType(err)).
				Msg("could not synchronize offline replay epoch from the journal")
		}
	} else if epochErr != nil {
		log.Warn().Str("event", oplog.EventHostedMembershipRevocation).
			Str("error_type", oplog.ErrorType(epochErr)).
			Msg("could not read offline replay epoch from the journal")
	}
	// Finish cleanups that were already durable before the restart. Failure
	// leaves the collection closed and pending, never serving data.
	if err := svc.RunCollectionDeletionSweep(ctx); err != nil {
		log.Warn().Str("event", oplog.EventHostedMembershipRevocation).Str("error_type", oplog.ErrorType(err)).Msg("collection deletion cleanup is still pending")
	}
	return nil
}

func (svc *GroupService) applyCollectionRevocations(ctx context.Context, r *membershipRevocations, id uuid.UUID) error {
	scope := r.scope(id)
	// Apply the lifecycle stream first so a replayed invitation acceptance can
	// restore the membership it created, then let the revocation stream remove
	// that exact membership incarnation. The streams have independent
	// positions, and the revocation is the later authority when a backup
	// predates both: applying it first would let the acceptance replay recreate
	// a membership that was removed afterwards.
	if err := r.journal.ApplyLifecycle(ctx, id, scope.lifecycle.Load(), func(op revocations.LifecycleOperation) error {
		if err := svc.applyLifecycleOperation(ctx, op); err != nil {
			return err
		}
		scope.lifecycle.Store(op.Position)
		return nil
	}); err != nil {
		return err
	}
	return r.journal.Apply(ctx, id, scope.position.Load(), func(op revocations.Operation) error {
		if err := svc.repos.Groups.ApplyMembershipRevocation(ctx, id, op.Member, op.Membership); err != nil {
			return err
		}
		scope.position.Store(op.Position)
		return nil
	})
}

// applyLifecycleOperation restores one confirmed collection lifecycle effect
// on the working database. Every effect is idempotent and ordered by journal
// position, so an exact retry or a replay after an older restore is safe.
func (svc *GroupService) applyLifecycleOperation(ctx context.Context, op revocations.LifecycleOperation) error {
	switch op.Kind {
	case revocations.LifecycleClosureClose, revocations.LifecycleClosureCancel:
		event := repo.ClosureJournalEvent{
			Revision:    op.Revision,
			RequestedAt: op.RequestedAt,
			NotifiedAt:  op.NotifiedAt,
			DeadlineAt:  op.DeadlineAt,
		}
		if !op.CancelledAt.IsZero() {
			cancelledAt := op.CancelledAt
			event.CancelledAt = &cancelledAt
		}
		return svc.repos.Groups.ApplyHostedClosure(ctx, op.Collection, event)
	case revocations.LifecycleEarlyDeletionConfirm:
		return svc.repos.Groups.ConfirmEarlyCollectionDeletion(ctx, op.Collection, op.RecordedAt)
	case revocations.LifecycleCollectionDelete:
		reason := op.Reason
		if reason == "" {
			reason = repo.CollectionDeletionWindowEnded
		}
		_, err := svc.repos.Groups.ConfirmCollectionDeletion(
			ctx, op.Collection, op.ID, reason, op.RequestedAt, op.RecordedAt,
		)
		return err
	case revocations.LifecycleInvitationRevoke:
		at := op.RecordedAt
		if !op.CancelledAt.IsZero() {
			at = op.CancelledAt
		}
		return svc.repos.Groups.InvitationApplyRevocation(ctx, op.Collection, op.InvitationID, at)
	case revocations.LifecyclePreparationCancel:
		if err := svc.repos.Groups.CancelPreparedCollection(ctx, op.Collection); err != nil &&
			!errors.Is(err, repo.ErrPreparationNotPending) {
			return err
		}
		return nil
	case revocations.LifecycleInvitationUse:
		return svc.repos.Groups.InvitationApplyUse(ctx, repo.InvitationUse{
			InvitationID: op.InvitationID,
			GroupID:      op.Collection,
			UserID:       op.UserID,
			MembershipID: op.MembershipID,
			Role:         op.Role,
			Preparation:  op.Role == usergroup.RoleOwner.String(),
			Now:          op.RecordedAt,
		})
	default:
		return nil
	}
}

func (svc *GroupService) HasMembershipJournal() bool {
	return svc.revocations != nil
}

// RevokeMembership confirms a hosted revocation only once the original
// operation is durable and applied to the working database.
func (svc *GroupService) RevokeMembership(ctx Context, member, operationID uuid.UUID) error {
	if err := svc.requireOwner(ctx); err != nil {
		return err
	}
	if member == uuid.Nil || member == ctx.UID || operationID == uuid.Nil {
		return validate.NewRequestError(errors.New("valid member and operation IDs are required"), http.StatusBadRequest)
	}
	r := svc.revocations
	if r == nil {
		return revocationUnavailable()
	}

	request := revocations.Request{ID: operationID, Collection: ctx.GID, Actor: ctx.UID, Member: member}
	scope := r.scope(ctx.GID)
	scope.writer.Lock()
	defer scope.writer.Unlock()

	if scope.pending.ID == operationID && scope.pending != request {
		return validate.NewRequestError(revocations.ErrConflict, http.StatusConflict)
	}
	if scope.pending.ID != uuid.Nil && scope.pending != request {
		return revocationUnavailable()
	}
	scope.blocked.Store(true)
	scope.setPending(request)
	journalCtx, cancel := context.WithTimeout(ctx.Context, 10*time.Second)
	defer cancel()
	// If a PostgreSQL connection drops while a response is being written,
	// its database locks can disappear before the handler exits. Retain a
	// local fence so a retry on this process still waits for that issuance.
	if err := scope.issuance.Acquire(journalCtx, exclusiveIssuanceFence); err != nil {
		// No journal call was made, so the collection cannot have an
		// unrecorded restriction. Reopen it immediately.
		scope.clearPending()
		scope.blocked.Store(false)
		return revocationUnavailable()
	}
	defer scope.issuance.Release(exclusiveIssuanceFence)

	operation, replayed, err := svc.recordRevocation(journalCtx, r, request)
	if errors.Is(err, revocations.ErrConflict) || ent.IsNotFound(err) {
		scope.clearPending()
		scope.blocked.Store(false)
		return validate.NewRequestError(err, revocationRejectionStatus(err))
	}
	if err != nil {
		log.Error().Str("event", oplog.EventHostedMembershipRevocation).Str("error_type", oplog.ErrorType(err)).Str("collection_id", ctx.GID.String()).Str("operation_id", operationID.String()).
			Msg("membership revocation is unconfirmed; the next access retries the same operation")
		return revocationUnavailable()
	}
	// Once durable, the operation no longer needs in-memory retry state; a
	// later repair or exact retry can read it from the journal.
	scope.clearPending()
	if err = svc.applyCollectionRevocations(journalCtx, r, ctx.GID); err != nil {
		scope.needsReplay.Store(true)
		log.Error().Str("event", oplog.EventHostedMembershipRevocation).Str("error_type", oplog.ErrorType(err)).Str("collection_id", ctx.GID.String()).Str("operation_id", operationID.String()).
			Msg("membership revocation applied too late; retry or wait for repair")
		return revocationUnavailable()
	}
	scope.blocked.Store(false)
	scope.needsReplay.Store(false)
	if replayed {
		current, lookupErr := svc.repos.Groups.RevocableMembership(journalCtx, ctx.GID, member)
		if lookupErr == nil && current != operation.Membership {
			return validate.NewRequestError(ErrMembershipRegranted, http.StatusConflict)
		}
		if lookupErr != nil && !ent.IsNotFound(lookupErr) {
			log.Warn().Str("event", oplog.EventHostedMembershipRevocation).Str("error_type", oplog.ErrorType(lookupErr)).Str("collection_id", ctx.GID.String()).
				Msg("could not check for a membership granted after the replayed revocation")
		}
	}
	return nil
}

// recordRevocation writes the operation to the journal. The working membership
// is looked up inside the journal transaction so its collection lock covers the
// lookup and the append.
func (svc *GroupService) recordRevocation(ctx context.Context, r *membershipRevocations, request revocations.Request) (revocations.Operation, bool, error) {
	return r.journal.Record(ctx, request, func() (uuid.UUID, error) {
		return svc.repos.Groups.RevocableMembership(ctx, request.Collection, request.Member)
	})
}

func revocationRejectionStatus(err error) int {
	if errors.Is(err, revocations.ErrConflict) {
		return http.StatusConflict
	}
	return http.StatusNotFound
}

func revocationUnavailable() error {
	return validate.NewRequestError(errRevocationUnavailable, http.StatusServiceUnavailable)
}

// readVerifiedCollections holds the journal fence while issuing collection
// data. The callback can issue data only for the independently verified scopes.
func (svc *GroupService) readVerifiedCollections(ctx context.Context, ids []uuid.UUID, serve func(map[uuid.UUID]bool) error) error {
	r := svc.revocations
	if r == nil {
		verified := make(map[uuid.UUID]bool, len(ids))
		for _, id := range ids {
			verified[id] = true
		}
		return serve(verified)
	}
	ids = slices.Clone(ids)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	svc.repairScopes(ctx, r, ids)
	candidates := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		scope := r.scope(id)
		if scope.blocked.Load() {
			log.Warn().Str("event", oplog.EventHostedMembershipRevocation).Str("collection_id", id.String()).Msg("collection is closed by an unapplied journal operation")
			continue
		}
		if !scope.issuance.TryAcquire(1) {
			log.Warn().Str("event", oplog.EventHostedMembershipRevocation).Str("collection_id", id.String()).Msg("collection issuance is in progress during verification")
			continue
		}
		defer scope.issuance.Release(1)
		candidates = append(candidates, id)
	}
	entered := false
	err := r.journal.ReadPositions(ctx, candidates, func(positions map[uuid.UUID]revocations.Positions) error {
		entered = true
		verified := make(map[uuid.UUID]bool, len(positions))
		for id, position := range positions {
			scope := r.scope(id)
			ok := !scope.blocked.Load() &&
				scope.position.Load() == position.Revocation &&
				scope.lifecycle.Load() == position.Lifecycle
			verified[id] = ok
			if !ok {
				log.Warn().Str("event", oplog.EventHostedMembershipRevocation).Str("collection_id", id.String()).
					Bool("blocked", scope.blocked.Load()).
					Int64("applied_revocation", scope.position.Load()).
					Int64("journal_revocation", position.Revocation).
					Int64("applied_lifecycle", scope.lifecycle.Load()).
					Int64("journal_lifecycle", position.Lifecycle).
					Msg("collection journal position does not match the applied state")
			}
		}
		return serve(verified)
	})
	if err != nil && !entered {
		log.Error().Str("event", oplog.EventHostedMembershipRevocation).Str("error_type", oplog.ErrorType(err)).Msg("collection access could not be verified")
		return revocationUnavailable()
	}
	return err
}

// repairScopes resolves a scope that was closed by a durable operation whose
// local apply failed, or by an operation whose journal record is still
// unconfirmed. Only such a scope is touched, so ordinary requests neither wait
// nor write. A successful repair reopens reads.
func (svc *GroupService) repairScopes(ctx context.Context, r *membershipRevocations, ids []uuid.UUID) {
	for _, id := range ids {
		scope := r.scope(id)
		if !scope.needsReplay.Load() && !scope.unconfirmed.Load() {
			continue
		}
		if !scope.writer.TryLock() {
			continue
		}
		repairCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var err error
		if scope.needsReplay.Load() {
			err = svc.applyCollectionRevocations(repairCtx, r, id)
			if err == nil {
				scope.needsReplay.Store(false)
			}
		}
		// An apply failure and an unconfirmed record can coexist when a new
		// operation was attempted before the earlier one repaired. Resolve both
		// before reopening, otherwise a committed-but-unconfirmed record could
		// be hidden by the earlier apply succeeding.
		if err == nil && scope.unconfirmed.Load() {
			if scope.pending.ID != uuid.Nil {
				err = svc.repairPending(repairCtx, r, scope)
			} else {
				scope.unconfirmed.Store(false)
			}
		}
		cancel()
		if err != nil {
			log.Warn().Str("event", oplog.EventHostedMembershipRevocation).Str("error_type", oplog.ErrorType(err)).Str("collection_id", id.String()).Msg("membership revocation repair is still pending")
		} else if !scope.needsReplay.Load() && !scope.unconfirmed.Load() {
			scope.blocked.Store(false)
		}
		scope.writer.Unlock()
	}
}

// repairPending retries an operation that was not confirmed on the original
// request. Reusing the operation ID lets the journal resolve a commit whose
// response was lost; if the member is already gone the collection reopens.
func (svc *GroupService) repairPending(ctx context.Context, r *membershipRevocations, scope *revocationScope) error {
	request := scope.pending
	if request.ID == uuid.Nil {
		scope.clearPending()
		scope.blocked.Store(false)
		return nil
	}
	if err := scope.issuance.Acquire(ctx, exclusiveIssuanceFence); err != nil {
		return err
	}
	defer scope.issuance.Release(exclusiveIssuanceFence)

	operation, replayed, err := svc.recordRevocation(ctx, r, request)
	if errors.Is(err, revocations.ErrConflict) {
		return err
	}
	if ent.IsNotFound(err) {
		// The member is already gone, so the intended effect holds.
		scope.clearPending()
		scope.blocked.Store(false)
		return nil
	}
	if err != nil {
		return err
	}
	scope.clearPending()
	if err := svc.applyCollectionRevocations(ctx, r, request.Collection); err != nil {
		scope.needsReplay.Store(true)
		return err
	}
	scope.blocked.Store(false)
	scope.needsReplay.Store(false)
	if replayed {
		current, lookupErr := svc.repos.Groups.RevocableMembership(ctx, request.Collection, request.Member)
		if lookupErr == nil && current != operation.Membership {
			log.Warn().Str("event", oplog.EventHostedMembershipRevocation).Str("collection_id", request.Collection.String()).
				Msg("an earlier revocation was resolved after a newer membership was granted; the newer membership stays")
		}
		if lookupErr != nil && !ent.IsNotFound(lookupErr) {
			log.Warn().Str("event", oplog.EventHostedMembershipRevocation).Str("error_type", oplog.ErrorType(lookupErr)).Str("collection_id", request.Collection.String()).
				Msg("could not check for a membership granted after the replayed revocation")
		}
	}
	return nil
}

func (svc *GroupService) ReadVerifiedCollection(ctx context.Context, id uuid.UUID, serve func() error) error {
	return svc.readVerifiedCollections(ctx, []uuid.UUID{id}, func(verified map[uuid.UUID]bool) error {
		if !verified[id] {
			return revocationUnavailable()
		}
		return serve()
	})
}

// CheckVerifiedCollection verifies and repairs a collection's journal state
// without holding the issuance fence for the caller's later work.
func (svc *GroupService) CheckVerifiedCollection(ctx context.Context, id uuid.UUID) error {
	if !svc.HasMembershipJournal() {
		return nil
	}
	return svc.readVerifiedCollections(ctx, []uuid.UUID{id}, func(verified map[uuid.UUID]bool) error {
		if !verified[id] {
			return revocationUnavailable()
		}
		return nil
	})
}

// ReadVerifiedMemberships filters even account responses so a stale session
// snapshot cannot advertise membership in an unavailable collection.
func (svc *GroupService) ReadVerifiedMemberships(ctx context.Context, user repo.UserOut, serve func(repo.UserOut) error) error {
	if !svc.HasMembershipJournal() {
		return serve(user)
	}
	return svc.readVerifiedCollections(ctx, user.GroupIDs, func(verified map[uuid.UUID]bool) error {
		current := user
		current.GroupIDs = make([]uuid.UUID, 0, len(verified))
		current.DefaultGroupID = uuid.Nil
		for _, id := range user.GroupIDs {
			if !verified[id] {
				continue
			}
			member, err := svc.repos.Groups.IsMember(ctx, id, user.ID)
			if err != nil {
				return err
			}
			if member {
				current.GroupIDs = append(current.GroupIDs, id)
				if id == user.DefaultGroupID {
					current.DefaultGroupID = id
				}
			}
		}
		return serve(current)
	})
}
