package repo

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/groupinvitationtoken"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/hostedinvitationbinding"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/hostedinvitationcontinuation"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/user"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

// InvitationBinding is the fresh identity assertion captured by the OIDC
// transaction that was started for an invitation.
type InvitationBinding struct {
	ID            uuid.UUID
	InvitationID  uuid.UUID
	SessionID     uuid.UUID
	Email         string
	EmailVerified bool
	ExpiresAt     time.Time
	ConsumedAt    *time.Time
}

// InvitationAcceptance describes one attempt to consume a member invitation.
// Address checks use the identity asserted by the caller. Email-addressed
// invitations additionally require FreshEmail, which only an ID token obtained
// for this acceptance can supply.
type InvitationAcceptance struct {
	InvitationID uuid.UUID
	Token        []byte
	BindingID    *uuid.UUID
	UserID       uuid.UUID
	Issuer       string
	Subject      string
	Email        string
	FreshEmail   bool
	Hosted       bool
	// ConfirmPreparation distinguishes an explicit owner confirmation from the
	// automatic post-sign-in acceptance path.
	ConfirmPreparation bool
	MembershipID       uuid.UUID
	Now                time.Time
}

// InvitationCreateAddressed creates one hosted invitation and atomically
// revokes a previous pending invitation for the same recipient. Reissuing thus
// replaces the old link instead of leaving two usable ones.
func (r *GroupRepository) InvitationCreateAddressed(ctx context.Context, groupID uuid.UUID, invite GroupInvitationCreate) (GroupInvitation, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return GroupInvitation{}, err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now()
	role := invite.Role
	if role == "" {
		role = usergroup.RoleUser.String()
	}
	purpose := invite.Purpose
	if purpose == "" {
		purpose = InvitationPurposeMember
	}
	revoke := tx.GroupInvitationToken.Update().
		Where(
			groupinvitationtoken.HasGroupWith(group.ID(groupID)),
			groupinvitationtoken.PurposeEQ(purpose),
			groupinvitationtoken.RevokedAtIsNil(),
			groupinvitationtoken.UsesGT(0),
			groupinvitationtoken.ExpiresAtGT(now),
		)
	switch {
	case invite.RecipientEmail != "":
		revoke = revoke.Where(groupinvitationtoken.RecipientEmailEQ(normalizeInvitationEmail(invite.RecipientEmail)))
	case invite.RecipientIssuer != "" && invite.RecipientSubject != "":
		revoke = revoke.Where(
			groupinvitationtoken.RecipientIssuerEQ(invite.RecipientIssuer),
			groupinvitationtoken.RecipientSubjectEQ(invite.RecipientSubject),
		)
	}
	if _, err := revoke.SetRevokedAt(now).Save(ctx); err != nil {
		return GroupInvitation{}, err
	}

	created, err := tx.GroupInvitationToken.Create().
		SetGroupID(groupID).
		SetToken(invite.Token).
		SetExpiresAt(invite.ExpiresAt).
		SetUses(invite.Uses).
		SetRecipientIssuer(invite.RecipientIssuer).
		SetRecipientSubject(invite.RecipientSubject).
		SetRecipientEmail(normalizeInvitationEmail(invite.RecipientEmail)).
		SetRole(role).
		SetPurpose(purpose).
		Save(ctx)
	if err != nil {
		return GroupInvitation{}, err
	}

	loaded, err := tx.GroupInvitationToken.Query().
		Where(groupinvitationtoken.ID(created.ID)).
		WithGroup().
		Only(ctx)
	if err != nil {
		return GroupInvitation{}, err
	}
	if err := tx.Commit(); err != nil {
		return GroupInvitation{}, err
	}
	return r.invitationMapper.Map(loaded), nil
}

// InvitationUsableByToken reports whether the token still identifies a usable
// invitation. It is used when opening a link, before any OIDC transaction is
// started.
func (r *GroupRepository) InvitationUsableByToken(ctx context.Context, token []byte, now time.Time) (GroupInvitation, error) {
	invitation, err := r.db.GroupInvitationToken.Query().
		Where(
			groupinvitationtoken.Token(token),
			groupinvitationtoken.RevokedAtIsNil(),
			groupinvitationtoken.ExpiresAtGT(now),
			groupinvitationtoken.UsesGT(0),
		).
		WithGroup().
		Only(ctx)
	if err != nil {
		return GroupInvitation{}, err
	}
	return r.invitationMapper.Map(invitation), nil
}

// InvitationContinuationCreate stores one opaque continuation handle for an
// invitation. The caller keeps the raw handle in a browser cookie.
func (r *GroupRepository) InvitationContinuationCreate(ctx context.Context, invitationID uuid.UUID, handle []byte, expiresAt time.Time) error {
	_, err := r.db.HostedInvitationContinuation.Create().
		SetInvitationID(invitationID).
		SetHandle(handle).
		SetExpiresAt(expiresAt).
		Save(ctx)
	return err
}

// InvitationContinuationConsume validates and consumes one continuation
// handle. A used, expired or unknown handle yields ErrInvitationContinuation.
func (r *GroupRepository) InvitationContinuationConsume(ctx context.Context, handle []byte, now time.Time) (uuid.UUID, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer func() { _ = tx.Rollback() }()

	continuation, err := tx.HostedInvitationContinuation.Query().
		Where(
			hostedinvitationcontinuation.Handle(handle),
			hostedinvitationcontinuation.UsedAtIsNil(),
			hostedinvitationcontinuation.ExpiresAtGT(now),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return uuid.Nil, ErrInvitationContinuation
		}
		return uuid.Nil, err
	}
	n, err := tx.HostedInvitationContinuation.Update().
		Where(
			hostedinvitationcontinuation.ID(continuation.ID),
			hostedinvitationcontinuation.UsedAtIsNil(),
		).
		SetUsedAt(now).
		Save(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	if n == 0 {
		return uuid.Nil, ErrInvitationContinuation
	}
	if err := tx.Commit(); err != nil {
		return uuid.Nil, err
	}
	return continuation.InvitationID, nil
}

// InvitationBindingCreate records the fresh claims from the OIDC transaction
// that was started for this invitation.
func (r *GroupRepository) InvitationBindingCreate(ctx context.Context, sessionID, invitationID uuid.UUID, email string, emailVerified bool, expiresAt time.Time) (uuid.UUID, error) {
	created, err := r.db.HostedInvitationBinding.Create().
		SetSessionID(sessionID).
		SetInvitationID(invitationID).
		SetEmail(normalizeInvitationEmail(email)).
		SetEmailVerified(emailVerified).
		SetExpiresAt(expiresAt).
		Save(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	return created.ID, nil
}

// InvitationBindingBySession returns the unconsumed binding for a hosted
// session. Missing or consumed bindings share the same generic error so
// callers do not distinguish the cases.
func (r *GroupRepository) InvitationBindingBySession(ctx context.Context, sessionID uuid.UUID, now time.Time) (InvitationBinding, error) {
	binding, err := r.db.HostedInvitationBinding.Query().
		Where(
			hostedinvitationbinding.SessionID(sessionID),
			hostedinvitationbinding.ConsumedAtIsNil(),
			hostedinvitationbinding.ExpiresAtGT(now),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return InvitationBinding{}, ErrInvitationBinding
		}
		return InvitationBinding{}, err
	}
	return mapInvitationBinding(binding), nil
}

func mapInvitationBinding(binding *ent.HostedInvitationBinding) InvitationBinding {
	return InvitationBinding{
		ID:            binding.ID,
		InvitationID:  binding.InvitationID,
		SessionID:     binding.SessionID,
		Email:         binding.Email,
		EmailVerified: binding.EmailVerified,
		ExpiresAt:     binding.ExpiresAt,
		ConsumedAt:    binding.ConsumedAt,
	}
}

// InvitationAccept consumes an invitation by token for the current identity.
func (r *GroupRepository) InvitationAccept(ctx context.Context, token []byte, userID uuid.UUID, issuer, subject, email string, freshEmail, hosted bool) (Group, error) {
	return r.invitationAccept(ctx, InvitationAcceptance{
		Token:      token,
		UserID:     userID,
		Issuer:     issuer,
		Subject:    subject,
		Email:      email,
		FreshEmail: freshEmail,
		Hosted:     hosted,
		Now:        time.Now(),
	})
}

// InvitationAcceptByID consumes an invitation that was already bound to a
// hosted session, marking the binding consumed in the same transaction.
func (r *GroupRepository) InvitationAcceptByID(ctx context.Context, acceptance InvitationAcceptance) (Group, error) {
	return r.invitationAccept(ctx, acceptance)
}

// ValidateInvitationAcceptance performs every read-only check that must pass
// before an acceptance may be recorded in the independent journal. It never
// consumes an invitation, so a rejected attempt leaves the link usable.
func (r *GroupRepository) ValidateInvitationAcceptance(ctx context.Context, in InvitationAcceptance) (GroupInvitation, error) {
	query := r.db.GroupInvitationToken.Query().WithGroup()
	if in.InvitationID != uuid.Nil {
		query = query.Where(groupinvitationtoken.ID(in.InvitationID))
	} else {
		query = query.Where(groupinvitationtoken.Token(in.Token))
	}
	invitation, err := query.Only(ctx)
	if err != nil {
		return GroupInvitation{}, err
	}
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	if invitation.RevokedAt != nil {
		return GroupInvitation{}, ErrInvitationRevoked
	}
	if !invitation.ExpiresAt.After(in.Now) {
		return GroupInvitation{}, ErrInvitationExpired
	}
	if invitation.Uses <= 0 {
		return GroupInvitation{}, ErrInvitationUsedUp
	}
	preparation := invitation.Purpose == InvitationPurposeOwnerPreparation
	if preparation && (!in.Hosted || !in.ConfirmPreparation) {
		return GroupInvitation{}, ErrPreparationConfirmation
	}
	if err := invitationMatchesRecipient(invitation, in); err != nil {
		return GroupInvitation{}, err
	}
	if preparation {
		if err := r.validatePreparationAcceptance(ctx, invitation, in); err != nil {
			return GroupInvitation{}, err
		}
	} else if err := r.validateMemberAcceptance(ctx, invitation, in); err != nil {
		return GroupInvitation{}, err
	}
	return r.invitationMapper.Map(invitation), nil
}

// validatePreparationAcceptance checks a hosted owner preparing their own
// collection. It does not consume a guest place.
func (r *GroupRepository) validatePreparationAcceptance(ctx context.Context, invitation *ent.GroupInvitationToken, in InvitationAcceptance) error {
	group := invitation.Edges.Group
	if !group.Hosted || group.ProvisioningPreparedAt == nil || group.PreparationConfirmedAt != nil {
		return ErrCollectionUnavailable
	}
	if group.ProvisioningIssuer != in.Issuer || group.ProvisioningSubject != in.Subject {
		return ErrInvitationRecipientMismatch
	}
	blocked, err := accountDeletionExists(ctx, r.db.AccountDeletion, in.Issuer, in.Subject)
	if err != nil {
		return err
	}
	if blocked {
		return ErrAccountDeletionPending
	}
	snapshot, err := snapshotForKey(ctx, r.db.CommercialSnapshot.Query(), group.ProvisioningIssuer, group.ProvisioningSubject)
	if err != nil {
		return err
	}
	if err := requireSnapshotUsable(ctx, r.db.RestoreRun, snapshot, in.Now); err != nil {
		return err
	}
	owner, err := r.IsOwnerOf(ctx, in.UserID, group.ID)
	if err != nil {
		return err
	}
	if owner {
		return ErrInvitationAlreadyMember
	}
	return nil
}

// validateMemberAcceptance checks an ordinary member invitation, including the
// owner's distinct guest allowance before the durable use is recorded.
func (r *GroupRepository) validateMemberAcceptance(ctx context.Context, invitation *ent.GroupInvitationToken, in InvitationAcceptance) error {
	if in.Hosted {
		usable, err := r.HostedCollectionUsable(ctx, invitation.Edges.Group.ID)
		if err != nil {
			return err
		}
		if !usable {
			return ErrCollectionUnavailable
		}
	}
	isMember, err := r.IsMember(ctx, invitation.Edges.Group.ID, in.UserID)
	if err != nil {
		return err
	}
	if isMember {
		return ErrInvitationAlreadyMember
	}
	if in.Hosted {
		// Only a new distinct person consumes a place. Reject an exhausted
		// allowance before the durable use is recorded, so a refused
		// acceptance leaves the invitation usable.
		if err := r.ensureGuestAllowanceForAcceptance(ctx, invitation.Edges.Group.ID, in.UserID, in.Now); err != nil {
			return err
		}
	}
	role := usergroup.Role(invitation.Role)
	if role == "" {
		role = usergroup.RoleUser
	}
	return usergroup.RoleValidator(role)
}

func (r *GroupRepository) invitationAccept(ctx context.Context, in InvitationAcceptance) (Group, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return Group{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if in.Now.IsZero() {
		in.Now = time.Now()
	}

	query := tx.GroupInvitationToken.Query().WithGroup()
	if in.InvitationID != uuid.Nil {
		query = query.Where(groupinvitationtoken.ID(in.InvitationID))
	} else {
		query = query.Where(groupinvitationtoken.Token(in.Token))
	}
	invitation, err := query.Only(ctx)
	if err != nil {
		return Group{}, err
	}

	if invitation.RevokedAt != nil {
		return Group{}, ErrInvitationRevoked
	}
	if !invitation.ExpiresAt.After(in.Now) {
		return Group{}, ErrInvitationExpired
	}
	if invitation.Uses <= 0 {
		return Group{}, ErrInvitationUsedUp
	}
	preparation := invitation.Purpose == InvitationPurposeOwnerPreparation
	if preparation && (!in.Hosted || !in.ConfirmPreparation) {
		// Opening a preparation link or signing in does not confirm it. Only
		// the explicit confirmation endpoint sets ConfirmPreparation.
		return Group{}, ErrPreparationConfirmation
	}
	if err := invitationMatchesRecipient(invitation, in); err != nil {
		return Group{}, err
	}
	if preparation {
		if err := confirmPreparationAcceptance(ctx, tx, invitation, in); err != nil {
			return Group{}, err
		}
	} else if err := acceptMemberInvitation(ctx, tx, invitation, in); err != nil {
		return Group{}, err
	}

	if in.BindingID != nil {
		n, err := tx.HostedInvitationBinding.Update().
			Where(
				hostedinvitationbinding.ID(*in.BindingID),
				hostedinvitationbinding.InvitationID(invitation.ID),
				hostedinvitationbinding.ConsumedAtIsNil(),
			).
			SetConsumedAt(in.Now).
			Save(ctx)
		if err != nil {
			return Group{}, err
		}
		if n == 0 {
			return Group{}, ErrInvitationBindingConsumed
		}
	}

	if err := consumeMemberInvitation(ctx, tx, invitation.ID); err != nil {
		return Group{}, err
	}
	if err := tx.Commit(); err != nil {
		return Group{}, err
	}

	group := r.groupMapper.Map(invitation.Edges.Group)
	if invitation.Edges.Group.Hosted {
		group.CommercialStatus, err = r.commercialStatusForGroup(ctx, invitation.Edges.Group)
		if err != nil {
			return Group{}, err
		}
	}
	return group, nil
}

// acceptMemberInvitation admits an ordinary member. An existing member keeps
// the ordinary "already member" result even when the owner's guest allowance is
// exhausted; only a new distinct person consumes a place.
func acceptMemberInvitation(ctx context.Context, tx *ent.Tx, invitation *ent.GroupInvitationToken, in InvitationAcceptance) error {
	if in.Hosted {
		if err := lockUsableHostedCollection(ctx, tx, invitation.Edges.Group.ID); err != nil {
			return err
		}
	}

	isMember, err := tx.Group.Query().
		Where(group.ID(invitation.Edges.Group.ID), group.HasUsersWith(user.ID(in.UserID))).
		Exist(ctx)
	if err != nil {
		return err
	}
	if isMember {
		return ErrInvitationAlreadyMember
	}

	if in.Hosted {
		// The owner row lock inside this check serializes acceptances into
		// different collections of the same owner, so two concurrent joins
		// cannot both take the last guest place.
		if err := ensureCommercialGuestGrowth(ctx, tx, invitation.Edges.Group.ID, in.UserID); err != nil {
			return err
		}
	}

	role := usergroup.Role(invitation.Role)
	if role == "" {
		role = usergroup.RoleUser
	}
	if err := usergroup.RoleValidator(role); err != nil {
		return err
	}
	membershipID := in.MembershipID
	if membershipID == uuid.Nil {
		membershipID = uuid.New()
	}
	_, err = tx.UserGroup.Create().
		SetUserID(in.UserID).
		SetGroupID(invitation.Edges.Group.ID).
		SetRole(role).
		SetMembershipID(membershipID).
		Save(ctx)
	return err
}

func invitationMatchesRecipient(invitation *ent.GroupInvitationToken, in InvitationAcceptance) error {
	if invitation.RecipientIssuer != "" || invitation.RecipientSubject != "" {
		if invitation.RecipientIssuer == "" || invitation.RecipientSubject == "" {
			return ErrInvitationRecipientMismatch
		}
		if invitation.RecipientIssuer != in.Issuer || invitation.RecipientSubject != in.Subject {
			return ErrInvitationRecipientMismatch
		}
		return nil
	}
	if invitation.RecipientEmail != "" {
		if !in.FreshEmail {
			return ErrInvitationFreshEmailRequired
		}
		if normalizeInvitationEmail(invitation.RecipientEmail) != normalizeInvitationEmail(in.Email) {
			return ErrInvitationRecipientMismatch
		}
	}
	return nil
}

// confirmPreparedCollection claims an operator-prepared collection for the
// signed-in owner. It rechecks the fresh commercial right but deliberately
// does not require another free place: confirmation converts the existing
// reservation instead of reserving a second one. Pause or expiry refuses the
// confirmation before the link is consumed; a reduced slot count does not.
// confirmPreparationAcceptance refuses an owner confirmation while the
// identity's account deletion is in progress, then applies the preparation.
func confirmPreparationAcceptance(ctx context.Context, tx *ent.Tx, invitation *ent.GroupInvitationToken, in InvitationAcceptance) error {
	blocked, err := accountDeletionExists(ctx, tx.AccountDeletion, in.Issuer, in.Subject)
	if err != nil {
		return err
	}
	if blocked {
		return ErrAccountDeletionPending
	}
	return confirmPreparedCollection(ctx, tx, invitation, in)
}

func confirmPreparedCollection(ctx context.Context, tx *ent.Tx, invitation *ent.GroupInvitationToken, in InvitationAcceptance) error {
	groupID := invitation.Edges.Group.ID
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	// Lock the collection row before checking its preparation state. The
	// conditional update also serializes an operator cancellation.
	locked, err := tx.Group.Update().
		Where(
			group.ID(groupID),
			group.HostedEQ(true),
			group.ProvisioningPreparedAtNotNil(),
			group.PreparationConfirmedAtIsNil(),
		).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return err
	}
	if locked == 0 {
		// An exact retry after a successful confirmation is a success when the
		// caller is already the owner; otherwise the preparation is gone.
		owner, err := tx.UserGroup.Query().
			Where(usergroup.GroupID(groupID), usergroup.UserID(in.UserID), usergroup.RoleEQ(usergroup.RoleOwner)).
			Exist(ctx)
		if err != nil {
			return err
		}
		if owner {
			return nil
		}
		return ErrCollectionUnavailable
	}

	prepared, err := tx.Group.Query().Where(group.ID(groupID)).Only(ctx)
	if err != nil {
		return err
	}
	if prepared.ProvisioningIssuer != in.Issuer || prepared.ProvisioningSubject != in.Subject {
		return ErrInvitationRecipientMismatch
	}
	snapshot, err := snapshotForKey(ctx, tx.CommercialSnapshot.Query(), prepared.ProvisioningIssuer, prepared.ProvisioningSubject)
	if err != nil {
		return err
	}
	if err := requireSnapshotUsable(ctx, tx.RestoreRun, snapshot, now); err != nil {
		// The invitation stays unconsumed so the owner can retry once the
		// commercial right is restored.
		return err
	}

	alreadyOwner, err := tx.UserGroup.Query().
		Where(usergroup.GroupID(groupID), usergroup.UserID(in.UserID), usergroup.RoleEQ(usergroup.RoleOwner)).
		Exist(ctx)
	if err != nil {
		return err
	}
	if !alreadyOwner {
		membershipID := in.MembershipID
		if membershipID == uuid.Nil {
			membershipID = uuid.New()
		}
		if _, err := tx.UserGroup.Create().
			SetUserID(in.UserID).
			SetGroupID(groupID).
			SetRole(usergroup.RoleOwner).
			SetMembershipID(membershipID).
			Save(ctx); err != nil {
			return err
		}
	}
	if err := tx.Group.UpdateOneID(groupID).SetPreparationConfirmedAt(now).Exec(ctx); err != nil {
		return err
	}

	current, err := tx.User.Get(ctx, in.UserID)
	if err != nil {
		return err
	}
	if current.DefaultGroupID == nil || *current.DefaultGroupID == uuid.Nil {
		if err := tx.User.UpdateOneID(in.UserID).SetDefaultGroupID(groupID).Exec(ctx); err != nil {
			return err
		}
	}

	types := EntityTypeRepository{db: tx.Client()}
	for _, isLocation := range []bool{false, true} {
		if _, err := types.GetDefault(ctx, groupID, isLocation); err != nil {
			return err
		}
	}
	return nil
}

func normalizeInvitationEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
