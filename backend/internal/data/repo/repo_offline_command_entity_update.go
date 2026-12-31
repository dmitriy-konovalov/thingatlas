package repo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityfield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

//nolint:gocyclo // addressed scalar, tag and custom-field planning stay in one transactional handler
func handleOfflineEntityUpdate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineEntityUpdatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{offlinePreconditionEntityExists: true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.EntityID == uuid.Nil {
		return offlineRejected("invalid_request", "entityId_required"), nil
	}
	if payload.Scalars == nil && payload.Tags == nil && len(payload.Fields) == 0 {
		return offlineRejected("invalid_request", "empty_patch"), nil
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	current := findOfflineSnapshotEntity(snapshot, payload.EntityID)
	if current == nil {
		return offlineConflict(
			"record_missing",
			"record_missing",
			[]OfflineCommandConflict{{
				RecordType:     offlineEntityRecordType,
				RecordID:       payload.EntityID,
				Field:          offlineConflictFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}},
			offlineRecordSelection{},
		), nil
	}
	targetSelection := offlineRecordSelection{EntityIDs: []uuid.UUID{payload.EntityID}}

	var patch EntityPatch
	scalarChanged := false
	if payload.Scalars != nil {
		changed, intentionalConflict, planErr := planOfflineEntityScalars(
			payload.Scalars, *current, payload.EntityID, &patch,
		)
		if planErr != nil {
			return offlineRejected("invalid_request", planErr.Error()), nil
		}
		if len(intentionalConflict) > 0 {
			return offlineConflict("precondition_conflict", "field_mismatch", intentionalConflict, targetSelection), nil
		}
		scalarChanged = changed
	}

	var finalTagIDs []uuid.UUID
	tagChanged := false
	if payload.Tags != nil {
		if payload.Tags.Add == nil && payload.Tags.Remove == nil {
			return offlineRejected("invalid_request", "empty_tags_patch"), nil
		}
		addSet := map[uuid.UUID]bool{}
		removeSet := map[uuid.UUID]bool{}
		addIDs := make([]uuid.UUID, 0, len(payload.Tags.Add))
		removeIDs := make([]uuid.UUID, 0, len(payload.Tags.Remove))
		for _, id := range payload.Tags.Add {
			if id == uuid.Nil || addSet[id] {
				return offlineRejected("invalid_request", "invalid_tag_add"), nil
			}
			addSet[id] = true
			addIDs = append(addIDs, id)
		}
		for _, id := range payload.Tags.Remove {
			if id == uuid.Nil || removeSet[id] {
				return offlineRejected("invalid_request", "invalid_tag_remove"), nil
			}
			if addSet[id] {
				return offlineRejected("invalid_request", "tag_added_and_removed"), nil
			}
			removeSet[id] = true
			removeIDs = append(removeIDs, id)
		}
		if len(addIDs) > 0 {
			existing, tagErr := c.tx.Tag.Query().
				Where(tag.IDIn(addIDs...), tag.HasGroupWith(group.ID(c.gid))).
				IDs(c.ctx)
			if tagErr != nil {
				return offlineCommandApplyResult{}, tagErr
			}
			existingSet := uuidSet(existing)
			for _, id := range addIDs {
				if _, ok := existingSet[id]; !ok {
					return offlineDependencyConflict("tag", id, "tag_missing", targetSelection), nil
				}
			}
		}
		working := map[uuid.UUID]bool{}
		for _, id := range current.TagIDs {
			working[id] = true
		}
		for _, id := range addIDs {
			working[id] = true
		}
		for _, id := range removeIDs {
			delete(working, id)
		}
		final := make([]uuid.UUID, 0, len(working))
		for id := range working {
			final = append(final, id)
		}
		sort.Slice(final, func(i, j int) bool { return final[i].String() < final[j].String() })
		currentSet := uuidSet(current.TagIDs)
		if len(final) != len(currentSet) {
			tagChanged = true
		} else {
			for _, id := range final {
				if _, ok := currentSet[id]; !ok {
					tagChanged = true
					break
				}
			}
		}
		if tagChanged {
			finalTagIDs = final
		}
	}

	var fieldPlans []offlineFieldPlan
	if len(payload.Fields) > 0 {
		plans, fieldResult, planErr := planOfflineEntityFieldPatch(
			c, *current, payload.EntityID, payload.Fields, targetSelection,
		)
		if planErr != nil {
			return offlineCommandApplyResult{}, planErr
		}
		if fieldResult != nil {
			return *fieldResult, nil
		}
		fieldPlans = plans
	}

	if !scalarChanged && !tagChanged && len(fieldPlans) == 0 {
		return offlineCommandApplyResult{
			Status:          offlineCommandStatusUnchanged,
			RecordSelection: targetSelection,
		}, nil
	}

	var plan *entityPatchPlan
	if scalarChanged || tagChanged {
		if tagChanged {
			patch.TagIDs = finalTagIDs
		}
		if err := patch.ValidatePatch(); err != nil {
			return offlineRejected("invalid_request", "validation_failed"), nil
		}
		built, planErr := buildSinglePatchPlan(c.ctx, c.tx, c.gid, payload.EntityID, patch)
		if planErr != nil {
			if validate.IsFieldError(planErr) || ent.IsNotFound(planErr) {
				return offlineRejected("invalid_request", "validation_failed"), nil
			}
			return offlineCommandApplyResult{}, planErr
		}
		plan = &built
	}

	historyBefore := entityHistorySnapshot{}
	if plan != nil {
		historyBefore = plan.before
	} else {
		loaded, loadErr := loadEntityHistorySnapshot(c.ctx, c.tx, c.gid, payload.EntityID)
		if loadErr != nil {
			return offlineCommandApplyResult{}, loadErr
		}
		historyBefore = loaded
	}

	const updateSavepoint = "offline_command_update_apply"
	if _, err := c.tx.ExecContext(c.ctx, "SAVEPOINT "+updateSavepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}
	rollbackUpdate := func() error {
		if _, rbErr := c.tx.ExecContext(c.ctx, "ROLLBACK TO SAVEPOINT "+updateSavepoint); rbErr != nil {
			return rbErr
		}
		_, relErr := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+updateSavepoint)
		return relErr
	}
	if plan != nil && plan.changed {
		if err := c.repo.applyEntityPatchPlanChanges(c.ctx, c.tx, c.gid, *plan); err != nil {
			return offlineCommandApplyResult{}, err
		}
	}
	if len(fieldPlans) > 0 {
		conflictID, err := applyOfflineFieldPlans(c.ctx, c.tx, c.gid, payload.EntityID, fieldPlans)
		if err != nil {
			return offlineCommandApplyResult{}, err
		}
		if conflictID != uuid.Nil {
			if rbErr := rollbackUpdate(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			conflicts := []OfflineCommandConflict{{
				RecordType:     "entityField",
				RecordID:       conflictID,
				Field:          offlineConflictFieldExists,
				Expected:       false,
				Current:        true,
				CurrentVersion: nil,
			}}
			return offlineConflict("precondition_conflict", "field_id_conflict", conflicts, targetSelection), nil
		}
	}
	historyAfter, err := loadEntityHistorySnapshot(c.ctx, c.tx, c.gid, payload.EntityID)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	meta := newEntityPatchHistoryMeta()
	if err := c.repo.recordEntityPatchHistory(
		c.ctx, c.tx, c.gid, historyBefore, historyAfter, patch.AssetID != nil, meta.revisionID, meta.occurredAt,
	); err != nil {
		return offlineCommandApplyResult{}, err
	}
	if _, err := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+updateSavepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}

	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: targetSelection,
	}, nil
}

func planOfflineEntityScalars(
	ops *offlineScalarPatch,
	current OfflineSnapshotEntity,
	entityID uuid.UUID,
	patch *EntityPatch,
) (bool, []OfflineCommandConflict, error) {
	if ops.Set == nil {
		return false, nil, errors.New("scalars.set is required")
	}
	if ops.Expected == nil {
		return false, nil, errors.New("scalars.expected is required")
	}
	setKeys := make([]string, 0, len(ops.Set))
	for field := range ops.Set {
		setKeys = append(setKeys, field)
	}
	sort.Strings(setKeys)
	for field := range ops.Expected {
		if _, ok := ops.Set[field]; !ok {
			return false, nil, fmt.Errorf("unexpected expected scalar %s", field)
		}
	}
	conflicts := make([]OfflineCommandConflict, 0)
	changed := false
	var validationPatch EntityPatch
	currentVersion := current.Version
	for _, field := range setKeys {
		if field == offlinePlacementFieldParentID || field == offlinePlacementFieldLocationID || field == offlinePlacementFieldEntityTypeID ||
			field == offlinePlacementFieldSyncChildren || field == "clearParent" || field == "clearLocation" {
			return false, nil, errors.New("placement_requires_move")
		}
		kind, ok := offlineEditableScalarKinds[field]
		if !ok {
			return false, nil, fmt.Errorf("unsupported scalar %s", field)
		}
		desired, desiredErr := parseOfflineScalarValue(kind, ops.Set[field])
		if desiredErr != nil {
			return false, nil, desiredErr
		}
		setOfflineScalarPatchField(&validationPatch, field, desired)
		currentValue := readOfflineEntityScalar(current, field)
		if offlineScalarValuesEqual(currentValue, desired) {
			continue
		}
		rawExpected, ok := ops.Expected[field]
		if !ok {
			return false, nil, fmt.Errorf("expected value is required for %s", field)
		}
		expected, expectedErr := parseOfflineScalarValue(kind, rawExpected)
		if expectedErr != nil {
			return false, nil, expectedErr
		}
		if !offlineScalarValuesEqual(currentValue, expected) {
			conflicts = append(conflicts, OfflineCommandConflict{
				RecordType:     offlineEntityRecordType,
				RecordID:       entityID,
				Field:          field,
				Expected:       expected,
				Current:        currentValue,
				CurrentVersion: &currentVersion,
			})
			continue
		}
		setOfflineScalarPatchField(patch, field, desired)
		changed = true
	}
	if err := validationPatch.ValidatePatch(); err != nil {
		return false, nil, errors.New("validation_failed")
	}
	return changed, conflicts, nil
}

func parseOfflineScalarValue(kind string, raw json.RawMessage) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("empty scalar value")
	}
	switch kind {
	case offlineScalarKindString:
		if bytes.Equal(trimmed, []byte("null")) {
			return nil, errors.New("string scalar must not be null")
		}
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return nil, err
		}
		return value, nil
	case offlineScalarKindBool:
		if bytes.Equal(trimmed, []byte("null")) {
			return nil, errors.New("boolean scalar must not be null")
		}
		var value bool
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return nil, err
		}
		return value, nil
	case offlineScalarKindNumber:
		if bytes.Equal(trimmed, []byte("null")) {
			return nil, errors.New("number scalar must not be null")
		}
		var value float64
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return nil, err
		}
		if !validateOfflineFiniteNonNegative(value) {
			return nil, errors.New("number scalar must be finite and non-negative")
		}
		return value, nil
	case offlineScalarKindDate:
		if bytes.Equal(trimmed, []byte("null")) {
			return nil, nil
		}
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return nil, err
		}
		if value == "" {
			return nil, nil
		}
		if _, err := time.Parse("2006-01-02", value); err != nil {
			return nil, errors.New("date must be YYYY-MM-DD or null")
		}
		return value, nil
	case offlineScalarKindAssetID:
		if bytes.Equal(trimmed, []byte("null")) {
			return nil, errors.New("assetId must be a string")
		}
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return nil, err
		}
		aid, err := parseEntityPatchAssetID(value)
		if err != nil {
			return nil, errors.New("assetId must be a valid non-negative asset ID")
		}
		return aid.String(), nil
	default:
		return nil, errors.New("unsupported scalar kind")
	}
}

func readOfflineEntityScalar(entity OfflineSnapshotEntity, field string) any {
	switch field {
	case "name":
		return entity.Name
	case offlineFieldDescription:
		return entity.Description
	case "notes":
		return entity.Notes
	case "manufacturer":
		return entity.Manufacturer
	case "modelNumber":
		return entity.ModelNumber
	case "serialNumber":
		return entity.SerialNumber
	case offlineScalarFieldArchived:
		return entity.Archived
	case "insured":
		return entity.Insured
	case "lifetimeWarranty":
		return entity.LifetimeWarranty
	case "warrantyDetails":
		return entity.WarrantyDetails
	case "purchaseFrom":
		return entity.PurchaseFrom
	case "soldTo":
		return entity.SoldTo
	case "soldNotes":
		return entity.SoldNotes
	case offlineScalarFieldPurchasePrice:
		return entity.PurchasePrice
	case "soldPrice":
		return entity.SoldPrice
	case offlineFieldQuantity:
		return entity.Quantity
	case offlineScalarKindAssetID:
		return entity.AssetID
	case "purchaseDate":
		if entity.PurchaseDate == nil {
			return nil
		}
		return *entity.PurchaseDate
	case "soldDate":
		if entity.SoldDate == nil {
			return nil
		}
		return *entity.SoldDate
	case "warrantyExpires":
		if entity.WarrantyExpires == nil {
			return nil
		}
		return *entity.WarrantyExpires
	default:
		return nil
	}
}

func offlineScalarValuesEqual(left, right any) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left == right
}

func setOfflineScalarPatchField(patch *EntityPatch, field string, value any) {
	switch field {
	case "name":
		v := value.(string)
		patch.Name = &v
	case offlineFieldDescription:
		v := value.(string)
		patch.Description = &v
	case "notes":
		v := value.(string)
		patch.Notes = &v
	case "manufacturer":
		v := value.(string)
		patch.Manufacturer = &v
	case "modelNumber":
		v := value.(string)
		patch.ModelNumber = &v
	case "serialNumber":
		v := value.(string)
		patch.SerialNumber = &v
	case offlineScalarFieldArchived:
		v := value.(bool)
		patch.Archived = &v
	case "insured":
		v := value.(bool)
		patch.Insured = &v
	case "lifetimeWarranty":
		v := value.(bool)
		patch.LifetimeWarranty = &v
	case "warrantyDetails":
		v := value.(string)
		patch.WarrantyDetails = &v
	case "purchaseFrom":
		v := value.(string)
		patch.PurchaseFrom = &v
	case "soldTo":
		v := value.(string)
		patch.SoldTo = &v
	case "soldNotes":
		v := value.(string)
		patch.SoldNotes = &v
	case offlineScalarFieldPurchasePrice:
		v := value.(float64)
		patch.PurchasePrice = &v
	case "soldPrice":
		v := value.(float64)
		patch.SoldPrice = &v
	case offlineFieldQuantity:
		v := value.(float64)
		patch.Quantity = &v
	case offlineScalarKindAssetID:
		v := value.(string)
		patch.AssetID = &v
	case "purchaseDate":
		v := offlineDateValue(value)
		patch.PurchaseDate = &v
	case "soldDate":
		v := offlineDateValue(value)
		patch.SoldDate = &v
	case "warrantyExpires":
		v := offlineDateValue(value)
		patch.WarrantyExpires = &v
	}
}

func offlineDateValue(value any) types.Date {
	if value == nil {
		return types.Date{}
	}
	return types.DateFromString(value.(string))
}

func parseOfflineFieldPatch(raw json.RawMessage, targetSelection offlineRecordSelection) (offlineFieldPatchInput, *offlineCommandApplyResult) {
	var input offlineFieldPatchInput
	var top map[string]json.RawMessage
	if err := decodeOfflineStrictJSON(raw, &top); err != nil {
		result := offlineRejected("invalid_request", "invalid_fields")
		return input, &result
	}
	for key := range top {
		if key != "set" && key != "remove" {
			result := offlineRejected("invalid_request", "invalid_fields")
			return input, &result
		}
	}
	if rawSet, ok := top["set"]; ok {
		var entries []json.RawMessage
		if err := decodeOfflineStrictJSON(rawSet, &entries); err != nil {
			result := offlineRejected("invalid_request", "invalid_fields_set")
			return input, &result
		}
		for _, entry := range entries {
			var setOp offlineFieldSetInput
			if err := decodeOfflineStrictJSON(entry, &setOp); err != nil {
				result := offlineRejected("invalid_request", "invalid_fields_set")
				return input, &result
			}
			input.Set = append(input.Set, setOp)
		}
	}
	if rawRemove, ok := top["remove"]; ok {
		var entries []json.RawMessage
		if err := decodeOfflineStrictJSON(rawRemove, &entries); err != nil {
			result := offlineRejected("invalid_request", "invalid_fields_remove")
			return input, &result
		}
		for _, entry := range entries {
			trimmed := bytes.TrimSpace(entry)
			if len(trimmed) > 0 && trimmed[0] == '"' {
				var rawID string
				if err := json.Unmarshal(trimmed, &rawID); err != nil {
					result := offlineRejected("invalid_request", "invalid_fields_remove")
					return input, &result
				}
				id, err := uuid.Parse(rawID)
				if err != nil || id == uuid.Nil {
					result := offlineRejected("invalid_request", "invalid_fields_remove")
					return input, &result
				}
				input.Remove = append(input.Remove, offlineFieldRemoveInput{ID: &id})
				continue
			}
			var removeOp offlineFieldRemoveInput
			if err := decodeOfflineStrictJSON(entry, &removeOp); err != nil {
				result := offlineRejected("invalid_request", "invalid_fields_remove")
				return input, &result
			}
			if removeOp.Expected == nil {
				if removeOp.Type != "" || removeOp.Name != nil || removeOp.TextValue != nil ||
					removeOp.NumberValue != nil || removeOp.BooleanValue != nil || removeOp.TimeValue != nil {
					removeOp.Expected = &offlineFieldExpected{
						ID:           removeOp.ID,
						Type:         removeOp.Type,
						Name:         removeOp.Name,
						TextValue:    removeOp.TextValue,
						NumberValue:  removeOp.NumberValue,
						BooleanValue: removeOp.BooleanValue,
						TimeValue:    removeOp.TimeValue,
					}
				}
			}
			input.Remove = append(input.Remove, removeOp)
		}
	}
	return input, nil
}

//nolint:gocyclo // addressed custom-field resolution and planning stay together
func planOfflineEntityFieldPatch(
	c *offlineCommandTxContext,
	current OfflineSnapshotEntity,
	entityID uuid.UUID,
	raw json.RawMessage,
	targetSelection offlineRecordSelection,
) ([]offlineFieldPlan, *offlineCommandApplyResult, error) {
	input, parseResult := parseOfflineFieldPatch(raw, targetSelection)
	if parseResult != nil {
		return nil, parseResult, nil
	}
	if len(input.Set) == 0 && len(input.Remove) == 0 {
		result := offlineRejected("invalid_request", "empty_fields_patch")
		return nil, &result, nil
	}
	byID := map[uuid.UUID]OfflineSnapshotField{}
	byName := map[string][]OfflineSnapshotField{}
	for _, field := range current.Fields {
		byID[field.ID] = field
		byName[field.Name] = append(byName[field.Name], field)
	}
	touched := map[uuid.UUID]bool{}
	nameOwners := map[string]map[uuid.UUID]bool{}
	for _, field := range current.Fields {
		if nameOwners[field.Name] == nil {
			nameOwners[field.Name] = map[uuid.UUID]bool{}
		}
		nameOwners[field.Name][field.ID] = true
	}
	plans := make([]offlineFieldPlan, 0)
	version := current.Version

	conflict := func(conflicts []OfflineCommandConflict) *offlineCommandApplyResult {
		result := offlineConflict("precondition_conflict", "field_mismatch", conflicts, targetSelection)
		return &result
	}
	rejected := func(reason string) *offlineCommandApplyResult {
		result := offlineRejected("invalid_request", reason)
		return &result
	}
	nameOwnerOther := func(name string, self uuid.UUID) (uuid.UUID, bool) {
		for owner := range nameOwners[name] {
			if owner != self {
				return owner, true
			}
		}
		return uuid.Nil, false
	}
	fieldValueForConflict := func(id uuid.UUID) any {
		if field, ok := byID[id]; ok {
			return offlineFieldConflictValue(field)
		}
		for _, plan := range plans {
			if plan.ID == id {
				return offlinePlanConflictValue(plan)
			}
		}
		return nil
	}

	resolveExisting := func(id *uuid.UUID, name *string) (*OfflineSnapshotField, *offlineCommandApplyResult) {
		if id != nil {
			if field, ok := byID[*id]; ok {
				return &field, nil
			}
			return nil, nil
		}
		if name == nil || !validateOfflineName(*name) {
			return nil, rejected("invalid_field_name")
		}
		matches := byName[*name]
		switch len(matches) {
		case 0:
			return nil, nil
		case 1:
			field := matches[0]
			return &field, nil
		default:
			return nil, rejected("ambiguous_field_name")
		}
	}

	for _, op := range input.Set {
		if op.ID == nil && (op.Name == nil || !validateOfflineName(*op.Name)) {
			result := offlineRejected("invalid_request", "invalid_field_name")
			return nil, &result, nil
		}
		if op.ID != nil && *op.ID == uuid.Nil {
			result := offlineRejected("invalid_request", "invalid_field_id")
			return nil, &result, nil
		}
		existing, resolveResult := resolveExisting(op.ID, op.Name)
		if resolveResult != nil {
			return nil, resolveResult, nil
		}
		if existing == nil && op.Expected != nil {
			recordID := uuid.Nil
			if op.ID != nil {
				recordID = *op.ID
			}
			conflicts := []OfflineCommandConflict{{
				RecordType:     "entityField",
				RecordID:       recordID,
				Field:          offlineConflictFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}}
			result := offlineConflict("record_missing", "record_missing", conflicts, targetSelection)
			return nil, &result, nil
		}
		if existing == nil {
			if op.ID == nil {
				result := offlineRejected("invalid_request", "field_id_required")
				return nil, &result, nil
			}
			if op.Name == nil || !validateOfflineName(*op.Name) {
				result := offlineRejected("invalid_request", "invalid_field_name")
				return nil, &result, nil
			}
			if touched[*op.ID] {
				result := offlineRejected("invalid_request", "duplicate_field_operation")
				return nil, &result, nil
			}
			typeName := op.Type
			if typeName == "" {
				inferred, inferErr := inferOfflineFieldType(op)
				if inferErr != nil {
					result := offlineRejected("invalid_request", "field_type_required")
					return nil, &result, nil
				}
				typeName = inferred
			}
			values, valueErr := parseOfflineFieldValueSet(
				typeName, *op.Name, op.TextValue, op.NumberValue,
				op.BooleanValue, op.TimeValue, true,
			)
			if valueErr != nil {
				result := offlineRejected("invalid_request", valueErr.Error())
				return nil, &result, nil
			}
			if ownerID, taken := nameOwnerOther(*op.Name, *op.ID); taken {
				conflicts := []OfflineCommandConflict{{
					RecordType:     offlineEntityRecordType,
					RecordID:       entityID,
					Field:          "fields." + *op.Name,
					Expected:       nil,
					Current:        fieldValueForConflict(ownerID),
					CurrentVersion: &version,
				}}
				return nil, conflict(conflicts), nil
			}
			touched[*op.ID] = true
			if nameOwners[*op.Name] == nil {
				nameOwners[*op.Name] = map[uuid.UUID]bool{}
			}
			nameOwners[*op.Name][*op.ID] = true
			plans = append(plans, offlineFieldPlan{
				Create: true,
				ID:     *op.ID,
				Name:   *op.Name,
				Type:   values.Type,
				Values: values,
			})
			continue
		}
		// Existing field update.
		if touched[existing.ID] {
			result := offlineRejected("invalid_request", "duplicate_field_operation")
			return nil, &result, nil
		}
		desiredName := existing.Name
		if op.Name != nil {
			if !validateOfflineName(*op.Name) {
				result := offlineRejected("invalid_request", "invalid_field_name")
				return nil, &result, nil
			}
			desiredName = *op.Name
		}
		desiredType := existing.Type
		if op.Type != "" {
			if op.Type != existing.Type {
				result := offlineRejected("rule_violation", "field_type_mismatch")
				return nil, &result, nil
			}
			desiredType = op.Type
		}
		values, valueErr := parseOfflineFieldValueSet(
			desiredType, desiredName, op.TextValue, op.NumberValue,
			op.BooleanValue, op.TimeValue, true,
		)
		if valueErr != nil {
			result := offlineRejected("invalid_request", valueErr.Error())
			return nil, &result, nil
		}
		if desiredName != existing.Name {
			if ownerID, taken := nameOwnerOther(desiredName, existing.ID); taken {
				conflicts := []OfflineCommandConflict{{
					RecordType:     offlineEntityRecordType,
					RecordID:       entityID,
					Field:          "fields." + desiredName,
					Expected:       nil,
					Current:        fieldValueForConflict(ownerID),
					CurrentVersion: &version,
				}}
				return nil, conflict(conflicts), nil
			}
		}
		if offlineFieldValueSetsEqual(offlineFieldValueSetFromSnapshot(*existing), values) {
			touched[existing.ID] = true
			continue
		}
		if op.Expected == nil {
			result := offlineRejected("invalid_request", "field_expected_required")
			return nil, &result, nil
		}
		if err := normalizeOfflineFieldExpected(op.Expected); err != nil {
			result := offlineRejected("invalid_request", err.Error())
			return nil, &result, nil
		}
		conflicts := compareOfflineFieldExpected(*existing, *op.Expected, entityID, version)
		if len(conflicts) > 0 {
			return nil, conflict(conflicts), nil
		}
		if desiredName != existing.Name {
			delete(nameOwners[existing.Name], existing.ID)
			if nameOwners[desiredName] == nil {
				nameOwners[desiredName] = map[uuid.UUID]bool{}
			}
			nameOwners[desiredName][existing.ID] = true
		}
		touched[existing.ID] = true
		plans = append(plans, offlineFieldPlan{
			ID:     existing.ID,
			Name:   desiredName,
			Type:   desiredType,
			Values: values,
		})
	}

	for _, op := range input.Remove {
		if op.ID == nil && op.Name == nil {
			result := offlineRejected("invalid_request", "invalid_field_address")
			return nil, &result, nil
		}
		if op.ID != nil && *op.ID == uuid.Nil {
			result := offlineRejected("invalid_request", "invalid_field_id")
			return nil, &result, nil
		}
		existing, resolveResult := resolveExisting(op.ID, op.Name)
		if resolveResult != nil {
			return nil, resolveResult, nil
		}
		if existing == nil {
			continue
		}
		if touched[existing.ID] {
			result := offlineRejected("invalid_request", "duplicate_field_operation")
			return nil, &result, nil
		}
		if op.Expected == nil {
			result := offlineRejected("invalid_request", "field_expected_required")
			return nil, &result, nil
		}
		if err := normalizeOfflineFieldExpected(op.Expected); err != nil {
			result := offlineRejected("invalid_request", err.Error())
			return nil, &result, nil
		}
		conflicts := compareOfflineFieldExpected(*existing, *op.Expected, entityID, version)
		if len(conflicts) > 0 {
			return nil, conflict(conflicts), nil
		}
		delete(nameOwners[existing.Name], existing.ID)
		touched[existing.ID] = true
		plans = append(plans, offlineFieldPlan{
			Delete: true,
			ID:     existing.ID,
			Name:   existing.Name,
			Type:   existing.Type,
		})
	}
	return plans, nil, nil
}

func offlinePlanConflictValue(plan offlineFieldPlan) map[string]any {
	return map[string]any{
		"id":                     plan.ID,
		"type":                   plan.Type,
		"name":                   plan.Name,
		"textValue":              plan.Values.TextValue,
		"numberValue":            plan.Values.NumberValue,
		offlineFieldBooleanValue: plan.Values.BooleanValue,
		"timeValue":              plan.Values.TimeValue,
	}
}

func inferOfflineFieldType(op offlineFieldSetInput) (string, error) {
	typeName := ""
	count := 0
	if op.TextValue != nil {
		typeName = fieldTypeText
		count++
	}
	if op.NumberValue != nil {
		typeName = fieldTypeNumber
		count++
	}
	if op.BooleanValue != nil {
		typeName = fieldTypeBoolean
		count++
	}
	if op.TimeValue != nil {
		typeName = fieldTypeTime
		count++
	}
	if count != 1 {
		return "", errors.New("field type is required")
	}
	return typeName, nil
}

func offlineFieldConflictValue(field OfflineSnapshotField) map[string]any {
	return map[string]any{
		"id":                     field.ID,
		"type":                   field.Type,
		"name":                   field.Name,
		"textValue":              field.TextValue,
		"numberValue":            field.NumberValue,
		offlineFieldBooleanValue: field.BooleanValue,
		"timeValue":              field.TimeValue,
	}
}

func normalizeOfflineFieldExpected(expected *offlineFieldExpected) error {
	if expected.ID == nil || expected.Name == nil || expected.Type == "" {
		return errors.New("field_expected_incomplete")
	}
	valueCount := 0
	if expected.TextValue != nil {
		valueCount++
	}
	if expected.NumberValue != nil {
		valueCount++
	}
	if expected.BooleanValue != nil {
		valueCount++
	}
	if expected.TimeValue != nil {
		valueCount++
	}
	if valueCount != 1 {
		return errors.New("field_expected_incomplete")
	}
	switch expected.Type {
	case fieldTypeText:
		if expected.TextValue == nil {
			return errors.New("field_expected_incomplete")
		}
	case fieldTypeNumber:
		if expected.NumberValue == nil {
			return errors.New("field_expected_incomplete")
		}
	case fieldTypeBoolean:
		if expected.BooleanValue == nil {
			return errors.New("field_expected_incomplete")
		}
	case fieldTypeTime:
		if expected.TimeValue == nil {
			return errors.New("field_expected_incomplete")
		}
		parsed, err := time.Parse(time.RFC3339Nano, *expected.TimeValue)
		if err != nil || parsed.IsZero() {
			return errors.New("field_expected_incomplete")
		}
		normalized := parsed.UTC().Format(time.RFC3339Nano)
		expected.TimeValue = &normalized
	default:
		return errors.New("field_expected_incomplete")
	}
	return nil
}

func compareOfflineFieldExpected(
	existing OfflineSnapshotField,
	expected offlineFieldExpected,
	entityID uuid.UUID,
	version string,
) []OfflineCommandConflict {
	fieldName := "fields." + existing.Name
	add := func(subfield string, expectedValue, currentValue any) OfflineCommandConflict {
		return OfflineCommandConflict{
			RecordType:     offlineEntityRecordType,
			RecordID:       entityID,
			Field:          fieldName + "." + subfield,
			Expected:       expectedValue,
			Current:        currentValue,
			CurrentVersion: &version,
		}
	}
	var conflicts []OfflineCommandConflict
	if expected.ID != nil && *expected.ID != existing.ID {
		conflicts = append(conflicts, add("id", expected.ID.String(), existing.ID.String()))
	}
	if expected.Type != "" && expected.Type != existing.Type {
		conflicts = append(conflicts, add("type", expected.Type, existing.Type))
	}
	if expected.Name != nil && *expected.Name != existing.Name {
		conflicts = append(conflicts, add("name", *expected.Name, existing.Name))
	}
	if expected.TextValue != nil && *expected.TextValue != existing.TextValue {
		conflicts = append(conflicts, add("textValue", *expected.TextValue, existing.TextValue))
	}
	if expected.NumberValue != nil && *expected.NumberValue != existing.NumberValue {
		conflicts = append(conflicts, add("numberValue", *expected.NumberValue, existing.NumberValue))
	}
	if expected.BooleanValue != nil && *expected.BooleanValue != existing.BooleanValue {
		conflicts = append(conflicts, add(offlineFieldBooleanValue, *expected.BooleanValue, existing.BooleanValue))
	}
	if expected.TimeValue != nil {
		current := any(nil)
		if existing.TimeValue != nil {
			current = *existing.TimeValue
		}
		if current == nil || *expected.TimeValue != current.(string) {
			conflicts = append(conflicts, add("timeValue", *expected.TimeValue, current))
		}
	}
	return conflicts
}

func applyOfflineFieldPlans(
	ctx context.Context,
	tx *ent.Tx,
	gid, entityID uuid.UUID,
	plans []offlineFieldPlan,
) (uuid.UUID, error) {
	for _, plan := range plans {
		switch {
		case plan.Delete:
			if _, err := tx.EntityField.Delete().
				Where(
					entityfield.ID(plan.ID),
					entityfield.HasEntityWith(entity.ID(entityID), entity.HasGroupWith(group.ID(gid))),
				).
				Exec(ctx); err != nil {
				return uuid.Nil, err
			}
		case plan.Create:
			conflict, err := createOfflineEntityFieldChecked(ctx, tx, entityID, plan.ID, plan.Values)
			if err != nil {
				return uuid.Nil, err
			}
			if conflict {
				return plan.ID, nil
			}
		default:
			update := tx.EntityField.Update().
				Where(
					entityfield.ID(plan.ID),
					entityfield.HasEntityWith(entity.ID(entityID), entity.HasGroupWith(group.ID(gid))),
				).
				SetName(plan.Name).
				SetType(entityfield.Type(plan.Type))
			switch plan.Type {
			case fieldTypeText:
				update.SetTextValue(plan.Values.TextValue)
			case fieldTypeNumber:
				update.SetNumberValue(plan.Values.NumberValue)
			case fieldTypeBoolean:
				update.SetBooleanValue(plan.Values.BooleanValue)
			case fieldTypeTime:
				if plan.Values.TimeValue == nil {
					return uuid.Nil, errors.New("time field value is missing")
				}
				parsed, err := time.Parse(time.RFC3339Nano, *plan.Values.TimeValue)
				if err != nil {
					return uuid.Nil, err
				}
				update.SetTimeValue(parsed.UTC())
			default:
				return uuid.Nil, errors.New("unsupported custom field type")
			}
			if _, err := update.Save(ctx); err != nil {
				return uuid.Nil, err
			}
		}
	}
	return uuid.Nil, nil
}
