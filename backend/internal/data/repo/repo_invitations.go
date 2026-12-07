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
	Now          time.Time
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
	revoke := tx.GroupInvitationToken.Update().
		Where(
			groupinvitationtoken.HasGroupWith(group.ID(groupID)),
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

	role := invite.Role
	if role == "" {
		role = usergroup.RoleUser.String()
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
	if err := invitationMatchesRecipient(invitation, in); err != nil {
		return Group{}, err
	}
	if in.Hosted {
		if err := lockUsableHostedCollection(ctx, tx, invitation.Edges.Group.ID); err != nil {
			return Group{}, err
		}
	}

	isMember, err := tx.Group.Query().
		Where(group.ID(invitation.Edges.Group.ID), group.HasUsersWith(user.ID(in.UserID))).
		Exist(ctx)
	if err != nil {
		return Group{}, err
	}
	if isMember {
		return Group{}, ErrInvitationAlreadyMember
	}

	role := usergroup.Role(invitation.Role)
	if role == "" {
		role = usergroup.RoleUser
	}
	if err := usergroup.RoleValidator(role); err != nil {
		return Group{}, err
	}
	if _, err := tx.UserGroup.Create().
		SetUserID(in.UserID).
		SetGroupID(invitation.Edges.Group.ID).
		SetRole(role).
		Save(ctx); err != nil {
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

func normalizeInvitationEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
