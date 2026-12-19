package v1

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/adapters"
)

type AppKeyCollectionPayload struct {
	CollectionID uuid.UUID `json:"collectionId"`
	Access       string    `json:"access"       enums:"read,write"`
}

// AppKeyExpiration distinguishes an omitted expiresAt (default TTL), an
// explicit null (no expiration), and an RFC 3339 date without changing the
// service contract into a three-valued primitive.
type AppKeyExpiration struct {
	Present bool
	Null    bool
	At      *time.Time
}

func (e *AppKeyExpiration) UnmarshalJSON(data []byte) error {
	e.Present = true
	trimmed := bytes.TrimSpace(data)
	if string(trimmed) == "null" {
		e.Null = true
		return nil
	}
	var at time.Time
	if err := json.Unmarshal(trimmed, &at); err != nil {
		return errors.New("expiresAt must be an RFC 3339 timestamp or null")
	}
	e.At = &at
	return nil
}

func (e AppKeyExpiration) MarshalJSON() ([]byte, error) {
	if e.At != nil {
		return json.Marshal(e.At)
	}
	return []byte("null"), nil
}

type AppKeyCreatePayload struct {
	Name         string                    `json:"name"                   validate:"required,min=1,max=255"`
	ExpiresAt    AppKeyExpiration          `json:"expiresAt,omitempty"    extensions:"x-nullable"           swaggertype:"string"`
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
//	@Summary	List Hosted App Keys
//	@Tags		User
//	@Produce	json
//	@Success	200	{object}	[]repo.AppKeyOut
//	@Router		/v1/users/self/app-keys [GET]
//	@Security	Bearer
func (ctrl *V1Controller) HandleUserAppKeysList() errchain.HandlerFunc {
	fn := func(r *http.Request) ([]repo.AppKeyOut, error) {
		actor := services.UseUserCtx(r.Context())
		if actor == nil || actor.ID == uuid.Nil {
			return nil, validate.NewRequestError(errors.New("user not found in context"), http.StatusInternalServerError)
		}
		return ctrl.svc.AppKeys.List(services.NewContext(r.Context()))
	}
	return adapters.Command(fn, http.StatusOK)
}

// HandleUserAppKeyCreate godoc
//
//	@Summary	Create Hosted App Key
//	@Tags		User
//	@Produce	json
//	@Param		payload	body		AppKeyCreatePayload	true	"App key name, optional expiration and fixed collection permissions"
//	@Success	201		{object}	repo.AppKeyCreatedOut
//	@Failure	400		{object}	validate.ErrorResponse
//	@Failure	403		{object}	validate.ErrorResponse	"Hosted account or a selected collection is not available"
//	@Failure	503		{object}	validate.ErrorResponse	"Account status or key hashing is unavailable"
//	@Router		/v1/users/self/app-keys [POST]
//	@Security	Bearer
func (ctrl *V1Controller) HandleUserAppKeyCreate() errchain.HandlerFunc {
	fn := func(r *http.Request, payload AppKeyCreatePayload) (repo.AppKeyCreatedOut, error) {
		noExpiration := payload.NoExpiration != nil && *payload.NoExpiration
		if payload.ExpiresAt.Null {
			noExpiration = true
		}
		collections := make([]services.AppKeyCollectionRequest, 0, len(payload.Collections))
		for _, selected := range payload.Collections {
			collections = append(collections, services.AppKeyCollectionRequest{
				CollectionID: selected.CollectionID,
				Access:       repo.AppKeyAccess(selected.Access),
			})
		}
		created, err := ctrl.svc.AppKeys.Create(services.NewContext(r.Context()), services.AppKeyCreateRequest{
			Name:         payload.Name,
			ExpiresAt:    payload.ExpiresAt.At,
			NoExpiration: noExpiration,
			Collections:  collections,
		})
		if err != nil {
			return repo.AppKeyCreatedOut{}, appKeyCreateError(err)
		}
		return created, nil
	}
	return adapters.Action(fn, http.StatusCreated)
}

// HandleUserAppKeyDelete godoc
//
//	@Summary	Revoke Hosted App Key
//	@Tags		User
//	@Param		id	path	string	true	"App Key ID"
//	@Success	204
//	@Failure	404	{object}	validate.ErrorResponse
//	@Router		/v1/users/self/app-keys/{id} [DELETE]
//	@Security	Bearer
func (ctrl *V1Controller) HandleUserAppKeyDelete() errchain.HandlerFunc {
	fn := func(r *http.Request, id uuid.UUID) (any, error) {
		actor := services.UseUserCtx(r.Context())
		if actor == nil || actor.ID == uuid.Nil {
			return nil, validate.NewRequestError(errors.New("user not found in context"), http.StatusInternalServerError)
		}
		return nil, ctrl.svc.AppKeys.Revoke(services.NewContext(r.Context()), id)
	}
	return adapters.CommandID("id", fn, http.StatusNoContent)
}
