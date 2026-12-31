package repo

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityfield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

type offlineEntityCreatePayload struct {
	EntityID         uuid.UUID                 `json:"entityId"`
	EntityTypeID     *uuid.UUID                `json:"entityTypeId,omitempty"`
	ParentID         *uuid.UUID                `json:"parentId,omitempty"`
	LocationID       *uuid.UUID                `json:"locationId,omitempty"`
	Name             string                    `json:"name"`
	Description      string                    `json:"description"`
	Quantity         *float64                  `json:"quantity,omitempty"`
	Insured          *bool                     `json:"insured,omitempty"`
	Archived         *bool                     `json:"archived,omitempty"`
	Notes            string                    `json:"notes"`
	SerialNumber     string                    `json:"serialNumber"`
	ModelNumber      string                    `json:"modelNumber"`
	Manufacturer     string                    `json:"manufacturer"`
	PurchaseDate     *string                   `json:"purchaseDate,omitempty"`
	PurchaseFrom     string                    `json:"purchaseFrom"`
	PurchasePrice    *float64                  `json:"purchasePrice,omitempty"`
	SoldDate         *string                   `json:"soldDate,omitempty"`
	SoldTo           string                    `json:"soldTo"`
	SoldPrice        *float64                  `json:"soldPrice,omitempty"`
	SoldNotes        string                    `json:"soldNotes"`
	LifetimeWarranty *bool                     `json:"lifetimeWarranty,omitempty"`
	WarrantyExpires  *string                   `json:"warrantyExpires,omitempty"`
	WarrantyDetails  string                    `json:"warrantyDetails"`
	TagIDs           []uuid.UUID               `json:"tagIds,omitempty"`
	Fields           []offlineEntityFieldInput `json:"fields,omitempty"`
	AssetID          *string                   `json:"assetId,omitempty"`
}

type offlineEntityFieldInput struct {
	ID           *uuid.UUID `json:"id,omitempty"`
	Type         string     `json:"type"`
	Name         string     `json:"name"`
	TextValue    *string    `json:"textValue,omitempty"`
	NumberValue  *int       `json:"numberValue,omitempty"`
	BooleanValue *bool      `json:"booleanValue,omitempty"`
	TimeValue    *string    `json:"timeValue,omitempty"`
}

type offlineEntityUpdatePayload struct {
	EntityID uuid.UUID           `json:"entityId"`
	Scalars  *offlineScalarPatch `json:"scalars,omitempty"`
	Tags     *offlineTagPatch    `json:"tags,omitempty"`
	Fields   json.RawMessage     `json:"fields,omitempty"`
}

type offlineScalarPatch struct {
	Set      map[string]json.RawMessage `json:"set"`
	Expected map[string]json.RawMessage `json:"expected"`
}

type offlineTagPatch struct {
	Add    []uuid.UUID `json:"add,omitempty"`
	Remove []uuid.UUID `json:"remove,omitempty"`
}

type offlineFieldExpected struct {
	ID           *uuid.UUID `json:"id,omitempty"`
	Type         string     `json:"type,omitempty"`
	Name         *string    `json:"name,omitempty"`
	TextValue    *string    `json:"textValue,omitempty"`
	NumberValue  *int       `json:"numberValue,omitempty"`
	BooleanValue *bool      `json:"booleanValue,omitempty"`
	TimeValue    *string    `json:"timeValue,omitempty"`
}

type offlineFieldSetInput struct {
	ID           *uuid.UUID            `json:"id,omitempty"`
	Type         string                `json:"type,omitempty"`
	Name         *string               `json:"name,omitempty"`
	TextValue    *string               `json:"textValue,omitempty"`
	NumberValue  *int                  `json:"numberValue,omitempty"`
	BooleanValue *bool                 `json:"booleanValue,omitempty"`
	TimeValue    *string               `json:"timeValue,omitempty"`
	Expected     *offlineFieldExpected `json:"expected,omitempty"`
}

type offlineFieldRemoveInput struct {
	ID           *uuid.UUID            `json:"id,omitempty"`
	Type         string                `json:"type,omitempty"`
	Name         *string               `json:"name,omitempty"`
	TextValue    *string               `json:"textValue,omitempty"`
	NumberValue  *int                  `json:"numberValue,omitempty"`
	BooleanValue *bool                 `json:"booleanValue,omitempty"`
	TimeValue    *string               `json:"timeValue,omitempty"`
	Expected     *offlineFieldExpected `json:"expected,omitempty"`
}

type offlineFieldPatchInput struct {
	Set    []offlineFieldSetInput
	Remove []offlineFieldRemoveInput
}

type offlineFieldValueSet struct {
	Type         string
	Name         string
	TextValue    string
	NumberValue  int
	BooleanValue bool
	TimeValue    *string
}

type offlineFieldPlan struct {
	Create bool
	Delete bool
	ID     uuid.UUID
	Name   string
	Type   string
	Values offlineFieldValueSet
}

const (
	offlineScalarKindString         = "string"
	offlineScalarKindBool           = "bool"
	offlineScalarKindNumber         = "number"
	offlineScalarKindDate           = "date"
	offlineScalarKindAssetID        = "assetId"
	offlineEntityRecordType         = "entity"
	offlineScalarFieldArchived      = "archived"
	offlineScalarFieldPurchasePrice = "purchasePrice"
	offlineConflictFieldExists      = "exists"
)

var offlineEditableScalarKinds = map[string]string{
	"name":                  offlineScalarKindString,
	offlineFieldDescription: offlineScalarKindString,
	"notes":                 offlineScalarKindString,
	"manufacturer":          offlineScalarKindString,
	"modelNumber":           offlineScalarKindString,
	"serialNumber":          offlineScalarKindString,
	"archived":              offlineScalarKindBool,
	"insured":               offlineScalarKindBool,
	"lifetimeWarranty":      offlineScalarKindBool,
	"warrantyExpires":       offlineScalarKindDate,
	"warrantyDetails":       offlineScalarKindString,
	"purchaseDate":          offlineScalarKindDate,
	"purchaseFrom":          offlineScalarKindString,
	"purchasePrice":         offlineScalarKindNumber,
	"soldDate":              offlineScalarKindDate,
	"soldTo":                offlineScalarKindString,
	"soldPrice":             offlineScalarKindNumber,
	"soldNotes":             offlineScalarKindString,
	"assetId":               offlineScalarKindAssetID,
	offlineFieldQuantity:    offlineScalarKindNumber,
}

func offlineRejected(code, reason string) offlineCommandApplyResult {
	return offlineCommandApplyResult{Status: "rejected", Code: code, Reason: reason}
}

func offlineConflict(
	code, reason string,
	conflicts []OfflineCommandConflict,
	currentSelection offlineRecordSelection,
) offlineCommandApplyResult {
	return offlineCommandApplyResult{
		Status:           "conflict",
		Code:             code,
		Reason:           reason,
		Conflicts:        conflicts,
		IncludeCurrent:   true,
		CurrentSelection: currentSelection,
	}
}

func offlineLimitFailure(err error) (offlineCommandApplyResult, bool) {
	var limitErr *CommercialLimitError
	if !errors.As(err, &limitErr) {
		return offlineCommandApplyResult{}, false
	}
	switch limitErr.Resource {
	case CommercialLimitItems:
		return offlineRejected("itemLimitReached", "item_limit_reached"), true
	case CommercialLimitAttachments:
		return offlineRejected("limit_exceeded", "attachment_limit_reached"), true
	case CommercialLimitGuests:
		return offlineRejected("guestLimitReached", "guest_limit_reached"), true
	default:
		return offlineRejected("limit_exceeded", "limit_exceeded"), true
	}
}

func offlineDependencyConflict(
	recordType string,
	recordID uuid.UUID,
	reason string,
	currentSelection offlineRecordSelection,
) offlineCommandApplyResult {
	return offlineConflict(
		"dependency_missing",
		reason,
		[]OfflineCommandConflict{{
			RecordType:     recordType,
			RecordID:       recordID,
			Field:          offlineConflictFieldExists,
			Expected:       true,
			Current:        false,
			CurrentVersion: nil,
		}},
		currentSelection,
	)
}

func offlineRecordIDConflict(
	recordType string,
	recordID uuid.UUID,
	entityID uuid.UUID,
	version *string,
) offlineCommandApplyResult {
	conflicts := []OfflineCommandConflict{{
		RecordType:     recordType,
		RecordID:       recordID,
		Field:          offlineConflictFieldExists,
		Expected:       false,
		Current:        true,
		CurrentVersion: version,
	}}
	selection := offlineRecordSelection{}
	if entityID != uuid.Nil {
		selection.EntityIDs = []uuid.UUID{entityID}
	}
	return offlineConflict("record_id_conflict", "record_id_conflict", conflicts, selection)
}

func validateOfflineName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.RuneCountInString(name) <= 255
}

func validateOfflineFiniteNonNegative(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0
}

func parseOfflineDate(raw *string) (types.Date, error) {
	if raw == nil || *raw == "" {
		return types.Date{}, nil
	}
	parsed, err := time.Parse("2006-01-02", *raw)
	if err != nil {
		return types.Date{}, err
	}
	return types.DateFromTime(parsed), nil
}

//nolint:gocyclo // flat strict type/value checks for the four snapshot field types
func parseOfflineFieldValueSet(
	typeName string,
	name string,
	textValue *string,
	numberValue *int,
	booleanValue *bool,
	timeValue *string,
	requireName bool,
) (offlineFieldValueSet, error) {
	if requireName && !validateOfflineName(name) {
		return offlineFieldValueSet{}, errors.New("field name must be non-empty and at most 255 characters")
	}
	if name != "" && !validateOfflineName(name) {
		return offlineFieldValueSet{}, errors.New("field name must be non-empty and at most 255 characters")
	}
	out := offlineFieldValueSet{Type: typeName, Name: name}
	valueCount := 0
	if textValue != nil {
		valueCount++
	}
	if numberValue != nil {
		valueCount++
	}
	if booleanValue != nil {
		valueCount++
	}
	if timeValue != nil {
		valueCount++
	}
	if valueCount != 1 {
		return offlineFieldValueSet{}, errors.New("field requires exactly one value matching its type")
	}
	switch typeName {
	case fieldTypeText:
		if textValue == nil {
			return offlineFieldValueSet{}, errors.New("text field requires textValue")
		}
		out.TextValue = *textValue
		if utf8.RuneCountInString(out.TextValue) > entityFieldTextMaxLen {
			return offlineFieldValueSet{}, errors.New("field textValue must be at most 500 characters")
		}
	case fieldTypeNumber:
		if numberValue == nil {
			return offlineFieldValueSet{}, errors.New("number field requires numberValue")
		}
		out.NumberValue = *numberValue
	case fieldTypeBoolean:
		if booleanValue == nil {
			return offlineFieldValueSet{}, errors.New("boolean field requires booleanValue")
		}
		out.BooleanValue = *booleanValue
	case fieldTypeTime:
		if timeValue == nil || strings.TrimSpace(*timeValue) == "" {
			return offlineFieldValueSet{}, errors.New("time field requires timeValue")
		}
		parsed, err := time.Parse(time.RFC3339Nano, *timeValue)
		if err != nil || parsed.IsZero() {
			return offlineFieldValueSet{}, errors.New("timeValue must be an RFC 3339 timestamp")
		}
		formatted := parsed.UTC().Format(time.RFC3339Nano)
		out.TimeValue = &formatted
	default:
		return offlineFieldValueSet{}, errors.New("field type must be one of text, number, boolean, time")
	}
	return out, nil
}

func offlineFieldValueSetFromSnapshot(field OfflineSnapshotField) offlineFieldValueSet {
	return offlineFieldValueSet{
		Type:         field.Type,
		Name:         field.Name,
		TextValue:    field.TextValue,
		NumberValue:  field.NumberValue,
		BooleanValue: field.BooleanValue,
		TimeValue:    field.TimeValue,
	}
}

func offlineFieldValueSetsEqual(left, right offlineFieldValueSet) bool {
	if left.Type != right.Type || left.Name != right.Name ||
		left.TextValue != right.TextValue || left.NumberValue != right.NumberValue ||
		left.BooleanValue != right.BooleanValue {
		return false
	}
	if (left.TimeValue == nil) != (right.TimeValue == nil) {
		return false
	}
	return left.TimeValue == nil || *left.TimeValue == *right.TimeValue
}

func validateOfflineEntityCreatePayload(payload offlineEntityCreatePayload) error {
	if payload.EntityID == uuid.Nil {
		return errors.New("entityId is required")
	}
	patch := EntityPatch{
		Name:             &payload.Name,
		Description:      &payload.Description,
		Notes:            &payload.Notes,
		Manufacturer:     &payload.Manufacturer,
		ModelNumber:      &payload.ModelNumber,
		SerialNumber:     &payload.SerialNumber,
		Archived:         payload.Archived,
		Insured:          payload.Insured,
		LifetimeWarranty: payload.LifetimeWarranty,
		WarrantyDetails:  &payload.WarrantyDetails,
		PurchaseFrom:     &payload.PurchaseFrom,
		PurchasePrice:    payload.PurchasePrice,
		SoldTo:           &payload.SoldTo,
		SoldPrice:        payload.SoldPrice,
		SoldNotes:        &payload.SoldNotes,
		AssetID:          payload.AssetID,
		Quantity:         payload.Quantity,
	}
	if payload.PurchaseDate != nil {
		parsed, err := parseOfflineDate(payload.PurchaseDate)
		if err != nil {
			return errors.New("purchaseDate must be YYYY-MM-DD or null")
		}
		patch.PurchaseDate = &parsed
	}
	if payload.SoldDate != nil {
		parsed, err := parseOfflineDate(payload.SoldDate)
		if err != nil {
			return errors.New("soldDate must be YYYY-MM-DD or null")
		}
		patch.SoldDate = &parsed
	}
	if payload.WarrantyExpires != nil {
		parsed, err := parseOfflineDate(payload.WarrantyExpires)
		if err != nil {
			return errors.New("warrantyExpires must be YYYY-MM-DD or null")
		}
		patch.WarrantyExpires = &parsed
	}
	if err := patch.ValidatePatch(); err != nil {
		return errors.New("validation_failed")
	}
	seenFieldIDs := map[uuid.UUID]bool{}
	for _, field := range payload.Fields {
		if field.ID == nil || *field.ID == uuid.Nil {
			return errors.New("new custom fields require a client-generated id")
		}
		if seenFieldIDs[*field.ID] {
			return errors.New("duplicate custom field id")
		}
		seenFieldIDs[*field.ID] = true
		if _, err := parseOfflineFieldValueSet(
			field.Type, field.Name, field.TextValue, field.NumberValue,
			field.BooleanValue, field.TimeValue, true,
		); err != nil {
			return err
		}
	}
	for _, tagID := range payload.TagIDs {
		if tagID == uuid.Nil {
			return errors.New("tagIds must not contain the nil id")
		}
	}
	return nil
}

//nolint:gocyclo // create validation, dependency checks and insertion stay in one transactional handler
func handleOfflineEntityCreate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineEntityCreatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{"entityIdAbsent": true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if err := validateOfflineEntityCreatePayload(payload); err != nil {
		return offlineRejected("invalid_request", err.Error()), nil
	}

	exists, err := c.tx.Entity.Query().
		Where(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid))).
		Exist(c.ctx)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	if exists {
		snapshot, snapErr := c.snapshot()
		if snapErr != nil {
			return offlineCommandApplyResult{}, snapErr
		}
		var version *string
		if current := findOfflineSnapshotEntity(snapshot, payload.EntityID); current != nil {
			v := current.Version
			version = &v
		}
		return offlineRecordIDConflict(offlineEntityRecordType, payload.EntityID, payload.EntityID, version), nil
	}

	var entityTypeRow *ent.EntityType
	var typeID uuid.UUID
	if payload.EntityTypeID != nil && *payload.EntityTypeID != uuid.Nil {
		row, typeErr := c.tx.EntityType.Query().
			Where(entitytype.ID(*payload.EntityTypeID), entitytype.HasGroupWith(group.ID(c.gid))).
			Only(c.ctx)
		if ent.IsNotFound(typeErr) {
			return offlineDependencyConflict("entityType", *payload.EntityTypeID, "entity_type_missing", offlineRecordSelection{}), nil
		}
		if typeErr != nil {
			return offlineCommandApplyResult{}, typeErr
		}
		entityTypeRow = row
		typeID = row.ID
	} else {
		defaultID, defaultErr := resolveDefaultEntityTypeWithClient(c.ctx, c.tx.Client(), c.gid, false)
		if defaultErr != nil {
			return offlineCommandApplyResult{}, defaultErr
		}
		typeID = defaultID
		row, typeErr := c.tx.EntityType.Query().
			Where(entitytype.ID(typeID), entitytype.HasGroupWith(group.ID(c.gid))).
			Only(c.ctx)
		if typeErr != nil {
			return offlineCommandApplyResult{}, typeErr
		}
		entityTypeRow = row
	}
	isLocation := entityTypeRow.IsLocation

	var parentID uuid.UUID
	if payload.ParentID != nil && *payload.ParentID != uuid.Nil {
		parentID = *payload.ParentID
		parentRow, parentErr := c.tx.Entity.Query().
			Where(entity.ID(parentID), entity.HasGroupWith(group.ID(c.gid))).
			WithEntityType().
			Only(c.ctx)
		if ent.IsNotFound(parentErr) {
			return offlineDependencyConflict(offlineEntityRecordType, parentID, "parent_missing", offlineRecordSelection{}), nil
		}
		if parentErr != nil {
			return offlineCommandApplyResult{}, parentErr
		}
		if isLocation && (parentRow.Edges.EntityType == nil || !parentRow.Edges.EntityType.IsLocation) {
			return offlineRejected("rule_violation", "invalid_parent"), nil
		}
	}

	var locationID uuid.UUID
	if payload.LocationID != nil && *payload.LocationID != uuid.Nil {
		locationID = *payload.LocationID
		locationRow, locationErr := c.tx.Entity.Query().
			Where(entity.ID(locationID), entity.HasGroupWith(group.ID(c.gid))).
			WithEntityType().
			Only(c.ctx)
		if ent.IsNotFound(locationErr) {
			return offlineDependencyConflict(offlineEntityRecordType, locationID, "location_missing", offlineRecordSelection{}), nil
		}
		if locationErr != nil {
			return offlineCommandApplyResult{}, locationErr
		}
		if locationRow.Edges.EntityType == nil || !locationRow.Edges.EntityType.IsLocation {
			return offlineRejected("rule_violation", "invalid_location"), nil
		}
	}

	finalParent, locationOverride, resolveErr := resolveLocationOverride(
		c.ctx, c.tx.Entity, c.gid, uuid.Nil, parentID, locationID,
	)
	if resolveErr != nil {
		return offlineRejected("rule_violation", "invalid_placement"), nil
	}
	if isLocation && locationOverride != uuid.Nil {
		return offlineRejected("rule_violation", "location_cannot_override"), nil
	}

	tagIDs := make([]uuid.UUID, 0, len(payload.TagIDs))
	seenTags := map[uuid.UUID]bool{}
	for _, tagID := range payload.TagIDs {
		if seenTags[tagID] {
			continue
		}
		seenTags[tagID] = true
		tagIDs = append(tagIDs, tagID)
	}
	if len(tagIDs) > 0 {
		existingTagIDs, tagErr := c.tx.Tag.Query().
			Where(tag.IDIn(tagIDs...), tag.HasGroupWith(group.ID(c.gid))).
			IDs(c.ctx)
		if tagErr != nil {
			return offlineCommandApplyResult{}, tagErr
		}
		existingTags := uuidSet(existingTagIDs)
		for _, tagID := range tagIDs {
			if _, ok := existingTags[tagID]; !ok {
				return offlineDependencyConflict("tag", tagID, "tag_missing", offlineRecordSelection{}), nil
			}
		}
	}

	if !isLocation {
		if growthErr := ensureCommercialItemGrowth(c.ctx, c.tx, c.gid); growthErr != nil {
			if result, ok := offlineLimitFailure(growthErr); ok {
				return result, nil
			}
			return offlineCommandApplyResult{}, growthErr
		}
	}

	assetID := AssetID(0)
	if c.options.AutoIncrementAssetID {
		highest, assetErr := c.repo.GetHighestAssetIDTx(c.ctx, c.tx, c.gid)
		if assetErr != nil {
			return offlineCommandApplyResult{}, assetErr
		}
		assetID = highest + 1
	} else if payload.AssetID != nil && strings.TrimSpace(*payload.AssetID) != "" {
		parsed, assetErr := parseEntityPatchAssetID(*payload.AssetID)
		if assetErr != nil {
			return offlineRejected("invalid_request", "invalid_asset_id"), nil
		}
		assetID = parsed
	}

	quantity := 0.0
	if payload.Quantity != nil {
		quantity = *payload.Quantity
	}
	insured := false
	if payload.Insured != nil {
		insured = *payload.Insured
	}
	archived := false
	if payload.Archived != nil {
		archived = *payload.Archived
	}
	lifetimeWarranty := false
	if payload.LifetimeWarranty != nil {
		lifetimeWarranty = *payload.LifetimeWarranty
	}
	purchasePrice := 0.0
	if payload.PurchasePrice != nil {
		purchasePrice = *payload.PurchasePrice
	}
	soldPrice := 0.0
	if payload.SoldPrice != nil {
		soldPrice = *payload.SoldPrice
	}
	purchaseDate, _ := parseOfflineDate(payload.PurchaseDate)
	soldDate, _ := parseOfflineDate(payload.SoldDate)
	warrantyExpires, _ := parseOfflineDate(payload.WarrantyExpires)

	create := c.tx.Entity.Create().
		SetID(payload.EntityID).
		SetName(payload.Name).
		SetDescription(payload.Description).
		SetNotes(payload.Notes).
		SetQuantity(quantity).
		SetInsured(insured).
		SetArchived(archived).
		SetSerialNumber(payload.SerialNumber).
		SetModelNumber(payload.ModelNumber).
		SetManufacturer(payload.Manufacturer).
		SetPurchaseFrom(payload.PurchaseFrom).
		SetPurchasePrice(purchasePrice).
		SetSoldTo(payload.SoldTo).
		SetSoldPrice(soldPrice).
		SetSoldNotes(payload.SoldNotes).
		SetLifetimeWarranty(lifetimeWarranty).
		SetWarrantyDetails(payload.WarrantyDetails).
		SetGroupID(c.gid).
		SetEntityTypeID(typeID).
		SetAssetID(int64(assetID))
	if !purchaseDate.Time().IsZero() {
		create.SetPurchaseDate(purchaseDate.Time())
	}
	if !soldDate.Time().IsZero() {
		create.SetSoldDate(soldDate.Time())
	}
	if !warrantyExpires.Time().IsZero() {
		create.SetWarrantyExpires(warrantyExpires.Time())
	}
	if finalParent != uuid.Nil {
		create.SetParentID(finalParent)
	}
	if locationOverride != uuid.Nil {
		create.SetLocationID(locationOverride)
	}
	if len(tagIDs) > 0 {
		create.AddTagIDs(tagIDs...)
	}
	const createSavepoint = "offline_command_create_apply"
	if _, err := c.tx.ExecContext(c.ctx, "SAVEPOINT "+createSavepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}
	rollbackCreate := func() error {
		if _, rbErr := c.tx.ExecContext(c.ctx, "ROLLBACK TO SAVEPOINT "+createSavepoint); rbErr != nil {
			return rbErr
		}
		_, relErr := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+createSavepoint)
		return relErr
	}
	if _, err := create.Save(c.ctx); err != nil {
		if ent.IsConstraintError(err) {
			if rbErr := rollbackCreate(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return offlineRecordIDConflict(offlineEntityRecordType, payload.EntityID, uuid.Nil, nil), nil
		}
		return offlineCommandApplyResult{}, err
	}
	for _, field := range payload.Fields {
		values, valueErr := parseOfflineFieldValueSet(
			field.Type, field.Name, field.TextValue, field.NumberValue,
			field.BooleanValue, field.TimeValue, true,
		)
		if valueErr != nil {
			return offlineRejected("invalid_request", valueErr.Error()), nil
		}
		conflict, err := createOfflineEntityFieldChecked(c.ctx, c.tx, payload.EntityID, *field.ID, values)
		if err != nil {
			return offlineCommandApplyResult{}, err
		}
		if conflict {
			if rbErr := rollbackCreate(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return offlineRecordIDConflict("entityField", *field.ID, uuid.Nil, nil), nil
		}
	}
	if _, err := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+createSavepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}
	if err := c.repo.recordEntityCreationHistory(
		c.ctx, c.tx, c.gid, payload.EntityID, HistoryKindCreated,
		newEntityHistoryMetaAt(c.now), nil,
	); err != nil {
		return offlineCommandApplyResult{}, err
	}

	affectedEntities := []uuid.UUID{payload.EntityID}
	if finalParent != uuid.Nil && finalParent != payload.EntityID {
		affectedEntities = append(affectedEntities, finalParent)
	}
	return offlineCommandApplyResult{
		Status:  offlineCommandStatusApplied,
		Changed: true,
		RecordSelection: offlineRecordSelection{
			EntityIDs: affectedEntities,
		},
	}, nil
}

func createOfflineEntityFieldChecked(
	ctx context.Context,
	tx *ent.Tx,
	entityID, fieldID uuid.UUID,
	values offlineFieldValueSet,
) (bool, error) {
	const savepoint = "offline_command_field_create"
	if _, err := tx.ExecContext(ctx, "SAVEPOINT "+savepoint); err != nil {
		return false, err
	}
	err := createOfflineEntityField(ctx, tx, entityID, fieldID, values)
	if err != nil {
		if ent.IsConstraintError(err) {
			if _, rbErr := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+savepoint); rbErr != nil {
				return false, rbErr
			}
			if _, relErr := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+savepoint); relErr != nil {
				return false, relErr
			}
			return true, nil
		}
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+savepoint); err != nil {
		return false, err
	}
	return false, nil
}

func createOfflineEntityField(
	ctx context.Context,
	tx *ent.Tx,
	entityID, fieldID uuid.UUID,
	values offlineFieldValueSet,
) error {
	create := tx.EntityField.Create().
		SetID(fieldID).
		SetEntityID(entityID).
		SetType(entityfield.Type(values.Type)).
		SetName(values.Name)
	switch values.Type {
	case fieldTypeText:
		create.SetTextValue(values.TextValue)
	case fieldTypeNumber:
		create.SetNumberValue(values.NumberValue)
	case fieldTypeBoolean:
		create.SetBooleanValue(values.BooleanValue)
	case fieldTypeTime:
		if values.TimeValue == nil {
			return errors.New("time field value is missing")
		}
		parsed, err := time.Parse(time.RFC3339Nano, *values.TimeValue)
		if err != nil {
			return err
		}
		create.SetTimeValue(parsed.UTC())
	default:
		return errors.New("unsupported custom field type")
	}
	_, err := create.Save(ctx)
	return err
}
