package services

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

func mcpBatchInvalidParams(message string) error {
	return validate.NewRequestErrorCode(errors.New(message), http.StatusBadRequest, "invalid_params")
}

func normalizeMCPBatchUUIDs(ids []uuid.UUID, field string) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return ids, nil
	}
	seen := make(map[uuid.UUID]struct{}, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, mcpBatchInvalidParams(field + " must not contain an empty UUID")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out, nil
}

// normalizeMCPBatchRequest validates the closed request shape and returns a
// canonical command plus the content hash that binds replay to the exact
// collection, selector and patch. Preview is an execution mode and is not part
// of the content hash.
func normalizeMCPBatchRequest(req repo.EntityBatchRequest) (repo.EntityBatchRequest, string, error) {
	if req.CollectionID == uuid.Nil {
		return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("collectionId is required")
	}
	if req.CommandID == uuid.Nil {
		return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("commandId is required")
	}
	hasEntityIDs := req.EntityIDs != nil
	hasFilter := req.Filter != nil
	if hasEntityIDs == hasFilter {
		return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("exactly one of entityIds or filter is required")
	}

	out := req
	if hasEntityIDs {
		if len(req.EntityIDs) == 0 {
			return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("entityIds must not be empty")
		}
		if len(req.EntityIDs) > repo.EntityBatchMaxEntities {
			return repo.EntityBatchRequest{}, "", validate.NewRequestErrorCode(
				errors.New("entityIds exceeds the maximum batch size"),
				http.StatusUnprocessableEntity,
				"batch_too_large",
			)
		}
		ids, err := normalizeMCPBatchUUIDs(req.EntityIDs, "entityIds")
		if err != nil {
			return repo.EntityBatchRequest{}, "", err
		}
		out.EntityIDs = ids
		out.Filter = nil
	} else {
		filter := *req.Filter
		if (filter.MatchAllTags || filter.NegateTags) && len(filter.TagIDs) == 0 {
			return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("matchAllTags and negateTags require tagIds")
		}
		if filter.MatchAllTags && filter.NegateTags {
			return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("matchAllTags and negateTags cannot be combined")
		}
		if strings.TrimSpace(filter.Q) == "" && len(filter.EntityTypeIDs) == 0 && len(filter.LocationIDs) == 0 && len(filter.TagIDs) == 0 {
			return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("filter must include at least one criterion")
		}
		entityTypes, err := normalizeMCPBatchUUIDs(filter.EntityTypeIDs, "filter.entityTypeIds")
		if err != nil {
			return repo.EntityBatchRequest{}, "", err
		}
		locations, err := normalizeMCPBatchUUIDs(filter.LocationIDs, "filter.locationIds")
		if err != nil {
			return repo.EntityBatchRequest{}, "", err
		}
		tags, err := normalizeMCPBatchUUIDs(filter.TagIDs, "filter.tagIds")
		if err != nil {
			return repo.EntityBatchRequest{}, "", err
		}
		filter.EntityTypeIDs = entityTypes
		filter.LocationIDs = locations
		filter.TagIDs = tags
		out.EntityIDs = nil
		out.Filter = &filter
	}

	patch := req.Patch
	if err := (repo.EntityPatch{
		Manufacturer: patch.Manufacturer,
		Archived:     patch.Archived,
	}).ValidatePatch(); err != nil {
		return repo.EntityBatchRequest{}, "", err
	}
	if patch.Tags != nil {
		add, err := normalizeMCPBatchUUIDs(patch.Tags.Add, "patch.tags.add")
		if err != nil {
			return repo.EntityBatchRequest{}, "", err
		}
		remove, err := normalizeMCPBatchUUIDs(patch.Tags.Remove, "patch.tags.remove")
		if err != nil {
			return repo.EntityBatchRequest{}, "", err
		}
		addSet := make(map[uuid.UUID]struct{}, len(add))
		for _, id := range add {
			addSet[id] = struct{}{}
		}
		for _, id := range remove {
			if _, conflict := addSet[id]; conflict {
				return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("a tag cannot be both added and removed")
			}
		}
		if len(add) == 0 && len(remove) == 0 {
			patch.Tags = nil
		} else {
			patch.Tags = &repo.EntityBatchTagOps{Add: add, Remove: remove}
		}
	}
	if patch.Manufacturer == nil && patch.Archived == nil && patch.Tags == nil {
		return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("patch must contain at least one change")
	}
	out.Patch = patch

	canonical := struct {
		CollectionID uuid.UUID               `json:"collectionId"`
		EntityIDs    []uuid.UUID             `json:"entityIds,omitempty"`
		Filter       *repo.EntityBatchFilter `json:"filter,omitempty"`
		Patch        repo.EntityBatchPatch   `json:"patch"`
	}{
		CollectionID: out.CollectionID,
		EntityIDs:    out.EntityIDs,
		Filter:       out.Filter,
		Patch:        out.Patch,
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return repo.EntityBatchRequest{}, "", err
	}
	digest := sha256.Sum256(encoded)
	return out, hex.EncodeToString(digest[:]), nil
}

func mapMCPBatchError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, repo.ErrEntityBatchTooLarge):
		return validate.NewRequestErrorCode(
			errors.New("entity batch selection exceeds the maximum of 500 entities"),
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
		return mcpBatchInvalidParams("filter must include at least one criterion")
	default:
		return err
	}
}

// BatchUpdateMCP executes the typed hosted MCP internal batch command for the
// authenticated App-key context. Callers have already run MCP admission,
// collection write access and the restore write gate; this method validates
// the closed request shape and delegates the atomic selection, write and
// idempotency record to the repository.
func (svc *EntityService) BatchUpdateMCP(ctx Context, req repo.EntityBatchRequest) (repo.EntityBatchResult, error) {
	if ctx.AppKeyID == uuid.Nil {
		return repo.EntityBatchResult{}, mcpBatchInvalidParams("hosted app key is required")
	}
	normalized, hash, err := normalizeMCPBatchRequest(req)
	if err != nil {
		return repo.EntityBatchResult{}, err
	}
	result, err := svc.repo.Entities.ExecuteEntityBatch(ctx.Context, ctx.GID, ctx.AppKeyID, normalized, hash)
	if err != nil {
		return repo.EntityBatchResult{}, mapMCPBatchError(err)
	}
	return result, nil
}
