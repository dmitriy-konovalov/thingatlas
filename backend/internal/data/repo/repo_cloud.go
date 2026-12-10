package repo

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/groupinvitationtoken"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/predicate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/user"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

// CollectionClosureWindowDays is the owner's export window after the operator
// records closure and notification. It is a calendar-day window, so a closure
// notified on the last day of a month ends on the same day thirty calendar
// days later rather than after a fixed number of hours.
const CollectionClosureWindowDays = 30

var (
	ErrClosureConflict       = errors.New("closure revision conflicts with a different action or notification")
	ErrClosureWindowEnded    = errors.New("collection closure export window has ended")
	ErrMemberAccountExists   = errors.New("sign in to accept the member invitation")
	ErrCollectionUnavailable = errors.New("collection is not available for ordinary use")
)

// ClosureState is the owner-visible state of a collection closure.
type ClosureState string

const (
	ClosureOpen      ClosureState = "open"
	ClosureExpired   ClosureState = "expired"
	ClosureCancelled ClosureState = "cancelled"
)

// GroupClosure is the confirmed closure state exposed on a collection.
// Self-hosted collections never have one.
type GroupClosure struct {
	State       ClosureState `json:"state"                 enums:"open,expired,cancelled"`
	Revision    int64        `json:"revision"`
	RequestedAt *time.Time   `json:"requestedAt,omitempty"`
	NotifiedAt  *time.Time   `json:"notifiedAt,omitempty"`
	DeadlineAt  *time.Time   `json:"deadlineAt,omitempty"`
	CancelledAt *time.Time   `json:"cancelledAt,omitempty"`
}

func closureFromGroup(g *ent.Group, now time.Time) *GroupClosure {
	if g.ClosureRequestedAt == nil {
		return nil
	}
	closure := &GroupClosure{
		Revision:    g.ClosureRevision,
		RequestedAt: g.ClosureRequestedAt,
		NotifiedAt:  g.ClosureNotifiedAt,
		DeadlineAt:  g.ClosureDeadlineAt,
		CancelledAt: g.ClosureCancelledAt,
	}
	switch {
	case g.ClosureCancelledAt != nil:
		closure.State = ClosureCancelled
	case g.ClosureDeadlineAt == nil || !now.Before(*g.ClosureDeadlineAt):
		closure.State = ClosureExpired
	default:
		closure.State = ClosureOpen
	}
	return closure
}

// HostedCollectionUsable reports whether a hosted collection permits ordinary
// use now. The owner's fresh enabled commercial scope is required in addition
// to an owner membership and the absence of an active closure. Self-hosted
// collections are not hosted and are never restricted by commercial rights.
func (r *GroupRepository) HostedCollectionUsable(ctx context.Context, id uuid.UUID) (bool, error) {
	hosted, err := r.db.Group.Query().Where(group.ID(id), hostedCollectionUsable()).Exist(ctx)
	if err != nil || !hosted {
		return false, err
	}
	owner, err := ownerOfGroup(ctx, r.db.UserGroup.Query(), id)
	if ent.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	snapshot, err := snapshotForIdentity(ctx, r.db.CommercialSnapshot.Query(), owner)
	if err != nil {
		return false, err
	}
	return snapshotUsable(ctx, r.db.RestoreRun, snapshot, time.Now())
}

// SetHostedClosure records a confirmed closure and the notification that
// starts the owner's thirty-day export window. Revisions order actions: a stale
// close is ignored, an exact repeat is safe, and the same revision cannot
// change the notification or action. A later revision may close a cancelled
// collection again.
func (r *GroupRepository) SetHostedClosure(ctx context.Context, id uuid.UUID, revision int64, notifiedAt time.Time) (*GroupClosure, error) {
	if revision < 1 {
		return nil, ErrClosureConflict
	}
	now := time.Now()
	notifiedAt = notifiedAt.UTC()
	deadlineAt := notifiedAt.AddDate(0, 0, CollectionClosureWindowDays)

	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	hosted := group.And(group.ID(id), group.HostedEQ(true), group.DeletionConfirmedAtIsNil())
	g, err := tx.Group.Query().Where(hosted).Only(ctx)
	if err != nil {
		return nil, err
	}
	if revision <= g.ClosureRevision {
		return closedOrConflicted(g, revision, notifiedAt, now)
	}
	if g.ClosureRequestedAt != nil && g.ClosureCancelledAt == nil &&
		(g.ClosureDeadlineAt == nil || !now.Before(*g.ClosureDeadlineAt)) {
		return nil, ErrClosureWindowEnded
	}

	n, err := tx.Group.Update().
		Where(hosted, group.ClosureRevisionLT(revision)).
		SetClosureRevision(revision).
		SetClosureRequestedAt(now).
		SetClosureNotifiedAt(notifiedAt).
		SetClosureDeadlineAt(deadlineAt).
		ClearClosureCancelledAt().
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		// A concurrent request applied a different state between the read and
		// the conditional update. Resolve it with the same revision rules.
		g, err = tx.Group.Query().Where(group.ID(id), group.HostedEQ(true)).Only(ctx)
		if err != nil {
			return nil, err
		}
		if g.DeletionConfirmedAt != nil {
			return nil, ErrCollectionDeletionNotEligible
		}
		return closedOrConflicted(g, revision, notifiedAt, now)
	}
	g, err = tx.Group.Query().Where(hosted).Only(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return closureFromGroup(g, now), nil
}

// closedOrConflicted resolves a close request whose revision is already
// recorded. A lower revision is stale and returns the current state; the same
// revision is accepted only when it repeats the active notification.
func closedOrConflicted(g *ent.Group, revision int64, notifiedAt, now time.Time) (*GroupClosure, error) {
	if revision < g.ClosureRevision {
		return closureFromGroup(g, now), nil
	}
	if g.ClosureRequestedAt != nil && g.ClosureCancelledAt == nil &&
		g.ClosureNotifiedAt != nil && g.ClosureNotifiedAt.Equal(notifiedAt) {
		return closureFromGroup(g, now), nil
	}
	return nil, ErrClosureConflict
}

// CancelHostedClosure withdraws an active closure before its export window
// ends. Revisions order actions, so a delayed cancellation cannot withdraw a
// newer closure. A repeated cancellation at the same revision is safe.
// Cancelling after the window has ended is refused because deletion is then
// the only remaining outcome.
func (r *GroupRepository) CancelHostedClosure(ctx context.Context, id uuid.UUID, revision int64) (*GroupClosure, error) {
	if revision < 1 {
		return nil, ErrClosureConflict
	}
	now := time.Now()

	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	hosted := group.And(group.ID(id), group.HostedEQ(true), group.DeletionConfirmedAtIsNil())
	g, err := tx.Group.Query().Where(hosted).Only(ctx)
	if err != nil {
		return nil, err
	}
	if revision <= g.ClosureRevision {
		return cancelledOrConflicted(g, revision, now)
	}
	active := g.ClosureRequestedAt != nil && g.ClosureCancelledAt == nil
	if active && (g.ClosureDeadlineAt == nil || !now.Before(*g.ClosureDeadlineAt)) {
		return nil, ErrClosureWindowEnded
	}

	update := tx.Group.Update().
		Where(hosted, group.ClosureRevisionLT(revision)).
		SetClosureRevision(revision)
	if active {
		update = update.
			Where(group.ClosureRequestedAtNotNil(), group.ClosureCancelledAtIsNil(),
				group.ClosureDeadlineAtGT(now)).
			SetClosureCancelledAt(now)
	}
	n, err := update.Save(ctx)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		g, err = tx.Group.Query().Where(group.ID(id), group.HostedEQ(true)).Only(ctx)
		if err != nil {
			return nil, err
		}
		if g.DeletionConfirmedAt != nil {
			return nil, ErrCollectionDeletionNotEligible
		}
		if g.ClosureRequestedAt != nil && g.ClosureCancelledAt == nil &&
			(g.ClosureDeadlineAt == nil || !now.Before(*g.ClosureDeadlineAt)) {
			return nil, ErrClosureWindowEnded
		}
		return cancelledOrConflicted(g, revision, now)
	}
	g, err = tx.Group.Query().Where(hosted).Only(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return closureFromGroup(g, now), nil
}

// cancelledOrConflicted resolves a cancellation whose revision is already
// recorded. A lower revision is stale and returns the current state; the same
// revision is accepted only when the closure is already cancelled or absent.
func cancelledOrConflicted(g *ent.Group, revision int64, now time.Time) (*GroupClosure, error) {
	if revision < g.ClosureRevision {
		return closureFromGroup(g, now), nil
	}
	if g.ClosureRequestedAt == nil || g.ClosureCancelledAt != nil {
		return closureFromGroup(g, now), nil
	}
	return nil, ErrClosureConflict
}

// ClosureJournalEvent is the exact confirmed closure state recorded in the
// independent journal. Replaying it on an older working-database copy restores
// the same notification and deadline instead of computing a new window from the
// restore time.
type ClosureJournalEvent struct {
	Revision    int64
	RequestedAt time.Time
	NotifiedAt  time.Time
	DeadlineAt  time.Time
	CancelledAt *time.Time
}

// ApplyHostedClosure applies one journal-confirmed closure or cancellation.
// Only a higher revision changes the working state, so an exact retry and a
// late replay are safe and a delayed close cannot reopen a cancellation.
func (r *GroupRepository) ApplyHostedClosure(ctx context.Context, id uuid.UUID, event ClosureJournalEvent) error {
	hosted := group.And(group.ID(id), group.HostedEQ(true))
	g, err := r.db.Group.Query().Where(hosted).Only(ctx)
	if ent.IsNotFound(err) {
		// A collection removed after the operation needs no replay.
		return nil
	}
	if err != nil {
		return err
	}
	if event.Revision <= g.ClosureRevision {
		return nil
	}
	update := r.db.Group.Update().
		Where(hosted, group.ClosureRevisionLT(event.Revision)).
		SetClosureRevision(event.Revision)
	if event.RequestedAt.IsZero() {
		update = update.ClearClosureRequestedAt()
	} else {
		update = update.SetClosureRequestedAt(event.RequestedAt)
	}
	if event.NotifiedAt.IsZero() {
		update = update.ClearClosureNotifiedAt()
	} else {
		update = update.SetClosureNotifiedAt(event.NotifiedAt)
	}
	if event.DeadlineAt.IsZero() {
		update = update.ClearClosureDeadlineAt()
	} else {
		update = update.SetClosureDeadlineAt(event.DeadlineAt)
	}
	if event.CancelledAt != nil {
		update = update.SetClosureCancelledAt(*event.CancelledAt)
	} else {
		update = update.ClearClosureCancelledAt()
	}
	n, err := update.Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		// A concurrent higher revision won; the journal replay must not
		// overwrite it.
		return nil
	}
	return nil
}

// ExportWindowOpen reports whether a collection may create or download an
// export now. Collections without an active closure are always allowed. A
// cancelled closure no longer restricts exports, while an active closure
// stops them at its deadline even when an archive was already built.
func (r *GroupRepository) ExportWindowOpen(ctx context.Context, id uuid.UUID, now time.Time) (bool, error) {
	return r.db.Group.Query().
		Where(group.ID(id), collectionExportWindowOpen(now)).
		Exist(ctx)
}

// InvitationCreationAllowed reports whether the collection may issue new member
// invitations. Self-hosted collections are unrestricted. A hosted collection
// must have a fresh enabled owner scope and an owner membership, so an
// inactive collection can still revoke existing invitations or membership but
// cannot create new ones.
func (r *GroupRepository) InvitationCreationAllowed(ctx context.Context, id uuid.UUID) (bool, error) {
	hosted, err := r.db.Group.Query().Where(group.ID(id), group.HostedEQ(true)).Exist(ctx)
	if err != nil {
		return false, err
	}
	if !hosted {
		return true, nil
	}
	return r.HostedCollectionUsable(ctx, id)
}

func hostedCollectionUsable() predicate.Group {
	return group.And(
		group.HostedEQ(true),
		group.HasUserGroupsWith(usergroup.RoleEQ(usergroup.RoleOwner)),
		collectionHasNoActiveClosure(),
		collectionNotDeleting(),
	)
}

// collectionNotDeleting closes every path once the final ban is confirmed,
// including the owner's management and export exception.
func collectionNotDeleting() predicate.Group {
	return group.DeletionConfirmedAtIsNil()
}

// collectionHasNoActiveClosure keeps ordinary work blocked for as long as a
// confirmed closure is active. Only an explicit cancellation reopens it; an
// expired window never does.
func collectionHasNoActiveClosure() predicate.Group {
	return group.Or(group.ClosureRequestedAtIsNil(), group.ClosureCancelledAtNotNil())
}

func collectionExportWindowOpen(now time.Time) predicate.Group {
	return group.And(
		collectionNotDeleting(),
		group.Or(
			collectionHasNoActiveClosure(),
			group.ClosureDeadlineAtGT(now),
		),
	)
}

// lockUsableHostedCollection takes the collection's write lock and rechecks the
// owner's current commercial scope in the same transaction as membership
// changes. The conditional update serializes with closure updates.
func lockUsableHostedCollection(ctx context.Context, tx *ent.Tx, id uuid.UUID) error {
	n, err := tx.Group.Update().Where(group.ID(id), hostedCollectionUsable()).
		SetUpdatedAt(time.Now()).Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrCollectionUnavailable
	}
	owner, err := ownerOfGroup(ctx, tx.UserGroup.Query(), id)
	if ent.IsNotFound(err) {
		return ErrCollectionUnavailable
	}
	if err != nil {
		return err
	}
	snapshot, err := snapshotForIdentity(ctx, tx.CommercialSnapshot.Query(), owner)
	if err != nil {
		return err
	}
	usable, err := snapshotUsable(ctx, tx.RestoreRun, snapshot, time.Now())
	if err != nil {
		return err
	}
	if !usable {
		return ErrCollectionUnavailable
	}
	return nil
}

// usableRegistrationInvitation selects a live one-use invitation for the
// legacy hosted registration path.
func usableRegistrationInvitation(q *ent.GroupInvitationTokenQuery, token []byte, now time.Time) *ent.GroupInvitationTokenQuery {
	return q.Where(
		groupinvitationtoken.Token(token),
		groupinvitationtoken.ExpiresAtGT(now),
		groupinvitationtoken.UsesGT(0),
		groupinvitationtoken.RevokedAtIsNil(),
	).WithGroup()
}

func (r *GroupRepository) RegisterHostedMember(ctx context.Context, token []byte, registration UserCreate) error {
	now := time.Now()
	// Read the invitation before opening the transaction so waiting for the
	// owner acceptance lock cannot hold database locks. Registration consumes a
	// guest place, so it must serialize with journaled acceptances.
	preview, err := usableRegistrationInvitation(r.db.GroupInvitationToken.Query(), token, now).Only(ctx)
	if err != nil {
		return err
	}
	unlock, err := r.LockGuestAcceptance(ctx, preview.Edges.Group.ID)
	if err != nil {
		return err
	}
	defer unlock()

	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	invitation, err := usableRegistrationInvitation(tx.GroupInvitationToken.Query(), token, now).Only(ctx)
	if err != nil {
		return err
	}
	if invitation.RecipientIssuer != "" || invitation.RecipientSubject != "" || invitation.RecipientEmail != "" {
		// Addressed invitations are accepted only through the hosted OIDC
		// transaction, where the recipient's key or verified email is current.
		return ErrInvitationRecipientMismatch
	}
	registration.DefaultGroupID = invitation.Edges.Group.ID
	if err := lockUsableHostedCollection(ctx, tx, registration.DefaultGroupID); err != nil {
		return err
	}
	// An existing account cannot register again. Report the conflict before the
	// invitation use is consumed so the recipient can sign in and accept it.
	exists, err := tx.User.Query().Where(user.EmailEqualFold(registration.Email)).Exist(ctx)
	if err != nil {
		return err
	}
	if exists {
		return ErrMemberAccountExists
	}
	// A registration creates a new profile, so it always consumes a new
	// distinct guest place when the owner has an allowance. The check shares the
	// transaction with the insert, so a refused registration rolls back without
	// consuming the invitation.
	if err := ensureCommercialGuestPlace(ctx, tx, registration.DefaultGroupID); err != nil {
		return err
	}
	if err := consumeMemberInvitation(ctx, tx, invitation.ID); err != nil {
		return err
	}
	if _, err := insertUserWithMembership(ctx, tx, registration, nil); err != nil {
		if ent.IsConstraintError(err) {
			return ErrMemberAccountExists
		}
		return err
	}
	return tx.Commit()
}

func (r *GroupRepository) HostedMemberCanUseCollection(ctx context.Context, userID, groupID uuid.UUID) (bool, error) {
	usable, err := r.HostedCollectionUsable(ctx, groupID)
	if err != nil || !usable {
		return false, err
	}
	return r.IsMember(ctx, groupID, userID)
}

// HostedOwnerOrUsable reports whether an actor may use an owner-exempt hosted
// operation: the owner always keeps collection management and export, while a
// member needs current ordinary access. It is the shared rule for the
// owner-or-active middleware and background work started by a member.
// Self-hosted collections never reach this check.
func (r *GroupRepository) HostedOwnerOrUsable(ctx context.Context, userID, groupID uuid.UUID) (bool, error) {
	owner, err := r.IsOwnerOf(ctx, userID, groupID)
	if err != nil {
		return false, err
	}
	hosted, err := r.db.Group.Query().Where(group.ID(groupID), group.HostedEQ(true)).Exist(ctx)
	if err != nil || !hosted {
		// Self-hosted collections keep their existing owner behavior.
		return owner, nil
	}
	deleting, err := r.db.Group.Query().
		Where(group.ID(groupID), group.DeletionConfirmedAtNotNil()).
		Exist(ctx)
	if err != nil || deleting {
		return false, err
	}
	if owner {
		return true, nil
	}
	return r.HostedMemberCanUseCollection(ctx, userID, groupID)
}
