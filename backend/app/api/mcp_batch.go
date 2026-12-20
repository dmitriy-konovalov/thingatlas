package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/server"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
)

const mcpBatchMaxBodyBytes = 1 << 20

type mcpBatchTagOpsPayload struct {
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

type mcpBatchPatchPayload struct {
	Name             *string                  `json:"name,omitempty"`
	Description      *string                  `json:"description,omitempty"`
	Notes            *string                  `json:"notes,omitempty"`
	Manufacturer     *string                  `json:"manufacturer,omitempty"`
	ModelNumber      *string                  `json:"modelNumber,omitempty"`
	SerialNumber     *string                  `json:"serialNumber,omitempty"`
	Archived         *bool                    `json:"archived,omitempty"`
	Insured          *bool                    `json:"insured,omitempty"`
	LifetimeWarranty *bool                    `json:"lifetimeWarranty,omitempty"`
	WarrantyExpires  *types.Date              `json:"warrantyExpires,omitempty"`
	WarrantyDetails  *string                  `json:"warrantyDetails,omitempty"`
	PurchaseDate     *types.Date              `json:"purchaseDate,omitempty"`
	PurchaseFrom     *string                  `json:"purchaseFrom,omitempty"`
	PurchasePrice    *float64                 `json:"purchasePrice,omitempty"`
	SoldDate         *types.Date              `json:"soldDate,omitempty"`
	SoldTo           *string                  `json:"soldTo,omitempty"`
	SoldPrice        *float64                 `json:"soldPrice,omitempty"`
	SoldNotes        *string                  `json:"soldNotes,omitempty"`
	AssetID          *string                  `json:"assetId,omitempty"`
	Quantity         *float64                 `json:"quantity,omitempty"`
	ParentID         *string                  `json:"parentId,omitempty"`
	LocationID       *string                  `json:"locationId,omitempty"`
	EntityTypeID     *string                  `json:"entityTypeId,omitempty"`
	ClearParent      bool                     `json:"clearParent,omitempty"`
	ClearLocation    bool                     `json:"clearLocation,omitempty"`
	Tags             *mcpBatchTagOpsPayload   `json:"tags,omitempty"`
	Fields           *mcpBatchFieldOpsPayload `json:"fields,omitempty"`
}

type mcpBatchFieldSetPayload struct {
	ID           *string    `json:"id,omitempty"`
	Name         *string    `json:"name,omitempty"`
	Type         string     `json:"type,omitempty"`
	TextValue    *string    `json:"textValue,omitempty"`
	NumberValue  *int       `json:"numberValue,omitempty"`
	BooleanValue *bool      `json:"booleanValue,omitempty"`
	TimeValue    *time.Time `json:"timeValue,omitempty"`
}

type mcpBatchFieldRemovePayload struct {
	ID   *string `json:"id,omitempty"`
	Name *string `json:"name,omitempty"`
}

type mcpBatchFieldOpsPayload struct {
	Set    []mcpBatchFieldSetPayload    `json:"set,omitempty"`
	Remove []mcpBatchFieldRemovePayload `json:"remove,omitempty"`
}

type mcpBatchFilterPayload struct {
	Q                  string   `json:"q,omitempty"`
	EntityTypeIDs      []string `json:"entityTypeIds,omitempty"`
	LocationIDs        []string `json:"locationIds,omitempty"`
	DirectParentIDs    []string `json:"directParentIds,omitempty"`
	LocationSubtreeIDs []string `json:"locationSubtreeIds,omitempty"`
	TagIDs             []string `json:"tagIds,omitempty"`
	MatchAllTags       bool     `json:"matchAllTags,omitempty"`
	NegateTags         bool     `json:"negateTags,omitempty"`
	IncludeArchived    bool     `json:"includeArchived,omitempty"`
	ArchiveMode        string   `json:"archiveMode,omitempty"`
}

type mcpBatchPayload struct {
	CollectionID string                 `json:"collectionId"`
	CommandID    string                 `json:"commandId"`
	Preview      bool                   `json:"preview,omitempty"`
	EntityIDs    []string               `json:"entityIds,omitempty"`
	Filter       *mcpBatchFilterPayload `json:"filter,omitempty"`
	Patch        mcpBatchPatchPayload   `json:"patch"`
}

var errMCPBatchUUID = errors.New("MCP batch UUID must be canonical lowercase")

func parseMCPBatchUUID(raw string, required bool) (uuid.UUID, error) {
	if raw == "" {
		if required {
			return uuid.Nil, errMCPBatchUUID
		}
		return uuid.Nil, nil
	}
	parsed, err := uuid.Parse(raw)
	if err != nil || parsed.String() != raw {
		return uuid.Nil, errMCPBatchUUID
	}
	return parsed, nil
}

func parseMCPBatchUUIDs(raw []string) ([]uuid.UUID, error) {
	if raw == nil {
		return nil, nil
	}
	out := make([]uuid.UUID, 0, len(raw))
	for _, value := range raw {
		id, err := parseMCPBatchUUID(value, true)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

func decodeMCPBatchRequest(body []byte) (repo.EntityBatchRequest, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var payload mcpBatchPayload
	if err := decoder.Decode(&payload); err != nil {
		return repo.EntityBatchRequest{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return repo.EntityBatchRequest{}, errors.New("multiple JSON values")
		}
		return repo.EntityBatchRequest{}, err
	}

	collectionID, err := parseMCPBatchUUID(payload.CollectionID, false)
	if err != nil {
		return repo.EntityBatchRequest{}, err
	}
	commandID, err := parseMCPBatchUUID(payload.CommandID, false)
	if err != nil {
		return repo.EntityBatchRequest{}, err
	}
	entityIDs, err := parseMCPBatchUUIDs(payload.EntityIDs)
	if err != nil {
		return repo.EntityBatchRequest{}, err
	}
	parseRelationUUID := func(raw *string) (uuid.UUID, error) {
		if raw == nil {
			return uuid.Nil, nil
		}
		if *raw == "" {
			return uuid.Nil, errMCPBatchUUID
		}
		return parseMCPBatchUUID(*raw, true)
	}
	parentID, err := parseRelationUUID(payload.Patch.ParentID)
	if err != nil {
		return repo.EntityBatchRequest{}, err
	}
	locationID, err := parseRelationUUID(payload.Patch.LocationID)
	if err != nil {
		return repo.EntityBatchRequest{}, err
	}
	entityTypeID, err := parseRelationUUID(payload.Patch.EntityTypeID)
	if err != nil {
		return repo.EntityBatchRequest{}, err
	}
	request := repo.EntityBatchRequest{
		CollectionID: collectionID,
		CommandID:    commandID,
		Preview:      payload.Preview,
		EntityIDs:    entityIDs,
		Patch: repo.EntityBatchPatch{
			Name:             payload.Patch.Name,
			Description:      payload.Patch.Description,
			Notes:            payload.Patch.Notes,
			Manufacturer:     payload.Patch.Manufacturer,
			ModelNumber:      payload.Patch.ModelNumber,
			SerialNumber:     payload.Patch.SerialNumber,
			Archived:         payload.Patch.Archived,
			Insured:          payload.Patch.Insured,
			LifetimeWarranty: payload.Patch.LifetimeWarranty,
			WarrantyExpires:  payload.Patch.WarrantyExpires,
			WarrantyDetails:  payload.Patch.WarrantyDetails,
			PurchaseDate:     payload.Patch.PurchaseDate,
			PurchaseFrom:     payload.Patch.PurchaseFrom,
			PurchasePrice:    payload.Patch.PurchasePrice,
			SoldDate:         payload.Patch.SoldDate,
			SoldTo:           payload.Patch.SoldTo,
			SoldPrice:        payload.Patch.SoldPrice,
			SoldNotes:        payload.Patch.SoldNotes,
			AssetID:          payload.Patch.AssetID,
			Quantity:         payload.Patch.Quantity,
			ParentID:         parentID,
			LocationID:       locationID,
			EntityTypeID:     entityTypeID,
			ClearParent:      payload.Patch.ClearParent,
			ClearLocation:    payload.Patch.ClearLocation,
		},
	}
	if payload.Filter != nil {
		entityTypes, err := parseMCPBatchUUIDs(payload.Filter.EntityTypeIDs)
		if err != nil {
			return repo.EntityBatchRequest{}, err
		}
		locations, err := parseMCPBatchUUIDs(payload.Filter.LocationIDs)
		if err != nil {
			return repo.EntityBatchRequest{}, err
		}
		directParents, err := parseMCPBatchUUIDs(payload.Filter.DirectParentIDs)
		if err != nil {
			return repo.EntityBatchRequest{}, err
		}
		locationSubtrees, err := parseMCPBatchUUIDs(payload.Filter.LocationSubtreeIDs)
		if err != nil {
			return repo.EntityBatchRequest{}, err
		}
		tags, err := parseMCPBatchUUIDs(payload.Filter.TagIDs)
		if err != nil {
			return repo.EntityBatchRequest{}, err
		}
		request.Filter = &repo.EntityBatchFilter{
			Q:                  payload.Filter.Q,
			EntityTypeIDs:      entityTypes,
			LocationIDs:        locations,
			DirectParentIDs:    directParents,
			LocationSubtreeIDs: locationSubtrees,
			TagIDs:             tags,
			MatchAllTags:       payload.Filter.MatchAllTags,
			NegateTags:         payload.Filter.NegateTags,
			IncludeArchived:    payload.Filter.IncludeArchived,
			ArchiveMode:        payload.Filter.ArchiveMode,
		}
	}
	if payload.Patch.Tags != nil {
		add, err := parseMCPBatchUUIDs(payload.Patch.Tags.Add)
		if err != nil {
			return repo.EntityBatchRequest{}, err
		}
		remove, err := parseMCPBatchUUIDs(payload.Patch.Tags.Remove)
		if err != nil {
			return repo.EntityBatchRequest{}, err
		}
		if add == nil {
			add = []uuid.UUID{}
		}
		if remove == nil {
			remove = []uuid.UUID{}
		}
		request.Patch.Tags = &repo.EntityBatchTagOps{Add: add, Remove: remove}
	}
	if payload.Patch.Fields != nil {
		ops := &repo.EntityFieldPatchOps{}
		for _, set := range payload.Patch.Fields.Set {
			var id *uuid.UUID
			if set.ID != nil {
				parsed, err := parseMCPBatchUUID(*set.ID, true)
				if err != nil {
					return repo.EntityBatchRequest{}, err
				}
				id = &parsed
			}
			ops.Set = append(ops.Set, repo.EntityFieldSet{
				ID:           id,
				Name:         set.Name,
				Type:         set.Type,
				TextValue:    set.TextValue,
				NumberValue:  set.NumberValue,
				BooleanValue: set.BooleanValue,
				TimeValue:    set.TimeValue,
			})
		}
		for _, remove := range payload.Patch.Fields.Remove {
			var id *uuid.UUID
			if remove.ID != nil {
				parsed, err := parseMCPBatchUUID(*remove.ID, true)
				if err != nil {
					return repo.EntityBatchRequest{}, err
				}
				id = &parsed
			}
			ops.Remove = append(ops.Remove, repo.EntityFieldRemove{ID: id, Name: remove.Name})
		}
		request.Patch.Fields = ops
	}
	return request, nil
}

func mcpInvalidParamsError(message string) error {
	return validate.NewRequestErrorCode(errors.New(message), http.StatusBadRequest, "invalid_params")
}

func mcpCollectionAccessError(r *http.Request, err error) error {
	if err == nil {
		return nil
	}
	return normalizeMCPAppKeyError(r, appKeyError(err))
}

func writeMCPFieldErrors(w http.ResponseWriter, err error) error {
	var fieldErrors validate.FieldErrors
	if !errors.As(err, &fieldErrors) {
		return err
	}
	fields := make(map[string]string, len(fieldErrors))
	for _, fieldError := range fieldErrors {
		fields[fieldError.Field] = fieldError.Error
	}
	return server.JSON(w, http.StatusUnprocessableEntity, mid.ErrorResponse{
		Error:  "Validation Error",
		Code:   "validation_failed",
		Fields: fields,
	})
}

func mapMCPBatchServiceError(err error) error {
	if err == nil {
		return nil
	}
	var invalidErr *services.MCPBatchInvalidParamsError
	switch {
	case errors.As(err, &invalidErr):
		return mcpInvalidParamsError(invalidErr.Message)
	case errors.Is(err, repo.ErrEntityBatchTooLarge):
		return validate.NewRequestErrorCode(
			errors.New("entity batch selection exceeds the maximum of 500 entities"),
			http.StatusUnprocessableEntity,
			"batch_too_large",
		)
	case errors.Is(err, repo.ErrEntityBatchSearchTruncated):
		return validate.NewRequestErrorCode(
			errors.New("entity batch filter search exceeded the configured engine hit limit"),
			http.StatusUnprocessableEntity,
			"batch_too_large",
		)
	case errors.Is(err, repo.ErrEntityBatchConfirmationRequired):
		return validate.NewRequestErrorCode(
			errors.New("entity batch filter selection requires preview confirmation"),
			http.StatusConflict,
			"batch_confirmation_required",
		)
	case errors.Is(err, repo.ErrEntityBatchCommandConflict):
		return validate.NewRequestErrorCode(
			errors.New("commandId was already used for a different command"),
			http.StatusConflict,
			"command_conflict",
		)
	case errors.Is(err, repo.ErrEntityBatchEmptyFilter):
		return mcpInvalidParamsError("filter must include at least one criterion")
	case errors.Is(err, repo.ErrCommercialLimitExceeded):
		return validate.NewRequestErrorCode(errors.New("commercial usage limit reached"), http.StatusForbidden, "itemLimitReached")
	case errors.Is(err, repo.ErrCollectionUnavailable):
		return validate.NewRequestErrorCode(errors.New("collection is unavailable"), http.StatusForbidden, "collectionUnavailable")
	case ent.IsNotFound(err):
		return validate.NewRequestErrorCode(errors.New("not found"), http.StatusNotFound, "not_found")
	default:
		return validate.NewRequestErrorCode(errors.New("internal error"), http.StatusInternalServerError, "internal_error")
	}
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
			services.ErrRestoreWritesClosed,
			http.StatusServiceUnavailable,
			"restore_writes_closed",
		)
	}
	ctx := services.SetTenantCtx(r.Context(), req.CollectionID)
	result, serviceErr := a.services.Entities.BatchUpdateMCP(services.NewContext(ctx), req)
	if serviceErr != nil {
		if validate.IsFieldError(serviceErr) {
			return writeMCPFieldErrors(w, serviceErr)
		}
		return mapMCPBatchServiceError(serviceErr)
	}
	return server.JSON(w, http.StatusOK, result)
}
