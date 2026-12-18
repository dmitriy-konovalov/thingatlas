package v1

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/adapters"
)

type AppKeyCollectionPayload struct {
	CollectionID uuid.UUID `json:"collectionId"`
	GroupID      uuid.UUID `json:"groupId,omitempty"`
	Access       string    `json:"access" enums:"read,write"`
}

type AppKeyCreatePayload struct {
	Name         string                    `json:"name" validate:"required,min=1,max=255"`
	ExpiresAt    json.RawMessage           `json:"expiresAt,omitempty" swaggertype:"string" extensions:"x-nullable"`
	NoExpiration *bool                     `json:"noExpiration,omitempty"`
	Collections  []AppKeyCollectionPayload `json:"collections"`
}

func appKeyCreateError(err error) error {
	switch {
	case errors.Is(err, services.ErrHostedAccountStatusUnavailable):
		return validate.NewRequestErrorCode(errors.New("hosted account status is unavailable"), http.StatusServiceUnavailable, "app_key_account_unavailable")
	case errors.Is(err, services.ErrAppKeyAccountDenied):
		return validate.NewRequestErrorCode(errors.New("hosted account is not allowed"), http.StatusForbidden, "app_key_account_denied")
	case errors.Is(err, repo.ErrHostedIdentityRequired):
		return validate.NewRequestError(err, http.StatusForbidden)
	case errors.Is(err, services.ErrAppKeyInvalidName),
		errors.Is(err, services.ErrAppKeyExpiryInvalid),
		errors.Is(err, services.ErrAppKeyExpiryConflict),
		errors.Is(err, services.ErrAppKeyCollectionsRequired),
		errors.Is(err, services.ErrAppKeyCollectionDuplicate),
		errors.Is(err, services.ErrAppKeyCollectionAccessInvalid):
		return validate.NewRequestError(err, http.StatusBadRequest)
	case errors.Is(err, services.ErrAppKeyCollectionUnavailable):
		return validate.NewRequestErrorCode(repo.ErrCollectionUnavailable, http.StatusForbidden, growthCodeCollectionUnavailable)
	case errors.Is(err, services.ErrAppKeyUnavailable):
		return validate.NewRequestErrorCode(errors.New("app key authentication is unavailable"), http.StatusServiceUnavailable, "app_key_unavailable")
	default:
		return err
	}
}

// HandleUserAppKeysList godoc
//
//	@Summary		List Hosted App Keys
//	@Tags			User
//	@Produce		json
//	@Success		200	{object}	[]repo.AppKeyOut
//	@Router			/v1/users/self/app-keys [GET]
//	@Security		Bearer
func (ctrl *V1Controller) HandleUserAppKeysList() errchain.HandlerFunc {
	fn := func(r *http.Request) ([]repo.AppKeyOut, error) {
		actor := services.UseUserCtx(r.Context())
		if actor == nil || actor.ID == uuid.Nil {
			return nil, validate.NewRequestError(errors.New("user not found in context"), http.StatusInternalServerError)
		}
		return ctrl.svc.AppKeys.List(r.Context(), actor.ID)
	}
	return adapters.Command(fn, http.StatusOK)
}

// HandleUserAppKeyCreate godoc
//
//	@Summary		Create Hosted App Key
//	@Tags			User
//	@Produce		json
//	@Param			payload	body		AppKeyCreatePayload	true	"App key name, optional expiration and fixed collection permissions"
//	@Success		201		{object}	repo.AppKeyCreatedOut
//	@Failure		400		{object}	validate.ErrorResponse
//	@Failure		403		{object}	validate.ErrorResponse	"Hosted account or a selected collection is not available"
//	@Failure		503		{object}	validate.ErrorResponse	"Account status or key hashing is unavailable"
//	@Router			/v1/users/self/app-keys [POST]
//	@Security		Bearer
func (ctrl *V1Controller) HandleUserAppKeyCreate() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		r.Body = http.MaxBytesReader(w, r.Body, 256*1024)
		var payload AppKeyCreatePayload
		if err := server.Decode(r, &payload); err != nil {
			return validate.NewRequestError(err, http.StatusBadRequest)
		}

		var (
			expiresAt    *time.Time
			noExpiration bool
		)
		if payload.NoExpiration != nil {
			noExpiration = *payload.NoExpiration
		}
		rawExpiry := bytes.TrimSpace(payload.ExpiresAt)
		switch {
		case len(rawExpiry) == 0:
		case string(rawExpiry) == "null":
			noExpiration = true
		default:
			if noExpiration {
				return appKeyCreateError(services.ErrAppKeyExpiryConflict)
			}
			var parsed time.Time
			if err := json.Unmarshal(rawExpiry, &parsed); err != nil {
				return validate.NewRequestError(errors.New("expiresAt must be an RFC 3339 timestamp or null"), http.StatusBadRequest)
			}
			expiresAt = &parsed
		}

		collections := make([]services.AppKeyCollectionRequest, 0, len(payload.Collections))
		for _, selected := range payload.Collections {
			collectionID := selected.CollectionID
			if collectionID == uuid.Nil {
				collectionID = selected.GroupID
			} else if selected.GroupID != uuid.Nil && selected.GroupID != collectionID {
				return validate.NewRequestError(errors.New("collectionId and groupId must match"), http.StatusBadRequest)
			}
			collections = append(collections, services.AppKeyCollectionRequest{
				CollectionID: collectionID,
				Access:       repo.AppKeyAccess(selected.Access),
			})
		}

		created, err := ctrl.svc.AppKeys.Create(services.NewContext(r.Context()), services.AppKeyCreateRequest{
			Name:         payload.Name,
			ExpiresAt:    expiresAt,
			NoExpiration: noExpiration,
			Collections:  collections,
		})
		if err != nil {
			return appKeyCreateError(err)
		}
		w.Header().Set("Cache-Control", "no-store")
		return server.JSON(w, http.StatusCreated, created)
	}
}

// HandleUserAppKeyDelete godoc
//
//	@Summary		Revoke Hosted App Key
//	@Tags			User
//	@Param			id	path	string	true	"App Key ID"
//	@Success		204
//	@Failure		404	{object}	validate.ErrorResponse
//	@Router			/v1/users/self/app-keys/{id} [DELETE]
//	@Security		Bearer
func (ctrl *V1Controller) HandleUserAppKeyDelete() errchain.HandlerFunc {
	fn := func(r *http.Request, id uuid.UUID) (any, error) {
		actor := services.UseUserCtx(r.Context())
		if actor == nil || actor.ID == uuid.Nil {
			return nil, validate.NewRequestError(errors.New("user not found in context"), http.StatusInternalServerError)
		}
		return nil, ctrl.svc.AppKeys.Revoke(r.Context(), actor.ID, id)
	}
	return adapters.CommandID("id", fn, http.StatusNoContent)
}
