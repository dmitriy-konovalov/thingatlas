package main

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

type offlineEpochRotateRequest struct {
	OperationID string `json:"operationId"`
}

// rotateOfflineReplayEpoch is the hosted operator action that durably records
// a fresh replay epoch in the independent journal after a supported data
// rollback. Repeating the same operation ID returns the same epoch.
func (a *app) rotateOfflineReplayEpoch(w http.ResponseWriter, r *http.Request) error {
	var body offlineEpochRotateRequest
	if err := decodeCloudRequest(w, r, &body); err != nil {
		return err
	}
	operationID, err := uuid.Parse(body.OperationID)
	if err != nil || operationID == uuid.Nil {
		return validate.NewRequestError(errors.New("operationId must be a UUID"), http.StatusBadRequest)
	}
	epoch, rotatedAt, err := a.services.Group.RotateOfflineReplayEpoch(r.Context(), operationID)
	switch {
	case err == nil:
		return server.JSON(w, http.StatusOK, offlineEpochRotateResponse{
			InstanceEpoch: epoch,
			RotatedAt:     rotatedAt.UTC().Format(time.RFC3339),
		})
	case errors.Is(err, services.ErrOfflineEpochUnavailable):
		return server.JSON(w, http.StatusServiceUnavailable, cloudErrorResponse{Code: cloudCodeUnavailable})
	default:
		log.Warn().Str("event", oplog.EventHostedCollection).Str("error_type", oplog.ErrorType(err)).
			Str("operation_id", operationID.String()).
			Msg("offline replay epoch rotation failed")
		return server.JSON(w, http.StatusServiceUnavailable, cloudErrorResponse{Code: cloudCodeUnavailable})
	}
}
