package repo

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/groupinvitationtoken"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/predicate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/user"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

var (
	ErrProvisionConflict     = errors.New("operation ID was already used with different collection details")
	ErrActivityConflict      = errors.New("revision was already accepted with different activity")
	ErrOwnerInvitation       = errors.New("owner invitation is invalid, expired, or addressed to another account")
	ErrOwnerAccountExists    = errors.New("sign in to the account addressed by the invitation")
	ErrCollectionUnavailable = errors.New("collection is not available for ordinary use")
)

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
	ID              uuid.UUID
	InvitationToken string
}

func (r *GroupRepository) PrepareHostedCollection(ctx context.Context, operation, name, email, fingerprint, token string) (PreparedCollection, error) {
	find := func() (*ent.Group, error) {
		return r.db.Group.Query().Where(group.ProvisionOperationEQ(operation)).Only(ctx)
	}
	g, err := find()
	if ent.IsNotFound(err) {
		g, err = r.createHostedCollection(ctx, operation, name, email, fingerprint, token)
		if ent.IsConstraintError(err) {
			// A concurrent request may have committed the same operation.
			g, err = find()
		}
	}
	if err != nil {
		return PreparedCollection{}, err
	}
	if g.ProvisionFingerprint != fingerprint {
		return PreparedCollection{}, ErrProvisionConflict
	}

	now := time.Now()
	if g.OwnerConfirmedAt == nil && g.OwnerInvitationExpiresAt != nil && !g.OwnerInvitationExpiresAt.After(now) {
		// An operator may retry a preparation after the original link expires.
		// Replace only the expired invitation, keeping the original collection.
		err := r.db.Group.Update().
			Where(group.ID(g.ID), group.OwnerConfirmedAtIsNil(), group.OwnerInvitationExpiresAtLTE(now)).
			SetOwnerInvitationToken(token).
			SetOwnerInvitationHash(invitationDigest(token)).
			SetOwnerInvitationExpiresAt(now.Add(7 * 24 * time.Hour)).
			Exec(ctx)
		if err != nil {
			return PreparedCollection{}, err
		}
		g, err = find()
		if err != nil {
			return PreparedCollection{}, err
		}
	}

	return PreparedCollection{ID: g.ID, InvitationToken: g.OwnerInvitationToken}, nil
}

func (r *GroupRepository) createHostedCollection(ctx context.Context, operation, name, email, fingerprint, token string) (*ent.Group, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	g, err := tx.Group.Create().
		SetName(name).
		SetProvisionOperation(operation).
		SetProvisionFingerprint(fingerprint).
		SetOwnerInvitationEmail(email).
		SetOwnerInvitationToken(token).
		SetOwnerInvitationHash(invitationDigest(token)).
		SetOwnerInvitationExpiresAt(time.Now().Add(7 * 24 * time.Hour)).
		Save(ctx)
	if err != nil {
		return nil, err
	}

	types := EntityTypeRepository{db: tx.Client()}
	for _, isLocation := range []bool{false, true} {
		if _, err := types.GetDefault(ctx, g.ID, isLocation); err != nil {
			return nil, err
		}
	}

	return g, tx.Commit()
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

func hostedCollectionUsable() predicate.Group {
	return group.And(
		group.ProvisionOperationNotNil(), group.OwnerConfirmedAtNotNil(),
		group.SubscriptionRevisionGT(0), group.SubscriptionActiveEQ(true),
		group.HasUserGroupsWith(usergroup.RoleEQ(usergroup.RoleOwner)),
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
	if err := consumeMemberInvitation(ctx, tx, invitation.ID); err != nil {
		return err
	}
	if _, err := insertUserWithMembership(ctx, tx, registration, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *GroupRepository) HostedMemberCanUseCollection(ctx context.Context, userID, groupID uuid.UUID) bool {
	ok, err := r.db.Group.Query().Where(group.ID(groupID), hostedCollectionUsable(),
		group.HasUserGroupsWith(usergroup.UserID(userID)),
	).Exist(ctx)
	if err != nil {
		log.Warn().Err(err).Str("collection_id", groupID.String()).Msg("could not authorize hosted collection event")
	}
	return ok
}

// ConfirmHostedOwner consumes the invitation and creates the owner membership
// in one transaction. For an existing user, check their current email in that
// transaction rather than trusting an address supplied by the client.
func (r *GroupRepository) ConfirmHostedOwner(ctx context.Context, token string, userID uuid.UUID, registration *UserCreate) (Group, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return Group{}, err
	}
	defer func() { _ = tx.Rollback() }()

	valid := group.And(
		group.OwnerInvitationHashEQ(invitationDigest(token)),
		group.OwnerInvitationExpiresAtGT(time.Now()),
		group.OwnerConfirmedAtIsNil(),
	)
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
		if normalizeEmail(registration.Email) != g.OwnerInvitationEmail {
			return Group{}, ErrOwnerInvitation
		}
		exists, err := tx.User.Query().Where(user.EmailEqualFold(g.OwnerInvitationEmail)).Exist(ctx)
		if err != nil {
			return Group{}, err
		}
		if exists {
			return Group{}, ErrOwnerAccountExists
		}
		usr, err := tx.User.Create().SetName(registration.Name).
			SetEmail(g.OwnerInvitationEmail).SetNillablePassword(registration.Password).
			SetDefaultGroupID(g.ID).Save(ctx)
		if ent.IsConstraintError(err) {
			return Group{}, ErrOwnerAccountExists
		}
		if err != nil {
			return Group{}, err
		}
		userID = usr.ID
	} else {
		matches, err := tx.User.Query().Where(user.ID(userID), user.EmailEqualFold(g.OwnerInvitationEmail)).Exist(ctx)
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
