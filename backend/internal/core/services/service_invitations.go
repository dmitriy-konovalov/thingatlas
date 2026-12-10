package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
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
	if err := svc.CheckVerifiedCollection(ctx.Context, ctx.GID); err != nil {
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

	if err := svc.revokeReplacedInvitations(ctx.Context, ctx.GID, recipientIssuer, recipientSubject, recipientEmail, repo.InvitationPurposeMember); err != nil {
		return repo.GroupInvitation{}, "", err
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
		Purpose:          repo.InvitationPurposeMember,
	})
	if err != nil {
		return repo.GroupInvitation{}, "", err
	}
	return invitation, token.Raw, nil
}

// revokeReplacedInvitations records every link a reissue replaces in the
// independent journal before the working database stops accepting it. A
// restore from an older copy then reapplies the replacement.
func (svc *GroupService) revokeReplacedInvitations(ctx context.Context, groupID uuid.UUID, issuer, subject, email, purpose string) error {
	pending, err := svc.repos.Groups.PendingInvitationsForRecipient(ctx, groupID, issuer, subject, email, purpose)
	if err != nil {
		return err
	}
	for _, id := range pending {
		if err := svc.recordInvitationRevocation(ctx, groupID, id); err != nil {
			return err
		}
	}
	return nil
}

func (svc *GroupService) recordInvitationRevocation(ctx context.Context, groupID, invitationID uuid.UUID) error {
	if svc.revocations == nil {
		return nil
	}
	now := time.Now().UTC()
	request := revocations.LifecycleRequest{
		ID:           uuid.NewSHA1(uuid.NameSpaceOID, []byte("invitation.revoke:"+invitationID.String())),
		Collection:   groupID,
		Kind:         revocations.LifecycleInvitationRevoke,
		InvitationID: invitationID,
		CancelledAt:  now,
		RecordedAt:   now,
	}
	if err := svc.recordAndApplyLifecycle(ctx, request, func(revocations.LifecycleOperation, bool) error {
		return nil
	}); err != nil {
		return err
	}
	return nil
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
	return svc.acceptBoundInvitation(ctx, repo.InvitationAcceptance{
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

// ConfirmPreparation is the explicit owner action that claims an operator
// prepared collection. Opening the link or signing in alone never calls this.
func (svc *GroupService) ConfirmPreparation(ctx Context, invitationID uuid.UUID) (repo.Group, error) {
	// A hosted session has a provider-backed access lease and must still be
	// valid. Deployments that keep local login enabled can confirm from that
	// authenticated session; the exact hosted identity match below remains the
	// authority in both cases.
	if ctx.HostedSessionID != uuid.Nil && svc.hostedSessions != nil {
		if err := svc.hostedSessions.Authorize(ctx.Context, ctx.HostedSessionID); err != nil {
			return repo.Group{}, err
		}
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
	if issuer == "" || subject == "" {
		return repo.Group{}, ErrHostedInvitationOnly
	}
	blocked, err := svc.repos.Commercial.AccountDeletionBlocks(ctx.Context, issuer, subject)
	if err != nil {
		return repo.Group{}, err
	}
	if blocked {
		return repo.Group{}, repo.ErrAccountDeletionPending
	}
	acceptance := repo.InvitationAcceptance{
		InvitationID:       invitationID,
		UserID:             ctx.UID,
		Issuer:             issuer,
		Subject:            subject,
		Hosted:             true,
		ConfirmPreparation: true,
		Now:                time.Now(),
	}
	purpose, err := svc.repos.Groups.InvitationPurpose(ctx.Context, invitationID)
	if err != nil {
		return repo.Group{}, err
	}
	if purpose != repo.InvitationPurposeOwnerPreparation {
		return repo.Group{}, repo.ErrPreparationConfirmation
	}
	return svc.acceptInvitationUse(ctx, acceptance, repo.InvitationPurposeOwnerPreparation, func(invitation repo.GroupInvitation, replay bool) (repo.Group, error) {
		accepted, err := svc.repos.Groups.InvitationAcceptByID(ctx.Context, acceptance)
		if err == nil {
			return accepted, nil
		}
		if replay {
			if owner, ownerErr := svc.repos.Groups.IsOwnerOf(ctx.Context, ctx.UID, invitation.Group.ID); ownerErr == nil && owner {
				return svc.repos.Groups.GroupByID(ctx.Context, invitation.Group.ID)
			}
		}
		return repo.Group{}, err
	})
}

// acceptBoundInvitation validates the acceptance, records its use in the
// independent journal, and only then applies it. A failed apply keeps the
// collection closed until a replay repairs it.
func (svc *GroupService) acceptBoundInvitation(ctx Context, acceptance repo.InvitationAcceptance) (repo.Group, error) {
	return svc.acceptInvitationUse(ctx, acceptance, repo.InvitationPurposeMember, func(invitation repo.GroupInvitation, replay bool) (repo.Group, error) {
		accepted, err := svc.repos.Groups.InvitationAcceptByID(ctx.Context, acceptance)
		if err == nil {
			return accepted, nil
		}
		if replay && (errors.Is(err, repo.ErrInvitationUsedUp) || errors.Is(err, repo.ErrInvitationBindingConsumed) || errors.Is(err, repo.ErrInvitationAlreadyMember)) {
			if existing, lookupErr := svc.repos.Groups.GroupByID(ctx.Context, invitation.Group.ID); lookupErr == nil {
				return existing, nil
			}
		}
		return repo.Group{}, err
	})
}

// acceptInvitationUse validates one acceptance, verifies the collection
// against the journal, and records the use before applying it. The apply
// callback receives the replay flag so an exact retry can resolve to the state
// the first attempt already established.
func (svc *GroupService) acceptInvitationUse(ctx Context, acceptance repo.InvitationAcceptance, defaultPurpose string, apply func(repo.GroupInvitation, bool) (repo.Group, error)) (repo.Group, error) {
	invitation, err := svc.repos.Groups.ValidateInvitationAcceptance(ctx.Context, acceptance)
	if err != nil {
		return repo.Group{}, err
	}
	if svc.HasMembershipJournal() && acceptance.Hosted && !acceptance.ConfirmPreparation {
		// The journaled acceptance spans a separate database, so the database
		// transaction alone cannot keep the allowance check and the membership
		// insert together. The owner lock serializes acceptances into different
		// collections; the first read above is only a fast refusal, so validate
		// again once the lock is held.
		unlock, err := svc.repos.Groups.LockGuestAcceptance(ctx.Context, invitation.Group.ID)
		if err != nil {
			return repo.Group{}, err
		}
		defer unlock()
		acceptance.Now = time.Now()
		invitation, err = svc.repos.Groups.ValidateInvitationAcceptance(ctx.Context, acceptance)
		if err != nil {
			return repo.Group{}, err
		}
	}
	if err := svc.CheckVerifiedCollection(ctx.Context, invitation.Group.ID); err != nil {
		return repo.Group{}, err
	}
	request, _, skip, err := svc.prepareInvitationUse(ctx, invitation, acceptance, defaultPurpose)
	if err != nil {
		return repo.Group{}, err
	}
	if skip {
		return apply(invitation, false)
	}
	return svc.applyInvitationUse(ctx, request, func(_ revocations.LifecycleOperation, replay bool) (repo.Group, error) {
		return apply(invitation, replay)
	})
}

// prepareInvitationUse builds the durable use record for one acceptance. It
// returns skip when no journal is configured.
func (svc *GroupService) prepareInvitationUse(ctx Context, invitation repo.GroupInvitation, acceptance repo.InvitationAcceptance, defaultPurpose string) (revocations.LifecycleRequest, repo.Group, bool, error) {
	if svc.revocations == nil {
		return revocations.LifecycleRequest{}, repo.Group{}, true, nil
	}
	purpose := invitation.Purpose
	if purpose == "" {
		purpose = defaultPurpose
	}
	role := invitation.Role
	if purpose == repo.InvitationPurposeOwnerPreparation {
		role = usergroup.RoleOwner.String()
	}
	if role == "" {
		role = usergroup.RoleUser.String()
	}
	membershipID := uuid.NewSHA1(uuid.NameSpaceOID,
		[]byte("invitation.membership:"+invitation.ID.String()+":"+acceptance.UserID.String()))
	now := time.Now().UTC()
	return revocations.LifecycleRequest{
		ID:           uuid.NewSHA1(uuid.NameSpaceOID, []byte("invitation.use:"+invitation.ID.String())),
		Collection:   invitation.Group.ID,
		Kind:         revocations.LifecycleInvitationUse,
		InvitationID: invitation.ID,
		UserID:       acceptance.UserID,
		MembershipID: membershipID,
		Role:         role,
		RecordedAt:   now,
	}, repo.Group{}, false, nil
}

func (svc *GroupService) applyInvitationUse(ctx Context, request revocations.LifecycleRequest, apply func(revocations.LifecycleOperation, bool) (repo.Group, error)) (repo.Group, error) {
	var result repo.Group
	err := svc.recordAndApplyLifecycle(ctx.Context, request, func(operation revocations.LifecycleOperation, replay bool) error {
		group, err := apply(operation, replay)
		if err != nil {
			return err
		}
		result = group
		return nil
	})
	if errors.Is(err, revocations.ErrConflict) {
		return repo.Group{}, repo.ErrInvitationUsedUp
	}
	if err != nil {
		return repo.Group{}, err
	}
	if result.ID == uuid.Nil {
		group, err := svc.repos.Groups.GroupByID(ctx.Context, request.Collection)
		if err != nil {
			return repo.Group{}, err
		}
		result = group
	}
	return result, nil
}
