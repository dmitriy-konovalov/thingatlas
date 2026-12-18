package v1

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
	"go.opentelemetry.io/otel/attribute"
)

// HandleUserRegistration godoc
//
//	@Summary	Register New User
//	@Tags		User
//	@Produce	json
//	@Param		payload	body	services.UserRegistration	true	"User Data"
//	@Success	204
//	@Failure	403	{string}	string	"Local login is not enabled, the invitation is not available, or the owner guest limit is reached"
//	@Failure	409	{string}	string	"Account already exists; sign in to accept the invitation"
//	@Router		/v1/users/register [Post]
func (ctrl *V1Controller) HandleUserRegistration() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleUserRegistration")
		defer span.End()

		if !ctrl.config.Options.AllowLocalLogin {
			span.SetAttributes(attribute.String("registration.outcome", "local_login_disabled"))
			return validate.NewRequestError(fmt.Errorf("local login is not enabled"), http.StatusForbidden)
		}

		regData := services.UserRegistration{}

		if err := server.Decode(r, &regData); err != nil {
			recordCtrlSpanError(span, err)
			span.SetAttributes(attribute.String("registration.outcome", "decode_failed"))
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("failed to decode user registration data")
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		span.SetAttributes(
			attribute.Int("user.name.length", len(regData.Name)),
			attribute.Int("user.email.length", len(regData.Email)),
			attribute.Int("user.password.length", len(regData.Password)),
			attribute.Bool("registration.has_group_token", regData.GroupToken != ""),
		)

		if !ctrl.allowRegistration && regData.GroupToken == "" {
			span.SetAttributes(attribute.String("registration.outcome", "registration_disabled"))
			return validate.NewRequestError(fmt.Errorf("user registration disabled"), http.StatusForbidden)
		}

		if ctrl.config.Cloud.Enabled {
			if err := ctrl.svc.User.RegisterWithHostedInvitation(services.NewContext(spanCtx), regData); err != nil {
				return hostedInvitationError(err)
			}
			return server.JSON(w, http.StatusNoContent, nil)
		}

		usr, err := ctrl.svc.User.RegisterUser(spanCtx, regData)
		if err != nil {
			recordCtrlSpanError(span, err)
			span.SetAttributes(attribute.String("registration.outcome", "register_failed"))
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("failed to register user")
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		span.SetAttributes(
			attribute.String("registration.outcome", "success"),
			attribute.String("group.id", usr.DefaultGroupID.String()),
		)

		return server.JSON(w, http.StatusNoContent, nil)
	}
}

// HandleUserSelf godoc
//
//	@Summary	Get User Self
//	@Tags		User
//	@Produce	json
//	@Success	200	{object}	Wrapped{item=repo.UserOut}
//	@Router		/v1/users/self [GET]
//	@Security	Bearer
func (ctrl *V1Controller) HandleUserSelf() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleUserSelf")
		defer span.End()

		// The auth middleware has already loaded the user (handles both
		// session tokens and API keys); just return what's in context.
		usr := services.UseUserCtx(spanCtx)
		if usr == nil || usr.ID == uuid.Nil {
			span.SetAttributes(attribute.String("self.outcome", "lookup_failed"))
			log.Error().Str("event", oplog.EventUserAccount).Str("code", "user_context_missing").Msg("failed to get user")
			return validate.NewRequestError(errors.New("user not found in context"), http.StatusInternalServerError)
		}
		span.SetAttributes()

		// A hosted App key receives only the owner's basic profile fields.
		// Collection IDs, roles, default collection and IdP identifiers stay
		// private to the interactive session profile.
		if services.IsAppKeyAuth(spanCtx) {
			return server.JSON(w, http.StatusOK, Wrap(AppKeySelfProfile{
				ID:    usr.ID,
				Name:  usr.Name,
				Email: usr.Email,
			}))
		}
		return server.JSON(w, http.StatusOK, Wrap(*usr))
	}
}

type AppKeySelfProfile struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
}

// HandleUserSelfSubscription godoc
//
//	@Summary		Get Current Subscription
//	@Description	Returns the owner's current plan, effective state and current period end from the commercial source. Available in hosted mode; the period end is not a rights-snapshot expiry.
//	@Tags			User
//	@Produce		json
//	@Success		200	{object}	Wrapped{item=services.SubscriptionOut}
//	@Failure		403	{object}	validate.ErrorResponse
//	@Failure		404	{object}	validate.ErrorResponse	"The owner has no assigned plan"
//	@Failure		503	{object}	validate.ErrorResponse	"The commercial source is unavailable or not configured"
//	@Router			/v1/users/self/subscription [GET]
//	@Security		Bearer
func (ctrl *V1Controller) HandleUserSelfSubscription() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleUserSelfSubscription")
		defer span.End()

		actor := services.UseUserCtx(spanCtx)
		if actor == nil || actor.ID == uuid.Nil {
			return validate.NewRequestError(errors.New("user not found in context"), http.StatusInternalServerError)
		}
		if actor.OidcIssuer == nil || actor.OidcSubject == nil || *actor.OidcIssuer == "" || *actor.OidcSubject == "" {
			return validate.NewRequestError(errors.New("a hosted identity is required"), http.StatusForbidden)
		}
		if ctrl.svc.Subscription == nil {
			return validate.NewRequestErrorCode(errors.New("subscription is unavailable"), http.StatusServiceUnavailable, "subscription_unavailable")
		}
		subscription, err := ctrl.svc.Subscription.Current(spanCtx, *actor.OidcIssuer, *actor.OidcSubject)
		if err != nil {
			switch {
			case errors.Is(err, services.ErrSubscriptionNotFound):
				return validate.NewRequestErrorCode(errors.New("subscription not found"), http.StatusNotFound, "subscription_not_found")
			case errors.Is(err, services.ErrSubscriptionUnavailable):
				oplog.Warn(spanCtx, oplog.EventCommercialUsage).Str("code", "subscription_unavailable").Msg("current subscription could not be read")
				return validate.NewRequestErrorCode(errors.New("subscription is unavailable"), http.StatusServiceUnavailable, "subscription_unavailable")
			default:
				recordCtrlSpanError(span, err)
				oplog.Warn(spanCtx, oplog.EventCommercialUsage).Str("code", "subscription_read_failed").Msg("current subscription read failed")
				return validate.NewRequestErrorCode(errors.New("subscription is unavailable"), http.StatusServiceUnavailable, "subscription_unavailable")
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		return server.JSON(w, http.StatusOK, Wrap(subscription))
	}
}

// HandleUserSelfCommercialUsage godoc
//
//	@Summary	Get Current Commercial Usage
//	@Tags		User
//	@Produce	json
//	@Success	200	{object}	Wrapped{item=repo.CommercialUsageSummary}
//	@Router		/v1/users/self/commercial-usage [GET]
//	@Security	Bearer
func (ctrl *V1Controller) HandleUserSelfCommercialUsage() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleUserSelfCommercialUsage")
		defer span.End()

		actor := services.UseUserCtx(spanCtx)
		if actor == nil || actor.ID == uuid.Nil {
			recordCtrlSpanError(span, errors.New("user context not found"))
			return validate.NewRequestError(errors.New("user not found in context"), http.StatusInternalServerError)
		}
		span.SetAttributes()

		usage, err := ctrl.repo.Commercial.UsageSummary(spanCtx, actor.ID)
		if err != nil {
			recordCtrlSpanError(span, err)
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		span.SetAttributes(
			attribute.Bool("commercial.limits_active", usage.LimitsActive),
			attribute.Int64("commercial.collection_places_used", usage.CollectionPlaces.Used),
			attribute.Int64("commercial.items_used", usage.Items.Used),
			attribute.Int64("commercial.attachment_bytes_used", usage.AttachmentBytes.Used),
		)

		w.Header().Set("Cache-Control", "no-store")
		return server.JSON(w, http.StatusOK, Wrap(usage))
	}
}

// HandleUserSelfUpdate godoc
//
//	@Summary	Update Account
//	@Tags		User
//	@Produce	json
//	@Param		payload	body		repo.UserUpdate	true	"User Data"
//	@Success	200		{object}	Wrapped{item=repo.UserUpdate}
//	@Router		/v1/users/self [PUT]
//	@Security	Bearer
func (ctrl *V1Controller) HandleUserSelfUpdate() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleUserSelfUpdate")
		defer span.End()

		updateData := repo.UserUpdate{}
		if err := server.Decode(r, &updateData); err != nil {
			recordCtrlSpanError(span, err)
			span.SetAttributes(attribute.String("update.outcome", "decode_failed"))
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("failed to decode user update data")
			return validate.NewRequestError(err, http.StatusBadRequest)
		}

		actor := services.UseUserCtx(spanCtx)
		span.SetAttributes()
		newData, err := ctrl.svc.User.UpdateSelf(spanCtx, actor.ID, updateData)
		if err != nil {
			recordCtrlSpanError(span, err)
			span.SetAttributes(attribute.String("update.outcome", "service_failed"))
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		span.SetAttributes(attribute.String("update.outcome", "success"))

		return ctrl.svc.Group.ReadVerifiedMemberships(spanCtx, newData, func(user repo.UserOut) error {
			err := server.JSON(w, http.StatusOK, Wrap(user))
			if ctrl.svc.Group.HasMembershipJournal() {
				return mid.FlushCollectionResponse(w, err)
			}
			return err
		})
	}
}

// HandleUserSelfDelete godoc
//
//	@Summary	Delete Account
//	@Tags		User
//	@Produce	json
//	@Success	204
//	@Router		/v1/users/self [DELETE]
//	@Security	Bearer
func (ctrl *V1Controller) HandleUserSelfDelete() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleUserSelfDelete")
		defer span.End()

		if ctrl.isDemo {
			span.SetAttributes(attribute.String("delete.outcome", "demo_blocked"))
			return validate.NewRequestError(nil, http.StatusForbidden)
		}

		actor := services.UseUserCtx(spanCtx)
		span.SetAttributes()
		var err error
		if ctrl.config.Cloud.Enabled {
			err = ctrl.svc.User.DeleteHostedAccount(services.NewContext(spanCtx))
		} else {
			err = ctrl.svc.User.DeleteSelf(spanCtx, actor.ID)
		}
		if errors.Is(err, services.ErrOwnsCollections) {
			span.SetAttributes(attribute.String("delete.outcome", "owns_collections"))
			return validate.NewRequestError(err, http.StatusConflict)
		}
		if err != nil {
			recordCtrlSpanError(span, err)
			span.SetAttributes(attribute.String("delete.outcome", "delete_failed"))
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		span.SetAttributes(attribute.String("delete.outcome", "success"))

		return server.JSON(w, http.StatusNoContent, nil)
	}
}

// HandleUserSelfSettingsGet godoc
//
//	@Summary	Get user settings
//	@Tags		User
//	@Produce	json
//	@Success	200	{object}	Wrapped{item=map[string]interface{}}
//	@Router		/v1/users/self/settings [GET]
//	@Security	Bearer
func (ctrl *V1Controller) HandleUserSelfSettingsGet() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleUserSelfSettingsGet")
		defer span.End()

		actor := services.UseUserCtx(spanCtx)
		span.SetAttributes()
		settings, err := ctrl.svc.User.GetSettings(spanCtx, actor.ID)
		if err != nil {
			recordCtrlSpanError(span, err)
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		span.SetAttributes(attribute.Int("settings.keys.count", len(settings)))

		w.Header().Set("Cache-Control", "no-store")
		return server.JSON(w, http.StatusOK, Wrap(settings))
	}
}

// HandleUserSelfSettingsUpdate godoc
//
//	@Summary	Update user settings
//	@Tags		User
//	@Produce	json
//	@Success	200	{object}	Wrapped{item=map[string]interface{}}
//	@Router		/v1/users/self/settings [PUT]
//	@Param		payload	body	map[string]interface{}	true	"Settings Data"
//	@Security	Bearer
func (ctrl *V1Controller) HandleUserSelfSettingsUpdate() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleUserSelfSettingsUpdate")
		defer span.End()

		r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
		var settings map[string]interface{}
		if err := server.Decode(r, &settings); err != nil {
			recordCtrlSpanError(span, err)
			span.SetAttributes(attribute.String("settings.outcome", "decode_failed"))
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("failed to decode user settings data")
			return validate.NewRequestError(err, http.StatusBadRequest)
		}
		span.SetAttributes(attribute.Int("settings.keys.count", len(settings)))

		actor := services.UseUserCtx(spanCtx)
		span.SetAttributes()
		if err := ctrl.svc.User.SetSettings(spanCtx, actor.ID, settings); err != nil {
			recordCtrlSpanError(span, err)
			span.SetAttributes(attribute.String("settings.outcome", "set_failed"))
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}

		ctx := services.NewContext(spanCtx)
		ctrl.bus.Publish(eventbus.EventUserMutation, eventbus.GroupMutationEvent{GID: ctx.GID})

		newSettings, err := ctrl.svc.User.GetSettings(spanCtx, actor.ID)
		if err != nil {
			recordCtrlSpanError(span, err)
			span.SetAttributes(attribute.String("settings.outcome", "reload_failed"))
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		span.SetAttributes(attribute.String("settings.outcome", "success"))

		w.Header().Set("Cache-Control", "no-store")
		return server.JSON(w, http.StatusOK, Wrap(newSettings))
	}
}

type (
	ChangePassword struct {
		Current string `json:"current,omitempty"`
		New     string `json:"new,omitempty"`
	}
)

// HandleUserSelfChangePassword godoc
//
//	@Summary	Change Password
//	@Tags		User
//	@Success	204
//	@Param		payload	body	ChangePassword	true	"Password Payload"
//	@Router		/v1/users/change-password [PUT]
//	@Security	Bearer
func (ctrl *V1Controller) HandleUserSelfChangePassword() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleUserSelfChangePassword")
		defer span.End()

		if ctrl.isDemo {
			span.SetAttributes(attribute.String("change_password.outcome", "demo_blocked"))
			return validate.NewRequestError(nil, http.StatusForbidden)
		}

		var cp ChangePassword
		err := server.Decode(r, &cp)
		if err != nil {
			recordCtrlSpanError(span, err)
			span.SetAttributes(attribute.String("change_password.outcome", "decode_failed"))
			log.Error().Str("event", oplog.EventUserAccount).Str("error_type", oplog.ErrorType(err)).Msg("user failed to change password")
		}
		span.SetAttributes(
			attribute.Int("password.current.length", len(cp.Current)),
			attribute.Int("password.new.length", len(cp.New)),
		)

		ctx := services.NewContext(spanCtx)
		span.SetAttributes()

		ok := ctrl.svc.User.ChangePassword(ctx, cp.Current, cp.New)
		span.SetAttributes(attribute.Bool("change_password.ok", ok))
		if !ok {
			span.SetAttributes(attribute.String("change_password.outcome", "service_rejected"))
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		span.SetAttributes(attribute.String("change_password.outcome", "success"))

		return server.JSON(w, http.StatusNoContent, nil)
	}
}
