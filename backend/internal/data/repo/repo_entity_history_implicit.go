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

type implicitPlacement struct {
	EffectiveLocation     *historyNamedRef
	Parent                *historyNamedRef
	ParentPath            []uuid.UUID
	EffectiveLocationPath []uuid.UUID
}

type descendantPlacementCapture struct {
	rootID     uuid.UUID
	rootName   string
	placements map[uuid.UUID]implicitPlacement
}

// captureDescendantPlacements snapshots the effective placement and ancestor
// paths of every descendant of rootID within one collection. The recursive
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

	nodes, err := loadImplicitPlacementNodes(ctx, tx, gid, nodeIDs)
	if err != nil {
		return descendantPlacementCapture{}, err
	}
	if err := loadImplicitOverrideNodes(ctx, tx, gid, nodes); err != nil {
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
		node, ok := nodes[id]
		if !ok {
			continue
		}
		capture.placements[id] = implicitPlacementForNode(id, node, nodes)
	}
	return capture, nil
}

func loadImplicitPlacementNodes(
	ctx context.Context,
	tx *ent.Tx,
	gid uuid.UUID,
	ids []uuid.UUID,
) (map[uuid.UUID]implicitPlacementNode, error) {
	entities, err := tx.Entity.Query().
		Where(entity.IDIn(ids...), entity.HasGroupWith(group.ID(gid))).
		WithParent().
		WithLocation().
		WithEntityType().
		All(ctx)
	if err != nil {
		return nil, err
	}
	nodes := make(map[uuid.UUID]implicitPlacementNode, len(entities))
	for _, e := range entities {
		nodes[e.ID] = implicitPlacementNodeFromEntity(e)
	}
	return nodes, nil
}

func loadImplicitOverrideNodes(
	ctx context.Context,
	tx *ent.Tx,
	gid uuid.UUID,
	nodes map[uuid.UUID]implicitPlacementNode,
) error {
	missing := make([]uuid.UUID, 0)
	seen := map[uuid.UUID]struct{}{}
	for _, node := range nodes {
		if node.OverrideID == nil {
			continue
		}
		if _, ok := nodes[*node.OverrideID]; ok {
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
		WithParent().
		WithEntityType().
		All(ctx)
	if err != nil {
		return err
	}
	for _, e := range entities {
		nodes[e.ID] = implicitPlacementNodeFromEntity(e)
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

func implicitPlacementForNode(
	id uuid.UUID,
	node implicitPlacementNode,
	nodes map[uuid.UUID]implicitPlacementNode,
) implicitPlacement {
	effectiveLocation := implicitEffectiveLocation(id, node, nodes)
	return implicitPlacement{
		EffectiveLocation:     effectiveLocation,
		Parent:                implicitNamedRef(node.ParentID, nodes),
		ParentPath:            implicitParentPath(id, node, nodes),
		EffectiveLocationPath: implicitEffectiveLocationPath(effectiveLocation, nodes),
	}
}

func implicitEffectiveLocation(
	id uuid.UUID,
	node implicitPlacementNode,
	nodes map[uuid.UUID]implicitPlacementNode,
) *historyNamedRef {
	if node.OverrideID != nil {
		return implicitNamedRef(node.OverrideID, nodes)
	}
	seen := map[uuid.UUID]struct{}{id: {}}
	cur := node.ParentID
	for depth := 0; cur != nil && depth < maxAncestorDepth; depth++ {
		if _, ok := seen[*cur]; ok {
			break
		}
		seen[*cur] = struct{}{}
		parent, ok := nodes[*cur]
		if !ok {
			break
		}
		if parent.IsLocation {
			return &historyNamedRef{ID: parent.ID, Name: parent.Name}
		}
		cur = parent.ParentID
	}
	return nil
}

func implicitNamedRef(
	id *uuid.UUID,
	nodes map[uuid.UUID]implicitPlacementNode,
) *historyNamedRef {
	if id == nil {
		return nil
	}
	node, ok := nodes[*id]
	if !ok || node.Name == "" {
		return nil
	}
	return &historyNamedRef{ID: *id, Name: node.Name}
}

func implicitParentPath(
	id uuid.UUID,
	node implicitPlacementNode,
	nodes map[uuid.UUID]implicitPlacementNode,
) []uuid.UUID {
	path := make([]uuid.UUID, 0, 4)
	seen := map[uuid.UUID]struct{}{id: {}}
	cur := node.ParentID
	for depth := 0; cur != nil && depth < maxAncestorDepth; depth++ {
		if _, ok := seen[*cur]; ok {
			break
		}
		seen[*cur] = struct{}{}
		path = append(path, *cur)
		parent, ok := nodes[*cur]
		if !ok {
			break
		}
		cur = parent.ParentID
	}
	return path
}

func implicitEffectiveLocationPath(
	effectiveLocation *historyNamedRef,
	nodes map[uuid.UUID]implicitPlacementNode,
) []uuid.UUID {
	if effectiveLocation == nil {
		return nil
	}
	path := []uuid.UUID{effectiveLocation.ID}
	seen := map[uuid.UUID]struct{}{effectiveLocation.ID: {}}
	node, ok := nodes[effectiveLocation.ID]
	if !ok {
		return path
	}
	cur := node.ParentID
	for depth := 0; cur != nil && depth < maxAncestorDepth; depth++ {
		if _, seen := seen[*cur]; seen {
			break
		}
		seen[*cur] = struct{}{}
		parent, ok := nodes[*cur]
		if !ok {
			break
		}
		if parent.IsLocation {
			path = append(path, parent.ID)
		}
		cur = parent.ParentID
	}
	return path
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
	return !slices.Equal(before.ParentPath, after.ParentPath) ||
		!slices.Equal(before.EffectiveLocationPath, after.EffectiveLocationPath)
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
