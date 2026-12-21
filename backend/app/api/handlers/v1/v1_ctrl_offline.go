package v1

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

// Stable machine-readable codes of the offline PWA snapshot route.
const (
	OfflineCodeSessionUnverified    = "session_unverified"
	OfflineCodeInvalidRequest       = "invalid_request"
	OfflineCodeCollectionAccessLost = "collection_access_lost"
	OfflineCodeCollectionSuspended  = "collection_suspended"
	OfflineCodeSnapshotUnavailable  = "snapshot_unavailable"
)

// HandleOfflineCollectionSnapshot godoc
//
//	@Summary		Get one collection's offline snapshot
//	@Description	Returns the metadata snapshot of one explicitly named collection at a single read point. Binary attachments are fetched separately.
//	@Tags			Offline
//	@Produce		json
//	@Param			collectionId	path		string	true	"Collection ID"
//	@Success		200				{object}	repo.OfflineCollectionSnapshot
//	@Failure		400				{object}	validate.ErrorResponse	"Malformed request"
//	@Failure		401				{object}	validate.ErrorResponse	"Session is not verified"
//	@Failure		403				{object}	validate.ErrorResponse	"Collection access is temporarily suspended or finally lost"
//	@Failure		503				{object}	validate.ErrorResponse	"Collection snapshot is unavailable"
//	@Router			/v1/offline/collections/{collectionId}/snapshot [GET]
//	@Security		Bearer
func (ctrl *V1Controller) HandleOfflineCollectionSnapshot() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		if auth.GID == uuid.Nil {
			return validate.NewRequestErrorCode(errors.New("invalid collection ID"), http.StatusBadRequest, OfflineCodeInvalidRequest)
		}

		snapshot, err := ctrl.repo.Entities.OfflineSnapshot(r.Context(), auth.GID)
		if err != nil {
			oplog.Error(r.Context(), oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to read collection snapshot")
			return validate.NewRequestErrorCode(errors.New("collection snapshot is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}

		body, err := json.Marshal(snapshot)
		if err != nil {
			oplog.Error(r.Context(), oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to encode collection snapshot")
			return validate.NewRequestErrorCode(errors.New("collection snapshot is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}

		allowSlowResponse(w, r)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Del("X-ThingAtlas-Offline-Cache")
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(body); err != nil {
			log.Warn().Str("event", oplog.EventHTTPError).Str("error_type", oplog.ErrorType(err)).
				Msg("failed to write collection snapshot response")
		}
		return nil
	}
}
