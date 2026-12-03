package services

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

const OwnerInvitationPrefix = "owner_"

var ErrHostedRegistrationName = errors.New("name must contain between 1 and 255 bytes")

func (svc *UserService) RegisterWithHostedInvitation(ctx context.Context, data UserRegistration) error {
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
		_, err = svc.repos.Groups.ConfirmHostedOwner(ctx, data.GroupToken, uuid.Nil, &registration)
		return err
	}
	return svc.repos.Groups.RegisterHostedMember(ctx, hasher.HashToken(data.GroupToken), registration)
}
