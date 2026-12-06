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
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"golang.org/x/sync/semaphore"
)

var (
	errRevocationUnavailable = errors.New("collection access could not be verified against the revocation journal")
	ErrMembershipRegranted   = errors.New("membership was granted again after the original revocation; start a new removal")
)

const collectionFenceCapacity = 1 << 32

type membershipRevocations struct {
	journal *revocations.Journal
	scopes  sync.Map // collection ID -> *revocationScope
}

type revocationScope struct {
	writer      sync.Mutex
	issuance    *semaphore.Weighted
	pending     revocations.Request // protected by writer
	blocked     atomic.Bool
	needsReplay atomic.Bool
	position    atomic.Int64
}

func (r *membershipRevocations) scope(id uuid.UUID) *revocationScope {
	if value, ok := r.scopes.Load(id); ok {
		return value.(*revocationScope)
	}
	value, _ := r.scopes.LoadOrStore(id, &revocationScope{
		issuance: semaphore.NewWeighted(collectionFenceCapacity),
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
		if err := svc.applyRevocations(ctx, r, id); err != nil {
			scope := r.scope(id)
			scope.blocked.Store(true)
			scope.needsReplay.Store(true)
			log.Error().Err(err).Str("collection_id", id.String()).Msg("membership revocation replay left the collection closed")
		}
	}
	svc.revocations = r
	return nil
}

func (svc *GroupService) applyRevocations(ctx context.Context, r *membershipRevocations, id uuid.UUID) error {
	scope := r.scope(id)
	return r.journal.Apply(ctx, id, scope.position.Load(), func(op revocations.Operation) error {
		if err := svc.repos.Groups.ApplyMembershipRevocation(ctx, id, op.Member, op.Membership); err != nil {
			return err
		}
		scope.position.Store(op.Position)
		return nil
	})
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
	scope.pending = request
	journalCtx, cancel := context.WithTimeout(ctx.Context, 10*time.Second)
	defer cancel()
	// If a PostgreSQL connection drops while a response is being written,
	// its database locks can disappear before the handler exits. Retain a
	// local fence so a retry on this process still waits for that issuance.
	if err := scope.issuance.Acquire(journalCtx, collectionFenceCapacity); err != nil {
		return revocationUnavailable()
	}
	defer scope.issuance.Release(collectionFenceCapacity)

	operation, replayed, err := r.journal.Record(journalCtx, request, func() (uuid.UUID, error) {
		return svc.repos.Groups.RevocableMembership(journalCtx, ctx.GID, member)
	})
	if errors.Is(err, revocations.ErrConflict) || ent.IsNotFound(err) {
		scope.pending = revocations.Request{}
		scope.blocked.Store(false)
		return validate.NewRequestError(err, revocationRejectionStatus(err))
	}
	if err != nil {
		log.Error().Err(err).Str("collection_id", ctx.GID.String()).Str("operation_id", operationID.String()).
			Msg("membership revocation is unconfirmed; retry the same operation")
		return revocationUnavailable()
	}
	// Once durable, the operation no longer needs in-memory retry state; a
	// later repair or exact retry can read it from the journal.
	scope.pending = revocations.Request{}
	if err = svc.applyRevocations(journalCtx, r, ctx.GID); err != nil {
		scope.needsReplay.Store(true)
		log.Error().Err(err).Str("collection_id", ctx.GID.String()).Str("operation_id", operationID.String()).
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
			log.Warn().Err(lookupErr).Str("collection_id", ctx.GID.String()).
				Msg("could not check for a membership granted after the replayed revocation")
		}
	}
	return nil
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
		if scope.blocked.Load() || !scope.issuance.TryAcquire(1) {
			continue
		}
		defer scope.issuance.Release(1)
		candidates = append(candidates, id)
	}
	entered := false
	err := r.journal.Read(ctx, candidates, func(positions map[uuid.UUID]int64) error {
		entered = true
		verified := make(map[uuid.UUID]bool, len(positions))
		for id, position := range positions {
			scope := r.scope(id)
			verified[id] = !scope.blocked.Load() && scope.position.Load() == position
		}
		return serve(verified)
	})
	if err != nil && !entered {
		log.Error().Err(err).Msg("collection access could not be verified")
		return revocationUnavailable()
	}
	return err
}

// repairScopes retries a durable revocation whose local application failed,
// such as during startup replay. Only a blocked scope is touched, so ordinary
// requests neither wait nor write. A successful repair reopens reads.
func (svc *GroupService) repairScopes(ctx context.Context, r *membershipRevocations, ids []uuid.UUID) {
	for _, id := range ids {
		scope := r.scope(id)
		if !scope.needsReplay.Load() || !scope.writer.TryLock() {
			continue
		}
		repairCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := svc.applyRevocations(repairCtx, r, id)
		cancel()
		if err != nil {
			log.Warn().Err(err).Str("collection_id", id.String()).Msg("membership revocation repair is still pending")
		} else {
			scope.blocked.Store(false)
			scope.needsReplay.Store(false)
		}
		scope.writer.Unlock()
	}
}

func (svc *GroupService) ReadVerifiedCollection(ctx context.Context, id uuid.UUID, serve func() error) error {
	return svc.readVerifiedCollections(ctx, []uuid.UUID{id}, func(verified map[uuid.UUID]bool) error {
		if !verified[id] {
			return revocationUnavailable()
		}
		return serve()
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
