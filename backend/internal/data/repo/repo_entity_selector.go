package repo

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

type entitySelector struct {
	Q                  string
	EntityTypeIDs      []uuid.UUID
	IsLocation         *bool
	LocationIDs        []uuid.UUID
	DirectParentIDs    []uuid.UUID
	LocationSubtreeIDs []uuid.UUID
	TagIDs             []uuid.UUID
	MatchAllTags       bool
	NegateTags         bool
	IncludeArchived    bool
	ArchiveMode        string
}

func normalizeArchiveMode(mode string, includeArchived bool) (string, error) {
	switch mode {
	case "":
		if includeArchived {
			return "all", nil
		}
		return "active", nil
	case "active", "archived", "all":
		if includeArchived && mode != "all" {
			return "", validate.NewFieldErrors(validate.NewFieldError("archiveMode", "archiveMode conflicts with includeArchived"))
		}
		return mode, nil
	default:
		return "", validate.NewFieldErrors(validate.NewFieldError("archiveMode", "archiveMode must be active, archived or all"))
	}
}

func expandLocationSubtreeIDs(ctx context.Context, client *ent.Client, gid uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	seen := newIDSetFromIDs(ids)
	result := append([]uuid.UUID{}, ids...)
	frontier := append([]uuid.UUID{}, ids...)
	for depth := 0; depth < maxAncestorDepth && len(frontier) > 0; depth++ {
		children, err := client.Entity.Query().
			Where(
				entity.HasGroupWith(group.ID(gid)),
				entity.HasParentWith(entity.IDIn(frontier...)),
				entity.HasEntityTypeWith(entitytype.IsLocation(true)),
			).
			IDs(ctx)
		if err != nil {
			return nil, err
		}
		next := make([]uuid.UUID, 0, len(children))
		for _, id := range children {
			if seen[id] {
				continue
			}
			seen[id] = true
			result = append(result, id)
			next = append(next, id)
		}
		frontier = next
	}
	return result, nil
}

// applyEntitySelector applies the shared read and batch predicates. The same
// helper is used by list queries, batch previews and batch applies so filter
// meaning cannot drift between them.
func (r *EntityRepository) applyEntitySelector(ctx context.Context, client *ent.Client, qb *ent.EntityQuery, gid uuid.UUID, sel entitySelector) (*ent.EntityQuery, bool, error) {
	switch {
	case len(sel.EntityTypeIDs) > 0:
		qb = qb.Where(entity.HasEntityTypeWith(entitytype.IDIn(sel.EntityTypeIDs...)))
	case sel.IsLocation != nil && *sel.IsLocation:
		qb = qb.Where(entity.HasEntityTypeWith(entitytype.IsLocation(true)))
	default:
		qb = qb.Where(entity.Or(
			entity.Not(entity.HasEntityType()),
			entity.HasEntityTypeWith(entitytype.IsLocation(false)),
		))
	}
	archiveMode, err := normalizeArchiveMode(sel.ArchiveMode, sel.IncludeArchived)
	if err != nil {
		return qb, false, err
	}
	switch archiveMode {
	case "active":
		qb = qb.Where(entity.Archived(false))
	case "archived":
		qb = qb.Where(entity.Archived(true))
	}
	searchApplied := false
	if strings.TrimSpace(sel.Q) != "" {
		searchPred, err := r.search.Predicate(ctx, gid, sel.Q)
		if err != nil {
			return qb, false, err
		}
		if searchPred != nil {
			qb = qb.Where(searchPred)
			searchApplied = true
		}
	}
	if len(sel.LocationIDs) > 0 {
		qb = qb.Where(effectiveLocationIn(sel.LocationIDs))
	}
	if len(sel.DirectParentIDs) > 0 {
		qb = qb.Where(entity.HasParentWith(entity.IDIn(sel.DirectParentIDs...)))
	}
	if len(sel.LocationSubtreeIDs) > 0 {
		expanded, err := expandLocationSubtreeIDs(ctx, client, gid, sel.LocationSubtreeIDs)
		if err != nil {
			return qb, false, err
		}
		qb = qb.Where(effectiveLocationIn(expanded))
	}
	if len(sel.TagIDs) > 0 {
		qb = qb.Where(r.tagPredicates(ctx, EntityQuery{
			TagIDs:       sel.TagIDs,
			MatchAllTags: sel.MatchAllTags,
			NegateTags:   sel.NegateTags,
		})...)
	}
	return qb, searchApplied, nil
}
