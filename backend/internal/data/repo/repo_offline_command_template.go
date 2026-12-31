package repo

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityfield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/templatefield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

const (
	offlineTemplateRecordType  = "template"
	offlineTemplateFieldRecord = "templateField"
)

type offlineTemplateFieldInput struct {
	ID           uuid.UUID `json:"id"`
	Type         string    `json:"type"`
	Name         string    `json:"name"`
	TextValue    string    `json:"textValue"`
	NumberValue  int       `json:"numberValue"`
	BooleanValue bool      `json:"booleanValue"`
	TimeValue    *string   `json:"timeValue"`
}

type offlineTemplateContent struct {
	TemplateID              uuid.UUID                   `json:"templateId"`
	Name                    string                      `json:"name"`
	Description             string                      `json:"description"`
	Notes                   string                      `json:"notes"`
	DefaultQuantity         *float64                    `json:"defaultQuantity"`
	DefaultInsured          bool                        `json:"defaultInsured"`
	DefaultName             string                      `json:"defaultName"`
	DefaultDescription      string                      `json:"defaultDescription"`
	DefaultManufacturer     string                      `json:"defaultManufacturer"`
	DefaultModelNumber      string                      `json:"defaultModelNumber"`
	DefaultLifetimeWarranty bool                        `json:"defaultLifetimeWarranty"`
	DefaultWarrantyDetails  string                      `json:"defaultWarrantyDetails"`
	DefaultLocationID       *uuid.UUID                  `json:"defaultLocationId"`
	DefaultTagIDs           []uuid.UUID                 `json:"defaultTagIds"`
	IncludeWarrantyFields   bool                        `json:"includeWarrantyFields"`
	IncludePurchaseFields   bool                        `json:"includePurchaseFields"`
	IncludeSoldFields       bool                        `json:"includeSoldFields"`
	Fields                  []offlineTemplateFieldInput `json:"fields"`
}

type offlineTemplateUpdatePayload struct {
	offlineTemplateContent
	ExpectedVersion string `json:"expectedVersion"`
}

type offlineTemplateDeletePayload struct {
	TemplateID      uuid.UUID `json:"templateId"`
	ExpectedVersion string    `json:"expectedVersion"`
}

type offlineOptionalUUID struct {
	Set   bool
	Value *uuid.UUID
}

func (o *offlineOptionalUUID) UnmarshalJSON(raw []byte) error {
	o.Set = true
	if string(raw) == "null" {
		o.Value = nil
		return nil
	}
	var id uuid.UUID
	if err := json.Unmarshal(raw, &id); err != nil {
		return err
	}
	o.Value = &id
	return nil
}

type offlineOptionalUUIDList struct {
	Set   bool
	Value []uuid.UUID
}

func (o *offlineOptionalUUIDList) UnmarshalJSON(raw []byte) error {
	o.Set = true
	if string(raw) == "null" {
		o.Value = nil
		return nil
	}
	var ids []uuid.UUID
	if err := json.Unmarshal(raw, &ids); err != nil {
		return err
	}
	o.Value = ids
	return nil
}

type offlineTemplateCreateValues struct {
	Name             *string                 `json:"name"`
	Description      *string                 `json:"description"`
	Notes            *string                 `json:"notes"`
	Quantity         *float64                `json:"quantity"`
	Insured          *bool                   `json:"insured"`
	Archived         *bool                   `json:"archived"`
	ParentID         offlineOptionalUUID     `json:"parentId"`
	LocationID       offlineOptionalUUID     `json:"locationId"`
	EntityTypeID     offlineOptionalUUID     `json:"entityTypeId"`
	TagIDs           offlineOptionalUUIDList `json:"tagIds"`
	Manufacturer     *string                 `json:"manufacturer"`
	ModelNumber      *string                 `json:"modelNumber"`
	SerialNumber     *string                 `json:"serialNumber"`
	LifetimeWarranty *bool                   `json:"lifetimeWarranty"`
	WarrantyDetails  *string                 `json:"warrantyDetails"`
	PurchaseDate     *string                 `json:"purchaseDate"`
	PurchaseFrom     *string                 `json:"purchaseFrom"`
	PurchasePrice    *float64                `json:"purchasePrice"`
	SoldDate         *string                 `json:"soldDate"`
	SoldTo           *string                 `json:"soldTo"`
	SoldPrice        *float64                `json:"soldPrice"`
	SoldNotes        *string                 `json:"soldNotes"`
	WarrantyExpires  *string                 `json:"warrantyExpires"`
}

type offlineEntityCreateFromTemplatePayload struct {
	EntityID        uuid.UUID                   `json:"entityId"`
	TemplateID      uuid.UUID                   `json:"templateId"`
	TemplateVersion string                      `json:"templateVersion"`
	TemplateBasis   OfflineSnapshotTemplate     `json:"templateBasis"`
	Values          offlineTemplateCreateValues `json:"values"`
}

type offlineTemplateFieldValue struct {
	ID           uuid.UUID
	Type         string
	Name         string
	TextValue    string
	NumberValue  int
	BooleanValue bool
	TimeValue    time.Time
	Snapshot     OfflineSnapshotField
}

func offlineTemplateFieldSnapshot(
	id uuid.UUID,
	typeName, name, textValue string,
	numberValue int,
	booleanValue bool,
	timeValue *string,
) (OfflineSnapshotField, time.Time, error) {
	snapshot := OfflineSnapshotField{
		ID:           id,
		Type:         typeName,
		Name:         name,
		TextValue:    textValue,
		NumberValue:  numberValue,
		BooleanValue: booleanValue,
	}
	if typeName == fieldTypeTime {
		if timeValue != nil && strings.TrimSpace(*timeValue) != "" {
			parsed, err := time.Parse(time.RFC3339Nano, *timeValue)
			if err != nil {
				return OfflineSnapshotField{}, time.Time{}, errors.New("timeValue must be an RFC 3339 timestamp")
			}
			if !parsed.IsZero() {
				formatted := parsed.UTC().Format(time.RFC3339Nano)
				snapshot.TimeValue = &formatted
				return snapshot, parsed.UTC(), nil
			}
		}
		return snapshot, time.Time{}, nil
	}
	return snapshot, time.Time{}, nil
}

func parseOfflineTemplateFields(fields []offlineTemplateFieldInput) ([]offlineTemplateFieldValue, error) {
	out := make([]offlineTemplateFieldValue, 0, len(fields))
	seen := map[uuid.UUID]bool{}
	for _, field := range fields {
		if field.ID == uuid.Nil {
			return nil, errors.New("template field requires a client-generated id")
		}
		if seen[field.ID] {
			return nil, errors.New("duplicate template field id")
		}
		seen[field.ID] = true
		if !validateOfflineName(field.Name) {
			return nil, errors.New("field name must be non-empty and at most 255 characters")
		}
		if field.Type != fieldTypeText && field.Type != fieldTypeNumber &&
			field.Type != fieldTypeBoolean && field.Type != fieldTypeTime {
			return nil, errors.New("field type must be one of text, number, boolean, time")
		}
		if field.Type == fieldTypeText && utf8.RuneCountInString(field.TextValue) > entityFieldTextMaxLen {
			return nil, errors.New("field textValue must be at most 500 characters")
		}
		snapshot, parsedTime, err := offlineTemplateFieldSnapshot(
			field.ID, field.Type, field.Name, field.TextValue,
			field.NumberValue, field.BooleanValue, field.TimeValue,
		)
		if err != nil {
			return nil, err
		}
		out = append(out, offlineTemplateFieldValue{
			ID:           field.ID,
			Type:         field.Type,
			Name:         field.Name,
			TextValue:    field.TextValue,
			NumberValue:  field.NumberValue,
			BooleanValue: field.BooleanValue,
			TimeValue:    parsedTime,
			Snapshot:     snapshot,
		})
	}
	return out, nil
}

func parseOfflineTemplateSnapshotFields(fields []OfflineSnapshotField) ([]offlineTemplateFieldValue, error) {
	input := make([]offlineTemplateFieldInput, 0, len(fields))
	for _, field := range fields {
		input = append(input, offlineTemplateFieldInput(field))
	}
	return parseOfflineTemplateFields(input)
}

func validateOfflineTemplateContent(content *offlineTemplateContent) error {
	if content.TemplateID == uuid.Nil {
		return errors.New("templateId is required")
	}
	if !validateOfflineName(content.Name) {
		return errors.New("name must be non-empty and at most 255 characters")
	}
	if utf8.RuneCountInString(content.Description) > 1000 ||
		utf8.RuneCountInString(content.Notes) > 1000 ||
		utf8.RuneCountInString(content.DefaultDescription) > 1000 ||
		utf8.RuneCountInString(content.DefaultWarrantyDetails) > 1000 {
		return errors.New("template description fields must be at most 1000 characters")
	}
	if utf8.RuneCountInString(content.DefaultName) > 255 ||
		utf8.RuneCountInString(content.DefaultManufacturer) > 255 ||
		utf8.RuneCountInString(content.DefaultModelNumber) > 255 {
		return errors.New("template default name fields must be at most 255 characters")
	}
	if content.DefaultQuantity != nil {
		if err := validateQuantity("create template", *content.DefaultQuantity); err != nil {
			return errors.New("defaultQuantity must be a finite non-negative number")
		}
	}
	for _, tagID := range content.DefaultTagIDs {
		if tagID == uuid.Nil {
			return errors.New("defaultTagIds must not contain the nil id")
		}
	}
	return nil
}

func offlineTemplateQuantity(content offlineTemplateContent) float64 {
	if content.DefaultQuantity == nil {
		return 1
	}
	return *content.DefaultQuantity
}

func offlineTemplateDefaultLocation(content offlineTemplateContent) *uuid.UUID {
	if content.DefaultLocationID == nil || *content.DefaultLocationID == uuid.Nil {
		return nil
	}
	id := *content.DefaultLocationID
	return &id
}

func offlineTemplateDefaultTags(content offlineTemplateContent) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(content.DefaultTagIDs))
	seen := map[uuid.UUID]bool{}
	for _, id := range content.DefaultTagIDs {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func findOfflineSnapshotTemplate(
	snapshot OfflineCollectionSnapshot,
	id uuid.UUID,
) *OfflineSnapshotTemplate {
	for i := range snapshot.Templates {
		if snapshot.Templates[i].ID == id {
			return &snapshot.Templates[i]
		}
	}
	return nil
}

func offlineTemplateVersionConflict(
	current OfflineSnapshotTemplate,
	expectedVersion string,
	reason string,
) offlineCommandApplyResult {
	selection := offlineRecordSelection{TemplateIDs: []uuid.UUID{current.ID}}
	currentVersion := current.Version
	return offlineConflict(
		"precondition_conflict",
		reason,
		[]OfflineCommandConflict{{
			RecordType:     offlineTemplateRecordType,
			RecordID:       current.ID,
			Field:          offlineConflictFieldVersion,
			Expected:       expectedVersion,
			Current:        currentVersion,
			CurrentVersion: &currentVersion,
		}},
		selection,
	)
}

func validateOfflineTemplateReferences(
	c *offlineCommandTxContext,
	defaultLocationID *uuid.UUID,
	tagIDs []uuid.UUID,
	selection offlineRecordSelection,
) (*offlineCommandApplyResult, error) {
	if defaultLocationID != nil {
		locationRow, err := c.tx.Entity.Query().
			Where(entity.ID(*defaultLocationID), entity.HasGroupWith(group.ID(c.gid))).
			WithEntityType().
			Only(c.ctx)
		if ent.IsNotFound(err) {
			result := offlineDependencyConflict("entity", *defaultLocationID, "default_location_missing", selection)
			return &result, nil
		}
		if err != nil {
			return nil, err
		}
		if locationRow.Edges.EntityType == nil || !locationRow.Edges.EntityType.IsLocation {
			result := offlineRejected("rule_violation", "invalid_location")
			return &result, nil
		}
	}
	if len(tagIDs) > 0 {
		existingIDs, err := c.tx.Tag.Query().
			Where(tag.IDIn(tagIDs...), tag.HasGroupWith(group.ID(c.gid))).
			IDs(c.ctx)
		if err != nil {
			return nil, err
		}
		existing := uuidSet(existingIDs)
		for _, tagID := range tagIDs {
			if _, ok := existing[tagID]; !ok {
				result := offlineDependencyConflict("tag", tagID, "tag_missing", selection)
				return &result, nil
			}
		}
	}
	return nil, nil
}

func validateOfflineTemplateFieldIDs(
	c *offlineCommandTxContext,
	templateID uuid.UUID,
	fields []offlineTemplateFieldValue,
	creating bool,
) (*offlineCommandApplyResult, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, len(fields))
	for _, field := range fields {
		ids = append(ids, field.ID)
	}
	rows, err := c.tx.TemplateField.Query().
		Where(
			templatefield.IDIn(ids...),
			templatefield.HasEntityTemplateWith(entitytemplate.HasGroupWith(group.ID(c.gid))),
		).
		WithEntityTemplate().
		All(c.ctx)
	if err != nil {
		return nil, err
	}
	owner := map[uuid.UUID]uuid.UUID{}
	for _, row := range rows {
		if row.Edges.EntityTemplate != nil {
			owner[row.ID] = row.Edges.EntityTemplate.ID
		} else {
			owner[row.ID] = uuid.Nil
		}
	}
	for _, field := range fields {
		existingOwner, exists := owner[field.ID]
		if creating && exists {
			result := offlineConflict(
				"record_id_conflict",
				"record_id_conflict",
				[]OfflineCommandConflict{{
					RecordType:     offlineTemplateFieldRecord,
					RecordID:       field.ID,
					Field:          offlineConflictFieldExists,
					Expected:       false,
					Current:        true,
					CurrentVersion: nil,
				}},
				offlineRecordSelection{TemplateIDs: []uuid.UUID{templateID}},
			)
			return &result, nil
		}
		if !creating && exists && existingOwner != templateID {
			result := offlineConflict(
				"record_id_conflict",
				"record_id_conflict",
				[]OfflineCommandConflict{{
					RecordType:     offlineTemplateFieldRecord,
					RecordID:       field.ID,
					Field:          offlineConflictFieldExists,
					Expected:       false,
					Current:        true,
					CurrentVersion: nil,
				}},
				offlineRecordSelection{TemplateIDs: []uuid.UUID{templateID}},
			)
			return &result, nil
		}
	}
	return nil, nil
}

func templateFieldValuesMatch(left, right []offlineTemplateFieldValue) bool {
	if len(left) != len(right) {
		return false
	}
	byID := make(map[uuid.UUID]offlineTemplateFieldValue, len(left))
	for _, field := range left {
		byID[field.ID] = field
	}
	for _, field := range right {
		other, ok := byID[field.ID]
		if !ok || !offlineFieldValueSetsEqual(
			offlineFieldValueSet{
				Type: field.Type, Name: field.Name, TextValue: field.TextValue,
				NumberValue: field.NumberValue, BooleanValue: field.BooleanValue, TimeValue: field.Snapshot.TimeValue,
			},
			offlineFieldValueSet{
				Type: other.Type, Name: other.Name, TextValue: other.TextValue,
				NumberValue: other.NumberValue, BooleanValue: other.BooleanValue, TimeValue: other.Snapshot.TimeValue,
			},
		) {
			return false
		}
	}
	return true
}

func templateDefaultTagIDsEqual(left, right []uuid.UUID) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func templateDefaultLocationEqual(left, right *uuid.UUID) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func offlineTemplateContentMatchesSnapshot(
	current OfflineSnapshotTemplate,
	content offlineTemplateContent,
	fields []offlineTemplateFieldValue,
) bool {
	currentFields, err := parseOfflineTemplateSnapshotFields(current.Fields)
	if err != nil {
		return false
	}
	return content.Name == current.Name &&
		content.Description == current.Description &&
		content.Notes == current.Notes &&
		offlineTemplateQuantity(content) == current.DefaultQuantity &&
		content.DefaultInsured == current.DefaultInsured &&
		content.DefaultName == current.DefaultName &&
		content.DefaultDescription == current.DefaultDescription &&
		content.DefaultManufacturer == current.DefaultManufacturer &&
		content.DefaultModelNumber == current.DefaultModelNumber &&
		content.DefaultLifetimeWarranty == current.DefaultLifetimeWarranty &&
		content.DefaultWarrantyDetails == current.DefaultWarrantyDetails &&
		templateDefaultLocationEqual(offlineTemplateDefaultLocation(content), current.DefaultLocationID) &&
		templateDefaultTagIDsEqual(offlineTemplateDefaultTags(content), current.DefaultTagIDs) &&
		content.IncludeWarrantyFields == current.IncludeWarrantyFields &&
		content.IncludePurchaseFields == current.IncludePurchaseFields &&
		content.IncludeSoldFields == current.IncludeSoldFields &&
		templateFieldValuesMatch(fields, currentFields)
}

func offlineTemplateBasisMatchesSnapshot(current OfflineSnapshotTemplate, basis OfflineSnapshotTemplate) bool {
	content := offlineTemplateContentFromSnapshot(basis)
	fields, err := parseOfflineTemplateSnapshotFields(basis.Fields)
	if err != nil {
		return false
	}
	return offlineTemplateContentMatchesSnapshot(current, content, fields)
}

func offlineTemplateContentFromSnapshot(template OfflineSnapshotTemplate) offlineTemplateContent {
	quantity := template.DefaultQuantity
	tagIDs := append([]uuid.UUID(nil), template.DefaultTagIDs...)
	return offlineTemplateContent{
		TemplateID:              template.ID,
		Name:                    template.Name,
		Description:             template.Description,
		Notes:                   template.Notes,
		DefaultQuantity:         &quantity,
		DefaultInsured:          template.DefaultInsured,
		DefaultName:             template.DefaultName,
		DefaultDescription:      template.DefaultDescription,
		DefaultManufacturer:     template.DefaultManufacturer,
		DefaultModelNumber:      template.DefaultModelNumber,
		DefaultLifetimeWarranty: template.DefaultLifetimeWarranty,
		DefaultWarrantyDetails:  template.DefaultWarrantyDetails,
		DefaultLocationID:       template.DefaultLocationID,
		DefaultTagIDs:           tagIDs,
		IncludeWarrantyFields:   template.IncludeWarrantyFields,
		IncludePurchaseFields:   template.IncludePurchaseFields,
		IncludeSoldFields:       template.IncludeSoldFields,
	}
}

func createOfflineTemplateFieldRows(
	c *offlineCommandTxContext,
	templateID uuid.UUID,
	fields []offlineTemplateFieldValue,
) (uuid.UUID, error) {
	for _, field := range fields {
		create := c.tx.TemplateField.Create().
			SetID(field.ID).
			SetEntityTemplateID(templateID).
			SetType(templatefield.Type(field.Type)).
			SetName(field.Name).
			SetTextValue(field.TextValue).
			SetNumberValue(field.NumberValue).
			SetBooleanValue(field.BooleanValue)
		if field.Type == fieldTypeTime {
			create.SetTimeValue(field.TimeValue)
		}
		if _, err := create.Save(c.ctx); err != nil {
			return field.ID, err
		}
	}
	return uuid.Nil, nil
}

//nolint:gocyclo // create validation, dependency checks and insertion stay in one transactional handler
func handleOfflineTemplateCreate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var content offlineTemplateContent
	if err := decodeOfflineStrictJSON(envelope.Payload, &content); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{"templateIdAbsent": true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if err := validateOfflineTemplateContent(&content); err != nil {
		return offlineRejected("invalid_request", err.Error()), nil
	}
	fields, err := parseOfflineTemplateFields(content.Fields)
	if err != nil {
		return offlineRejected("invalid_request", err.Error()), nil
	}
	locationID := offlineTemplateDefaultLocation(content)
	tagIDs := offlineTemplateDefaultTags(content)
	selection := offlineRecordSelection{TemplateIDs: []uuid.UUID{content.TemplateID}}

	exists, err := c.tx.EntityTemplate.Query().
		Where(entitytemplate.ID(content.TemplateID), entitytemplate.HasGroupWith(group.ID(c.gid))).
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
		if current := findOfflineSnapshotTemplate(snapshot, content.TemplateID); current != nil {
			v := current.Version
			version = &v
		}
		return offlineRecordIDConflict(offlineTemplateRecordType, content.TemplateID, uuid.Nil, version), nil
	}
	if failure, err := validateOfflineTemplateReferences(c, locationID, tagIDs, selection); err != nil {
		return offlineCommandApplyResult{}, err
	} else if failure != nil {
		return *failure, nil
	}
	if failure, err := validateOfflineTemplateFieldIDs(c, content.TemplateID, fields, true); err != nil {
		return offlineCommandApplyResult{}, err
	} else if failure != nil {
		return *failure, nil
	}

	create := c.tx.EntityTemplate.Create().
		SetID(content.TemplateID).
		SetName(content.Name).
		SetDescription(content.Description).
		SetNotes(content.Notes).
		SetDefaultQuantity(offlineTemplateQuantity(content)).
		SetDefaultInsured(content.DefaultInsured).
		SetDefaultName(content.DefaultName).
		SetDefaultDescription(content.DefaultDescription).
		SetDefaultManufacturer(content.DefaultManufacturer).
		SetDefaultModelNumber(content.DefaultModelNumber).
		SetDefaultLifetimeWarranty(content.DefaultLifetimeWarranty).
		SetDefaultWarrantyDetails(content.DefaultWarrantyDetails).
		SetIncludeWarrantyFields(content.IncludeWarrantyFields).
		SetIncludePurchaseFields(content.IncludePurchaseFields).
		SetIncludeSoldFields(content.IncludeSoldFields).
		SetGroupID(c.gid)
	if locationID != nil {
		create.SetLocationID(*locationID)
	}
	if len(tagIDs) > 0 {
		create.SetDefaultTagIds(tagIDs)
	}
	const templateSavepoint = "offline_command_template_create_apply"
	if _, err := c.tx.ExecContext(c.ctx, "SAVEPOINT "+templateSavepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}
	rollbackTemplate := func() error {
		if _, rbErr := c.tx.ExecContext(c.ctx, "ROLLBACK TO SAVEPOINT "+templateSavepoint); rbErr != nil {
			return rbErr
		}
		_, relErr := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+templateSavepoint)
		return relErr
	}
	if _, err := create.Save(c.ctx); err != nil {
		if ent.IsConstraintError(err) {
			if rbErr := rollbackTemplate(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return offlineRecordIDConflict(offlineTemplateRecordType, content.TemplateID, uuid.Nil, nil), nil
		}
		return offlineCommandApplyResult{}, err
	}
	if fieldID, err := createOfflineTemplateFieldRows(c, content.TemplateID, fields); err != nil {
		if ent.IsConstraintError(err) {
			if rbErr := rollbackTemplate(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			if fieldID == uuid.Nil {
				fieldID = content.TemplateID
			}
			return offlineRecordIDConflict(offlineTemplateFieldRecord, fieldID, uuid.Nil, nil), nil
		}
		return offlineCommandApplyResult{}, err
	}
	if _, err := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+templateSavepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: selection,
	}, nil
}

//nolint:gocyclo // update preconditions, field reconciliation and replacement stay in one handler
func handleOfflineTemplateUpdate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineTemplateUpdatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{"templateExists": true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if err := validateOfflineTemplateContent(&payload.offlineTemplateContent); err != nil {
		return offlineRejected("invalid_request", err.Error()), nil
	}
	if strings.TrimSpace(payload.ExpectedVersion) == "" {
		return offlineRejected("invalid_request", "expectedVersion_required"), nil
	}
	fields, err := parseOfflineTemplateFields(payload.Fields)
	if err != nil {
		return offlineRejected("invalid_request", err.Error()), nil
	}
	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	current := findOfflineSnapshotTemplate(snapshot, payload.TemplateID)
	selection := offlineRecordSelection{TemplateIDs: []uuid.UUID{payload.TemplateID}}
	if current == nil {
		return offlineConflict(
			"record_missing",
			"record_missing",
			[]OfflineCommandConflict{{
				RecordType:     offlineTemplateRecordType,
				RecordID:       payload.TemplateID,
				Field:          offlineConflictFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}},
			offlineRecordSelection{},
		), nil
	}
	if current.Version != payload.ExpectedVersion {
		return offlineTemplateVersionConflict(*current, payload.ExpectedVersion, "field_mismatch"), nil
	}
	locationID := offlineTemplateDefaultLocation(payload.offlineTemplateContent)
	tagIDs := offlineTemplateDefaultTags(payload.offlineTemplateContent)
	if failure, err := validateOfflineTemplateReferences(c, locationID, tagIDs, selection); err != nil {
		return offlineCommandApplyResult{}, err
	} else if failure != nil {
		return *failure, nil
	}
	if failure, err := validateOfflineTemplateFieldIDs(c, payload.TemplateID, fields, false); err != nil {
		return offlineCommandApplyResult{}, err
	} else if failure != nil {
		return *failure, nil
	}
	if offlineTemplateContentMatchesSnapshot(*current, payload.offlineTemplateContent, fields) {
		return offlineCommandApplyResult{Status: offlineCommandStatusUnchanged, RecordSelection: selection}, nil
	}

	update := c.tx.EntityTemplate.UpdateOneID(payload.TemplateID).
		Where(entitytemplate.HasGroupWith(group.ID(c.gid))).
		SetName(payload.Name).
		SetDescription(payload.Description).
		SetNotes(payload.Notes).
		SetDefaultQuantity(offlineTemplateQuantity(payload.offlineTemplateContent)).
		SetDefaultInsured(payload.DefaultInsured).
		SetDefaultName(payload.DefaultName).
		SetDefaultDescription(payload.DefaultDescription).
		SetDefaultManufacturer(payload.DefaultManufacturer).
		SetDefaultModelNumber(payload.DefaultModelNumber).
		SetDefaultLifetimeWarranty(payload.DefaultLifetimeWarranty).
		SetDefaultWarrantyDetails(payload.DefaultWarrantyDetails).
		SetIncludeWarrantyFields(payload.IncludeWarrantyFields).
		SetIncludePurchaseFields(payload.IncludePurchaseFields).
		SetIncludeSoldFields(payload.IncludeSoldFields)
	if locationID != nil {
		update.SetLocationID(*locationID)
	} else {
		update.ClearLocation()
	}
	if len(tagIDs) > 0 {
		update.SetDefaultTagIds(tagIDs)
	} else {
		update.ClearDefaultTagIds()
	}
	if _, err := update.Save(c.ctx); err != nil {
		return offlineCommandApplyResult{}, err
	}

	existingFields, err := c.tx.TemplateField.Query().
		Where(
			templatefield.HasEntityTemplateWith(
				entitytemplate.ID(payload.TemplateID),
				entitytemplate.HasGroupWith(group.ID(c.gid)),
			),
		).
		All(c.ctx)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	desiredByID := make(map[uuid.UUID]offlineTemplateFieldValue, len(fields))
	for _, field := range fields {
		desiredByID[field.ID] = field
	}
	existingByID := make(map[uuid.UUID]string, len(existingFields))
	for _, existing := range existingFields {
		existingByID[existing.ID] = existing.Type.String()
		if _, keep := desiredByID[existing.ID]; keep {
			continue
		}
		if _, err := c.tx.TemplateField.Delete().
			Where(
				templatefield.ID(existing.ID),
				templatefield.HasEntityTemplateWith(
					entitytemplate.ID(payload.TemplateID),
					entitytemplate.HasGroupWith(group.ID(c.gid)),
				),
			).
			Exec(c.ctx); err != nil {
			return offlineCommandApplyResult{}, err
		}
	}
	for _, field := range fields {
		if _, exists := existingByID[field.ID]; exists {
			updateField := c.tx.TemplateField.Update().
				Where(
					templatefield.ID(field.ID),
					templatefield.HasEntityTemplateWith(
						entitytemplate.ID(payload.TemplateID),
						entitytemplate.HasGroupWith(group.ID(c.gid)),
					),
				).
				SetType(templatefield.Type(field.Type)).
				SetName(field.Name).
				SetTextValue(field.TextValue).
				SetNumberValue(field.NumberValue).
				SetBooleanValue(field.BooleanValue)
			if field.Type == fieldTypeTime {
				updateField.SetTimeValue(field.TimeValue)
			}
			if _, err := updateField.Save(c.ctx); err != nil {
				return offlineCommandApplyResult{}, err
			}
			continue
		}
		const fieldSavepoint = "offline_command_template_field_create"
		if _, err := c.tx.ExecContext(c.ctx, "SAVEPOINT "+fieldSavepoint); err != nil {
			return offlineCommandApplyResult{}, err
		}
		if _, err := createOfflineTemplateFieldRows(c, payload.TemplateID, []offlineTemplateFieldValue{field}); err != nil {
			if _, rbErr := c.tx.ExecContext(c.ctx, "ROLLBACK TO SAVEPOINT "+fieldSavepoint); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			if _, relErr := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+fieldSavepoint); relErr != nil {
				return offlineCommandApplyResult{}, relErr
			}
			if ent.IsConstraintError(err) {
				return offlineConflict(
					"record_id_conflict",
					"record_id_conflict",
					[]OfflineCommandConflict{{
						RecordType:     offlineTemplateFieldRecord,
						RecordID:       field.ID,
						Field:          offlineConflictFieldExists,
						Expected:       false,
						Current:        true,
						CurrentVersion: nil,
					}},
					selection,
				), nil
			}
			return offlineCommandApplyResult{}, err
		}
		if _, err := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+fieldSavepoint); err != nil {
			return offlineCommandApplyResult{}, err
		}
	}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: selection,
	}, nil
}

//nolint:gocyclo // delete preconditions, default-template cleanup and removal stay in one handler
func handleOfflineTemplateDelete(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineTemplateDeletePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{"templateExists": true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.TemplateID == uuid.Nil || strings.TrimSpace(payload.ExpectedVersion) == "" {
		return offlineRejected("invalid_request", "templateId_and_expectedVersion_required"), nil
	}
	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	current := findOfflineSnapshotTemplate(snapshot, payload.TemplateID)
	if current == nil {
		return offlineConflict(
			"record_missing",
			"record_missing",
			[]OfflineCommandConflict{{
				RecordType:     offlineTemplateRecordType,
				RecordID:       payload.TemplateID,
				Field:          offlineConflictFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}},
			offlineRecordSelection{},
		), nil
	}
	if current.Version != payload.ExpectedVersion {
		return offlineTemplateVersionConflict(*current, payload.ExpectedVersion, "field_mismatch"), nil
	}
	referencingTypes, err := c.tx.EntityType.Query().
		Where(
			entitytype.HasGroupWith(group.ID(c.gid)),
			entitytype.HasDefaultTemplateWith(entitytemplate.ID(payload.TemplateID)),
		).
		IDs(c.ctx)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	if len(referencingTypes) > 0 {
		if _, err := c.tx.EntityType.Update().
			Where(entitytype.IDIn(referencingTypes...), entitytype.HasGroupWith(group.ID(c.gid))).
			ClearDefaultTemplate().
			Save(c.ctx); err != nil {
			return offlineCommandApplyResult{}, err
		}
	}
	if _, err := c.tx.TemplateField.Delete().
		Where(
			templatefield.HasEntityTemplateWith(
				entitytemplate.ID(payload.TemplateID),
				entitytemplate.HasGroupWith(group.ID(c.gid)),
			),
		).
		Exec(c.ctx); err != nil {
		return offlineCommandApplyResult{}, err
	}
	deleted, err := c.tx.EntityTemplate.Delete().
		Where(entitytemplate.ID(payload.TemplateID), entitytemplate.HasGroupWith(group.ID(c.gid))).
		Exec(c.ctx)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	if deleted == 0 {
		return offlineConflict(
			"record_missing",
			"record_missing",
			[]OfflineCommandConflict{{
				RecordType:     offlineTemplateRecordType,
				RecordID:       payload.TemplateID,
				Field:          offlineConflictFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}},
			offlineRecordSelection{},
		), nil
	}
	removed := emptyOfflineRemovedRecords()
	removed.Templates = []uuid.UUID{payload.TemplateID}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: offlineRecordSelection{EntityTypeIDs: referencingTypes},
		Removed:         &removed,
	}, nil
}

func offlineOptionalString(value *string, fallback string) string {
	if value != nil {
		return *value
	}
	return fallback
}

func offlineOptionalBool(value *bool, fallback bool) bool {
	if value != nil {
		return *value
	}
	return fallback
}

func offlineOptionalFloat(value *float64, fallback float64) float64 {
	if value != nil {
		return *value
	}
	return fallback
}

func validateOfflineEntityScalarLimits(name, description, notes string) error {
	if !validateOfflineName(name) {
		return errors.New("name must be non-empty and at most 255 characters")
	}
	if utf8.RuneCountInString(description) > 1000 || utf8.RuneCountInString(notes) > 1000 {
		return errors.New("description and notes must be at most 1000 characters")
	}
	return nil
}

func parseOfflineOptionalDate(raw *string, field string) (*types.Date, error) {
	if raw == nil || *raw == "" {
		return nil, nil
	}
	parsed, err := parseOfflineDate(raw)
	if err != nil {
		return nil, errors.New(field + " must be YYYY-MM-DD or null")
	}
	return &parsed, nil
}

//nolint:gocyclo // create-from-template validation, dependency checks, placement and insertion stay in one handler
func handleOfflineEntityCreateFromTemplate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineEntityCreateFromTemplatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{
		"entityIdAbsent": true, "templateVersionMatches": true,
	}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.EntityID == uuid.Nil || payload.TemplateID == uuid.Nil {
		return offlineRejected("invalid_request", "entityId_and_templateId_required"), nil
	}
	if strings.TrimSpace(payload.TemplateVersion) == "" ||
		payload.TemplateBasis.ID != payload.TemplateID ||
		payload.TemplateBasis.Version != payload.TemplateVersion {
		return offlineRejected("invalid_request", "invalid_template_basis"), nil
	}
	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	template := findOfflineSnapshotTemplate(snapshot, payload.TemplateID)
	if template == nil {
		return offlineDependencyConflict(
			offlineTemplateRecordType,
			payload.TemplateID,
			"template_missing",
			offlineRecordSelection{},
		), nil
	}
	if template.Version != payload.TemplateVersion ||
		!offlineTemplateBasisMatchesSnapshot(*template, payload.TemplateBasis) {
		return offlineTemplateVersionConflict(*template, payload.TemplateVersion, "template_changed"), nil
	}
	entityVersion := ""
	if currentEntity := findOfflineSnapshotEntity(snapshot, payload.EntityID); currentEntity != nil {
		entityVersion = currentEntity.Version
	}
	if entityVersion != "" {
		version := entityVersion
		return offlineRecordIDConflict(offlineEntityRecordType, payload.EntityID, payload.EntityID, &version), nil
	}

	templateFields, err := parseOfflineTemplateSnapshotFields(payload.TemplateBasis.Fields)
	if err != nil {
		return offlineRejected("invalid_request", err.Error()), nil
	}
	values := payload.Values
	name := offlineOptionalString(values.Name, payload.TemplateBasis.DefaultName)
	description := offlineOptionalString(values.Description, payload.TemplateBasis.DefaultDescription)
	notes := offlineOptionalString(values.Notes, "")
	if err := validateOfflineEntityScalarLimits(name, description, notes); err != nil {
		return offlineRejected("invalid_request", err.Error()), nil
	}
	quantity := offlineOptionalFloat(values.Quantity, payload.TemplateBasis.DefaultQuantity)
	if err := validateQuantity("create entity from template", quantity); err != nil {
		return offlineRejected("invalid_request", "invalid_quantity"), nil
	}
	insured := offlineOptionalBool(values.Insured, payload.TemplateBasis.DefaultInsured)
	archived := offlineOptionalBool(values.Archived, false)
	manufacturer := offlineOptionalString(values.Manufacturer, payload.TemplateBasis.DefaultManufacturer)
	modelNumber := offlineOptionalString(values.ModelNumber, payload.TemplateBasis.DefaultModelNumber)
	serialNumber := offlineOptionalString(values.SerialNumber, "")
	lifetimeWarranty := offlineOptionalBool(values.LifetimeWarranty, payload.TemplateBasis.DefaultLifetimeWarranty)
	warrantyDetails := offlineOptionalString(values.WarrantyDetails, payload.TemplateBasis.DefaultWarrantyDetails)
	purchaseFrom := offlineOptionalString(values.PurchaseFrom, "")
	soldTo := offlineOptionalString(values.SoldTo, "")
	soldNotes := offlineOptionalString(values.SoldNotes, "")
	purchasePrice := offlineOptionalFloat(values.PurchasePrice, 0)
	soldPrice := offlineOptionalFloat(values.SoldPrice, 0)
	if !validateOfflineFiniteNonNegative(purchasePrice) || !validateOfflineFiniteNonNegative(soldPrice) {
		return offlineRejected("invalid_request", "invalid_price"), nil
	}
	purchaseDate, dateErr := parseOfflineOptionalDate(values.PurchaseDate, "purchaseDate")
	if dateErr != nil {
		return offlineRejected("invalid_request", dateErr.Error()), nil
	}
	soldDate, dateErr := parseOfflineOptionalDate(values.SoldDate, "soldDate")
	if dateErr != nil {
		return offlineRejected("invalid_request", dateErr.Error()), nil
	}
	warrantyExpires, dateErr := parseOfflineOptionalDate(values.WarrantyExpires, "warrantyExpires")
	if dateErr != nil {
		return offlineRejected("invalid_request", dateErr.Error()), nil
	}

	var entityTypeRow *ent.EntityType
	var typeID uuid.UUID
	if values.EntityTypeID.Value != nil && *values.EntityTypeID.Value != uuid.Nil {
		row, typeErr := c.tx.EntityType.Query().
			Where(entitytype.ID(*values.EntityTypeID.Value), entitytype.HasGroupWith(group.ID(c.gid))).
			Only(c.ctx)
		if ent.IsNotFound(typeErr) {
			return offlineDependencyConflict("entityType", *values.EntityTypeID.Value, "entity_type_missing", offlineRecordSelection{}), nil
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
	if values.ParentID.Set {
		if values.ParentID.Value != nil && *values.ParentID.Value != uuid.Nil {
			parentID = *values.ParentID.Value
		}
	} else if payload.TemplateBasis.DefaultLocationID != nil && *payload.TemplateBasis.DefaultLocationID != uuid.Nil {
		parentID = *payload.TemplateBasis.DefaultLocationID
	}
	if parentID != uuid.Nil {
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
	if values.LocationID.Value != nil && *values.LocationID.Value != uuid.Nil {
		locationID = *values.LocationID.Value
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

	rawTagIDs := payload.TemplateBasis.DefaultTagIDs
	if values.TagIDs.Set {
		rawTagIDs = values.TagIDs.Value
	}
	tagIDs := make([]uuid.UUID, 0, len(rawTagIDs))
	seenTags := map[uuid.UUID]bool{}
	for _, tagID := range rawTagIDs {
		if tagID == uuid.Nil || seenTags[tagID] {
			if tagID == uuid.Nil {
				return offlineRejected("invalid_request", "invalid_tag_id"), nil
			}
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
			if _, exists := existingTags[tagID]; !exists {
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
	}

	create := c.tx.Entity.Create().
		SetID(payload.EntityID).
		SetName(name).
		SetDescription(description).
		SetNotes(notes).
		SetQuantity(quantity).
		SetInsured(insured).
		SetArchived(archived).
		SetSerialNumber(serialNumber).
		SetModelNumber(modelNumber).
		SetManufacturer(manufacturer).
		SetPurchaseFrom(purchaseFrom).
		SetPurchasePrice(purchasePrice).
		SetSoldTo(soldTo).
		SetSoldPrice(soldPrice).
		SetSoldNotes(soldNotes).
		SetLifetimeWarranty(lifetimeWarranty).
		SetWarrantyDetails(warrantyDetails).
		SetGroupID(c.gid).
		SetEntityTypeID(typeID).
		SetAssetID(int64(assetID))
	if purchaseDate != nil && !purchaseDate.Time().IsZero() {
		create.SetPurchaseDate(purchaseDate.Time())
	}
	if soldDate != nil && !soldDate.Time().IsZero() {
		create.SetSoldDate(soldDate.Time())
	}
	if warrantyExpires != nil && !warrantyExpires.Time().IsZero() {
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
	const savepoint = "offline_command_create_from_template_apply"
	if _, err := c.tx.ExecContext(c.ctx, "SAVEPOINT "+savepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}
	rollback := func() error {
		if _, rbErr := c.tx.ExecContext(c.ctx, "ROLLBACK TO SAVEPOINT "+savepoint); rbErr != nil {
			return rbErr
		}
		_, relErr := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+savepoint)
		return relErr
	}
	if _, err := create.Save(c.ctx); err != nil {
		if ent.IsConstraintError(err) {
			if rbErr := rollback(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return offlineRecordIDConflict(offlineEntityRecordType, payload.EntityID, uuid.Nil, nil), nil
		}
		return offlineCommandApplyResult{}, err
	}
	for _, field := range templateFields {
		fieldID := uuid.New()
		entityFieldCreate := c.tx.EntityField.Create().
			SetID(fieldID).
			SetEntityID(payload.EntityID).
			SetType(fieldTypeToEntityFieldEnum(field.Type)).
			SetName(field.Name).
			SetTextValue(field.TextValue).
			SetNumberValue(field.NumberValue).
			SetBooleanValue(field.BooleanValue)
		if field.Type == fieldTypeTime {
			entityFieldCreate.SetTimeValue(field.TimeValue)
		}
		if _, err := entityFieldCreate.Save(c.ctx); err != nil {
			if rbErr := rollback(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return offlineCommandApplyResult{}, err
		}
	}
	if _, err := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+savepoint); err != nil {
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
			EntityIDs:   affectedEntities,
			TemplateIDs: nil,
		},
	}, nil
}

func fieldTypeToEntityFieldEnum(typeName string) entityfield.Type {
	switch typeName {
	case fieldTypeText:
		return entityfield.TypeText
	case fieldTypeNumber:
		return entityfield.TypeNumber
	case fieldTypeBoolean:
		return entityfield.TypeBoolean
	case fieldTypeTime:
		return entityfield.TypeTime
	default:
		return entityfield.TypeText
	}
}

func lockOfflineRowForUpdate(
	ctx context.Context,
	tx *ent.Tx,
	query string,
	id, gid uuid.UUID,
) error {
	if id == uuid.Nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, query, id, gid)
	return err
}

func lockOfflineTemplateCreateReferences(ctx context.Context, tx *ent.Tx, gid uuid.UUID, payload json.RawMessage) error {
	var refs struct {
		DefaultLocationID *uuid.UUID  `json:"defaultLocationId"`
		DefaultTagIDs     []uuid.UUID `json:"defaultTagIds"`
	}
	if err := json.Unmarshal(payload, &refs); err != nil {
		return nil
	}
	if refs.DefaultLocationID != nil {
		if err := lockOfflineRowForUpdate(ctx, tx, `SELECT id FROM entities WHERE id = $1 AND group_entities = $2 FOR UPDATE`, *refs.DefaultLocationID, gid); err != nil {
			return err
		}
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range refs.DefaultTagIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if err := lockOfflineRowForUpdate(ctx, tx, `SELECT id FROM tags WHERE id = $1 AND group_tags = $2 FOR UPDATE`, id, gid); err != nil {
			return err
		}
	}
	return nil
}

func lockOfflineTemplateRow(ctx context.Context, tx *ent.Tx, gid uuid.UUID, payload json.RawMessage) error {
	var target struct {
		TemplateID uuid.UUID `json:"templateId"`
	}
	if err := json.Unmarshal(payload, &target); err != nil {
		return nil
	}
	return lockOfflineRowForUpdate(
		ctx, tx,
		`SELECT id FROM entity_templates WHERE id = $1 AND group_entity_templates = $2 FOR UPDATE`,
		target.TemplateID, gid,
	)
}

func lockOfflineCreateFromTemplateReferences(ctx context.Context, tx *ent.Tx, gid uuid.UUID, payload json.RawMessage) error {
	var refs struct {
		TemplateID uuid.UUID `json:"templateId"`
		Values     struct {
			ParentID     *uuid.UUID  `json:"parentId"`
			LocationID   *uuid.UUID  `json:"locationId"`
			EntityTypeID *uuid.UUID  `json:"entityTypeId"`
			TagIDs       []uuid.UUID `json:"tagIds"`
		} `json:"values"`
	}
	if err := json.Unmarshal(payload, &refs); err != nil {
		return nil
	}
	if err := lockOfflineRowForUpdate(
		ctx, tx,
		`SELECT id FROM entity_templates WHERE id = $1 AND group_entity_templates = $2 FOR UPDATE`,
		refs.TemplateID, gid,
	); err != nil {
		return err
	}
	for _, id := range []*uuid.UUID{refs.Values.ParentID, refs.Values.LocationID} {
		if id == nil {
			continue
		}
		if err := lockOfflineRowForUpdate(ctx, tx, `SELECT id FROM entities WHERE id = $1 AND group_entities = $2 FOR UPDATE`, *id, gid); err != nil {
			return err
		}
	}
	if refs.Values.EntityTypeID != nil {
		if err := lockOfflineRowForUpdate(ctx, tx, `SELECT id FROM entity_types WHERE id = $1 AND group_entity_types = $2 FOR UPDATE`, *refs.Values.EntityTypeID, gid); err != nil {
			return err
		}
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range refs.Values.TagIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if err := lockOfflineRowForUpdate(ctx, tx, `SELECT id FROM tags WHERE id = $1 AND group_tags = $2 FOR UPDATE`, id, gid); err != nil {
			return err
		}
	}
	return nil
}
