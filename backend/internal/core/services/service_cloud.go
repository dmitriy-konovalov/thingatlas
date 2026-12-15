package services

import (
	"errors"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

var (
	ErrHostedRegistrationName = errors.New("name must contain between 1 and 255 bytes")
	ErrOwnsCollections        = errors.New("your collections must be closed before you can delete your account")
)

// CreateHostedCollection lets a signed-in owner explicitly create their own
// hosted collection. The repository checks the fresh commercial scope and
// reserves one collection place in the same transaction as the insert.
func (svc *GroupService) CreateHostedCollection(ctx Context, name string) (repo.Group, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 255 {
		return repo.Group{}, ErrHostedRegistrationName
	}
	return svc.repos.Groups.CreateHostedCollection(ctx, ctx.UID, name)
}

func (svc *GroupService) CanReceiveHostedCollectionEvents(ctx Context) bool {
	ok, err := svc.repos.Groups.HostedMemberCanUseCollection(ctx, ctx.UID, ctx.GID)
	if err != nil {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("error_type", oplog.ErrorType(err)).Str("collection_id", ctx.GID.String()).Msg("could not authorize hosted collection event")
		return false
	}
	return ok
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
