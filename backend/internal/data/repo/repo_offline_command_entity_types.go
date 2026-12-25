package repo

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
)

const (
	offlineEntityTypeRecordType   = "entityType"
	offlineEntityTypeReasonInUse  = "type_in_use"
	offlineEntityTypeReasonTempl  = "template_missing"
	offlineEntityTypeFieldExists  = "exists"
	offlineEntityTypeFieldVersion = "version"
	offlineEntityTypeFieldInUse   = "inUse"
	offlineEntityTypeIconMax      = 255
)

type offlineEntityTypeCreatePayload struct {
	EntityTypeID      uuid.UUID  `json:"entityTypeId"`
	Name              string     `json:"name"`
	IsLocation        bool       `json:"isLocation"`
	Icon              string     `json:"icon"`
	DefaultTemplateID *uuid.UUID `json:"defaultTemplateId,omitempty"`
}

type offlineEntityTypeUpdatePayload struct {
	EntityTypeID uuid.UUID                  `json:"entityTypeId"`
	Set          map[string]json.RawMessage `json:"set"`
	Expected     map[string]json.RawMessage `json:"expected"`
}

type offlineEntityTypeDeletePayload struct {
	EntityTypeID    uuid.UUID `json:"entityTypeId"`
	ExpectedVersion string    `json:"expectedVersion"`
}

type offlineEntityTypePatchFields struct {
	name                   *string
	isLocation             *bool
	icon                   *string
	defaultTemplate        *uuid.UUID
	defaultTemplateChanged bool
}

func validateOfflineEntityTypeValues(name, icon string) error {
	if !validateOfflineName(name) {
		return errors.New("invalid_name")
	}
	if utf8.RuneCountInString(icon) > offlineEntityTypeIconMax {
		return errors.New("icon_too_long")
	}
	return nil
}

func parseOfflineEntityTypeString(raw json.RawMessage, field string) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", errors.New(field + " must be a string")
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", errors.New(field + " must be a string")
	}
	return value, nil
}

func parseOfflineEntityTypeBool(raw json.RawMessage, field string) (bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false, errors.New(field + " must be a boolean")
	}
	var value bool
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return false, errors.New(field + " must be a boolean")
	}
	return value, nil
}

func parseOfflineEntityTypeTemplate(raw json.RawMessage) (*uuid.UUID, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, errors.New("defaultTemplateId must be a UUID or null")
	}
	if value == "" {
		return nil, nil
	}
	parsed, err := uuid.Parse(value)
	if err != nil {
		return nil, errors.New("defaultTemplateId must be a UUID or null")
	}
	if parsed == uuid.Nil {
		return nil, nil
	}
	return &parsed, nil
}

func offlineTemplatePtrValue(value *uuid.UUID) any {
	if value == nil {
		return nil
	}
	return value.String()
}

func offlineEntityTypeTemplateConflictResult(
	c *offlineCommandTxContext,
	templateID *uuid.UUID,
	selection offlineRecordSelection,
) (offlineCommandApplyResult, error) {
	if templateID == nil || *templateID == uuid.Nil {
		return offlineCommandApplyResult{}, nil
	}
	return offlineDependencyConflict(
		"template",
		*templateID,
		offlineEntityTypeReasonTempl,
		selection,
	), nil
}

//nolint:gocyclo // addressed offline entity type command validation and conflict reporting stay in one transaction handler
func handleOfflineEntityTypeCreate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineEntityTypeCreatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{offlinePreconditionEntityTypeIDAbsent: true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.EntityTypeID == uuid.Nil {
		return offlineRejected("invalid_request", "entityTypeId_required"), nil
	}
	if err := validateOfflineEntityTypeValues(payload.Name, payload.Icon); err != nil {
		return offlineRejected("invalid_request", err.Error()), nil
	}
	templateID := payload.DefaultTemplateID
	if templateID != nil && *templateID == uuid.Nil {
		templateID = nil
	}

	exists, err := c.tx.EntityType.Query().
		Where(entitytype.ID(payload.EntityTypeID), entitytype.HasGroupWith(group.ID(c.gid))).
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
		selection := offlineRecordSelection{}
		for i := range snapshot.EntityTypes {
			if snapshot.EntityTypes[i].ID == payload.EntityTypeID {
				v := snapshot.EntityTypes[i].Version
				version = &v
				selection.EntityTypeIDs = []uuid.UUID{payload.EntityTypeID}
				break
			}
		}
		return offlineConflict(
			"record_id_conflict",
			"record_id_conflict",
			[]OfflineCommandConflict{{
				RecordType:     offlineEntityTypeRecordType,
				RecordID:       payload.EntityTypeID,
				Field:          offlineEntityTypeFieldExists,
				Expected:       false,
				Current:        true,
				CurrentVersion: version,
			}},
			selection,
		), nil
	}

	if templateID != nil {
		templateExists, templateErr := c.tx.EntityTemplate.Query().
			Where(
				entitytemplate.ID(*templateID),
				entitytemplate.HasGroupWith(group.ID(c.gid)),
			).
			Exist(c.ctx)
		if templateErr != nil {
			return offlineCommandApplyResult{}, templateErr
		}
		if !templateExists {
			return offlineEntityTypeTemplateConflictResult(c, templateID, offlineRecordSelection{})
		}
	}

	const createSavepoint = "offline_command_entity_type_create"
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
	typeRepo := &EntityTypeRepository{db: c.tx.Client()}
	if _, err := typeRepo.createWithID(c.ctx, c.gid, payload.EntityTypeID, EntityTypeCreate{
		Name:              payload.Name,
		IsLocation:        payload.IsLocation,
		Icon:              payload.Icon,
		DefaultTemplateID: templateID,
	}); err != nil {
		if ent.IsConstraintError(err) {
			if rbErr := rollbackCreate(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return offlineConflict(
				"record_id_conflict",
				"record_id_conflict",
				[]OfflineCommandConflict{{
					RecordType:     offlineEntityTypeRecordType,
					RecordID:       payload.EntityTypeID,
					Field:          offlineEntityTypeFieldExists,
					Expected:       false,
					Current:        true,
					CurrentVersion: nil,
				}},
				offlineRecordSelection{},
			), nil
		}
		if ent.IsNotFound(err) {
			if rbErr := rollbackCreate(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return offlineEntityTypeTemplateConflictResult(c, templateID, offlineRecordSelection{})
		}
		return offlineCommandApplyResult{}, err
	}
	if _, err := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+createSavepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}

	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: offlineRecordSelection{EntityTypeIDs: []uuid.UUID{payload.EntityTypeID}},
	}, nil
}

//nolint:gocyclo // addressed offline entity type command validation and conflict reporting stay in one transaction handler
func handleOfflineEntityTypeUpdate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineEntityTypeUpdatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{offlinePreconditionEntityTypeExists: true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.EntityTypeID == uuid.Nil {
		return offlineRejected("invalid_request", "entityTypeId_required"), nil
	}
	if len(payload.Set) == 0 {
		return offlineRejected("invalid_request", "empty_patch"), nil
	}
	for field := range payload.Expected {
		if _, ok := payload.Set[field]; !ok {
			return offlineRejected("invalid_request", "unexpected_expected_field"), nil
		}
	}

	setKeys := make([]string, 0, len(payload.Set))
	for field := range payload.Set {
		setKeys = append(setKeys, field)
	}
	sort.Strings(setKeys)

	desiredStrings := map[string]string{}
	desiredBools := map[string]bool{}
	desiredTemplate := (*uuid.UUID)(nil)
	desiredTemplateSet := false
	for _, field := range setKeys {
		raw := payload.Set[field]
		switch field {
		case "name":
			value, parseErr := parseOfflineEntityTypeString(raw, field)
			if parseErr != nil || !validateOfflineName(value) {
				return offlineRejected("invalid_request", "invalid_value"), nil
			}
			desiredStrings[field] = value
		case "icon":
			value, parseErr := parseOfflineEntityTypeString(raw, field)
			if parseErr != nil || utf8.RuneCountInString(value) > offlineEntityTypeIconMax {
				return offlineRejected("invalid_request", "invalid_value"), nil
			}
			desiredStrings[field] = value
		case offlineFieldIsLocation:
			value, parseErr := parseOfflineEntityTypeBool(raw, field)
			if parseErr != nil {
				return offlineRejected("invalid_request", "invalid_value"), nil
			}
			desiredBools[field] = value
		case offlineFieldDefaultTemplateID:
			value, parseErr := parseOfflineEntityTypeTemplate(raw)
			if parseErr != nil {
				return offlineRejected("invalid_request", "invalid_value"), nil
			}
			desiredTemplate = value
			desiredTemplateSet = true
		default:
			return offlineRejected("invalid_request", "unsupported_field"), nil
		}
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	var current *OfflineSnapshotEntityType
	for i := range snapshot.EntityTypes {
		if snapshot.EntityTypes[i].ID == payload.EntityTypeID {
			copyValue := snapshot.EntityTypes[i]
			current = &copyValue
			break
		}
	}
	targetSelection := offlineRecordSelection{EntityTypeIDs: []uuid.UUID{payload.EntityTypeID}}
	if current == nil {
		return offlineConflict(
			"record_missing",
			"record_missing",
			[]OfflineCommandConflict{{
				RecordType:     offlineEntityTypeRecordType,
				RecordID:       payload.EntityTypeID,
				Field:          offlineEntityTypeFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}},
			offlineRecordSelection{},
		), nil
	}

	currentStrings := map[string]string{
		"name": current.Name,
		"icon": current.Icon,
	}
	currentBools := map[string]bool{
		offlineFieldIsLocation: current.IsLocation,
	}
	currentTemplate := current.DefaultTemplateID
	if currentTemplate != nil && *currentTemplate == uuid.Nil {
		currentTemplate = nil
	}
	conflicts := make([]OfflineCommandConflict, 0)
	changed := false
	apply := offlineEntityTypePatchFields{}
	for _, field := range setKeys {
		switch field {
		case "name", "icon":
			desiredValue := desiredStrings[field]
			if desiredValue == currentStrings[field] {
				continue
			}
			if _, ok := payload.Expected[field]; !ok {
				return offlineRejected("invalid_request", "expected_value_required"), nil
			}
			expectedValue, parseErr := parseOfflineEntityTypeString(payload.Expected[field], field)
			if parseErr != nil {
				return offlineRejected("invalid_request", "invalid_expected"), nil
			}
			if expectedValue != currentStrings[field] {
				conflicts = append(conflicts, OfflineCommandConflict{
					RecordType:     offlineEntityTypeRecordType,
					RecordID:       payload.EntityTypeID,
					Field:          field,
					Expected:       expectedValue,
					Current:        currentStrings[field],
					CurrentVersion: &current.Version,
				})
				continue
			}
			valueCopy := desiredValue
			if field == "name" {
				apply.name = &valueCopy
			} else {
				apply.icon = &valueCopy
			}
			changed = true
		case offlineFieldIsLocation:
			desiredValue := desiredBools[field]
			if desiredValue == currentBools[field] {
				continue
			}
			if _, ok := payload.Expected[field]; !ok {
				return offlineRejected("invalid_request", "expected_value_required"), nil
			}
			expectedValue, parseErr := parseOfflineEntityTypeBool(payload.Expected[field], field)
			if parseErr != nil {
				return offlineRejected("invalid_request", "invalid_expected"), nil
			}
			if expectedValue != currentBools[field] {
				conflicts = append(conflicts, OfflineCommandConflict{
					RecordType:     offlineEntityTypeRecordType,
					RecordID:       payload.EntityTypeID,
					Field:          field,
					Expected:       expectedValue,
					Current:        currentBools[field],
					CurrentVersion: &current.Version,
				})
				continue
			}
			valueCopy := desiredValue
			apply.isLocation = &valueCopy
			changed = true
		case offlineFieldDefaultTemplateID:
			if !desiredTemplateSet {
				continue
			}
			if offlineTemplatePtrEqual(desiredTemplate, currentTemplate) {
				continue
			}
			if _, ok := payload.Expected[field]; !ok {
				return offlineRejected("invalid_request", "expected_value_required"), nil
			}
			expectedTemplate, parseErr := parseOfflineEntityTypeTemplate(payload.Expected[field])
			if parseErr != nil {
				return offlineRejected("invalid_request", "invalid_expected"), nil
			}
			if !offlineTemplatePtrEqual(expectedTemplate, currentTemplate) {
				conflicts = append(conflicts, OfflineCommandConflict{
					RecordType:     offlineEntityTypeRecordType,
					RecordID:       payload.EntityTypeID,
					Field:          field,
					Expected:       offlineTemplatePtrValue(expectedTemplate),
					Current:        offlineTemplatePtrValue(currentTemplate),
					CurrentVersion: &current.Version,
				})
				continue
			}
			apply.defaultTemplate = desiredTemplate
			apply.defaultTemplateChanged = true
			changed = true
		}
	}
	if len(conflicts) > 0 {
		return offlineConflict("precondition_conflict", "field_mismatch", conflicts, targetSelection), nil
	}
	if !changed {
		return offlineCommandApplyResult{
			Status:          offlineCommandStatusUnchanged,
			RecordSelection: targetSelection,
		}, nil
	}

	if apply.defaultTemplateChanged && apply.defaultTemplate != nil {
		templateExists, templateErr := c.tx.EntityTemplate.Query().
			Where(
				entitytemplate.ID(*apply.defaultTemplate),
				entitytemplate.HasGroupWith(group.ID(c.gid)),
			).
			Exist(c.ctx)
		if templateErr != nil {
			return offlineCommandApplyResult{}, templateErr
		}
		if !templateExists {
			return offlineEntityTypeTemplateConflictResult(c, apply.defaultTemplate, targetSelection)
		}
	}
	typeRepo := &EntityTypeRepository{db: c.tx.Client()}
	if _, err := typeRepo.updateFields(c.ctx, c.gid, payload.EntityTypeID, entityTypeFieldPatch{
		Name:               apply.name,
		IsLocation:         apply.isLocation,
		Icon:               apply.icon,
		DefaultTemplateSet: apply.defaultTemplateChanged,
		DefaultTemplateID:  apply.defaultTemplate,
	}); err != nil {
		if ent.IsNotFound(err) {
			return offlineDependencyConflict(
				"template",
				uuidValue(apply.defaultTemplate),
				offlineEntityTypeReasonTempl,
				targetSelection,
			), nil
		}
		return offlineCommandApplyResult{}, err
	}

	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: targetSelection,
	}, nil
}

func offlineTemplatePtrEqual(left, right *uuid.UUID) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func uuidValue(value *uuid.UUID) uuid.UUID {
	if value == nil {
		return uuid.Nil
	}
	return *value
}

//nolint:gocyclo // addressed offline entity type command validation and conflict reporting stay in one transaction handler
func handleOfflineEntityTypeDelete(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineEntityTypeDeletePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{offlinePreconditionEntityTypeExists: true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.EntityTypeID == uuid.Nil {
		return offlineRejected("invalid_request", "entityTypeId_required"), nil
	}
	if payload.ExpectedVersion == "" {
		return offlineRejected("invalid_request", "expectedVersion_required"), nil
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	var current *OfflineSnapshotEntityType
	for i := range snapshot.EntityTypes {
		if snapshot.EntityTypes[i].ID == payload.EntityTypeID {
			copyValue := snapshot.EntityTypes[i]
			current = &copyValue
			break
		}
	}
	if current == nil {
		return offlineConflict(
			"record_missing",
			"record_missing",
			[]OfflineCommandConflict{{
				RecordType:     offlineEntityTypeRecordType,
				RecordID:       payload.EntityTypeID,
				Field:          offlineEntityTypeFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}},
			offlineRecordSelection{},
		), nil
	}
	targetSelection := offlineRecordSelection{EntityTypeIDs: []uuid.UUID{payload.EntityTypeID}}
	if payload.ExpectedVersion != current.Version {
		return offlineConflict(
			"precondition_conflict",
			offlineTagReasonVersion,
			[]OfflineCommandConflict{{
				RecordType:     offlineEntityTypeRecordType,
				RecordID:       payload.EntityTypeID,
				Field:          offlineEntityTypeFieldVersion,
				Expected:       payload.ExpectedVersion,
				Current:        current.Version,
				CurrentVersion: &current.Version,
			}},
			targetSelection,
		), nil
	}

	usedCount, err := c.tx.Entity.Query().
		Where(
			entity.HasGroupWith(group.ID(c.gid)),
			entity.HasEntityTypeWith(entitytype.ID(payload.EntityTypeID)),
		).
		Count(c.ctx)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	if usedCount > 0 {
		return offlineConflict(
			offlineEntityTypeReasonInUse,
			offlineEntityTypeReasonInUse,
			[]OfflineCommandConflict{{
				RecordType:     offlineEntityTypeRecordType,
				RecordID:       payload.EntityTypeID,
				Field:          offlineEntityTypeFieldInUse,
				Expected:       false,
				Current:        true,
				CurrentVersion: &current.Version,
			}},
			targetSelection,
		), nil
	}

	if _, err := c.tx.EntityType.Delete().
		Where(entitytype.ID(payload.EntityTypeID), entitytype.HasGroupWith(group.ID(c.gid))).
		Exec(c.ctx); err != nil {
		if ent.IsConstraintError(err) {
			return offlineConflict(
				offlineEntityTypeReasonInUse,
				offlineEntityTypeReasonInUse,
				[]OfflineCommandConflict{{
					RecordType:     offlineEntityTypeRecordType,
					RecordID:       payload.EntityTypeID,
					Field:          offlineEntityTypeFieldInUse,
					Expected:       false,
					Current:        true,
					CurrentVersion: &current.Version,
				}},
				targetSelection,
			), nil
		}
		return offlineCommandApplyResult{}, err
	}

	return offlineCommandApplyResult{
		Status:  offlineCommandStatusApplied,
		Changed: true,
		Removed: &OfflineCommandRemovedRecords{
			Entities:           []uuid.UUID{},
			Tags:               []uuid.UUID{},
			EntityTypes:        []uuid.UUID{payload.EntityTypeID},
			Templates:          []uuid.UUID{},
			MaintenanceEntries: []uuid.UUID{},
			Attachments:        []uuid.UUID{},
		},
	}, nil
}
