package services

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

const OwnerInvitationPrefix = "owner_"
const ownerInvitationLifetime = 7 * 24 * time.Hour

var (
	ErrHostedRegistrationName = errors.New("name must contain between 1 and 255 bytes")
	ErrProvisionConflict      = errors.New("operation ID was already used with different collection details")
	ErrOwnsCollections        = errors.New("your collections must be closed before you can delete your account")
)

func (svc *GroupService) PrepareHostedCollection(ctx Context, operation, name, email string) (repo.PreparedCollection, error) {
	groups := svc.repos.Groups
	fingerprint := sha256.Sum256([]byte(name + "\x00" + email))
	digest := hex.EncodeToString(fingerprint[:])
	prepared, err := groups.FindHostedCollection(ctx, operation)
	if ent.IsNotFound(err) {
		prepared, err = groups.CreateHostedCollection(ctx, repo.HostedCollectionCreate{
			Operation: operation, Name: name, Email: email, Fingerprint: digest,
			Token: newOwnerInvitationToken(ctx), ExpiresAt: time.Now().Add(ownerInvitationLifetime),
		})
		if !ent.IsConstraintError(err) {
			return prepared, err
		}
		// A concurrent request may have committed the same operation.
		existing, lookupErr := groups.FindHostedCollection(ctx, operation)
		if ent.IsNotFound(lookupErr) {
			return repo.PreparedCollection{}, err
		}
		prepared, err = existing, lookupErr
	}
	if err != nil {
		return repo.PreparedCollection{}, err
	}
	if prepared.Fingerprint != digest {
		return repo.PreparedCollection{}, ErrProvisionConflict
	}
	now := time.Now()
	if prepared.InvitationExpiry != nil && !prepared.InvitationExpiry.After(now) {
		if err := groups.ReplaceExpiredOwnerInvitation(ctx, prepared.ID, newOwnerInvitationToken(ctx), now, now.Add(ownerInvitationLifetime)); err != nil {
			return repo.PreparedCollection{}, err
		}
		return groups.FindHostedCollection(ctx, operation)
	}
	return prepared, nil
}

func newOwnerInvitationToken(ctx Context) string {
	return OwnerInvitationPrefix + hasher.GenerateTokenCtx(ctx).Raw
}

func (svc *GroupService) CanReceiveHostedCollectionEvents(ctx Context) bool {
	ok, err := svc.repos.Groups.HostedMemberCanUseCollection(ctx, ctx.UID, ctx.GID)
	if err != nil {
		log.Warn().Err(err).Str("collection_id", ctx.GID.String()).Msg("could not authorize hosted collection event")
		return false
	}
	return ok
}

func (svc *UserService) ConfirmHostedOwner(ctx Context, token string) (repo.Group, error) {
	if !strings.HasPrefix(token, OwnerInvitationPrefix) || ctx.User == nil {
		return repo.Group{}, repo.ErrOwnerInvitation
	}
	email := strings.ToLower(strings.TrimSpace(ctx.User.Email))
	return svc.repos.Groups.ConfirmHostedOwner(ctx, token, email, ctx.UID, nil)
}

func (svc *UserService) RegisterWithHostedInvitation(ctx Context, data UserRegistration) error {
	if len(data.Password) < PasswordMinLength {
		return ErrorPasswordTooShort
	}
	name := strings.TrimSpace(data.Name)
	if name == "" || len(name) > 255 {
		return ErrHostedRegistrationName
	}

	password, err := hasher.HashPasswordCtx(ctx, data.Password)
	if err != nil {
		return err
	}
	registration := repo.UserCreate{Name: name, Email: data.Email, Password: &password}
	if strings.HasPrefix(data.GroupToken, OwnerInvitationPrefix) {
		email := strings.ToLower(strings.TrimSpace(data.Email))
		matches, err := svc.repos.Groups.HostedOwnerInvitationMatches(ctx, data.GroupToken, email)
		if err != nil {
			return err
		}
		if !matches {
			return repo.ErrOwnerInvitation
		}
		_, err = svc.repos.Users.GetOneEmailNoEdges(ctx, email)
		if err == nil || ent.IsNotSingular(err) {
			return repo.ErrOwnerAccountExists
		}
		if !ent.IsNotFound(err) {
			return err
		}
		_, err = svc.repos.Groups.ConfirmHostedOwner(ctx, data.GroupToken, email, uuid.Nil, &registration)
		return err
	}
	return svc.repos.Groups.RegisterHostedMember(ctx, hasher.HashToken(data.GroupToken), registration)
}

func (svc *UserService) DeleteHostedAccount(ctx Context) error {
	deleted, err := svc.repos.Users.DeleteWithoutOwnedCollections(ctx, ctx.UID)
	if err != nil {
		return err
	}
	if !deleted {
		return ErrOwnsCollections
	}
	return nil
}
