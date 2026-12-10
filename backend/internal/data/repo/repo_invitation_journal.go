package repo

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/groupinvitationtoken"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

// InvitationUse is the working-database effect of one invitation acceptance.
// The journal records it before this is applied so an older restore cannot
// revive the same one-time link.
type InvitationUse struct {
	InvitationID uuid.UUID
	GroupID      uuid.UUID
	UserID       uuid.UUID
	MembershipID uuid.UUID
	Role         string
	Preparation  bool
	Now          time.Time
}

// InvitationApplyRevocation restores a committed revocation or replacement on
// an older working-database copy. A missing, already revoked or used row is a
// no-op: the journal's position still advances so a replay is idempotent.
func (r *GroupRepository) InvitationApplyRevocation(ctx context.Context, groupID, invitationID uuid.UUID, at time.Time) error {
	_, err := r.db.GroupInvitationToken.Update().
		Where(
			groupinvitationtoken.ID(invitationID),
			groupinvitationtoken.HasGroupWith(group.ID(groupID)),
			groupinvitationtoken.RevokedAtIsNil(),
		).
		SetRevokedAt(at).
		Save(ctx)
	return err
}

// InvitationApplyUse restores the result of one committed acceptance. It
// recreates the membership when the older copy still has the user and
// collection, and always consumes the invitation so its link cannot be used
// again. It never overwrites a newer membership incarnation.
func (r *GroupRepository) InvitationApplyUse(ctx context.Context, use InvitationUse) error {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	invitation, err := tx.GroupInvitationToken.Query().
		Where(groupinvitationtoken.ID(use.InvitationID)).
		WithGroup().
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}

	if use.GroupID == uuid.Nil {
		use.GroupID = invitation.Edges.Group.ID
	}
	if use.Preparation {
		if err := applyPreparationUse(ctx, tx, use); err != nil {
			return err
		}
	} else if err := applyMemberUse(ctx, tx, use); err != nil {
		return err
	}

	n, err := tx.GroupInvitationToken.Update().
		Where(groupinvitationtoken.ID(use.InvitationID), groupinvitationtoken.UsesGT(0)).
		SetUses(0).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		// Already consumed on this copy; the replay is still complete.
		return tx.Commit()
	}
	return tx.Commit()
}

func applyMemberUse(ctx context.Context, tx *ent.Tx, use InvitationUse) error {
	if use.UserID == uuid.Nil || use.MembershipID == uuid.Nil {
		return nil
	}
	_, err := tx.User.Get(ctx, use.UserID)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Group.Get(ctx, use.GroupID)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	existing, err := tx.UserGroup.Query().
		Where(usergroup.UserID(use.UserID), usergroup.GroupID(use.GroupID)).
		Only(ctx)
	if err == nil {
		if existing.MembershipID != nil && *existing.MembershipID == use.MembershipID {
			return nil
		}
		// A newer membership incarnation exists; keep it.
		return nil
	}
	if !ent.IsNotFound(err) {
		return err
	}
	role := usergroup.Role(use.Role)
	if role == "" || usergroup.RoleValidator(role) != nil {
		role = usergroup.RoleUser
	}
	// A journaled use is a committed acceptance. Take the owner row lock so the
	// insert serializes with live acceptance checks, but do not re-apply a
	// later allowance: lowering a limit keeps existing memberships, and this
	// person was already granted a place when the use was recorded.
	if _, err := lockedHostedOwner(ctx, tx, use.GroupID); err != nil {
		return err
	}
	_, err = tx.UserGroup.Create().
		SetUserID(use.UserID).
		SetGroupID(use.GroupID).
		SetRole(role).
		SetMembershipID(use.MembershipID).
		Save(ctx)
	if ent.IsConstraintError(err) {
		return nil
	}
	return err
}

func applyPreparationUse(ctx context.Context, tx *ent.Tx, use InvitationUse) error {
	if use.UserID == uuid.Nil || use.MembershipID == uuid.Nil {
		return nil
	}
	group, err := tx.Group.Get(ctx, use.GroupID)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.User.Get(ctx, use.UserID)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	owner, err := tx.UserGroup.Query().
		Where(usergroup.GroupID(use.GroupID), usergroup.UserID(use.UserID), usergroup.RoleEQ(usergroup.RoleOwner)).
		Exist(ctx)
	if err != nil {
		return err
	}
	if !owner {
		if _, err := tx.UserGroup.Create().
			SetUserID(use.UserID).
			SetGroupID(use.GroupID).
			SetRole(usergroup.RoleOwner).
			SetMembershipID(use.MembershipID).
			Save(ctx); err != nil && !ent.IsConstraintError(err) {
			return err
		}
	}
	if group.PreparationConfirmedAt == nil {
		now := use.Now
		if now.IsZero() {
			now = time.Now()
		}
		if err := tx.Group.UpdateOneID(use.GroupID).SetPreparationConfirmedAt(now).Exec(ctx); err != nil {
			return err
		}
	}
	current, err := tx.User.Get(ctx, use.UserID)
	if err != nil {
		return err
	}
	if current.DefaultGroupID == nil || *current.DefaultGroupID == uuid.Nil {
		if err := tx.User.UpdateOneID(use.UserID).SetDefaultGroupID(use.GroupID).Exec(ctx); err != nil {
			return err
		}
	}
	types := EntityTypeRepository{db: tx.Client()}
	for _, isLocation := range []bool{false, true} {
		if _, err := types.GetDefault(ctx, use.GroupID, isLocation); err != nil {
			return err
		}
	}
	return nil
}
