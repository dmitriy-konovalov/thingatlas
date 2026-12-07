package services

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

const (
	// InvitationContinuationTTL bounds the browser and cabinet round trip. The
	// original invitation can always be reopened to start a new continuation.
	InvitationContinuationTTL = 15 * time.Minute
	// InvitationBindingTTL bounds how long the fresh OIDC claims from one
	// transaction may be used to accept the invitation it was started for.
	InvitationBindingTTL = 10 * time.Minute
	// defaultAddressedInvitationTTL is the contract default for a new
	// invitation when the owner does not choose an earlier expiry.
	defaultAddressedInvitationTTL = 7 * 24 * time.Hour
)

var (
	ErrInvitationRecipientRequired = errors.New("an invitation must name a hosted identity or an email recipient")
	ErrInvitationRecipientInvalid  = errors.New("invitation recipient is malformed")
	ErrInvitationExpiryInvalid     = errors.New("invitation expiry must be in the future")
	ErrInvitationRoleInvalid       = errors.New("invitation role is not supported")
	ErrHostedInvitationOnly        = errors.New("addressed invitations require hosted identity sign-in")
)

// NewAddressedInvitation creates a one-use hosted invitation addressed to an
// exact hosted identity key or to an email. A reissue for the same recipient
// revokes the previous pending link atomically.
func (svc *GroupService) NewAddressedInvitation(ctx Context, expiresAt time.Time, recipientEmail, recipientIssuer, recipientSubject, role string) (repo.GroupInvitation, string, error) {
	if err := svc.requireOwner(ctx); err != nil {
		return repo.GroupInvitation{}, "", err
	}
	allowed, err := svc.repos.Groups.InvitationCreationAllowed(ctx.Context, ctx.GID)
	if err != nil {
		return repo.GroupInvitation{}, "", err
	}
	if !allowed {
		return repo.GroupInvitation{}, "", repo.ErrCollectionUnavailable
	}

	recipientEmail = strings.ToLower(strings.TrimSpace(recipientEmail))
	recipientIssuer = strings.TrimSpace(recipientIssuer)
	recipientSubject = strings.TrimSpace(recipientSubject)
	switch {
	case recipientEmail == "" && recipientIssuer == "" && recipientSubject == "":
		return repo.GroupInvitation{}, "", ErrInvitationRecipientRequired
	case (recipientIssuer == "") != (recipientSubject == ""):
		return repo.GroupInvitation{}, "", ErrInvitationRecipientInvalid
	case recipientEmail != "" && recipientIssuer != "":
		return repo.GroupInvitation{}, "", ErrInvitationRecipientInvalid
	}

	role = strings.TrimSpace(role)
	if role == "" {
		role = usergroup.RoleUser.String()
	}
	// An invitation grants member access. Ownership remains with the collection
	// creator and is not delegable through a shared link.
	if role != usergroup.RoleUser.String() {
		return repo.GroupInvitation{}, "", ErrInvitationRoleInvalid
	}

	now := time.Now()
	if expiresAt.IsZero() {
		expiresAt = now.Add(defaultAddressedInvitationTTL)
	}
	if !expiresAt.After(now) {
		return repo.GroupInvitation{}, "", ErrInvitationExpiryInvalid
	}

	token := hasher.GenerateToken()
	invitation, err := svc.repos.Groups.InvitationCreateAddressed(ctx.Context, ctx.GID, repo.GroupInvitationCreate{
		Token:            token.Hash,
		ExpiresAt:        expiresAt,
		Uses:             1,
		RecipientIssuer:  recipientIssuer,
		RecipientSubject: recipientSubject,
		RecipientEmail:   recipientEmail,
		Role:             role,
	})
	if err != nil {
		return repo.GroupInvitation{}, "", err
	}
	return invitation, token.Raw, nil
}

// OpenInvitation validates an invitation link and creates the opaque
// continuation that may cross the cabinet registration flow.
func (svc *GroupService) OpenInvitation(ctx Context, token string) (repo.GroupInvitation, string, time.Time, error) {
	hashed := hasher.HashToken(token)
	invitation, err := svc.repos.Groups.InvitationUsableByToken(ctx.Context, hashed, time.Now())
	if err != nil {
		if ent.IsNotFound(err) {
			return repo.GroupInvitation{}, "", time.Time{}, repo.ErrInvitationContinuation
		}
		return repo.GroupInvitation{}, "", time.Time{}, err
	}
	handle := hasher.GenerateToken()
	expiresAt := time.Now().Add(InvitationContinuationTTL)
	err = svc.repos.Groups.InvitationContinuationCreate(ctx.Context, invitation.ID, handle.Hash, expiresAt)
	if err != nil {
		return repo.GroupInvitation{}, "", time.Time{}, err
	}
	return invitation, handle.Raw, expiresAt, nil
}

// ConsumeInvitationContinuation resolves and consumes one handle. It returns
// only the original invitation ID; callers must still verify the recipient at
// acceptance.
func (svc *GroupService) ConsumeInvitationContinuation(ctx Context, handle string) (uuid.UUID, error) {
	return svc.repos.Groups.InvitationContinuationConsume(ctx.Context, hasher.HashToken(handle), time.Now())
}

// BindHostedInvitation records the fresh claims from the OIDC transaction that
// was started for the invitation. The binding is later consumed by acceptance.
func (svc *UserService) BindHostedInvitation(ctx Context, sessionID, invitationID uuid.UUID, email string, emailVerified bool) (uuid.UUID, error) {
	return svc.repos.Groups.InvitationBindingCreate(
		ctx.Context,
		sessionID,
		invitationID,
		email,
		emailVerified,
		time.Now().Add(InvitationBindingTTL),
	)
}

// AcceptBoundInvitation accepts an invitation that was bound to the current
// hosted session. It rechecks the session's lease so a session revoked between
// the cabinet return and this call cannot grant membership.
func (svc *GroupService) AcceptBoundInvitation(ctx Context, invitationID uuid.UUID) (repo.Group, error) {
	if ctx.HostedSessionID == uuid.Nil || svc.hostedSessions == nil {
		return repo.Group{}, ErrHostedInvitationOnly
	}
	if err := svc.hostedSessions.Authorize(ctx.Context, ctx.HostedSessionID); err != nil {
		return repo.Group{}, err
	}
	binding, err := svc.repos.Groups.InvitationBindingBySession(ctx.Context, ctx.HostedSessionID, time.Now())
	if err != nil {
		return repo.Group{}, err
	}
	if binding.InvitationID != invitationID {
		return repo.Group{}, repo.ErrInvitationContinuation
	}
	var issuer, subject string
	if ctx.User != nil {
		if ctx.User.OidcIssuer != nil {
			issuer = *ctx.User.OidcIssuer
		}
		if ctx.User.OidcSubject != nil {
			subject = *ctx.User.OidcSubject
		}
	}
	return svc.repos.Groups.InvitationAcceptByID(ctx.Context, repo.InvitationAcceptance{
		InvitationID: invitationID,
		BindingID:    &binding.ID,
		UserID:       ctx.UID,
		Issuer:       issuer,
		Subject:      subject,
		Email:        binding.Email,
		FreshEmail:   binding.EmailVerified,
		Hosted:       true,
		Now:          time.Now(),
	})
}
