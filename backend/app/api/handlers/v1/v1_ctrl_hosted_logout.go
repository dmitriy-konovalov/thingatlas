package v1

import (
	"errors"
	"net/http"

	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

// HandleOIDCBackchannelLogout godoc
//
//	@Summary		OIDC Back-Channel Logout
//	@Description	Receives a signed logout token from the hosted OpenID Provider.
//	@Description	The token is validated before any local session changes.
//	@Tags			Authentication
//	@Accept			x-www-form-urlencoded
//	@Param			logout_token	formData	string	true	"Signed logout token"
//	@Success		200
//	@Failure		400	{string}	string	"invalid logout token"
//	@Router			/v1/users/login/oidc/backchannel-logout [POST]
func (ctrl *V1Controller) HandleOIDCBackchannelLogout() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleOIDCBackchannelLogout")
		defer span.End()

		if ctrl.oidcProvider == nil || !ctrl.oidcProvider.HostedIdentityEnabled() {
			return validate.NewRequestError(errors.New("hosted identity is not enabled"), http.StatusNotFound)
		}
		if r.Method != http.MethodPost {
			return validate.NewRequestError(errors.New("method not allowed"), http.StatusMethodNotAllowed)
		}
		if err := r.ParseForm(); err != nil {
			return validate.NewRequestError(errors.New("invalid form body"), http.StatusBadRequest)
		}
		raw := r.PostFormValue("logout_token")
		if raw == "" {
			return validate.NewRequestError(errors.New("logout_token is required"), http.StatusBadRequest)
		}

		claims, err := ctrl.oidcProvider.ValidateLogoutToken(spanCtx, raw)
		if err != nil {
			log.Warn().Str("event", oplog.EventHostedOIDC).Str("error_type", oplog.ErrorType(err)).Msg("rejected OIDC back-channel logout token")
			return validate.NewRequestError(errors.New("invalid logout token"), http.StatusBadRequest)
		}

		var affected int
		if claims.SessionID != "" {
			affected, err = ctrl.svc.HostedSessions.RevokeBySID(
				spanCtx, claims.Issuer, claims.SessionID, claims.Subject, "backchannel_sid",
			)
		} else {
			affected, err = ctrl.svc.HostedSessions.RevokeBySubject(
				spanCtx, claims.Issuer, claims.Subject, claims.IssuedAt, "backchannel_subject",
			)
		}
		if err != nil {
			return err
		}

		// Record the receipt only after the local changes committed. A crash
		// between the two makes a retry re-apply an idempotent revocation
		// instead of ignoring a notification that was never applied.
		fresh, err := ctrl.svc.HostedSessions.RecordLogoutJTI(spanCtx, claims.Issuer, claims.JTI)
		if err != nil {
			return err
		}
		if !fresh {
			return server.JSON(w, http.StatusOK, map[string]bool{"ok": true})
		}

		log.Info().Str("event", oplog.EventHostedOIDC).
			Bool("sid_scoped", claims.SessionID != "").
			Int("sessions_revoked", affected).
			Msg("applied OIDC back-channel logout")
		return server.JSON(w, http.StatusOK, map[string]interface{}{"ok": true, "revoked": affected})
	}
}
