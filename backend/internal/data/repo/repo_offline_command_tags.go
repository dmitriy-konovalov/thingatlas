package repo

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
)

const (
	offlineTagRecordType     = "tag"
	offlineTagReasonDepth    = "max_depth_exceeded"
	offlineTagReasonCycle    = "cycle_detected"
	offlineTagReasonMissing  = "tag_missing"
	offlineTagReasonVersion  = "version_mismatch"
	offlineTagFieldParentID  = "parentId"
	offlineTagFieldExists    = "exists"
	offlineTagFieldVersion   = "version"
	offlineTagDescriptionMax = 1000
	offlineTagColorMax       = 255
	offlineTagIconMax        = 255
)

type offlineTagCreatePayload struct {
	TagID       uuid.UUID  `json:"tagId"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Color       string     `json:"color"`
	Icon        string     `json:"icon"`
	ParentID    *uuid.UUID `json:"parentId,omitempty"`
}

type offlineTagUpdatePayload struct {
	TagID    uuid.UUID                  `json:"tagId"`
	Set      map[string]json.RawMessage `json:"set"`
	Expected map[string]json.RawMessage `json:"expected"`
}

type offlineTagDeletePayload struct {
	TagID           uuid.UUID `json:"tagId"`
	ExpectedVersion string    `json:"expectedVersion"`
}

type offlineTagPatchFields struct {
	name        *string
	description *string
	color       *string
	icon        *string
	parentID    *uuid.UUID
}

func validateOfflineTagValues(name, description, color, icon string) error {
	if !validateOfflineName(name) {
		return errors.New("invalid_name")
	}
	if utf8.RuneCountInString(description) > offlineTagDescriptionMax {
		return errors.New("description_too_long")
	}
	if utf8.RuneCountInString(color) > offlineTagColorMax {
		return errors.New("color_too_long")
	}
	if utf8.RuneCountInString(icon) > offlineTagIconMax {
		return errors.New("icon_too_long")
	}
	return nil
}

func parseOfflineTagString(raw json.RawMessage, field string) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", fmt.Errorf("%s must be a string", field)
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", fmt.Errorf("%s must be a string", field)
	}
	return value, nil
}

func parseOfflineTagParent(raw json.RawMessage) (uuid.UUID, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return uuid.Nil, nil
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return uuid.Nil, errors.New("parentId must be a UUID or null")
	}
	if value == "" {
		return uuid.Nil, nil
	}
	parsed, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil, errors.New("parentId must be a UUID or null")
	}
	return parsed, nil
}

func offlineTagParentConflictResult(
	parentID uuid.UUID,
	selection offlineRecordSelection,
) offlineCommandApplyResult {
	// The lookup is collection-scoped: a missing parent and a foreign parent are
	// indistinguishable so another collection's IDs are never probed.
	return offlineDependencyConflict(offlineTagRecordType, parentID, offlineTagReasonMissing, selection)
}

//nolint:gocyclo // addressed offline tag command validation and conflict reporting stay in one transaction handler
func handleOfflineTagCreate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineTagCreatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{offlinePreconditionTagIDAbsent: true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.TagID == uuid.Nil {
		return offlineRejected("invalid_request", "tagId_required"), nil
	}
	if err := validateOfflineTagValues(payload.Name, payload.Description, payload.Color, payload.Icon); err != nil {
		return offlineRejected("invalid_request", err.Error()), nil
	}
	parentID := uuid.Nil
	if payload.ParentID != nil {
		parentID = *payload.ParentID
	}

	exists, err := c.tx.Tag.Query().
		Where(tag.ID(payload.TagID), tag.HasGroupWith(group.ID(c.gid))).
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
		for i := range snapshot.Tags {
			if snapshot.Tags[i].ID == payload.TagID {
				v := snapshot.Tags[i].Version
				version = &v
				selection.TagIDs = []uuid.UUID{payload.TagID}
				break
			}
		}
		return offlineConflict(
			"record_id_conflict",
			"record_id_conflict",
			[]OfflineCommandConflict{{
				RecordType:     offlineTagRecordType,
				RecordID:       payload.TagID,
				Field:          offlineTagFieldExists,
				Expected:       false,
				Current:        true,
				CurrentVersion: version,
			}},
			selection,
		), nil
	}

	tagRepo := &TagRepository{db: c.tx.Client()}

	const createSavepoint = "offline_command_tag_create"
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
	// Keep the client ID for the row; createWithID validates the parent again
	// against the same transaction state and does not publish before commit.
	if _, err := tagRepo.createWithID(c.ctx, c.gid, payload.TagID, TagCreate{
		Name:        payload.Name,
		Description: payload.Description,
		Color:       payload.Color,
		Icon:        payload.Icon,
		ParentID:    parentID,
	}); err != nil {
		if ent.IsConstraintError(err) {
			if rbErr := rollbackCreate(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return offlineConflict(
				"record_id_conflict",
				"record_id_conflict",
				[]OfflineCommandConflict{{
					RecordType:     offlineTagRecordType,
					RecordID:       payload.TagID,
					Field:          offlineTagFieldExists,
					Expected:       false,
					Current:        true,
					CurrentVersion: nil,
				}},
				offlineRecordSelection{},
			), nil
		}
		if errors.Is(err, ErrTagParentNotFound) || errors.Is(err, ErrTagMaxDepth) {
			if rbErr := rollbackCreate(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			if errors.Is(err, ErrTagParentNotFound) {
				return offlineTagParentConflictResult(parentID, offlineRecordSelection{}), nil
			}
			return offlineRejected("rule_violation", offlineTagReasonDepth), nil
		}
		return offlineCommandApplyResult{}, err
	}
	if _, err := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+createSavepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}

	selection := offlineRecordSelection{TagIDs: []uuid.UUID{payload.TagID}}
	if parentID != uuid.Nil {
		selection.TagIDs = append(selection.TagIDs, parentID)
	}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		TagChanged:      true,
		RecordSelection: selection,
	}, nil
}

//nolint:gocyclo // addressed offline tag command validation and conflict reporting stay in one transaction handler
func handleOfflineTagUpdate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineTagUpdatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{offlinePreconditionTagExists: true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.TagID == uuid.Nil {
		return offlineRejected("invalid_request", "tagId_required"), nil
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

	desired := offlineTagPatchFields{}
	desiredParent := uuid.Nil
	desiredParentSet := false
	desiredStrings := map[string]string{}
	for _, field := range setKeys {
		raw := payload.Set[field]
		switch field {
		case "name":
			value, parseErr := parseOfflineTagString(raw, field)
			if parseErr != nil {
				return offlineRejected("invalid_request", "invalid_value"), nil
			}
			if !validateOfflineName(value) {
				return offlineRejected("invalid_request", "invalid_name"), nil
			}
			desiredStrings[field] = value
			desired.name = &value
		case offlineFieldDescription:
			value, parseErr := parseOfflineTagString(raw, field)
			if parseErr != nil || utf8.RuneCountInString(value) > offlineTagDescriptionMax {
				return offlineRejected("invalid_request", "invalid_value"), nil
			}
			desiredStrings[field] = value
			desired.description = &value
		case offlineFieldColor:
			value, parseErr := parseOfflineTagString(raw, field)
			if parseErr != nil || utf8.RuneCountInString(value) > offlineTagColorMax {
				return offlineRejected("invalid_request", "invalid_value"), nil
			}
			desiredStrings[field] = value
			desired.color = &value
		case "icon":
			value, parseErr := parseOfflineTagString(raw, field)
			if parseErr != nil || utf8.RuneCountInString(value) > offlineTagIconMax {
				return offlineRejected("invalid_request", "invalid_value"), nil
			}
			desiredStrings[field] = value
			desired.icon = &value
		case offlineTagFieldParentID:
			value, parseErr := parseOfflineTagParent(raw)
			if parseErr != nil {
				return offlineRejected("invalid_request", "invalid_value"), nil
			}
			desiredParent = value
			desiredParentSet = true
		default:
			return offlineRejected("invalid_request", "unsupported_field"), nil
		}
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	var current *OfflineSnapshotTag
	for i := range snapshot.Tags {
		if snapshot.Tags[i].ID == payload.TagID {
			copyValue := snapshot.Tags[i]
			current = &copyValue
			break
		}
	}
	targetSelection := offlineRecordSelection{TagIDs: []uuid.UUID{payload.TagID}}
	if current == nil {
		return offlineConflict(
			"record_missing",
			"record_missing",
			[]OfflineCommandConflict{{
				RecordType:     offlineTagRecordType,
				RecordID:       payload.TagID,
				Field:          offlineTagFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}},
			offlineRecordSelection{},
		), nil
	}

	currentStrings := map[string]string{
		"name":                  current.Name,
		offlineFieldDescription: current.Description,
		offlineFieldColor:       current.Color,
		"icon":                  current.Icon,
	}
	currentParent := current.ParentID
	if currentParent == uuid.Nil {
		// Snapshot uses the nil UUID for a root tag.
		currentParent = uuid.Nil
	}
	conflicts := make([]OfflineCommandConflict, 0)
	changed := false
	apply := offlineTagPatchFields{}
	for _, field := range setKeys {
		if field == offlineTagFieldParentID {
			if !desiredParentSet || desiredParent == currentParent {
				continue
			}
			if _, ok := payload.Expected[field]; !ok {
				return offlineRejected("invalid_request", "expected_value_required"), nil
			}
			expectedParent, parseErr := parseOfflineTagParent(payload.Expected[field])
			if parseErr != nil {
				return offlineRejected("invalid_request", "invalid_expected"), nil
			}
			if expectedParent != currentParent {
				conflicts = append(conflicts, OfflineCommandConflict{
					RecordType:     offlineTagRecordType,
					RecordID:       payload.TagID,
					Field:          field,
					Expected:       expectedParent.String(),
					Current:        currentParent.String(),
					CurrentVersion: &current.Version,
				})
				continue
			}
			parentCopy := desiredParent
			apply.parentID = &parentCopy
			changed = true
			continue
		}
		desiredValue := desiredStrings[field]
		if desiredValue == currentStrings[field] {
			continue
		}
		if _, ok := payload.Expected[field]; !ok {
			return offlineRejected("invalid_request", "expected_value_required"), nil
		}
		expectedValue, parseErr := parseOfflineTagString(payload.Expected[field], field)
		if parseErr != nil {
			return offlineRejected("invalid_request", "invalid_expected"), nil
		}
		if expectedValue != currentStrings[field] {
			conflicts = append(conflicts, OfflineCommandConflict{
				RecordType:     offlineTagRecordType,
				RecordID:       payload.TagID,
				Field:          field,
				Expected:       expectedValue,
				Current:        currentStrings[field],
				CurrentVersion: &current.Version,
			})
			continue
		}
		valueCopy := desiredValue
		switch field {
		case "name":
			apply.name = &valueCopy
		case offlineFieldDescription:
			apply.description = &valueCopy
		case offlineFieldColor:
			apply.color = &valueCopy
		case "icon":
			apply.icon = &valueCopy
		}
		changed = true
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

	tagRepo := &TagRepository{db: c.tx.Client()}
	if _, err := tagRepo.updateFields(c.ctx, c.gid, payload.TagID, tagFieldPatch{
		Name:        apply.name,
		Description: apply.description,
		Color:       apply.color,
		Icon:        apply.icon,
		ParentID:    apply.parentID,
	}); err != nil {
		switch {
		case errors.Is(err, ErrTagParentNotFound):
			return offlineTagParentConflictResult(*apply.parentID, targetSelection), nil
		case errors.Is(err, ErrTagCycle):
			return offlineRejected("rule_violation", offlineTagReasonCycle), nil
		case errors.Is(err, ErrTagMaxDepth):
			return offlineRejected("rule_violation", offlineTagReasonDepth), nil
		default:
			return offlineCommandApplyResult{}, err
		}
	}

	selection := offlineRecordSelection{TagIDs: []uuid.UUID{payload.TagID}}
	if currentParent != uuid.Nil {
		selection.TagIDs = append(selection.TagIDs, currentParent)
	}
	if apply.parentID != nil && *apply.parentID != uuid.Nil && *apply.parentID != currentParent {
		selection.TagIDs = append(selection.TagIDs, *apply.parentID)
	}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		TagChanged:      true,
		RecordSelection: selection,
	}, nil
}

//nolint:gocyclo // addressed offline tag command validation and conflict reporting stay in one transaction handler
func handleOfflineTagDelete(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineTagDeletePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{offlinePreconditionTagExists: true}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.TagID == uuid.Nil {
		return offlineRejected("invalid_request", "tagId_required"), nil
	}
	if payload.ExpectedVersion == "" {
		return offlineRejected("invalid_request", "expectedVersion_required"), nil
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	var current *OfflineSnapshotTag
	for i := range snapshot.Tags {
		if snapshot.Tags[i].ID == payload.TagID {
			copyValue := snapshot.Tags[i]
			current = &copyValue
			break
		}
	}
	if current == nil {
		return offlineConflict(
			"record_missing",
			"record_missing",
			[]OfflineCommandConflict{{
				RecordType:     offlineTagRecordType,
				RecordID:       payload.TagID,
				Field:          offlineTagFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}},
			offlineRecordSelection{},
		), nil
	}
	targetSelection := offlineRecordSelection{TagIDs: []uuid.UUID{payload.TagID}}
	if payload.ExpectedVersion != current.Version {
		return offlineConflict(
			"precondition_conflict",
			offlineTagReasonVersion,
			[]OfflineCommandConflict{{
				RecordType:     offlineTagRecordType,
				RecordID:       payload.TagID,
				Field:          offlineTagFieldVersion,
				Expected:       payload.ExpectedVersion,
				Current:        current.Version,
				CurrentVersion: &current.Version,
			}},
			targetSelection,
		), nil
	}

	selection := offlineRecordSelection{}
	if current.ParentID != uuid.Nil {
		selection.TagIDs = append(selection.TagIDs, current.ParentID)
	}
	for _, tagRecord := range snapshot.Tags {
		if tagRecord.ParentID == payload.TagID {
			selection.TagIDs = append(selection.TagIDs, tagRecord.ID)
		}
	}
	for _, entityRecord := range snapshot.Entities {
		for _, tagID := range entityRecord.TagIDs {
			if tagID == payload.TagID {
				selection.EntityIDs = append(selection.EntityIDs, entityRecord.ID)
				break
			}
		}
	}

	if _, err := c.tx.Tag.Delete().
		Where(tag.ID(payload.TagID), tag.HasGroupWith(group.ID(c.gid))).
		Exec(c.ctx); err != nil {
		return offlineCommandApplyResult{}, err
	}

	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		TagChanged:      true,
		RecordSelection: selection,
		Removed: &OfflineCommandRemovedRecords{
			Entities:           []uuid.UUID{},
			Tags:               []uuid.UUID{payload.TagID},
			EntityTypes:        []uuid.UUID{},
			Templates:          []uuid.UUID{},
			MaintenanceEntries: []uuid.UUID{},
			Attachments:        []uuid.UUID{},
		},
	}, nil
}
