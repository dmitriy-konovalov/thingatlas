package services

import (
	"net/http"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

// GetHostedNotificationSettings returns the owner-only hosted notification
// setting for the acting collection after verifying the current owner,
// verified collection state and ordinary access.
func (svc *GroupService) GetHostedNotificationSettings(ctx Context) (repo.GroupNotificationSettings, error) {
	if err := svc.requireHostedNotificationOwner(ctx); err != nil {
		return repo.GroupNotificationSettings{}, err
	}
	settings, err := svc.repos.Groups.NotificationSettings(ctx.Context, ctx.GID)
	if err != nil {
		return repo.GroupNotificationSettings{}, hostedNotificationAccessError(err)
	}
	return settings, nil
}

// SetHostedNotificationSettings changes the owner-only hosted notification
// setting for the acting collection.
func (svc *GroupService) SetHostedNotificationSettings(ctx Context, enabled bool) (repo.GroupNotificationSettings, error) {
	if err := svc.requireHostedNotificationOwner(ctx); err != nil {
		return repo.GroupNotificationSettings{}, err
	}
	settings, err := svc.repos.Groups.SetNotificationSettings(ctx.Context, ctx.GID, enabled)
	if err != nil {
		return repo.GroupNotificationSettings{}, hostedNotificationAccessError(err)
	}
	return settings, nil
}

func (svc *GroupService) requireHostedNotificationOwner(ctx Context) error {
	if err := svc.requireOwner(ctx); err != nil {
		return err
	}
	if err := svc.CheckVerifiedCollection(ctx.Context, ctx.GID); err != nil {
		return err
	}
	usable, err := svc.repos.Groups.HostedCollectionUsable(ctx.Context, ctx.GID)
	if err != nil {
		return err
	}
	if !usable {
		return validate.NewRequestError(repo.ErrCollectionUnavailable, http.StatusForbidden)
	}
	return nil
}

func hostedNotificationAccessError(err error) error {
	if err == nil {
		return nil
	}
	if ent.IsNotFound(err) {
		return validate.NewRequestError(repo.ErrCollectionUnavailable, http.StatusForbidden)
	}
	return err
}
