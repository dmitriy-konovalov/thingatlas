package repo

import (
	"context"
	"slices"
	"sort"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
)

const implicitMoveGraphQuery = `
WITH RECURSIVE
descendants(id, depth) AS (
	SELECT id, 0
	FROM entities
	WHERE entity_children = $1 AND group_entities = $2
	UNION ALL
	SELECT child.id, descendants.depth + 1
	FROM descendants
	JOIN entities child
		ON child.entity_children = descendants.id
		AND child.group_entities = $2
	WHERE descendants.depth < $3
),
ancestors(id, depth) AS (
	SELECT id, 0
	FROM entities
	WHERE id = $1 AND group_entities = $2
	UNION ALL
	SELECT parent.entity_children, ancestors.depth + 1
	FROM ancestors
	JOIN entities parent
		ON parent.id = ancestors.id
		AND parent.group_entities = $2
	WHERE parent.entity_children IS NOT NULL
		AND ancestors.depth < $3
)
SELECT id, 1 FROM descendants
UNION
SELECT id, 0 FROM ancestors`

type implicitPlacementNode struct {
	ID         uuid.UUID
	Name       string
	ParentID   *uuid.UUID
	OverrideID *uuid.UUID
	IsLocation bool
}

type implicitPlacementGraph map[uuid.UUID]implicitPlacementNode

type implicitPlacement struct {
	EffectiveLocation *historyNamedRef
	Parent            *historyNamedRef
	ParentPath        []uuid.UUID
}

type descendantPlacementCapture struct {
	rootID     uuid.UUID
	rootName   string
	placements map[uuid.UUID]implicitPlacement
}

// captureDescendantPlacements snapshots the effective placement and ancestor
// path of every descendant of rootID within one collection. The recursive
// query walks only the parent subtree rooted at rootID and the root's ancestor
// chain, bounded by the same depth limit as other parent-chain walks.
func captureDescendantPlacements(
	ctx context.Context,
	tx *ent.Tx,
	gid, rootID uuid.UUID,
) (descendantPlacementCapture, error) {
	capture := descendantPlacementCapture{
		rootID:     rootID,
		placements: map[uuid.UUID]implicitPlacement{},
	}
	if entityHistorySuppressed(ctx) || rootID == uuid.Nil {
		return capture, nil
	}

	rows, err := tx.QueryContext(ctx, implicitMoveGraphQuery, rootID, gid, maxAncestorDepth)
	if err != nil {
		return descendantPlacementCapture{}, err
	}
	defer func() { _ = rows.Close() }()

	descendantIDs := make([]uuid.UUID, 0)
	nodeIDs := make([]uuid.UUID, 0, 8)
	seenNode := map[uuid.UUID]struct{}{}
	seenDescendant := map[uuid.UUID]struct{}{}
	for rows.Next() {
		var id uuid.UUID
		var descendant int
		if err := rows.Scan(&id, &descendant); err != nil {
			return descendantPlacementCapture{}, err
		}
		if _, seen := seenNode[id]; !seen {
			seenNode[id] = struct{}{}
			nodeIDs = append(nodeIDs, id)
		}
		if descendant == 1 && id != rootID {
			if _, seen := seenDescendant[id]; !seen {
				seenDescendant[id] = struct{}{}
				descendantIDs = append(descendantIDs, id)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return descendantPlacementCapture{}, err
	}
	if len(nodeIDs) == 0 {
		return capture, nil
	}

	nodes, err := loadImplicitPlacementGraph(ctx, tx, gid, nodeIDs)
	if err != nil {
		return descendantPlacementCapture{}, err
	}
	if err := nodes.loadMissingOverrideNodes(ctx, tx, gid); err != nil {
		return descendantPlacementCapture{}, err
	}
	if root, ok := nodes[rootID]; ok {
		capture.rootName = root.Name
	}
	if len(descendantIDs) == 0 {
		return capture, nil
	}

	sort.Slice(descendantIDs, func(i, j int) bool {
		return descendantIDs[i].String() < descendantIDs[j].String()
	})
	for _, id := range descendantIDs {
		if _, ok := nodes[id]; !ok {
			continue
		}
		capture.placements[id] = nodes.placementFor(id)
	}
	return capture, nil
}

func loadImplicitPlacementGraph(
	ctx context.Context,
	tx *ent.Tx,
	gid uuid.UUID,
	ids []uuid.UUID,
) (implicitPlacementGraph, error) {
	entities, err := tx.Entity.Query().
		Where(entity.IDIn(ids...), entity.HasGroupWith(group.ID(gid))).
		WithParent().
		WithLocation().
		WithEntityType().
		All(ctx)
	if err != nil {
		return nil, err
	}
	graph := make(implicitPlacementGraph, len(entities))
	for _, e := range entities {
		graph[e.ID] = implicitPlacementNodeFromEntity(e)
	}
	return graph, nil
}

func (g implicitPlacementGraph) loadMissingOverrideNodes(
	ctx context.Context,
	tx *ent.Tx,
	gid uuid.UUID,
) error {
	missing := make([]uuid.UUID, 0)
	seen := map[uuid.UUID]struct{}{}
	for _, node := range g {
		if node.OverrideID == nil {
			continue
		}
		if _, ok := g[*node.OverrideID]; ok {
			continue
		}
		if _, ok := seen[*node.OverrideID]; ok {
			continue
		}
		seen[*node.OverrideID] = struct{}{}
		missing = append(missing, *node.OverrideID)
	}
	if len(missing) == 0 {
		return nil
	}
	entities, err := tx.Entity.Query().
		Where(entity.IDIn(missing...), entity.HasGroupWith(group.ID(gid))).
		All(ctx)
	if err != nil {
		return err
	}
	for _, e := range entities {
		g[e.ID] = implicitPlacementNode{ID: e.ID, Name: e.Name}
	}
	return nil
}

func implicitPlacementNodeFromEntity(e *ent.Entity) implicitPlacementNode {
	node := implicitPlacementNode{
		ID:         e.ID,
		Name:       e.Name,
		IsLocation: e.Edges.EntityType != nil && e.Edges.EntityType.IsLocation,
	}
	if e.Edges.Parent != nil {
		id := e.Edges.Parent.ID
		node.ParentID = &id
	}
	if e.Edges.Location != nil {
		id := e.Edges.Location.ID
		node.OverrideID = &id
	}
	return node
}

func (g implicitPlacementGraph) placementFor(id uuid.UUID) implicitPlacement {
	node, ok := g[id]
	if !ok {
		return implicitPlacement{}
	}
	return implicitPlacement{
		EffectiveLocation: g.effectiveLocation(id, node),
		Parent:            g.namedRef(node.ParentID),
		ParentPath:        g.parentPath(id, node),
	}
}

func (g implicitPlacementGraph) namedRef(id *uuid.UUID) *historyNamedRef {
	if id == nil {
		return nil
	}
	node, ok := g[*id]
	if !ok || node.Name == "" {
		return nil
	}
	return &historyNamedRef{ID: *id, Name: node.Name}
}

func (g implicitPlacementGraph) effectiveLocation(
	id uuid.UUID,
	node implicitPlacementNode,
) *historyNamedRef {
	if node.OverrideID != nil {
		return g.namedRef(node.OverrideID)
	}
	var result *historyNamedRef
	g.walkAncestors(id, node.ParentID, func(ancestor implicitPlacementNode) bool {
		if ancestor.IsLocation {
			result = &historyNamedRef{ID: ancestor.ID, Name: ancestor.Name}
			return false
		}
		return true
	})
	return result
}

func (g implicitPlacementGraph) parentPath(
	id uuid.UUID,
	node implicitPlacementNode,
) []uuid.UUID {
	path := make([]uuid.UUID, 0, 4)
	g.walkAncestors(id, node.ParentID, func(ancestor implicitPlacementNode) bool {
		path = append(path, ancestor.ID)
		return true
	})
	return path
}

func (g implicitPlacementGraph) walkAncestors(
	id uuid.UUID,
	start *uuid.UUID,
	visit func(implicitPlacementNode) bool,
) {
	seen := map[uuid.UUID]struct{}{id: {}}
	cur := start
	for depth := 0; cur != nil && depth < maxAncestorDepth; depth++ {
		if _, ok := seen[*cur]; ok {
			break
		}
		seen[*cur] = struct{}{}
		node, ok := g[*cur]
		if !ok {
			break
		}
		if !visit(node) {
			return
		}
		cur = node.ParentID
	}
}

func captureUpdateByGroupImplicitMoves(
	ctx context.Context,
	tx *ent.Tx,
	gid uuid.UUID,
	before entityHistorySnapshot,
	data EntityUpdate,
	parentID, locationOverride uuid.UUID,
) (descendantPlacementCapture, error) {
	needsCapture := data.SyncChildEntityLocations ||
		historyNamedRefID(before.Parent) != parentID ||
		historyNamedRefID(before.Override) != locationOverride ||
		(data.EntityTypeID != uuid.Nil && historyNamedRefID(before.EntityType) != data.EntityTypeID)
	if !needsCapture {
		return descendantPlacementCapture{}, nil
	}
	return captureDescendantPlacements(ctx, tx, gid, data.ID)
}

func implicitPlacementChanged(before, after implicitPlacement) bool {
	if historyNamedRefID(before.EffectiveLocation) != historyNamedRefID(after.EffectiveLocation) {
		return true
	}
	return !slices.Equal(before.ParentPath, after.ParentPath)
}

// recordEntityHistoryWithImplicitMoves writes the direct history events for an
// entity change and then appends implicit moved events for descendants whose
// effective placement changed in the same transaction and revision.
func (r *EntityRepository) recordEntityHistoryWithImplicitMoves(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID uuid.UUID,
	before entityHistorySnapshot,
	after *entityHistorySnapshot,
	includeAssetID bool,
	implicitBefore descendantPlacementCapture,
	meta *entityHistoryMeta,
) error {
	causeEventID, err := r.recordEntityHistoryChange(
		ctx, tx, gid, before, after, includeAssetID, meta,
	)
	if err != nil {
		return err
	}
	return r.recordImplicitDescendantMoves(
		ctx, tx, gid, entityID, causeEventID, implicitBefore, meta,
	)
}

// recordImplicitDescendantMoves compares the descendant placements captured
// before a direct change with the current placements and appends one implicit
// moved event per affected descendant in the same transaction and revision as
// the direct action.
func (r *EntityRepository) recordImplicitDescendantMoves(
	ctx context.Context,
	tx *ent.Tx,
	gid uuid.UUID,
	causeEntityID, causeEventID uuid.UUID,
	before descendantPlacementCapture,
	meta *entityHistoryMeta,
) error {
	if entityHistorySuppressed(ctx) || len(before.placements) == 0 {
		return nil
	}
	if meta == nil {
		meta = newEntityHistoryMeta()
	}
	after, err := captureDescendantPlacements(ctx, tx, gid, before.rootID)
	if err != nil {
		return err
	}
	causeName := after.rootName
	if causeName == "" {
		causeName = before.rootName
	}
	descendantIDs := make([]uuid.UUID, 0, len(before.placements))
	for id := range before.placements {
		descendantIDs = append(descendantIDs, id)
	}
	sort.Slice(descendantIDs, func(i, j int) bool {
		return descendantIDs[i].String() < descendantIDs[j].String()
	})

	actor := HistoryActorFromContext(ctx)
	events := make([]EntityHistoryEventCreate, 0)
	for _, id := range descendantIDs {
		beforePlacement := before.placements[id]
		afterPlacement, ok := after.placements[id]
		if !ok || !implicitPlacementChanged(beforePlacement, afterPlacement) {
			continue
		}
		payload := map[string]any{
			"from":        historyPlacementRefsPayload(beforePlacement.EffectiveLocation, beforePlacement.Parent),
			"to":          historyPlacementRefsPayload(afterPlacement.EffectiveLocation, afterPlacement.Parent),
			"implicit":    true,
			"causeEntity": historyNamedRefPayload(causeEntityID, causeName),
		}
		if causeEventID != uuid.Nil {
			payload["causeEventId"] = causeEventID.String()
		}
		events = append(events, EntityHistoryEventCreate{
			GroupID:    gid,
			EntityID:   id,
			RevisionID: meta.revisionID,
			OccurredAt: meta.occurredAt.UTC(),
			Kind:       HistoryKindMoved,
			Actor:      actor,
			Payload:    payload,
		})
	}
	return appendEntityHistoryEvents(ctx, tx, events)
}
