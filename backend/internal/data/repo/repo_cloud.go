package repo

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/groupinvitationtoken"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/predicate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/user"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

// CollectionClosureWindowDays is the owner's export window after the operator
// records closure and notification. It is a calendar-day window, so a closure
// notified on the last day of a month ends on the same day thirty calendar
// days later rather than after a fixed number of hours.
const CollectionClosureWindowDays = 30

var (
	ErrActivityConflict      = errors.New("revision was already accepted with different activity")
	ErrClosureConflict       = errors.New("closure revision conflicts with a different action or notification")
	ErrClosureWindowEnded    = errors.New("collection closure export window has ended")
	ErrOwnerInvitation       = errors.New("owner invitation is invalid, expired, or addressed to another account")
	ErrOwnerAccountExists    = errors.New("sign in to the account addressed by the invitation")
	ErrMemberAccountExists   = errors.New("sign in to accept the member invitation")
	ErrCollectionUnavailable = errors.New("collection is not available for ordinary use")
)

// ClosureState is the operator-facing state of a collection closure.
type ClosureState string

const (
	ClosureOpen      ClosureState = "open"
	ClosureExpired   ClosureState = "expired"
	ClosureCancelled ClosureState = "cancelled"
)

// GroupClosure is the operator-confirmed closure state exposed on a collection.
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

func invitationDigest(token string) string {
	return hex.EncodeToString(hasher.HashToken(token))
}

func subscriptionActivity(g *ent.Group) string {
	switch {
	case g.ProvisionOperation == nil:
		return ""
	case g.SubscriptionRevision == 0:
		return "unconfirmed"
	case g.SubscriptionActive:
		return "active"
	default:
		return "inactive"
	}
}

type PreparedCollection struct {
	ID               uuid.UUID
	InvitationToken  string
	Fingerprint      string
	InvitationExpiry *time.Time
}

type HostedCollectionCreate struct {
	Operation, Name, Email, Fingerprint, Token string
	ExpiresAt                                  time.Time
}

func (r *GroupRepository) FindHostedCollection(ctx context.Context, operation string) (PreparedCollection, error) {
	g, err := r.db.Group.Query().Where(group.ProvisionOperationEQ(operation)).Only(ctx)
	if err != nil {
		return PreparedCollection{}, err
	}
	return PreparedCollection{
		ID: g.ID, InvitationToken: g.OwnerInvitationToken,
		Fingerprint: g.ProvisionFingerprint, InvitationExpiry: g.OwnerInvitationExpiresAt,
	}, nil
}

func (r *GroupRepository) ReplaceExpiredOwnerInvitation(ctx context.Context, id uuid.UUID, token string, now, expiresAt time.Time) error {
	return r.db.Group.Update().
		Where(group.ID(id), group.OwnerConfirmedAtIsNil(), group.OwnerInvitationExpiresAtLTE(now)).
		SetOwnerInvitationToken(token).
		SetOwnerInvitationHash(invitationDigest(token)).
		SetOwnerInvitationExpiresAt(expiresAt).
		Exec(ctx)
}

func (r *GroupRepository) CreateHostedCollection(ctx context.Context, data HostedCollectionCreate) (PreparedCollection, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return PreparedCollection{}, err
	}
	defer func() { _ = tx.Rollback() }()

	g, err := tx.Group.Create().
		SetName(data.Name).
		SetProvisionOperation(data.Operation).
		SetProvisionFingerprint(data.Fingerprint).
		SetOwnerInvitationEmail(data.Email).
		SetOwnerInvitationToken(data.Token).
		SetOwnerInvitationHash(invitationDigest(data.Token)).
		SetOwnerInvitationExpiresAt(data.ExpiresAt).
		Save(ctx)
	if err != nil {
		return PreparedCollection{}, err
	}

	types := EntityTypeRepository{db: tx.Client()}
	for _, isLocation := range []bool{false, true} {
		if _, err := types.GetDefault(ctx, g.ID, isLocation); err != nil {
			return PreparedCollection{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return PreparedCollection{}, err
	}
	return PreparedCollection{
		ID: g.ID, InvitationToken: data.Token, Fingerprint: data.Fingerprint, InvitationExpiry: g.OwnerInvitationExpiresAt,
	}, nil
}

func (r *GroupRepository) MarkOwnerInvitationSent(ctx context.Context, id uuid.UUID, token string) error {
	// A delayed SMTP response must not clear a replacement invitation.
	return r.db.Group.Update().
		Where(group.ID(id), group.OwnerInvitationHashEQ(invitationDigest(token))).
		ClearOwnerInvitationToken().
		Exec(ctx)
}

type ConfirmedActivity struct {
	Revision int64 `json:"revision"`
	Active   bool  `json:"active"`
}

func (r *GroupRepository) SetHostedActivity(ctx context.Context, id uuid.UUID, activity ConfirmedActivity) (ConfirmedActivity, error) {
	hosted := group.And(group.ID(id), group.ProvisionOperationNotNil())
	n, err := r.db.Group.Update().
		Where(hosted, group.SubscriptionRevisionLT(activity.Revision)).
		SetSubscriptionRevision(activity.Revision).
		SetSubscriptionActive(activity.Active).
		Save(ctx)
	if err != nil || n != 0 {
		return activity, err
	}

	g, err := r.db.Group.Query().Where(hosted).Only(ctx)
	if err != nil {
		return ConfirmedActivity{}, err
	}
	if g.SubscriptionRevision == activity.Revision && g.SubscriptionActive != activity.Active {
		return ConfirmedActivity{}, ErrActivityConflict
	}
	return ConfirmedActivity{Revision: g.SubscriptionRevision, Active: g.SubscriptionActive}, nil
}

func (r *GroupRepository) HostedCollectionUsable(ctx context.Context, id uuid.UUID) (bool, error) {
	return r.db.Group.Query().Where(group.ID(id), hostedCollectionUsable()).Exist(ctx)
}

// SetHostedClosure records an operator-confirmed closure and the notification
// that starts the owner's thirty-day export window. Revisions order operator
// actions: a stale close is ignored, an exact repeat is safe, and the same
// revision cannot change the notification or action. A later revision may
// close a cancelled collection again.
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

	hosted := group.And(group.ID(id), group.ProvisionOperationNotNil())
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
		g, err = tx.Group.Query().Where(hosted).Only(ctx)
		if err != nil {
			return nil, err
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

	hosted := group.And(group.ID(id), group.ProvisionOperationNotNil())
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
		g, err = tx.Group.Query().Where(hosted).Only(ctx)
		if err != nil {
			return nil, err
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
// must have a confirmed owner and confirmed active subscription activity, so an
// inactive collection can still revoke existing invitations or membership but
// cannot create new ones.
func (r *GroupRepository) InvitationCreationAllowed(ctx context.Context, id uuid.UUID) (bool, error) {
	hosted, err := r.db.Group.Query().Where(group.ID(id), group.ProvisionOperationNotNil()).Exist(ctx)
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
		group.ProvisionOperationNotNil(), group.OwnerConfirmedAtNotNil(),
		group.SubscriptionRevisionGT(0), group.SubscriptionActiveEQ(true),
		group.HasUserGroupsWith(usergroup.RoleEQ(usergroup.RoleOwner)),
		collectionHasNoActiveClosure(),
	)
}

// collectionHasNoActiveClosure keeps ordinary work blocked for as long as a
// confirmed closure is active. Only an explicit cancellation reopens it; an
// expired window never does.
func collectionHasNoActiveClosure() predicate.Group {
	return group.Or(group.ClosureRequestedAtIsNil(), group.ClosureCancelledAtNotNil())
}

func collectionExportWindowOpen(now time.Time) predicate.Group {
	return group.Or(
		collectionHasNoActiveClosure(),
		group.ClosureDeadlineAtGT(now),
	)
}

// Keep activity and invitation acceptance in the same commit order. The
// conditional update locks the collection row until membership is committed.
func lockUsableHostedCollection(ctx context.Context, tx *ent.Tx, id uuid.UUID) error {
	n, err := tx.Group.Update().Where(group.ID(id), hostedCollectionUsable()).
		SetUpdatedAt(time.Now()).Save(ctx)
	if err == nil && n == 0 {
		return ErrCollectionUnavailable
	}
	return err
}

func (r *GroupRepository) RegisterHostedMember(ctx context.Context, token []byte, registration UserCreate) error {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	invitation, err := tx.GroupInvitationToken.Query().Where(
		groupinvitationtoken.Token(token),
		groupinvitationtoken.ExpiresAtGT(time.Now()),
		groupinvitationtoken.UsesGT(0),
	).WithGroup().Only(ctx)
	if err != nil {
		return err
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
	return r.db.Group.Query().Where(group.ID(groupID), hostedCollectionUsable(),
		group.HasUserGroupsWith(usergroup.UserID(userID)),
	).Exist(ctx)
}

func (r *GroupRepository) HostedOwnerInvitationMatches(ctx context.Context, token, email string) (bool, error) {
	return r.db.Group.Query().Where(validHostedOwnerInvitation(token, email)).Exist(ctx)
}

func validHostedOwnerInvitation(token, email string) predicate.Group {
	return group.And(
		group.OwnerInvitationHashEQ(invitationDigest(token)),
		group.OwnerInvitationEmailEQ(email),
		group.OwnerInvitationExpiresAtGT(time.Now()),
		group.OwnerConfirmedAtIsNil(),
	)
}

// ConfirmHostedOwner atomically claims the invitation for the expected recipient
// and creates the owner membership.
func (r *GroupRepository) ConfirmHostedOwner(ctx context.Context, token, email string, userID uuid.UUID, registration *UserCreate) (Group, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return Group{}, err
	}
	defer func() { _ = tx.Rollback() }()

	valid := validHostedOwnerInvitation(token, email)
	g, err := tx.Group.Query().Where(valid).Only(ctx)
	if ent.IsNotFound(err) {
		return Group{}, ErrOwnerInvitation
	}
	if err != nil {
		return Group{}, err
	}
	n, err := tx.Group.Update().Where(group.ID(g.ID), valid).
		SetOwnerConfirmedAt(time.Now()).
		ClearOwnerInvitationHash().
		ClearOwnerInvitationToken().
		ClearOwnerInvitationEmail().
		ClearOwnerInvitationExpiresAt().
		Save(ctx)
	if err != nil {
		return Group{}, err
	}
	if n == 0 {
		return Group{}, ErrOwnerInvitation
	}

	if registration != nil {
		usr, err := tx.User.Create().SetName(registration.Name).
			SetEmail(email).SetNillablePassword(registration.Password).
			SetDefaultGroupID(g.ID).Save(ctx)
		if ent.IsConstraintError(err) {
			return Group{}, ErrOwnerAccountExists
		}
		if err != nil {
			return Group{}, err
		}
		userID = usr.ID
	} else {
		// Recheck the current email and serialize with hosted account deletion.
		matches, err := lockAccount(ctx, tx, user.ID(userID), user.EmailEqualFold(email))
		if err != nil {
			return Group{}, err
		}
		if !matches {
			return Group{}, ErrOwnerInvitation
		}
		// An existing account keeps its selected collection, if it has one.
		if err := tx.User.Update().Where(user.ID(userID), user.Or(user.DefaultGroupIDIsNil(), user.DefaultGroupIDEQ(uuid.Nil))).
			SetDefaultGroupID(g.ID).Exec(ctx); err != nil {
			return Group{}, err
		}
	}

	if err := tx.UserGroup.Create().SetUserID(userID).SetGroupID(g.ID).SetRole(usergroup.RoleOwner).Exec(ctx); err != nil {
		return Group{}, err
	}
	if err := tx.Commit(); err != nil {
		return Group{}, err
	}
	return r.groupMapper.Map(g), nil
}
