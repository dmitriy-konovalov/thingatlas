package repo

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
)

type offlineEntityMovePayload struct {
	EntityID uuid.UUID                  `json:"entityId"`
	Set      map[string]json.RawMessage `json:"set"`
	Expected map[string]json.RawMessage `json:"expected"`
	Children json.RawMessage            `json:"children,omitempty"`
}

type offlineMoveChildInput struct {
	ID      uuid.UUID `json:"id"`
	Version string    `json:"version"`
}

type offlineMovePlacement struct {
	parentPresent   bool
	parentID        *uuid.UUID
	locationPresent bool
	locationID      *uuid.UUID
	typePresent     bool
	typeID          uuid.UUID
	syncPresent     bool
	sync            bool
}

var offlineMoveFieldNames = map[string]bool{
	offlinePlacementFieldParentID:     true,
	offlinePlacementFieldLocationID:   true,
	offlinePlacementFieldEntityTypeID: true,
	offlinePlacementFieldSyncChildren: true,
}

func parseOfflineNullableUUID(raw json.RawMessage) (*uuid.UUID, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("empty uuid value")
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var rawID string
	if err := json.Unmarshal(trimmed, &rawID); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(strings.TrimSpace(rawID))
	if err != nil || id == uuid.Nil {
		return nil, errors.New("invalid uuid")
	}
	return &id, nil
}

func parseOfflineBool(raw json.RawMessage) (bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false, errors.New("boolean value is required")
	}
	var value bool
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return false, err
	}
	return value, nil
}

func offlineNullableUUIDValue(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return id.String()
}

func offlineUUIDPointersEqual(left, right *uuid.UUID) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func offlineMoveSelection(ids ...*uuid.UUID) offlineRecordSelection {
	values := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id != nil {
			values = append(values, *id)
		}
	}
	return offlineRecordSelection{EntityIDs: uniqueUUIDs(values)}
}

func findOfflineSnapshotEntityType(snapshot OfflineCollectionSnapshot, id *uuid.UUID) *OfflineSnapshotEntityType {
	if id == nil {
		return nil
	}
	for i := range snapshot.EntityTypes {
		if snapshot.EntityTypes[i].ID == *id {
			return &snapshot.EntityTypes[i]
		}
	}
	return nil
}

//nolint:gocyclo // flat placement payload parsing and atomic precondition checks
func handleOfflineEntityMove(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineEntityMovePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{"entityExists": true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.EntityID == uuid.Nil {
		return offlineRejected("invalid_request", "entityId_required"), nil
	}
	if len(payload.Set) == 0 {
		return offlineRejected("invalid_request", "empty_patch"), nil
	}
	if payload.Expected == nil {
		return offlineRejected("invalid_request", "expected_required"), nil
	}
	for field := range payload.Set {
		if !offlineMoveFieldNames[field] {
			return offlineRejected("invalid_request", "unsupported_placement_field"), nil
		}
	}
	for field := range payload.Expected {
		if !offlineMoveFieldNames[field] {
			return offlineRejected("invalid_request", "unsupported_expected_field"), nil
		}
	}

	var desired offlineMovePlacement
	for _, field := range []string{offlinePlacementFieldParentID, offlinePlacementFieldLocationID, offlinePlacementFieldEntityTypeID, offlinePlacementFieldSyncChildren} {
		raw, present := payload.Set[field]
		if !present {
			continue
		}
		if _, expectedPresent := payload.Expected[field]; !expectedPresent {
			return offlineRejected("invalid_request", "expected_required"), nil
		}
		switch field {
		case offlinePlacementFieldParentID:
			parsed, err := parseOfflineNullableUUID(raw)
			if err != nil {
				return offlineRejected("invalid_request", "invalid_parent_id"), nil
			}
			desired.parentPresent = true
			desired.parentID = parsed
		case offlinePlacementFieldLocationID:
			parsed, err := parseOfflineNullableUUID(raw)
			if err != nil {
				return offlineRejected("invalid_request", "invalid_location_id"), nil
			}
			desired.locationPresent = true
			desired.locationID = parsed
		case offlinePlacementFieldEntityTypeID:
			parsed, err := parseOfflineNullableUUID(raw)
			if err != nil || parsed == nil {
				return offlineRejected("invalid_request", "invalid_entity_type_id"), nil
			}
			desired.typePresent = true
			desired.typeID = *parsed
		case offlinePlacementFieldSyncChildren:
			parsed, err := parseOfflineBool(raw)
			if err != nil {
				return offlineRejected("invalid_request", "invalid_sync_child_flag"), nil
			}
			desired.syncPresent = true
			desired.sync = parsed
		}
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	current := findOfflineSnapshotEntity(snapshot, payload.EntityID)
	if current == nil {
		return offlineRecordMissingConflict(offlineEntityRecordType, payload.EntityID, offlineRecordSelection{}), nil
	}
	targetSelection := offlineMoveSelection(&payload.EntityID, current.ParentID)

	// Expected placement inputs are compared together so a competing move or
	// type/sync change is visible as a conflict rather than overwritten.
	expectedConflicts := make([]OfflineCommandConflict, 0)
	currentVersion := current.Version
	addExpectedConflict := func(field string, expected, currentValue any) {
		expectedConflicts = append(expectedConflicts, OfflineCommandConflict{
			RecordType:     offlineEntityRecordType,
			RecordID:       payload.EntityID,
			Field:          field,
			Expected:       expected,
			Current:        currentValue,
			CurrentVersion: &currentVersion,
		})
	}
	if raw, present := payload.Expected[offlinePlacementFieldParentID]; present {
		expected, err := parseOfflineNullableUUID(raw)
		if err != nil {
			return offlineRejected("invalid_request", "invalid_expected_parent_id"), nil
		}
		if !offlineUUIDPointersEqual(expected, current.ParentID) {
			addExpectedConflict(offlinePlacementFieldParentID, offlineNullableUUIDValue(expected), offlineNullableUUIDValue(current.ParentID))
		}
	}
	if raw, present := payload.Expected[offlinePlacementFieldLocationID]; present {
		expected, err := parseOfflineNullableUUID(raw)
		if err != nil {
			return offlineRejected("invalid_request", "invalid_expected_location_id"), nil
		}
		if !offlineUUIDPointersEqual(expected, current.LocationID) {
			addExpectedConflict(offlinePlacementFieldLocationID, offlineNullableUUIDValue(expected), offlineNullableUUIDValue(current.LocationID))
		}
	}
	if raw, present := payload.Expected[offlinePlacementFieldEntityTypeID]; present {
		expected, err := parseOfflineNullableUUID(raw)
		if err != nil {
			return offlineRejected("invalid_request", "invalid_expected_entity_type_id"), nil
		}
		if !offlineUUIDPointersEqual(expected, current.EntityTypeID) {
			addExpectedConflict(offlinePlacementFieldEntityTypeID, offlineNullableUUIDValue(expected), offlineNullableUUIDValue(current.EntityTypeID))
		}
	}
	if raw, present := payload.Expected[offlinePlacementFieldSyncChildren]; present {
		expected, err := parseOfflineBool(raw)
		if err != nil {
			return offlineRejected("invalid_request", "invalid_expected_sync_child_flag"), nil
		}
		if expected != current.SyncChildEntityLocations {
			addExpectedConflict(offlinePlacementFieldSyncChildren, expected, current.SyncChildEntityLocations)
		}
	}
	if len(expectedConflicts) > 0 {
		return offlineConflict("precondition_conflict", "placement_changed", expectedConflicts, targetSelection), nil
	}

	currentType := findOfflineSnapshotEntityType(snapshot, current.EntityTypeID)
	if current.EntityTypeID == nil || currentType == nil {
		return offlineRejected("rule_violation", "invalid_entity_type"), nil
	}
	newType := currentType
	if desired.typePresent {
		newType = findOfflineSnapshotEntityType(snapshot, &desired.typeID)
		if newType == nil {
			return offlineDependencyConflict("entityType", desired.typeID, "entity_type_missing", targetSelection), nil
		}
	}

	desiredParent := cloneUUIDPtr(current.ParentID)
	desiredOverride := cloneUUIDPtr(current.LocationID)
	parentIsLocation := false
	if desiredParent != nil {
		parentRow := findOfflineSnapshotEntity(snapshot, *desiredParent)
		if parentRow == nil {
			return offlineDependencyConflict(offlineEntityRecordType, *desiredParent, "destination_missing", targetSelection), nil
		}
		parentType := findOfflineSnapshotEntityType(snapshot, parentRow.EntityTypeID)
		parentIsLocation = parentType != nil && parentType.IsLocation
	}
	var locationTarget *OfflineSnapshotEntity
	if desired.locationPresent && desired.locationID != nil {
		locationTarget = findOfflineSnapshotEntity(snapshot, *desired.locationID)
		if locationTarget == nil {
			return offlineDependencyConflict(offlineEntityRecordType, *desired.locationID, "destination_missing", targetSelection), nil
		}
		locationType := findOfflineSnapshotEntityType(snapshot, locationTarget.EntityTypeID)
		if locationType == nil || !locationType.IsLocation {
			return offlineRejected("rule_violation", "invalid_location"), nil
		}
	}

	if desired.parentPresent {
		if desired.parentID == nil {
			desiredParent = nil
			if !desired.locationPresent {
				desiredOverride = nil
			}
		} else {
			desiredParent = cloneUUIDPtr(desired.parentID)
			parentRow := findOfflineSnapshotEntity(snapshot, *desiredParent)
			if parentRow == nil {
				return offlineDependencyConflict(offlineEntityRecordType, *desiredParent, "destination_missing", targetSelection), nil
			}
			parentType := findOfflineSnapshotEntityType(snapshot, parentRow.EntityTypeID)
			parentIsLocation = parentType != nil && parentType.IsLocation
			if !desired.locationPresent && parentIsLocation {
				desiredOverride = nil
			}
		}
	}
	if desired.locationPresent {
		if desired.locationID == nil {
			desiredOverride = nil
		} else {
			locationID := *desired.locationID
			switch {
			case desiredParent == nil || *desiredParent == locationID:
				desiredParent = &locationID
				desiredOverride = nil
			case parentIsLocation:
				return offlineRejected("rule_violation", "parent_location_conflict"), nil
			default:
				desiredOverride = &locationID
			}
		}
	}

	if desiredParent != nil {
		parentRow := findOfflineSnapshotEntity(snapshot, *desiredParent)
		if parentRow == nil {
			return offlineDependencyConflict(offlineEntityRecordType, *desiredParent, "destination_missing", targetSelection), nil
		}
		parentType := findOfflineSnapshotEntityType(snapshot, parentRow.EntityTypeID)
		parentIsLocation = parentType != nil && parentType.IsLocation
		if newType.IsLocation && !parentIsLocation {
			return offlineRejected("rule_violation", "invalid_parent"), nil
		}
		if cycleErr := ensureNoParentCycle(
			c.ctx, c.tx, c.gid, payload.EntityID, *desiredParent,
			map[uuid.UUID]uuid.UUID{payload.EntityID: *desiredParent},
		); cycleErr != nil {
			return offlineRejected("rule_violation", "cycle"), nil
		}
	}
	if newType.IsLocation && desiredOverride != nil {
		return offlineRejected("rule_violation", "location_cannot_override"), nil
	}

	typeChanged := desired.typePresent && desired.typeID != *current.EntityTypeID
	if typeChanged && currentType.IsLocation && !newType.IsLocation {
		if growthErr := ensureCommercialItemGrowth(c.ctx, c.tx, c.gid); growthErr != nil {
			if result, ok := offlineLimitFailure(growthErr); ok {
				return result, nil
			}
			return offlineCommandApplyResult{}, growthErr
		}
	}

	syncChanged := desired.syncPresent && desired.sync != current.SyncChildEntityLocations
	effectiveSync := current.SyncChildEntityLocations
	if desired.syncPresent {
		effectiveSync = desired.sync
	}
	childrenToClear := make([]uuid.UUID, 0)
	if effectiveSync && len(payload.Children) == 0 {
		for _, item := range snapshot.Entities {
			if item.ID == payload.EntityID || item.ParentID == nil || *item.ParentID != payload.EntityID {
				continue
			}
			if item.LocationID != nil {
				return offlineRejected("invalid_request", "children_required"), nil
			}
		}
	}
	if effectiveSync && len(payload.Children) > 0 {
		var children []offlineMoveChildInput
		if err := decodeOfflineStrictJSON(payload.Children, &children); err != nil || children == nil {
			return offlineRejected("invalid_request", "invalid_children"), nil
		}
		seenChildren := map[uuid.UUID]bool{}
		conflicts := make([]OfflineCommandConflict, 0)
		selectionIDs := []uuid.UUID{payload.EntityID}
		if current.ParentID != nil {
			selectionIDs = append(selectionIDs, *current.ParentID)
		}
		for _, child := range children {
			if child.ID == uuid.Nil || strings.TrimSpace(child.Version) == "" || seenChildren[child.ID] {
				return offlineRejected("invalid_request", "invalid_children"), nil
			}
			seenChildren[child.ID] = true
			selectionIDs = append(selectionIDs, child.ID)
			childRow := findOfflineSnapshotEntity(snapshot, child.ID)
			if childRow == nil {
				conflicts = append(conflicts, OfflineCommandConflict{
					RecordType:     offlineEntityRecordType,
					RecordID:       child.ID,
					Field:          offlineConflictFieldExists,
					Expected:       true,
					Current:        false,
					CurrentVersion: nil,
				})
				continue
			}
			if childRow.Version != child.Version {
				version := childRow.Version
				conflicts = append(conflicts, OfflineCommandConflict{
					RecordType:     offlineEntityRecordType,
					RecordID:       child.ID,
					Field:          offlineConflictFieldVersion,
					Expected:       child.Version,
					Current:        childRow.Version,
					CurrentVersion: &version,
				})
				continue
			}
			if childRow.ParentID == nil || *childRow.ParentID != payload.EntityID {
				version := childRow.Version
				conflicts = append(conflicts, OfflineCommandConflict{
					RecordType:     offlineEntityRecordType,
					RecordID:       child.ID,
					Field:          offlinePlacementFieldParentID,
					Expected:       payload.EntityID.String(),
					Current:        offlineNullableUUIDValue(childRow.ParentID),
					CurrentVersion: &version,
				})
				continue
			}
			if childRow.LocationID != nil {
				childrenToClear = append(childrenToClear, child.ID)
			}
		}
		if len(conflicts) > 0 {
			return offlineConflict(
				"precondition_conflict",
				"child_changed",
				conflicts,
				offlineRecordSelection{EntityIDs: selectionIDs},
			), nil
		}
	}

	relationChanged := !offlineUUIDPointersEqual(desiredParent, current.ParentID) ||
		!offlineUUIDPointersEqual(desiredOverride, current.LocationID)
	changed := relationChanged || typeChanged || syncChanged || len(childrenToClear) > 0
	if !changed {
		return offlineCommandApplyResult{
			Status:          offlineCommandStatusUnchanged,
			RecordSelection: offlineRecordSelection{EntityIDs: []uuid.UUID{payload.EntityID}},
		}, nil
	}

	if err := lockEntityGraph(c.ctx, c.tx, c.gid); err != nil {
		return offlineCommandApplyResult{}, err
	}
	implicitBefore, err := captureDescendantPlacements(c.ctx, c.tx, c.gid, payload.EntityID)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	before, err := loadEntityHistorySnapshot(c.ctx, c.tx, c.gid, payload.EntityID)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}

	if relationChanged || typeChanged || syncChanged {
		q := c.tx.Entity.Update().Where(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid)))
		if relationChanged {
			if desiredParent == nil {
				q.ClearParent()
			} else {
				q.SetParentID(*desiredParent)
			}
			if desiredOverride == nil {
				q.ClearLocation()
			} else {
				q.SetLocationID(*desiredOverride)
			}
		}
		if typeChanged {
			q.SetEntityTypeID(newType.ID)
		}
		if syncChanged {
			q.SetSyncChildEntityLocations(desired.sync)
		}
		if _, err := q.Save(c.ctx); err != nil {
			return offlineCommandApplyResult{}, err
		}
	}
	for _, childID := range childrenToClear {
		affected, err := c.tx.Entity.Update().
			Where(
				entity.ID(childID),
				entity.HasGroupWith(group.ID(c.gid)),
				entity.HasParentWith(entity.ID(payload.EntityID)),
			).
			ClearLocation().
			Save(c.ctx)
		if err != nil {
			return offlineCommandApplyResult{}, err
		}
		if affected != 1 {
			return offlineCommandApplyResult{}, errors.New("offline move child changed under lock")
		}
	}
	meta := newEntityHistoryMetaAt(c.now)
	causeEventID, err := c.repo.recordEntityHistoryChange(
		c.ctx, c.tx, c.gid, before, nil, false, meta,
	)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	if err := c.repo.recordImplicitDescendantMoves(
		c.ctx, c.tx, c.gid, payload.EntityID, causeEventID, implicitBefore, meta,
	); err != nil {
		return offlineCommandApplyResult{}, err
	}

	recordIDs := []uuid.UUID{payload.EntityID}
	if !offlineUUIDPointersEqual(current.ParentID, desiredParent) {
		if current.ParentID != nil {
			recordIDs = append(recordIDs, *current.ParentID)
		}
		if desiredParent != nil {
			recordIDs = append(recordIDs, *desiredParent)
		}
	}
	recordIDs = append(recordIDs, childrenToClear...)
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: offlineRecordSelection{EntityIDs: uniqueUUIDs(recordIDs)},
	}, nil
}

func cloneUUIDPtr(id *uuid.UUID) *uuid.UUID {
	if id == nil {
		return nil
	}
	value := *id
	return &value
}

func uniqueUUIDs(ids []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ids))
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
