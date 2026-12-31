package repo

import (
	"context"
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
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

const (
	entityFieldNameMaxLen = 255
	entityFieldTextMaxLen = 500
	fieldTypeText         = "text"
	fieldTypeNumber       = "number"
	fieldTypeBoolean      = "boolean"
	fieldTypeTime         = "time"
)

func fieldError(field, message string) error {
	return validate.NewFieldErrors(validate.NewFieldError(field, message))
}

func checkNonNegativeFinite(field string, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fieldError(field, "must be a finite number")
	}
	if value < 0 {
		return fieldError(field, "must not be negative")
	}
	return nil
}

func parseEntityPatchAssetID(raw string) (AssetID, error) {
	if raw == "" {
		return AssetID(0), nil
	}
	aid, ok := ParseAssetID(raw)
	if !ok || aid < 0 {
		return 0, fieldError("assetId", "must be a valid non-negative asset ID")
	}
	return aid, nil
}

func fieldValueKind(op EntityFieldSet) (string, bool) {
	kind := ""
	count := 0
	if op.TextValue != nil {
		kind = fieldTypeText
		count++
	}
	if op.NumberValue != nil {
		kind = fieldTypeNumber
		count++
	}
	if op.BooleanValue != nil {
		kind = fieldTypeBoolean
		count++
	}
	if op.TimeValue != nil {
		kind = fieldTypeTime
		count++
	}
	return kind, count == 1
}

func validateEntityFieldOps(ops *EntityFieldPatchOps) error {
	if ops == nil {
		return nil
	}
	var errs validate.FieldErrors
	add := func(message string) {
		errs = append(errs, validate.NewFieldError("fields", message))
	}
	seen := make(map[string]struct{})
	mark := func(key, message string) {
		if _, exists := seen[key]; exists {
			add(message)
			return
		}
		seen[key] = struct{}{}
	}
	for _, op := range ops.Set {
		if (op.ID == nil) == (op.Name == nil) {
			add("each field set operation must address exactly one of id or name")
			continue
		}
		key := ""
		if op.ID != nil {
			if *op.ID == uuid.Nil {
				add("field id must not be empty")
				continue
			}
			key = "id:" + op.ID.String()
		} else {
			name := *op.Name
			if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > entityFieldNameMaxLen {
				add("field name must be non-empty and at most 255 characters")
				continue
			}
			key = "name:" + name
		}
		mark(key, "conflicting custom field operations target the same field")
		if op.Type != "" && op.Type != fieldTypeText && op.Type != fieldTypeNumber && op.Type != fieldTypeBoolean && op.Type != fieldTypeTime {
			add("field type must be one of text, number, boolean, time")
		}
		kind, single := fieldValueKind(op)
		if !single {
			add("each field set operation must supply exactly one value for its type")
			continue
		}
		if op.Type != "" && op.Type != kind {
			add("field type does not match the supplied value")
		}
		if op.TextValue != nil && utf8.RuneCountInString(*op.TextValue) > entityFieldTextMaxLen {
			add("field textValue must be at most 500 characters")
		}
		if op.TimeValue != nil && op.TimeValue.IsZero() {
			add("field timeValue must be a non-zero timestamp")
		}
	}
	for _, op := range ops.Remove {
		if (op.ID == nil) == (op.Name == nil) {
			add("each field remove operation must address exactly one of id or name")
			continue
		}
		key := ""
		if op.ID != nil {
			if *op.ID == uuid.Nil {
				add("field id must not be empty")
				continue
			}
			key = "id:" + op.ID.String()
		} else {
			name := *op.Name
			if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > entityFieldNameMaxLen {
				add("field name must be non-empty and at most 255 characters")
				continue
			}
			key = "name:" + name
		}
		mark(key, "conflicting custom field operations target the same field")
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// ValidatePatch applies the card field rules to every supplied patch field.
// Omitted pointer fields are skipped; an explicitly supplied empty optional
// string or empty date clears the stored value. The method name avoids the web
// adapter's Validate() hook so request decoding does not run the same
// struct-tag pass twice; core callers use this as the single validation entry
// point before applying a patch.
func (p EntityPatch) ValidatePatch() error {
	var errs validate.FieldErrors
	checked := p
	checked.Fields = nil
	if err := validate.Check(checked); err != nil {
		var fieldErrs validate.FieldErrors
		if errors.As(err, &fieldErrs) {
			errs = append(errs, fieldErrs...)
		} else {
			return err
		}
	}
	if p.Quantity != nil {
		if err := validateQuantity("patch entity", *p.Quantity); err != nil {
			errs = append(errs, validate.NewFieldError(offlineFieldQuantity, err.Error()))
		}
	}
	for field, value := range map[string]*float64{
		"purchasePrice": p.PurchasePrice,
		"soldPrice":     p.SoldPrice,
	} {
		if value == nil {
			continue
		}
		if err := checkNonNegativeFinite(field, *value); err != nil {
			var fieldErrs validate.FieldErrors
			_ = errors.As(err, &fieldErrs)
			errs = append(errs, fieldErrs...)
		}
	}
	if p.AssetID != nil {
		if _, err := parseEntityPatchAssetID(*p.AssetID); err != nil {
			var fieldErrs validate.FieldErrors
			_ = errors.As(err, &fieldErrs)
			errs = append(errs, fieldErrs...)
		}
	}
	if p.ClearParent && p.ParentID != uuid.Nil {
		errs = append(errs, validate.NewFieldError("clearParent", "cannot be combined with parentId"))
	}
	if p.ClearParent && p.LocationID != uuid.Nil {
		errs = append(errs, validate.NewFieldError("clearParent", "cannot be combined with locationId"))
	}
	if p.ClearLocation && p.LocationID != uuid.Nil {
		errs = append(errs, validate.NewFieldError("clearLocation", "cannot be combined with locationId"))
	}
	if err := validateEntityFieldOps(p.Fields); err != nil {
		var fieldErrs validate.FieldErrors
		_ = errors.As(err, &fieldErrs)
		errs = append(errs, fieldErrs...)
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func (p EntityBatchPatch) asEntityPatch() EntityPatch {
	return EntityPatch{
		Name:             p.Name,
		Description:      p.Description,
		Notes:            p.Notes,
		Manufacturer:     p.Manufacturer,
		ModelNumber:      p.ModelNumber,
		SerialNumber:     p.SerialNumber,
		Archived:         p.Archived,
		Insured:          p.Insured,
		LifetimeWarranty: p.LifetimeWarranty,
		WarrantyExpires:  p.WarrantyExpires,
		WarrantyDetails:  p.WarrantyDetails,
		PurchaseDate:     p.PurchaseDate,
		PurchaseFrom:     p.PurchaseFrom,
		PurchasePrice:    p.PurchasePrice,
		SoldDate:         p.SoldDate,
		SoldTo:           p.SoldTo,
		SoldPrice:        p.SoldPrice,
		SoldNotes:        p.SoldNotes,
		AssetID:          p.AssetID,
		Quantity:         p.Quantity,
		ParentID:         p.ParentID,
		LocationID:       p.LocationID,
		EntityTypeID:     p.EntityTypeID,
		ClearParent:      p.ClearParent,
		ClearLocation:    p.ClearLocation,
		Fields:           p.Fields,
	}
}

// IsEmpty reports whether a batch patch contains no supplied change.
//
//nolint:gocyclo // flat field presence check mirroring the card schema
func (p EntityBatchPatch) IsEmpty() bool {
	if p.Tags != nil && (len(p.Tags.Add) > 0 || len(p.Tags.Remove) > 0) {
		return false
	}
	if p.Fields != nil && (len(p.Fields.Set) > 0 || len(p.Fields.Remove) > 0) {
		return false
	}
	ep := p.asEntityPatch()
	return ep.Name == nil && ep.Description == nil && ep.Notes == nil &&
		ep.Manufacturer == nil && ep.ModelNumber == nil && ep.SerialNumber == nil &&
		ep.Archived == nil && ep.Insured == nil && ep.LifetimeWarranty == nil &&
		ep.WarrantyExpires == nil && ep.WarrantyDetails == nil &&
		ep.PurchaseDate == nil && ep.PurchaseFrom == nil && ep.PurchasePrice == nil &&
		ep.SoldDate == nil && ep.SoldTo == nil && ep.SoldPrice == nil && ep.SoldNotes == nil &&
		ep.AssetID == nil && ep.Quantity == nil && ep.ImportRef == nil &&
		ep.ParentID == uuid.Nil && ep.LocationID == uuid.Nil && ep.EntityTypeID == uuid.Nil &&
		!ep.ClearParent && !ep.ClearLocation
}

// ValidatePatch applies the shared card rules to a batch patch.
func (p EntityBatchPatch) ValidatePatch() error {
	if err := p.asEntityPatch().ValidatePatch(); err != nil {
		return err
	}
	if p.Tags != nil {
		add := make(map[uuid.UUID]struct{}, len(p.Tags.Add))
		for _, id := range p.Tags.Add {
			if id == uuid.Nil {
				return fieldError("tags", "tag ids must not be empty")
			}
			add[id] = struct{}{}
		}
		for _, id := range p.Tags.Remove {
			if id == uuid.Nil {
				return fieldError("tags", "tag ids must not be empty")
			}
			if _, conflict := add[id]; conflict {
				return fieldError("tags", "a tag cannot be both added and removed")
			}
		}
	}
	return nil
}

type entityTagPatch struct {
	replace    []uuid.UUID
	replaceSet bool
	add        []uuid.UUID
	remove     []uuid.UUID
}

type entityTagDiff struct {
	add     []uuid.UUID
	remove  []uuid.UUID
	changed bool
}

func planTagDiff(current []*ent.Tag, patch entityTagPatch) entityTagDiff {
	currentSet := newIDSet(current)
	var diff entityTagDiff
	if patch.replaceSet {
		want := newIDSetFromIDs(patch.replace)
		for id := range want {
			if !currentSet.Contains(id) {
				diff.add = append(diff.add, id)
			}
		}
		for _, id := range currentSet.Slice() {
			if !want[id] {
				diff.remove = append(diff.remove, id)
			}
		}
		diff.changed = len(diff.add) > 0 || len(diff.remove) > 0
		return diff
	}
	working := newIDSet(current)
	for _, id := range patch.add {
		if working.Contains(id) {
			continue
		}
		working.Insert(id)
		diff.add = append(diff.add, id)
	}
	for _, id := range patch.remove {
		if !working.Contains(id) {
			continue
		}
		working.Remove(id)
		diff.remove = append(diff.remove, id)
	}
	diff.changed = len(diff.add) > 0 || len(diff.remove) > 0
	return diff
}

func newIDSetFromIDs(ids []uuid.UUID) map[uuid.UUID]bool {
	out := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}

type entityFieldValue struct {
	text    string
	number  int
	boolean bool
	time    time.Time
}

type entityFieldWrite struct {
	id     uuid.UUID
	create bool
	name   string
	typ    string
	value  entityFieldValue
}

type entityPatchPlan struct {
	entityID        uuid.UUID
	patch           EntityPatch
	parsedAssetID   *AssetID
	currentParent   uuid.UUID
	currentOverride uuid.UUID
	finalParent     uuid.UUID
	finalOverride   uuid.UUID
	relationChanged bool
	currentTypeID   uuid.UUID
	finalTypeID     uuid.UUID
	typeChanged     bool
	tagDiff         entityTagDiff
	fieldWrites     []entityFieldWrite
	fieldDeletes    []uuid.UUID
	scalarChanged   bool
	changed         bool
	convertsToItem  bool
	rowUpdateNeeded bool
	relationTouched bool
	scalarSupplied  bool
	before          entityHistorySnapshot
}

type entityPatchContext struct {
	tx                  *ent.Tx
	gid                 uuid.UUID
	patch               EntityPatch
	parentTarget        *ent.Entity
	parentTargetIsLoc   bool
	locationTarget      *ent.Entity
	locationTargetValid bool
	typeTarget          *ent.EntityType
	parsedAssetID       *AssetID
	relationTouched     bool
	scalarSupplied      bool
}

func scalarSupplied(p EntityPatch) bool {
	return p.Name != nil || p.Description != nil || p.Notes != nil || p.Manufacturer != nil ||
		p.ModelNumber != nil || p.SerialNumber != nil || p.Archived != nil || p.Insured != nil ||
		p.LifetimeWarranty != nil || p.WarrantyExpires != nil || p.WarrantyDetails != nil ||
		p.PurchaseDate != nil || p.PurchaseFrom != nil || p.PurchasePrice != nil ||
		p.SoldDate != nil || p.SoldTo != nil || p.SoldPrice != nil || p.SoldNotes != nil ||
		p.AssetID != nil || p.Quantity != nil || p.ImportRef != nil
}

func newEntityPatchContext(ctx context.Context, tx *ent.Tx, gid uuid.UUID, patch EntityPatch) (*entityPatchContext, error) {
	pc := &entityPatchContext{
		tx:              tx,
		gid:             gid,
		patch:           patch,
		relationTouched: patch.ParentID != uuid.Nil || patch.LocationID != uuid.Nil || patch.ClearParent || patch.ClearLocation,
		scalarSupplied:  scalarSupplied(patch),
	}
	if patch.ParentID != uuid.Nil {
		parent, err := tx.Entity.Query().
			Where(entity.ID(patch.ParentID), entity.HasGroupWith(group.ID(gid))).
			WithEntityType().
			Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, &ent.NotFoundError{}
			}
			return nil, err
		}
		pc.parentTarget = parent
		pc.parentTargetIsLoc = parent.Edges.EntityType != nil && parent.Edges.EntityType.IsLocation
	}
	if patch.LocationID != uuid.Nil {
		location, err := tx.Entity.Query().
			Where(entity.ID(patch.LocationID), entity.HasGroupWith(group.ID(gid))).
			WithEntityType().
			Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, &ent.NotFoundError{}
			}
			return nil, err
		}
		if location.Edges.EntityType == nil || !location.Edges.EntityType.IsLocation {
			return nil, fieldError(locationField, "location must reference an existing location in this group")
		}
		pc.locationTarget = location
		pc.locationTargetValid = true
	}
	if patch.EntityTypeID != uuid.Nil {
		et, err := tx.EntityType.Query().
			Where(entitytype.ID(patch.EntityTypeID), entitytype.HasGroupWith(group.ID(gid))).
			Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, &ent.NotFoundError{}
			}
			return nil, err
		}
		pc.typeTarget = et
	}
	if patch.AssetID != nil {
		aid, err := parseEntityPatchAssetID(*patch.AssetID)
		if err != nil {
			return nil, err
		}
		pc.parsedAssetID = &aid
	}
	return pc, nil
}

func resolvePatchPlacement(ctx context.Context, pc *entityPatchContext, entityID, currentParent, currentOverride uuid.UUID) (uuid.UUID, uuid.UUID, error) {
	patch := pc.patch
	if patch.ClearParent {
		return uuid.Nil, uuid.Nil, nil
	}
	parent := currentParent
	if patch.ParentID != uuid.Nil {
		parent = patch.ParentID
	}
	if patch.LocationID != uuid.Nil {
		return resolveLocationOverride(ctx, pc.tx.Entity, pc.gid, entityID, parent, patch.LocationID)
	}
	if patch.ClearLocation {
		return parent, uuid.Nil, nil
	}
	if patch.ParentID != uuid.Nil {
		if pc.parentTargetIsLoc {
			return parent, uuid.Nil, nil
		}
		return parent, currentOverride, nil
	}
	return currentParent, currentOverride, nil
}

func samePatchDate(current time.Time, next types.Date) bool {
	return types.DateFromDBTime(current).String() == types.DateFromDBTime(next.Time()).String()
}

//nolint:gocyclo // flat equality checks for every editable scalar card field
func scalarPatchChanged(e *ent.Entity, patch EntityPatch, parsedAssetID *AssetID) bool {
	if patch.Name != nil && e.Name != *patch.Name {
		return true
	}
	if patch.Description != nil && e.Description != *patch.Description {
		return true
	}
	if patch.Notes != nil && e.Notes != *patch.Notes {
		return true
	}
	if patch.Manufacturer != nil && e.Manufacturer != *patch.Manufacturer {
		return true
	}
	if patch.ModelNumber != nil && e.ModelNumber != *patch.ModelNumber {
		return true
	}
	if patch.SerialNumber != nil && e.SerialNumber != *patch.SerialNumber {
		return true
	}
	if patch.Archived != nil && e.Archived != *patch.Archived {
		return true
	}
	if patch.Insured != nil && e.Insured != *patch.Insured {
		return true
	}
	if patch.LifetimeWarranty != nil && e.LifetimeWarranty != *patch.LifetimeWarranty {
		return true
	}
	if patch.WarrantyExpires != nil && !samePatchDate(e.WarrantyExpires, *patch.WarrantyExpires) {
		return true
	}
	if patch.WarrantyDetails != nil && e.WarrantyDetails != *patch.WarrantyDetails {
		return true
	}
	if patch.PurchaseDate != nil && !samePatchDate(e.PurchaseDate, *patch.PurchaseDate) {
		return true
	}
	if patch.PurchaseFrom != nil && e.PurchaseFrom != *patch.PurchaseFrom {
		return true
	}
	if patch.PurchasePrice != nil && e.PurchasePrice != *patch.PurchasePrice {
		return true
	}
	if patch.SoldDate != nil && !samePatchDate(e.SoldDate, *patch.SoldDate) {
		return true
	}
	if patch.SoldTo != nil && e.SoldTo != *patch.SoldTo {
		return true
	}
	if patch.SoldPrice != nil && e.SoldPrice != *patch.SoldPrice {
		return true
	}
	if patch.SoldNotes != nil && e.SoldNotes != *patch.SoldNotes {
		return true
	}
	if parsedAssetID != nil && e.AssetID != int64(*parsedAssetID) {
		return true
	}
	if patch.Quantity != nil && e.Quantity != *patch.Quantity {
		return true
	}
	if patch.ImportRef != nil && e.ImportRef != *patch.ImportRef {
		return true
	}
	return false
}

type resolvedField struct {
	existing *ent.EntityField
	name     string
	fieldID  uuid.UUID
}

//nolint:gocyclo // addressed field resolution, type checks and diff planning stay together
func planCustomFields(e *ent.Entity, ops *EntityFieldPatchOps) ([]entityFieldWrite, []uuid.UUID, bool, error) {
	if ops == nil || (len(ops.Set) == 0 && len(ops.Remove) == 0) {
		return nil, nil, false, nil
	}
	fields := e.Edges.Fields
	byID := make(map[uuid.UUID]*ent.EntityField, len(fields))
	byName := make(map[string][]*ent.EntityField)
	for _, f := range fields {
		byID[f.ID] = f
		byName[f.Name] = append(byName[f.Name], f)
	}
	targeted := make(map[string]struct{})
	markTarget := func(key string) error {
		if _, exists := targeted[key]; exists {
			return fieldError("fields", "conflicting custom field operations target the same field")
		}
		targeted[key] = struct{}{}
		return nil
	}
	resolve := func(id *uuid.UUID, name *string) (resolvedField, error) {
		if id != nil {
			f, ok := byID[*id]
			if !ok {
				return resolvedField{}, fieldError("fields", "custom field not found")
			}
			if err := markTarget("id:" + f.ID.String()); err != nil {
				return resolvedField{}, err
			}
			if err := markTarget("name:" + f.Name); err != nil {
				return resolvedField{}, err
			}
			return resolvedField{existing: f, name: f.Name, fieldID: f.ID}, nil
		}
		matches := byName[*name]
		switch len(matches) {
		case 0:
			if err := markTarget("name:" + *name); err != nil {
				return resolvedField{}, err
			}
			return resolvedField{name: *name}, nil
		case 1:
			f := matches[0]
			if err := markTarget("id:" + f.ID.String()); err != nil {
				return resolvedField{}, err
			}
			if err := markTarget("name:" + f.Name); err != nil {
				return resolvedField{}, err
			}
			return resolvedField{existing: f, name: f.Name, fieldID: f.ID}, nil
		default:
			return resolvedField{}, fieldError("fields", "custom field name is ambiguous")
		}
	}

	var writes []entityFieldWrite
	var deletes []uuid.UUID
	changed := false
	for _, op := range ops.Set {
		resolved, err := resolve(op.ID, op.Name)
		if err != nil {
			return nil, nil, false, err
		}
		kind, _ := fieldValueKind(op)
		typ := kind
		if op.Type != "" {
			typ = op.Type
		}
		if typ == "" {
			typ = kind
		}
		if resolved.existing != nil {
			existingType := resolved.existing.Type.String()
			if typ != existingType || kind != existingType {
				return nil, nil, false, fieldError("fields", "field type does not match the existing custom field")
			}
		} else if typ != kind {
			return nil, nil, false, fieldError("fields", "field type does not match the supplied value")
		}
		value := entityFieldValue{}
		switch kind {
		case fieldTypeText:
			value.text = *op.TextValue
		case fieldTypeNumber:
			value.number = *op.NumberValue
		case fieldTypeBoolean:
			value.boolean = *op.BooleanValue
		case fieldTypeTime:
			value.time = *op.TimeValue
		}
		if resolved.existing == nil {
			changed = true
			writes = append(writes, entityFieldWrite{
				create: true,
				name:   resolved.name,
				typ:    typ,
				value:  value,
			})
			continue
		}
		existing := resolved.existing
		same := false
		switch kind {
		case fieldTypeText:
			same = existing.TextValue == value.text
		case fieldTypeNumber:
			same = existing.NumberValue == value.number
		case fieldTypeBoolean:
			same = existing.BooleanValue == value.boolean
		case fieldTypeTime:
			same = existing.TimeValue.Equal(value.time)
		}
		if same {
			continue
		}
		changed = true
		writes = append(writes, entityFieldWrite{
			id:     resolved.fieldID,
			create: false,
			name:   resolved.name,
			typ:    typ,
			value:  value,
		})
	}
	for _, op := range ops.Remove {
		resolved, err := resolve(op.ID, op.Name)
		if err != nil {
			return nil, nil, false, err
		}
		if resolved.existing == nil {
			continue
		}
		changed = true
		deletes = append(deletes, resolved.existing.ID)
	}
	return writes, deletes, changed, nil
}

func planEntityPatch(ctx context.Context, pc *entityPatchContext, e *ent.Entity, tagPatch entityTagPatch) (entityPatchPlan, error) {
	plan := entityPatchPlan{
		entityID:        e.ID,
		patch:           pc.patch,
		parsedAssetID:   pc.parsedAssetID,
		relationTouched: pc.relationTouched,
		scalarSupplied:  pc.scalarSupplied,
	}
	if e.Edges.Parent != nil {
		plan.currentParent = e.Edges.Parent.ID
	}
	if e.Edges.Location != nil {
		plan.currentOverride = e.Edges.Location.ID
	}
	if e.Edges.EntityType != nil {
		plan.currentTypeID = e.Edges.EntityType.ID
	}
	finalParent, finalOverride, err := resolvePatchPlacement(ctx, pc, e.ID, plan.currentParent, plan.currentOverride)
	if err != nil {
		return entityPatchPlan{}, err
	}
	plan.finalParent = finalParent
	plan.finalOverride = finalOverride
	if pc.relationTouched {
		plan.relationChanged = finalParent != plan.currentParent || finalOverride != plan.currentOverride
	}
	plan.finalTypeID = plan.currentTypeID
	if pc.patch.EntityTypeID != uuid.Nil {
		plan.finalTypeID = pc.patch.EntityTypeID
		plan.typeChanged = plan.finalTypeID != plan.currentTypeID
		if plan.typeChanged && e.Edges.EntityType != nil && pc.typeTarget != nil {
			plan.convertsToItem = e.Edges.EntityType.IsLocation && !pc.typeTarget.IsLocation
		}
	}
	plan.tagDiff = planTagDiff(e.Edges.Tag, tagPatch)
	plan.scalarChanged = scalarPatchChanged(e, pc.patch, pc.parsedAssetID)
	writes, deletes, fieldsChanged, err := planCustomFields(e, pc.patch.Fields)
	if err != nil {
		return entityPatchPlan{}, err
	}
	plan.fieldWrites = writes
	plan.fieldDeletes = deletes
	plan.changed = plan.scalarChanged || plan.relationChanged || plan.typeChanged || plan.tagDiff.changed || fieldsChanged
	plan.rowUpdateNeeded = pc.scalarSupplied || (pc.relationTouched && plan.relationChanged) || (plan.typeChanged)
	return plan, nil
}

func clearOrSetDate(q *ent.EntityUpdate, value *types.Date, setter func(time.Time) *ent.EntityUpdate, clearer func() *ent.EntityUpdate) {
	if value == nil {
		return
	}
	if value.Time().IsZero() {
		clearer()
		return
	}
	setter(value.Time())
}

func applyEntityPatchScalarFields(q *ent.EntityUpdate, data EntityPatch, parsedAssetID *AssetID) {
	if data.Name != nil {
		q.SetName(*data.Name)
	}
	if data.Description != nil {
		q.SetDescription(*data.Description)
	}
	if data.Notes != nil {
		q.SetNotes(*data.Notes)
	}
	if data.Manufacturer != nil {
		q.SetManufacturer(*data.Manufacturer)
	}
	if data.ModelNumber != nil {
		q.SetModelNumber(*data.ModelNumber)
	}
	if data.SerialNumber != nil {
		q.SetSerialNumber(*data.SerialNumber)
	}
	if data.Archived != nil {
		q.SetArchived(*data.Archived)
	}
	if data.Insured != nil {
		q.SetInsured(*data.Insured)
	}
	if data.LifetimeWarranty != nil {
		q.SetLifetimeWarranty(*data.LifetimeWarranty)
	}
	clearOrSetDate(q, data.WarrantyExpires, q.SetWarrantyExpires, q.ClearWarrantyExpires)
	if data.WarrantyDetails != nil {
		q.SetWarrantyDetails(*data.WarrantyDetails)
	}
	clearOrSetDate(q, data.PurchaseDate, q.SetPurchaseDate, q.ClearPurchaseDate)
	if data.PurchaseFrom != nil {
		q.SetPurchaseFrom(*data.PurchaseFrom)
	}
	if data.PurchasePrice != nil {
		q.SetPurchasePrice(*data.PurchasePrice)
	}
	clearOrSetDate(q, data.SoldDate, q.SetSoldDate, q.ClearSoldDate)
	if data.SoldTo != nil {
		q.SetSoldTo(*data.SoldTo)
	}
	if data.SoldPrice != nil {
		q.SetSoldPrice(*data.SoldPrice)
	}
	if data.SoldNotes != nil {
		q.SetSoldNotes(*data.SoldNotes)
	}
	if parsedAssetID != nil {
		q.SetAssetID(int64(*parsedAssetID))
	}
	if data.ImportRef != nil {
		q.SetImportRef(*data.ImportRef)
	}
	if data.Quantity != nil {
		q.SetQuantity(*data.Quantity)
	}
}

func (r *EntityRepository) applyEntityPatchPlan(ctx context.Context, tx *ent.Tx, gid uuid.UUID, plan entityPatchPlan) error {
	return r.applyEntityPatchPlanWithMeta(ctx, tx, gid, plan, nil)
}

func (r *EntityRepository) applyEntityPatchPlanWithMeta(
	ctx context.Context,
	tx *ent.Tx,
	gid uuid.UUID,
	plan entityPatchPlan,
	meta *entityHistoryMeta,
) error {
	if !plan.changed {
		return nil
	}
	var implicitBefore descendantPlacementCapture
	if plan.relationChanged || plan.typeChanged {
		captured, err := captureDescendantPlacements(ctx, tx, gid, plan.entityID)
		if err != nil {
			return err
		}
		implicitBefore = captured
	}
	if err := r.applyEntityPatchPlanChanges(ctx, tx, gid, plan); err != nil {
		return err
	}
	if meta == nil {
		meta = newEntityHistoryMeta()
	}
	causeEventID, err := r.recordEntityHistoryChange(
		ctx, tx, gid, plan.before, nil, plan.patch.AssetID != nil, meta,
	)
	if err != nil {
		return err
	}
	return r.recordImplicitDescendantMoves(
		ctx, tx, gid, plan.entityID, causeEventID, implicitBefore, meta,
	)
}

func (r *EntityRepository) applyEntityPatchPlanChanges(ctx context.Context, tx *ent.Tx, gid uuid.UUID, plan entityPatchPlan) error {
	if plan.rowUpdateNeeded {
		q := tx.Entity.Update().Where(entity.ID(plan.entityID), entity.HasGroupWith(group.ID(gid)))
		applyEntityPatchScalarFields(q, plan.patch, plan.parsedAssetID)
		if plan.relationTouched {
			if plan.finalParent == uuid.Nil {
				q.ClearParent()
			} else {
				q.SetParentID(plan.finalParent)
			}
			if plan.finalOverride == uuid.Nil {
				q.ClearLocation()
			} else {
				q.SetLocationID(plan.finalOverride)
			}
		}
		if plan.patch.EntityTypeID != uuid.Nil {
			q.SetEntityTypeID(plan.finalTypeID)
		}
		if err := q.Exec(ctx); err != nil {
			return err
		}
	}
	if plan.tagDiff.changed {
		if len(plan.tagDiff.add) > 0 {
			if err := tx.Entity.Update().
				Where(entity.ID(plan.entityID), entity.HasGroupWith(group.ID(gid))).
				AddTagIDs(plan.tagDiff.add...).
				Exec(ctx); err != nil {
				return err
			}
		}
		if len(plan.tagDiff.remove) > 0 {
			if err := tx.Entity.Update().
				Where(entity.ID(plan.entityID), entity.HasGroupWith(group.ID(gid))).
				RemoveTagIDs(plan.tagDiff.remove...).
				Exec(ctx); err != nil {
				return err
			}
		}
	}
	for _, write := range plan.fieldWrites {
		if write.create {
			create := tx.EntityField.Create().
				SetEntityID(plan.entityID).
				SetType(entityfield.Type(write.typ)).
				SetName(write.name)
			switch write.typ {
			case fieldTypeText:
				create.SetTextValue(write.value.text)
			case fieldTypeNumber:
				create.SetNumberValue(write.value.number)
			case fieldTypeBoolean:
				create.SetBooleanValue(write.value.boolean)
			case fieldTypeTime:
				create.SetTimeValue(write.value.time)
			}
			if _, err := create.Save(ctx); err != nil {
				return err
			}
			continue
		}
		update := tx.EntityField.Update().
			Where(
				entityfield.ID(write.id),
				entityfield.HasEntityWith(entity.ID(plan.entityID), entity.HasGroupWith(group.ID(gid))),
			)
		switch write.typ {
		case fieldTypeText:
			update.SetTextValue(write.value.text)
		case fieldTypeNumber:
			update.SetNumberValue(write.value.number)
		case fieldTypeBoolean:
			update.SetBooleanValue(write.value.boolean)
		case fieldTypeTime:
			update.SetTimeValue(write.value.time)
		}
		if _, err := update.Save(ctx); err != nil {
			return err
		}
	}
	if len(plan.fieldDeletes) > 0 {
		if _, err := tx.EntityField.Delete().
			Where(
				entityfield.IDIn(plan.fieldDeletes...),
				entityfield.HasEntityWith(entity.ID(plan.entityID), entity.HasGroupWith(group.ID(gid))),
			).
			Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// lockEntityGraph serializes relation/placement changes for one collection in
// PostgreSQL and SQLite without changing any collection data. Cycle checks that
// follow see one committed parent graph even when two moves race.
func lockEntityGraph(ctx context.Context, tx *ent.Tx, gid uuid.UUID) error {
	_, err := tx.ExecContext(ctx, `UPDATE groups SET name = name WHERE id = $1`, gid)
	return err
}

func ensureNoParentCycle(ctx context.Context, tx *ent.Tx, gid, entityID, newParent uuid.UUID, overrides map[uuid.UUID]uuid.UUID) error {
	if newParent == uuid.Nil {
		return nil
	}
	cur := newParent
	for depth := 0; depth <= maxAncestorDepth; depth++ {
		if cur == entityID {
			return fieldError(offlineFieldParentID, "parent change would create a cycle")
		}
		if parent, ok := overrides[cur]; ok {
			if parent == uuid.Nil {
				return nil
			}
			cur = parent
			continue
		}
		parent, err := tx.Entity.Query().
			Where(entity.ID(cur), entity.HasGroupWith(group.ID(gid))).
			QueryParent().
			OnlyID(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil
			}
			return err
		}
		if parent == uuid.Nil {
			return nil
		}
		cur = parent
	}
	return fieldError(offlineFieldParentID, "parent change would create a cycle")
}

func ensureCommercialItemGrowthCount(ctx context.Context, tx *ent.Tx, gid uuid.UUID, additional int) error {
	if additional <= 0 {
		return nil
	}
	owner, err := lockedHostedOwner(ctx, tx, gid)
	if err != nil || owner == nil {
		return err
	}
	snapshot, err := freshOwnedSnapshot(ctx, tx, owner)
	if err != nil {
		return err
	}
	used, err := commercialItemCount(ctx, tx, owner.ID)
	if err != nil {
		return err
	}
	if used+int64(additional) > snapshot.ItemsLimit {
		return &CommercialLimitError{Resource: CommercialLimitItems}
	}
	return nil
}

func loadCardEntitiesForUpdate(ctx context.Context, tx *ent.Tx, gid uuid.UUID, ids []uuid.UUID) ([]*ent.Entity, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	entities, err := tx.Entity.Query().
		Where(entity.IDIn(ids...), entity.HasGroupWith(group.ID(gid))).
		WithTag().
		WithFields().
		WithParent(func(eq *ent.EntityQuery) {
			eq.WithEntityType()
		}).
		WithLocation(func(eq *ent.EntityQuery) {
			eq.WithEntityType()
		}).
		WithEntityType().
		All(ctx)
	if err != nil {
		return nil, err
	}
	if len(entities) != len(ids) {
		return nil, &ent.NotFoundError{}
	}
	return entities, nil
}

func (r *EntityRepository) prepareBatchPlans(ctx context.Context, tx *ent.Tx, gid uuid.UUID, ids []uuid.UUID, patch EntityBatchPatch) ([]entityPatchPlan, entityBatchCounts, error) {
	if err := patch.ValidatePatch(); err != nil {
		return nil, entityBatchCounts{}, err
	}
	ep := patch.asEntityPatch()
	pc, err := newEntityPatchContext(ctx, tx, gid, ep)
	if err != nil {
		return nil, entityBatchCounts{}, err
	}
	tagPatch := entityTagPatch{}
	if patch.Tags != nil {
		allTags := make([]uuid.UUID, 0, len(patch.Tags.Add)+len(patch.Tags.Remove))
		allTags = append(allTags, patch.Tags.Add...)
		allTags = append(allTags, patch.Tags.Remove...)
		if err := assertTagsInGroup(ctx, tx.Tag, gid, allTags); err != nil {
			return nil, entityBatchCounts{}, err
		}
		tagPatch.add = patch.Tags.Add
		tagPatch.remove = patch.Tags.Remove
	}
	if pc.parsedAssetID != nil && *pc.parsedAssetID > 0 && len(ids) > 1 {
		return nil, entityBatchCounts{}, fieldError("assetId", "the same assetId cannot be assigned to more than one entity in a batch")
	}
	entities, err := loadCardEntitiesForUpdate(ctx, tx, gid, ids)
	if err != nil {
		return nil, entityBatchCounts{}, err
	}
	plans := make([]entityPatchPlan, 0, len(entities))
	counts := entityBatchCounts{matched: len(entities)}
	overrides := make(map[uuid.UUID]uuid.UUID, len(entities))
	conversions := 0
	for _, e := range entities {
		plan, err := planEntityPatch(ctx, pc, e, tagPatch)
		if err != nil {
			return nil, entityBatchCounts{}, err
		}
		plans = append(plans, plan)
		overrides[plan.entityID] = plan.finalParent
		if plan.convertsToItem {
			conversions++
		}
		if plan.changed {
			counts.changed++
		} else {
			counts.unchanged++
		}
	}
	if pc.relationTouched {
		for _, plan := range plans {
			if plan.finalParent == uuid.Nil {
				continue
			}
			if err := ensureNoParentCycle(ctx, tx, gid, plan.entityID, plan.finalParent, overrides); err != nil {
				return nil, entityBatchCounts{}, err
			}
		}
	}
	if conversions > 0 {
		if err := ensureCommercialItemGrowthCount(ctx, tx, gid, conversions); err != nil {
			return nil, entityBatchCounts{}, err
		}
	}
	return plans, counts, nil
}

func (r *EntityRepository) applyBatchPlans(ctx context.Context, tx *ent.Tx, gid uuid.UUID, plans []entityPatchPlan) error {
	meta := newEntityHistoryMeta()
	for i := range plans {
		plan := plans[i]
		if !plan.changed {
			continue
		}
		before, err := loadEntityHistorySnapshot(ctx, tx, gid, plan.entityID)
		if err != nil {
			return err
		}
		plan.before = before
		if err := r.applyEntityPatchPlanWithMeta(ctx, tx, gid, plan, meta); err != nil {
			return err
		}
	}
	return nil
}

func buildSinglePatchPlan(ctx context.Context, tx *ent.Tx, gid, id uuid.UUID, data EntityPatch) (entityPatchPlan, error) {
	pc, err := newEntityPatchContext(ctx, tx, gid, data)
	if err != nil {
		return entityPatchPlan{}, err
	}
	if data.TagIDs != nil {
		if err := assertTagsInGroup(ctx, tx.Tag, gid, data.TagIDs); err != nil {
			return entityPatchPlan{}, err
		}
	}
	entities, err := loadCardEntitiesForUpdate(ctx, tx, gid, []uuid.UUID{id})
	if err != nil {
		return entityPatchPlan{}, err
	}
	e := entities[0]
	tagPatch := entityTagPatch{}
	if data.TagIDs != nil {
		tagPatch.replace = data.TagIDs
		tagPatch.replaceSet = true
	}
	plan, err := planEntityPatch(ctx, pc, e, tagPatch)
	if err != nil {
		return entityPatchPlan{}, err
	}
	before, err := entityHistorySnapshotFromEntity(ctx, tx, e)
	if err != nil {
		return entityPatchPlan{}, err
	}
	plan.before = before
	if pc.relationTouched {
		overrides := map[uuid.UUID]uuid.UUID{plan.entityID: plan.finalParent}
		if err := ensureNoParentCycle(ctx, tx, gid, plan.entityID, plan.finalParent, overrides); err != nil {
			return entityPatchPlan{}, err
		}
	}
	if plan.convertsToItem {
		if err := ensureCommercialItemGrowthCount(ctx, tx, gid, 1); err != nil {
			return entityPatchPlan{}, err
		}
	}
	return plan, nil
}
