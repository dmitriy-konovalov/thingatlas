package repo

import (
	"context"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/predicate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/user"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

// LegacyMembershipID marks a membership created before membership_id existed.
// The journal stores it as the nil UUID and applies it to the NULL row.
var LegacyMembershipID = uuid.Nil

// RevocableMembership returns the incarnation identifier of the user's
// ordinary membership in the group. Owners are not revocable through this
// path, so their membership is reported as not found. Memberships created
// before membership_id was introduced return LegacyMembershipID.
func (r *GroupRepository) RevocableMembership(ctx context.Context, groupID, userID uuid.UUID) (uuid.UUID, error) {
	membership, err := r.db.UserGroup.Query().
		Where(
			usergroup.UserID(userID),
			usergroup.GroupID(groupID),
			usergroup.RoleEQ(usergroup.RoleUser),
		).
		Only(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	if membership.MembershipID == nil {
		return LegacyMembershipID, nil
	}
	return *membership.MembershipID, nil
}

// ApplyMembershipRevocation removes exactly one membership incarnation.
// LegacyMembershipID targets a legacy row whose membership_id was never assigned.
// The user's default group moves to another remaining membership only when
// this call actually removed the membership and the default still points at
// the revoked group. A missing user, group or membership is a no-op so an
// idempotent replay succeeds, and a later reinvite keeps its fresh
// membership_id.
func (r *GroupRepository) ApplyMembershipRevocation(ctx context.Context, groupID, userID, membershipID uuid.UUID) error {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Lock the user row for the rest of the transaction without changing any
	// user data or timestamps. Concurrent revocations of memberships in
	// different collections then serialize before one of them chooses a
	// replacement default group from the memberships that remain.
	if _, err := tx.ExecContext(ctx, `UPDATE users SET name = name WHERE id = $1`, userID); err != nil {
		return err
	}

	where := []predicate.UserGroup{
		usergroup.UserID(userID),
		usergroup.GroupID(groupID),
		// Ownership is never removable through membership revocation.
		usergroup.RoleEQ(usergroup.RoleUser),
	}
	if membershipID == LegacyMembershipID {
		where = append(where, usergroup.MembershipIDIsNil())
	} else {
		where = append(where, usergroup.MembershipID(membershipID))
	}

	deleted, err := tx.UserGroup.Delete().Where(where...).Exec(ctx)
	if err != nil {
		return err
	}
	if deleted == 0 {
		return tx.Commit()
	}

	next := uuid.Nil
	other, err := tx.UserGroup.Query().
		Where(usergroup.UserID(userID)).
		Order(usergroup.ByGroupID()).
		First(ctx)
	switch {
	case err == nil:
		next = other.GroupID
	case !ent.IsNotFound(err):
		return err
	}

	update := tx.User.Update().
		Where(user.ID(userID), user.DefaultGroupID(groupID))
	if next == uuid.Nil {
		update = update.ClearDefaultGroupID()
	} else {
		update = update.SetDefaultGroupID(next)
	}
	if _, err := update.Save(ctx); err != nil {
		return err
	}

	return tx.Commit()
}
