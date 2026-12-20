package repo

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/mcpbatchcommand"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"modernc.org/sqlite"
)

const (
	// EntityBatchMaxEntities is the hard ceiling for one atomic batch. A
	// selection above it is refused rather than truncated.
	EntityBatchMaxEntities = 500
	// EntityBatchConfirmationThreshold is the filter match count above which
	// the command must be previewed before it is applied. Explicit entity IDs
	// are already a confirmed selection and do not need preview confirmation.
	EntityBatchConfirmationThreshold = 100
)

var (
	ErrEntityBatchTooLarge             = errors.New("entity batch selection exceeds the maximum entity count")
	ErrEntityBatchConfirmationRequired = errors.New("entity batch filter selection requires preview confirmation")
	ErrEntityBatchCommandConflict      = errors.New("entity batch command identifier was already used with different content")
	ErrEntityBatchEmptyFilter          = errors.New("entity batch filter has no usable criterion")
	ErrEntityBatchSearchTruncated      = errors.New("entity batch filter search reached the configured engine hit limit")
)

// EntityBatchFilter selects entities with the same predicates as the ordinary
// entity search: free-text q, exact entity types (items only when omitted),
// effective storage locations, tags including descendants, and archived
// inclusion. An empty filter is rejected by the service layer; includeArchived
// is only a modifier and never a selector by itself.
type EntityBatchFilter struct {
	Q               string      `json:"q,omitempty"`
	EntityTypeIDs   []uuid.UUID `json:"entityTypeIds,omitempty"`
	LocationIDs     []uuid.UUID `json:"locationIds,omitempty"`
	TagIDs          []uuid.UUID `json:"tagIds,omitempty"`
	MatchAllTags    bool        `json:"matchAllTags,omitempty"`
	NegateTags      bool        `json:"negateTags,omitempty"`
	IncludeArchived bool        `json:"includeArchived,omitempty"`
}

// EntityBatchTagOps adds and removes tags while preserving every other tag on
// the selected entities. The same tag may not appear in both lists.
type EntityBatchTagOps struct {
	Add    []uuid.UUID `json:"add,omitempty"`
	Remove []uuid.UUID `json:"remove,omitempty"`
}

// EntityBatchPatch is the closed set of changes allowed in one batch: set or
// clear the manufacturer, set or clear archived, and add/remove tags. Field
// validation and scalar writes reuse EntityPatch from the partial PATCH path.
type EntityBatchPatch struct {
	Manufacturer *string            `json:"manufacturer,omitempty"`
	Archived     *bool              `json:"archived,omitempty"`
	Tags         *EntityBatchTagOps `json:"tags,omitempty"`
}

// EntityBatchRequest is the typed hosted MCP internal batch command. Exactly
// one of EntityIDs and Filter selects the collection entities; CommandID is
// the adapter-supplied idempotency identifier and Preview requests a frozen
// preview without changing entity rows.
type EntityBatchRequest struct {
	CollectionID uuid.UUID          `json:"collectionId"`
	CommandID    uuid.UUID          `json:"commandId"`
	Preview      bool               `json:"preview,omitempty"`
	EntityIDs    []uuid.UUID        `json:"entityIds,omitempty"`
	Filter       *EntityBatchFilter `json:"filter,omitempty"`
	Patch        EntityBatchPatch   `json:"patch"`
}

// EntityBatchResult is the successful result of a preview or applied command.
// Preview responses include the exact frozen entity set and whether a larger
// filter selection still requires confirmation; applied responses and exact
// replays return the recorded counts.
type EntityBatchResult struct {
	CommandID            uuid.UUID   `json:"commandId"`
	Preview              bool        `json:"preview"`
	Matched              int         `json:"matched"`
	Changed              int         `json:"changed"`
	Unchanged            int         `json:"unchanged"`
	ConfirmationRequired bool        `json:"confirmationRequired,omitempty"`
	EntityIDs            []uuid.UUID `json:"entityIds,omitempty"`
}

type entityBatchDiff struct {
	scalar     EntityPatch
	addTags    []uuid.UUID
	removeTags []uuid.UUID
	changed    bool
}

type entityBatchCounts struct {
	matched   int
	changed   int
	unchanged int
}

// ExecuteEntityBatch atomically previews or applies one typed batch command.
// The command row and all entity changes commit in one transaction; concurrent
// callers with the same command identifier converge on one recorded result.
func (r *EntityRepository) ExecuteEntityBatch(ctx context.Context, gid, appKeyID uuid.UUID, req EntityBatchRequest, requestHash string) (EntityBatchResult, error) {
	for attempt := 0; attempt < 8; attempt++ {
		result, retry, err := r.executeEntityBatchOnce(ctx, gid, appKeyID, req, requestHash)
		if retry || isRetryableEntityBatchError(err) {
			if ctx.Err() != nil {
				return EntityBatchResult{}, ctx.Err()
			}
			time.Sleep(time.Duration(attempt+1) * 10 * time.Millisecond)
			continue
		}
		return result, err
	}
	return EntityBatchResult{}, errors.New("entity batch command could not be recorded")
}

// isRetryableEntityBatchError covers SQLite's transient busy/locked result
// when two identical commands race to create the same command row. The winner
// commits a recorded result and the retry returns it.
func isRetryableEntityBatchError(err error) bool {
	if err == nil {
		return false
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		code := sqliteErr.Code() & 0xff
		return code == 5 || code == 6 // SQLITE_BUSY, SQLITE_LOCKED
	}
	return false
}

func (r *EntityRepository) executeEntityBatchOnce(ctx context.Context, gid, appKeyID uuid.UUID, req EntityBatchRequest, requestHash string) (EntityBatchResult, bool, error) {
	ctx, span := entityTracer().Start(ctx, "repo.EntityRepository.ExecuteEntityBatch",
		trace.WithAttributes(
			attribute.String("group.id", gid.String()),
			attribute.String("command.id", req.CommandID.String()),
			attribute.Bool("command.preview", req.Preview),
			attribute.Bool("selector.entity_ids", req.EntityIDs != nil),
			attribute.Bool("selector.filter", req.Filter != nil),
		))
	defer span.End()

	tx, err := r.db.Tx(ctx)
	if err != nil {
		recordSpanError(span, err)
		return EntityBatchResult{}, false, err
	}
	committed := false
	defer func() {
		if !committed {
			if err := tx.Rollback(); err != nil {
				log.Warn().Str("event", oplog.EventRepo).Str("error_type", oplog.ErrorType(err)).Msg("failed to rollback transaction during entity batch command")
			}
		}
	}()

	existing, err := tx.MCPBatchCommand.Query().
		Where(
			mcpbatchcommand.AppKeyIDEQ(appKeyID),
			mcpbatchcommand.GroupIDEQ(gid),
			mcpbatchcommand.CommandIDEQ(req.CommandID),
		).
		Only(ctx)
	switch {
	case err == nil:
		if existing.RequestHash != requestHash {
			recordSpanError(span, ErrEntityBatchCommandConflict)
			return EntityBatchResult{}, false, ErrEntityBatchCommandConflict
		}
		if existing.Status == mcpbatchcommand.StatusApplied || req.Preview {
			return entityBatchResultFromCommand(existing), false, nil
		}
		if existing.Status == mcpbatchcommand.StatusApplying {
			return EntityBatchResult{}, true, nil
		}

		// Claim the previewed command atomically before changing entities.
		claimed, claimErr := tx.MCPBatchCommand.Update().
			Where(
				mcpbatchcommand.ID(existing.ID),
				mcpbatchcommand.StatusEQ(mcpbatchcommand.StatusPreviewed),
			).
			SetStatus(mcpbatchcommand.StatusApplying).
			Save(ctx)
		if claimErr != nil {
			recordSpanError(span, claimErr)
			return EntityBatchResult{}, false, claimErr
		}
		if claimed == 0 {
			return EntityBatchResult{}, true, nil
		}
		result, err := r.finishBatchApply(ctx, tx, gid, existing.ID, existing.SelectionIds, req.Patch)
		if err != nil {
			recordSpanError(span, err)
			return EntityBatchResult{}, false, err
		}
		if err := tx.Commit(); err != nil {
			recordSpanError(span, err)
			return EntityBatchResult{}, false, err
		}
		committed = true
		if result.Changed > 0 {
			r.publishMutationEvent(gid)
		}
		return result, false, nil
	case !ent.IsNotFound(err):
		recordSpanError(span, err)
		return EntityBatchResult{}, false, err
	}

	ids, err := r.selectBatchEntityIDs(ctx, tx, gid, req)
	if err != nil {
		recordSpanError(span, err)
		return EntityBatchResult{}, false, err
	}
	if req.Filter != nil && len(ids) > EntityBatchConfirmationThreshold && !req.Preview {
		recordSpanError(span, ErrEntityBatchConfirmationRequired)
		return EntityBatchResult{}, false, ErrEntityBatchConfirmationRequired
	}

	if req.Preview {
		counts, err := r.projectBatchChanges(ctx, tx, gid, ids, req.Patch)
		if err != nil {
			recordSpanError(span, err)
			return EntityBatchResult{}, false, err
		}
		confirmRequired := req.Filter != nil && len(ids) > EntityBatchConfirmationThreshold
		row, err := createBatchCommand(ctx, tx, appKeyID, gid, req.CommandID, requestHash, mcpbatchcommand.StatusPreviewed, ids, counts, confirmRequired)
		if ent.IsConstraintError(err) {
			return EntityBatchResult{}, true, nil
		}
		if err != nil {
			recordSpanError(span, err)
			return EntityBatchResult{}, false, err
		}
		if err := tx.Commit(); err != nil {
			recordSpanError(span, err)
			return EntityBatchResult{}, false, err
		}
		committed = true
		return entityBatchResultFromCommand(row), false, nil
	}

	row, err := createBatchCommand(ctx, tx, appKeyID, gid, req.CommandID, requestHash, mcpbatchcommand.StatusApplying, ids, entityBatchCounts{}, false)
	if ent.IsConstraintError(err) {
		return EntityBatchResult{}, true, nil
	}
	if err != nil {
		recordSpanError(span, err)
		return EntityBatchResult{}, false, err
	}
	result, err := r.finishBatchApply(ctx, tx, gid, row.ID, ids, req.Patch)
	if err != nil {
		recordSpanError(span, err)
		return EntityBatchResult{}, false, err
	}
	if err := tx.Commit(); err != nil {
		recordSpanError(span, err)
		return EntityBatchResult{}, false, err
	}
	committed = true
	if result.Changed > 0 {
		r.publishMutationEvent(gid)
	}
	return result, false, nil
}

func createBatchCommand(
	ctx context.Context,
	tx *ent.Tx,
	appKeyID, gid, commandID uuid.UUID,
	requestHash string,
	status mcpbatchcommand.Status,
	selection []uuid.UUID,
	counts entityBatchCounts,
	confirmationRequired bool,
) (*ent.MCPBatchCommand, error) {
	if selection == nil {
		selection = []uuid.UUID{}
	}
	return tx.MCPBatchCommand.Create().
		SetAppKeyID(appKeyID).
		SetGroupID(gid).
		SetCommandID(commandID).
		SetRequestHash(requestHash).
		SetStatus(status).
		SetSelectionIds(selection).
		SetMatched(counts.matched).
		SetChanged(counts.changed).
		SetUnchanged(counts.unchanged).
		SetConfirmationRequired(confirmationRequired).
		Save(ctx)
}

func (r *EntityRepository) finishBatchApply(ctx context.Context, tx *ent.Tx, gid, rowID uuid.UUID, ids []uuid.UUID, patch EntityBatchPatch) (EntityBatchResult, error) {
	counts, err := r.applyBatchChanges(ctx, tx, gid, ids, patch)
	if err != nil {
		return EntityBatchResult{}, err
	}
	updated, err := tx.MCPBatchCommand.UpdateOneID(rowID).
		SetStatus(mcpbatchcommand.StatusApplied).
		SetMatched(counts.matched).
		SetChanged(counts.changed).
		SetUnchanged(counts.unchanged).
		SetConfirmationRequired(false).
		Save(ctx)
	if err != nil {
		return EntityBatchResult{}, err
	}
	return entityBatchResultFromCommand(updated), nil
}

func entityBatchResultFromCommand(row *ent.MCPBatchCommand) EntityBatchResult {
	result := EntityBatchResult{
		CommandID: row.CommandID,
		Preview:   row.Status == mcpbatchcommand.StatusPreviewed,
		Matched:   row.Matched,
		Changed:   row.Changed,
		Unchanged: row.Unchanged,
	}
	if result.Preview {
		result.ConfirmationRequired = row.ConfirmationRequired
		result.EntityIDs = append([]uuid.UUID{}, row.SelectionIds...)
	}
	return result
}

func requireGroupCount(count int, err error, expected int) error {
	if err != nil {
		return err
	}
	if count != expected {
		return &ent.NotFoundError{}
	}
	return nil
}

func (r *EntityRepository) validateBatchFilterRefs(ctx context.Context, client *ent.Client, gid uuid.UUID, filter *EntityBatchFilter) error {
	if len(filter.EntityTypeIDs) > 0 {
		count, err := client.EntityType.Query().
			Where(entitytype.IDIn(filter.EntityTypeIDs...), entitytype.HasGroupWith(group.ID(gid))).
			Count(ctx)
		if err := requireGroupCount(count, err, len(filter.EntityTypeIDs)); err != nil {
			return err
		}
	}
	if len(filter.LocationIDs) > 0 {
		count, err := client.Entity.Query().
			Where(entity.IDIn(filter.LocationIDs...), entity.HasGroupWith(group.ID(gid))).
			Count(ctx)
		if err := requireGroupCount(count, err, len(filter.LocationIDs)); err != nil {
			return err
		}
	}
	if len(filter.TagIDs) > 0 {
		if err := assertTagsInGroup(ctx, client.Tag, gid, filter.TagIDs); err != nil {
			return err
		}
	}
	return nil
}

func (r *EntityRepository) selectBatchEntityIDs(ctx context.Context, tx *ent.Tx, gid uuid.UUID, req EntityBatchRequest) ([]uuid.UUID, error) {
	if req.EntityIDs != nil {
		if len(req.EntityIDs) > EntityBatchMaxEntities {
			return nil, ErrEntityBatchTooLarge
		}
		ids := append([]uuid.UUID{}, req.EntityIDs...)
		sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
		return ids, nil
	}
	if req.Filter == nil {
		return nil, errors.New("entity batch request has no selector")
	}
	filter := req.Filter
	if strings.TrimSpace(filter.Q) == "" &&
		len(filter.EntityTypeIDs) == 0 &&
		len(filter.LocationIDs) == 0 &&
		len(filter.TagIDs) == 0 {
		return nil, ErrEntityBatchEmptyFilter
	}
	if err := r.validateBatchFilterRefs(ctx, tx.Client(), gid, filter); err != nil {
		return nil, err
	}

	qb := tx.Entity.Query().Where(entity.HasGroupWith(group.ID(gid)))
	if len(filter.EntityTypeIDs) > 0 {
		qb = qb.Where(entity.HasEntityTypeWith(entitytype.IDIn(filter.EntityTypeIDs...)))
	} else {
		qb = qb.Where(entity.Or(
			entity.Not(entity.HasEntityType()),
			entity.HasEntityTypeWith(entitytype.IsLocation(false)),
		))
	}
	if !filter.IncludeArchived {
		qb = qb.Where(entity.Archived(false))
	}
	if strings.TrimSpace(filter.Q) != "" {
		searchPred, err := r.search.Predicate(ctx, gid, filter.Q)
		if err != nil {
			return nil, err
		}
		if searchPred != nil {
			qb = qb.Where(searchPred)
		} else if len(filter.EntityTypeIDs) == 0 && len(filter.LocationIDs) == 0 && len(filter.TagIDs) == 0 {
			// A query string that tokenizes to nothing must never turn into
			// an unconstrained whole-collection selection.
			return nil, ErrEntityBatchEmptyFilter
		}
	}
	if len(filter.LocationIDs) > 0 {
		qb = qb.Where(effectiveLocationIn(filter.LocationIDs))
	}
	if len(filter.TagIDs) > 0 {
		q := EntityQuery{
			TagIDs:       filter.TagIDs,
			MatchAllTags: filter.MatchAllTags,
			NegateTags:   filter.NegateTags,
		}
		qb = qb.Where(r.tagPredicates(ctx, q)...)
	}

	ids, err := qb.Order(ent.Asc(entity.FieldID)).Limit(EntityBatchMaxEntities + 1).IDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(ids) > EntityBatchMaxEntities {
		return nil, ErrEntityBatchTooLarge
	}
	if strings.TrimSpace(filter.Q) != "" {
		if capped, ok := r.search.(interface{ MaxHits() int64 }); ok {
			limit := capped.MaxHits()
			if limit > 0 && limit <= int64(EntityBatchMaxEntities) && int64(len(ids)) >= limit {
				// A capped search engine can return a subset of the real
				// matches; never apply a truncated selection silently.
				return nil, ErrEntityBatchSearchTruncated
			}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	return ids, nil
}

func (r *EntityRepository) validateBatchPatchRefs(ctx context.Context, tx *ent.Tx, gid uuid.UUID, patch EntityBatchPatch) error {
	if patch.Tags == nil {
		return nil
	}
	all := make([]uuid.UUID, 0, len(patch.Tags.Add)+len(patch.Tags.Remove))
	all = append(all, patch.Tags.Add...)
	all = append(all, patch.Tags.Remove...)
	return assertTagsInGroup(ctx, tx.Tag, gid, all)
}

func (r *EntityRepository) loadBatchEntities(ctx context.Context, tx *ent.Tx, gid uuid.UUID, ids []uuid.UUID) ([]*ent.Entity, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	entities, err := tx.Entity.Query().
		Where(entity.IDIn(ids...), entity.HasGroupWith(group.ID(gid))).
		WithTag().
		All(ctx)
	if err != nil {
		return nil, err
	}
	if len(entities) != len(ids) {
		return nil, &ent.NotFoundError{}
	}
	sort.Slice(entities, func(i, j int) bool { return entities[i].ID.String() < entities[j].ID.String() })
	return entities, nil
}

func computeEntityBatchDiff(e *ent.Entity, patch EntityBatchPatch) entityBatchDiff {
	var diff entityBatchDiff
	if patch.Manufacturer != nil && e.Manufacturer != *patch.Manufacturer {
		value := *patch.Manufacturer
		diff.scalar.Manufacturer = &value
		diff.changed = true
	}
	if patch.Archived != nil && e.Archived != *patch.Archived {
		value := *patch.Archived
		diff.scalar.Archived = &value
		diff.changed = true
	}
	if patch.Tags != nil {
		current := newIDSet(e.Edges.Tag)
		for _, id := range patch.Tags.Add {
			if current.Contains(id) {
				continue
			}
			diff.addTags = append(diff.addTags, id)
			current.Insert(id)
			diff.changed = true
		}
		for _, id := range patch.Tags.Remove {
			if !current.Contains(id) {
				continue
			}
			diff.removeTags = append(diff.removeTags, id)
			current.Remove(id)
			diff.changed = true
		}
	}
	return diff
}

func (r *EntityRepository) loadBatchChanges(ctx context.Context, tx *ent.Tx, gid uuid.UUID, ids []uuid.UUID, patch EntityBatchPatch) ([]*ent.Entity, error) {
	if err := r.validateBatchPatchRefs(ctx, tx, gid, patch); err != nil {
		return nil, err
	}
	return r.loadBatchEntities(ctx, tx, gid, ids)
}

func (r *EntityRepository) projectBatchChanges(ctx context.Context, tx *ent.Tx, gid uuid.UUID, ids []uuid.UUID, patch EntityBatchPatch) (entityBatchCounts, error) {
	ctx, span := entityTracer().Start(ctx, "repo.EntityRepository.projectBatchChanges",
		trace.WithAttributes(
			attribute.String("group.id", gid.String()),
			attribute.Int("entities.count", len(ids)),
		))
	defer span.End()
	entities, err := r.loadBatchChanges(ctx, tx, gid, ids, patch)
	if err != nil {
		recordSpanError(span, err)
		return entityBatchCounts{}, err
	}
	counts := entityBatchCounts{matched: len(entities)}
	for _, e := range entities {
		if computeEntityBatchDiff(e, patch).changed {
			counts.changed++
		} else {
			counts.unchanged++
		}
	}
	return counts, nil
}

func (r *EntityRepository) applyBatchChanges(ctx context.Context, tx *ent.Tx, gid uuid.UUID, ids []uuid.UUID, patch EntityBatchPatch) (entityBatchCounts, error) {
	ctx, span := entityTracer().Start(ctx, "repo.EntityRepository.applyBatchChanges",
		trace.WithAttributes(
			attribute.String("group.id", gid.String()),
			attribute.Int("entities.count", len(ids)),
		))
	defer span.End()
	entities, err := r.loadBatchChanges(ctx, tx, gid, ids, patch)
	if err != nil {
		recordSpanError(span, err)
		return entityBatchCounts{}, err
	}
	counts := entityBatchCounts{matched: len(entities)}
	for _, e := range entities {
		diff := computeEntityBatchDiff(e, patch)
		if !diff.changed {
			counts.unchanged++
			continue
		}
		counts.changed++
		if diff.scalar.Manufacturer != nil || diff.scalar.Archived != nil {
			q := tx.Entity.Update().
				Where(entity.ID(e.ID), entity.HasGroupWith(group.ID(gid)))
			applyEntityPatchScalarFields(q, diff.scalar)
			if err := q.Exec(ctx); err != nil {
				recordSpanError(span, err)
				return entityBatchCounts{}, fmt.Errorf("batch update entity fields: %w", err)
			}
		}
		if len(diff.addTags) > 0 {
			if err := tx.Entity.Update().
				Where(entity.ID(e.ID), entity.HasGroupWith(group.ID(gid))).
				AddTagIDs(diff.addTags...).
				Exec(ctx); err != nil {
				recordSpanError(span, err)
				return entityBatchCounts{}, fmt.Errorf("batch add entity tags: %w", err)
			}
		}
		if len(diff.removeTags) > 0 {
			if err := tx.Entity.Update().
				Where(entity.ID(e.ID), entity.HasGroupWith(group.ID(gid))).
				RemoveTagIDs(diff.removeTags...).
				Exec(ctx); err != nil {
				recordSpanError(span, err)
				return entityBatchCounts{}, fmt.Errorf("batch remove entity tags: %w", err)
			}
		}
	}
	return counts, nil
}
