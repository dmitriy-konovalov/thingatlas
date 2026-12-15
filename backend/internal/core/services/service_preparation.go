package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

// HostedPreparationRequest asks the operator service to reserve a collection
// for a known hosted identity, including an identity without a local profile.
type HostedPreparationRequest struct {
	OperationID uuid.UUID
	Name        string
	Issuer      string
	Subject     string
	ExpiresAt   time.Time
}

// HostedPreparationResult returns the prepared collection and, when this call
// created or reissued the link, its one-time secret.
type HostedPreparationResult struct {
	Group      repo.Group
	Invitation repo.GroupInvitation
	Token      string
	Created    bool
}

// PrepareHostedCollection reserves a place and issues the confirmation link.
// The operation UUID makes an exact operator retry reuse the same reservation;
// a retry issues a fresh link and revokes the previous one.
func (svc *GroupService) PrepareHostedCollection(ctx context.Context, in HostedPreparationRequest) (HostedPreparationResult, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Issuer = strings.TrimSpace(in.Issuer)
	in.Subject = strings.TrimSpace(in.Subject)
	if in.Name == "" || len(in.Name) > 255 || !validIssuer(in.Issuer) || in.Subject == "" {
		return HostedPreparationResult{}, repo.ErrPreparationIdentity
	}
	if !in.ExpiresAt.IsZero() && !in.ExpiresAt.After(time.Now()) {
		return HostedPreparationResult{}, ErrInvitationExpiryInvalid
	}
	token := hasher.GenerateToken()
	prepared, err := svc.repos.Groups.PrepareHostedCollection(ctx, repo.HostedPreparationInput{
		OperationID:         in.OperationID,
		Name:                in.Name,
		Issuer:              in.Issuer,
		Subject:             in.Subject,
		Token:               token.Hash,
		InvitationExpiresAt: in.ExpiresAt,
	})
	if err != nil {
		return HostedPreparationResult{}, err
	}
	if prepared.Created {
		return HostedPreparationResult{
			Group:      prepared.Group,
			Invitation: prepared.Invitation,
			Token:      token.Raw,
			Created:    true,
		}, nil
	}
	// An exact retry must not reserve a second place and must not silently
	// replace the link already delivered. The operator can request a new link
	// explicitly through ReissuePreparationInvitation.
	return HostedPreparationResult{Group: prepared.Group}, nil
}

// ReissuePreparationInvitation replaces the confirmation link for an
// unconfirmed preparation. The old link is recorded as revoked before the
// working database stops accepting it.
func (svc *GroupService) ReissuePreparationInvitation(ctx context.Context, collectionID uuid.UUID) (repo.GroupInvitation, string, error) {
	prepared, err := svc.repos.Groups.PreparationByID(ctx, collectionID)
	if err != nil {
		return repo.GroupInvitation{}, "", err
	}
	if err := svc.revokeReplacedInvitationsForPreparation(ctx, collectionID, prepared); err != nil {
		return repo.GroupInvitation{}, "", err
	}
	token := hasher.GenerateToken()
	invitation, err := svc.repos.Groups.InvitationCreateAddressed(ctx, collectionID, repo.GroupInvitationCreate{
		Token:            token.Hash,
		ExpiresAt:        time.Now().Add(defaultAddressedInvitationTTL),
		Uses:             1,
		RecipientIssuer:  prepared.ProvisioningIssuer,
		RecipientSubject: prepared.ProvisioningSubject,
		Role:             usergroup.RoleOwner.String(),
		Purpose:          repo.InvitationPurposeOwnerPreparation,
	})
	if err != nil {
		return repo.GroupInvitation{}, "", err
	}
	return invitation, token.Raw, nil
}

func (svc *GroupService) revokeReplacedInvitationsForPreparation(ctx context.Context, groupID uuid.UUID, prepared repo.Group) error {
	pending, err := svc.repos.Groups.PendingInvitationsForRecipient(ctx, groupID, prepared.ProvisioningIssuer, prepared.ProvisioningSubject, "", repo.InvitationPurposeOwnerPreparation)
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

// CancelHostedPreparation removes an unconfirmed preparation and frees its
// place. Link expiry, commercial pause and closure never do this implicitly.
func (svc *GroupService) CancelHostedPreparation(ctx context.Context, collectionID uuid.UUID) error {
	if svc.revocations == nil {
		return svc.repos.Groups.CancelPreparedCollection(ctx, collectionID)
	}
	// Check the current state before recording the cancellation so a
	// preparation already claimed by its owner is a definite rejection.
	if _, err := svc.repos.Groups.PreparationByID(ctx, collectionID); err != nil {
		if errors.Is(err, repo.ErrPreparationNotPending) || ent.IsNotFound(err) {
			log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", collectionID.String()).
				Msg("prepared collection cancellation refused")
		}
		return err
	}
	now := time.Now().UTC()
	request := revocations.LifecycleRequest{
		ID:          uuid.NewSHA1(uuid.NameSpaceOID, []byte("preparation.cancel:"+collectionID.String())),
		Collection:  collectionID,
		Kind:        revocations.LifecyclePreparationCancel,
		CancelledAt: now,
		RecordedAt:  now,
	}
	err := svc.recordAndApplyLifecycle(ctx, request, func(revocations.LifecycleOperation, bool) error {
		return nil
	})
	if errors.Is(err, revocations.ErrConflict) {
		return repo.ErrPreparationNotPending
	}
	return err
}
