package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/server"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

const mcpBatchMaxBodyBytes = 1 << 20

func mcpInvalidParamsError(message string) error {
	return validate.NewRequestErrorCode(errors.New(message), http.StatusBadRequest, "invalid_params")
}

func decodeMCPBatchRequest(body []byte) (repo.EntityBatchRequest, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var req repo.EntityBatchRequest
	if err := decoder.Decode(&req); err != nil {
		return repo.EntityBatchRequest{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return repo.EntityBatchRequest{}, errors.New("multiple JSON values")
		}
		return repo.EntityBatchRequest{}, err
	}
	return req, nil
}

func mcpCollectionAccessError(r *http.Request, err error) error {
	if err == nil {
		return nil
	}
	return normalizeMCPAppKeyError(r, appKeyError(err))
}

// handleMCPBatchEntities is the dedicated internal endpoint for the additive
// hosted MCP atomic batch entity update. It runs the same channel, App-key,
// account, consent and personal mcp admission as working calls, then checks
// write access to the explicit collection, the active collection and the
// restore write gate before delegating the closed command shape, atomic write
// and replay record to the core service.
func (a *app) handleMCPBatchEntities(w http.ResponseWriter, r *http.Request) error {
	r, admission, err := a.mcpAdmit(w, r)
	if err != nil {
		return err
	}
	if r.Body == nil {
		return mcpInvalidParamsError("invalid MCP batch request")
	}
	body, readErr := io.ReadAll(io.LimitReader(r.Body, mcpBatchMaxBodyBytes+1))
	if readErr != nil {
		return mcpInvalidParamsError("invalid MCP batch request")
	}
	if len(body) > mcpBatchMaxBodyBytes {
		return validate.NewRequestErrorCode(errors.New("MCP batch request body exceeds 1 MiB"), http.StatusRequestEntityTooLarge, "payload_too_large")
	}
	req, decodeErr := decodeMCPBatchRequest(body)
	if decodeErr != nil {
		return mcpInvalidParamsError("invalid MCP batch request")
	}
	if req.CollectionID == uuid.Nil {
		return mcpInvalidParamsError("collectionId is required")
	}
	if accessErr := a.services.AppKeys.CollectionAccess(r.Context(), admission.Key, req.CollectionID, repo.AppKeyAccessWrite); accessErr != nil {
		return mcpCollectionAccessError(r, accessErr)
	}
	if !a.services.Restore.WritesOpen() {
		return validate.NewRequestErrorCode(
			errors.New("collection writes are closed until the instance restore is reconciled"),
			http.StatusServiceUnavailable,
			"restore_writes_closed",
		)
	}
	ctx := services.SetTenantCtx(r.Context(), req.CollectionID)
	result, serviceErr := a.services.Entities.BatchUpdateMCP(services.NewContext(ctx), req)
	if serviceErr != nil {
		return serviceErr
	}
	return server.JSON(w, http.StatusOK, result)
}
