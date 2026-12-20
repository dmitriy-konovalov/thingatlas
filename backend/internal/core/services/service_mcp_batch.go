package services

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

// MCPBatchInvalidParamsError is a structural refusal of a hosted MCP batch
// request. The HTTP handler maps it to the stable invalid_params code; the
// service layer stays free of HTTP status and response-shape details.
type MCPBatchInvalidParamsError struct {
	Message string
}

func (e *MCPBatchInvalidParamsError) Error() string {
	return e.Message
}

func mcpBatchInvalidParams(message string) error {
	return &MCPBatchInvalidParamsError{Message: message}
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

func normalizeMCPBatchFields(ops *repo.EntityFieldPatchOps) *repo.EntityFieldPatchOps {
	if ops == nil {
		return nil
	}
	fieldKey := func(id *uuid.UUID, name *string) string {
		if id != nil {
			return "id:" + id.String()
		}
		if name != nil {
			return "name:" + *name
		}
		return ""
	}
	out := &repo.EntityFieldPatchOps{}
	if len(ops.Set) > 0 {
		out.Set = append([]repo.EntityFieldSet(nil), ops.Set...)
		sort.SliceStable(out.Set, func(i, j int) bool {
			return fieldKey(out.Set[i].ID, out.Set[i].Name) < fieldKey(out.Set[j].ID, out.Set[j].Name)
		})
	}
	if len(ops.Remove) > 0 {
		out.Remove = append([]repo.EntityFieldRemove(nil), ops.Remove...)
		sort.SliceStable(out.Remove, func(i, j int) bool {
			return fieldKey(out.Remove[i].ID, out.Remove[i].Name) < fieldKey(out.Remove[j].ID, out.Remove[j].Name)
		})
	}
	if len(out.Set) == 0 && len(out.Remove) == 0 {
		return nil
	}
	return out
}

// normalizeMCPBatchRequest validates the closed request shape and returns a
// canonical command plus the content hash that binds replay to the exact
// collection, selector and patch. Preview is an execution mode and is not part
// of the content hash.
//
//nolint:gocyclo // closed request shape validation and canonicalization for selectors and patch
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
		ids, err := normalizeMCPBatchUUIDs(req.EntityIDs, "entityIds")
		if err != nil {
			return repo.EntityBatchRequest{}, "", err
		}
		if len(ids) > repo.EntityBatchMaxEntities {
			return repo.EntityBatchRequest{}, "", repo.ErrEntityBatchTooLarge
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
		directParents, err := normalizeMCPBatchUUIDs(filter.DirectParentIDs, "filter.directParentIds")
		if err != nil {
			return repo.EntityBatchRequest{}, "", err
		}
		locationSubtrees, err := normalizeMCPBatchUUIDs(filter.LocationSubtreeIDs, "filter.locationSubtreeIds")
		if err != nil {
			return repo.EntityBatchRequest{}, "", err
		}
		if filter.ArchiveMode != "" {
			if filter.ArchiveMode != "active" && filter.ArchiveMode != "archived" && filter.ArchiveMode != "all" {
				return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("filter.archiveMode must be active, archived or all")
			}
			if filter.IncludeArchived && filter.ArchiveMode != "all" {
				return repo.EntityBatchRequest{}, "", mcpBatchInvalidParams("filter.archiveMode conflicts with includeArchived")
			}
		}
		filter.EntityTypeIDs = entityTypes
		filter.LocationIDs = locations
		filter.DirectParentIDs = directParents
		filter.LocationSubtreeIDs = locationSubtrees
		filter.TagIDs = tags
		out.EntityIDs = nil
		out.Filter = &filter
	}

	patch := req.Patch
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
	if err := patch.ValidatePatch(); err != nil {
		return repo.EntityBatchRequest{}, "", err
	}
	patch.Fields = normalizeMCPBatchFields(patch.Fields)
	if patch.IsEmpty() {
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
	return svc.repo.Entities.ExecuteEntityBatch(ctx.Context, ctx.GID, ctx.AppKeyID, normalized, hash)
}
