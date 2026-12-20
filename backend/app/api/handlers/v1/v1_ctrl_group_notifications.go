package v1

import (
	"net/http"

	"github.com/hay-kot/httpkit/errchain"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/web/adapters"
)

// HandleGroupNotificationSettingsGet godoc
//
//	@Summary		Get Collection Notification Settings
//	@Description	Hosted collection owner reads the managed maintenance email summary setting. Disabled by default and scoped to this collection.
//	@Tags			Group
//	@Produce		json
//	@Success		200	{object}	repo.GroupNotificationSettings
//	@Failure		401	{object}	validate.ErrorResponse	"Authentication is required"
//	@Failure		403	{object}	validate.ErrorResponse	"Only the collection owner with ordinary access may read this setting"
//	@Router			/v1/groups/notifications [Get]
//	@Security		Bearer
func (ctrl *V1Controller) HandleGroupNotificationSettingsGet() errchain.HandlerFunc {
	fn := func(r *http.Request) (repo.GroupNotificationSettings, error) {
		auth := services.NewContext(r.Context())
		return ctrl.svc.Group.GetHostedNotificationSettings(auth)
	}
	return adapters.Command(fn, http.StatusOK)
}

// HandleGroupNotificationSettingsUpdate godoc
//
//	@Summary		Update Collection Notification Settings
//	@Description	Hosted collection owner enables or disables the managed maintenance email summary setting for this collection only.
//	@Tags			Group
//	@Produce		json
//	@Param			payload	body		repo.GroupNotificationSettings	true	"Notification settings"
//	@Success		200		{object}	repo.GroupNotificationSettings
//	@Failure		401		{object}	validate.ErrorResponse	"Authentication is required"
//	@Failure		403		{object}	validate.ErrorResponse	"Only the collection owner with ordinary access may change this setting"
//	@Failure		503		{object}	validate.ErrorResponse	"Collection writes are closed until instance restore reconciliation"
//	@Router			/v1/groups/notifications [Put]
//	@Security		Bearer
func (ctrl *V1Controller) HandleGroupNotificationSettingsUpdate() errchain.HandlerFunc {
	fn := func(r *http.Request, body repo.GroupNotificationSettings) (repo.GroupNotificationSettings, error) {
		auth := services.NewContext(r.Context())
		return ctrl.svc.Group.SetHostedNotificationSettings(auth, body.MaintenanceRemindersEnabled)
	}
	return adapters.Action(fn, http.StatusOK)
}
