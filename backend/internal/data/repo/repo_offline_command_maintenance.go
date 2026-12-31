package repo

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/maintenanceentry"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

const (
	offlineMaintenanceRecordType       = "maintenanceEntry"
	offlineMaintenanceDescriptionLimit = 2500
	offlineMaintenanceFieldCompleted   = "completedDate"
	offlineMaintenanceFieldScheduled   = "scheduledDate"
	offlineMaintenanceFieldName        = "name"
	offlineMaintenanceFieldDescription = "description"
	offlineMaintenanceFieldCost        = "cost"
)

var (
	errOfflineMaintenanceNameInvalid = errors.New(
		"name must be non-empty and at most 255 characters",
	)
	errOfflineMaintenanceDescriptionTooLong = errors.New(
		"description must be at most 2500 characters",
	)
	errOfflineMaintenanceCostInvalid  = errors.New("cost must be a finite number")
	errOfflineMaintenanceDatesInvalid = errors.New(
		"either completedDate or scheduledDate must be set",
	)
)

type offlineMaintenanceCreatePayload struct {
	MaintenanceID uuid.UUID `json:"maintenanceId"`
	EntityID      uuid.UUID `json:"entityId"`
	CompletedDate *string   `json:"completedDate"`
	ScheduledDate *string   `json:"scheduledDate"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Cost          string    `json:"cost"`
}

type offlineMaintenanceDeletePayload struct {
	MaintenanceID   uuid.UUID `json:"maintenanceId"`
	ExpectedVersion string    `json:"expectedVersion"`
}

type offlineMaintenanceFields struct {
	CompletedDate *string
	ScheduledDate *string
	Name          string
	Description   string
	Cost          float64
	CostText      string
}

type offlineMaintenanceFieldCodec struct {
	parse func(json.RawMessage) (any, error)
	get   func(offlineMaintenanceFields) any
	set   func(*offlineMaintenanceFields, json.RawMessage) error
}

func offlineMaintenanceDateCodec(
	get func(offlineMaintenanceFields) *string,
	set func(*offlineMaintenanceFields, *string),
) offlineMaintenanceFieldCodec {
	return offlineMaintenanceFieldCodec{
		parse: func(raw json.RawMessage) (any, error) {
			value, err := offlineMaintenanceDateValue(raw)
			if err != nil || value == nil {
				return nil, err
			}
			return *value, nil
		},
		get: func(values offlineMaintenanceFields) any {
			value := get(values)
			if value == nil {
				return nil
			}
			return *value
		},
		set: func(values *offlineMaintenanceFields, raw json.RawMessage) error {
			value, err := offlineMaintenanceDateValue(raw)
			if err != nil {
				return err
			}
			set(values, value)
			return nil
		},
	}
}

func offlineMaintenanceStringCodec(
	field string,
	get func(offlineMaintenanceFields) string,
	set func(*offlineMaintenanceFields, string),
) offlineMaintenanceFieldCodec {
	return offlineMaintenanceFieldCodec{
		parse: func(raw json.RawMessage) (any, error) {
			return offlineMaintenanceStringValue(raw, field)
		},
		get: func(values offlineMaintenanceFields) any {
			return get(values)
		},
		set: func(values *offlineMaintenanceFields, raw json.RawMessage) error {
			value, err := offlineMaintenanceStringValue(raw, field)
			if err != nil {
				return err
			}
			set(values, value)
			return nil
		},
	}
}

var offlineMaintenanceFieldCodecs = map[string]offlineMaintenanceFieldCodec{
	offlineMaintenanceFieldCompleted: offlineMaintenanceDateCodec(
		func(values offlineMaintenanceFields) *string { return values.CompletedDate },
		func(values *offlineMaintenanceFields, value *string) { values.CompletedDate = value },
	),
	offlineMaintenanceFieldScheduled: offlineMaintenanceDateCodec(
		func(values offlineMaintenanceFields) *string { return values.ScheduledDate },
		func(values *offlineMaintenanceFields, value *string) { values.ScheduledDate = value },
	),
	offlineMaintenanceFieldName: offlineMaintenanceStringCodec(
		offlineMaintenanceFieldName,
		func(values offlineMaintenanceFields) string { return values.Name },
		func(values *offlineMaintenanceFields, value string) { values.Name = value },
	),
	offlineMaintenanceFieldDescription: offlineMaintenanceStringCodec(
		offlineMaintenanceFieldDescription,
		func(values offlineMaintenanceFields) string { return values.Description },
		func(values *offlineMaintenanceFields, value string) { values.Description = value },
	),
	offlineMaintenanceFieldCost: {
		parse: func(raw json.RawMessage) (any, error) {
			value, err := offlineMaintenanceStringValue(raw, offlineMaintenanceFieldCost)
			if err != nil {
				return nil, err
			}
			_, normalized, err := parseOfflineMaintenanceCost(value)
			if err != nil {
				return nil, err
			}
			return normalized, nil
		},
		get: func(values offlineMaintenanceFields) any { return values.CostText },
		set: func(values *offlineMaintenanceFields, raw json.RawMessage) error {
			rawCost, err := offlineMaintenanceStringValue(raw, offlineMaintenanceFieldCost)
			if err != nil {
				return err
			}
			cost, costText, err := parseOfflineMaintenanceCost(rawCost)
			if err != nil {
				return err
			}
			values.Cost = cost
			values.CostText = costText
			return nil
		},
	},
}

func offlineMaintenanceRecordMissing(id uuid.UUID, selection offlineRecordSelection) offlineCommandApplyResult {
	return offlineRecordMissingConflict(offlineMaintenanceRecordType, id, selection)
}

func offlineMaintenanceVersionMismatch(
	recordID uuid.UUID,
	expected, current string,
	selection offlineRecordSelection,
) offlineCommandApplyResult {
	version := current
	return offlineConflict(
		"precondition_conflict",
		"version_mismatch",
		[]OfflineCommandConflict{{
			RecordType:     offlineMaintenanceRecordType,
			RecordID:       recordID,
			Field:          offlineConflictFieldVersion,
			Expected:       expected,
			Current:        current,
			CurrentVersion: &version,
		}},
		selection,
	)
}

func validateOfflineMaintenanceValues(values offlineMaintenanceFields) error {
	if !validateOfflineName(values.Name) {
		return errOfflineMaintenanceNameInvalid
	}
	if utf8.RuneCountInString(values.Description) > offlineMaintenanceDescriptionLimit {
		return errOfflineMaintenanceDescriptionTooLong
	}
	if math.IsNaN(values.Cost) || math.IsInf(values.Cost, 0) {
		return errOfflineMaintenanceCostInvalid
	}
	if values.CompletedDate == nil && values.ScheduledDate == nil {
		return errOfflineMaintenanceDatesInvalid
	}
	return nil
}

func normalizeOfflineMaintenanceDate(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*raw)
	parsed, err := parseOfflineDate(&trimmed)
	if err != nil {
		return nil, errors.New("date must be YYYY-MM-DD or null")
	}
	if parsed.Time().IsZero() {
		return nil, nil
	}
	formatted := parsed.String()
	return &formatted, nil
}

func offlineMaintenanceDateForStorage(raw *string) types.Date {
	if raw == nil {
		return types.Date{}
	}
	return types.DateFromString(*raw)
}

func parseOfflineMaintenanceCost(raw string) (float64, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		trimmed = "0"
	}
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, "", errors.New("cost must be a decimal string")
	}
	return value, strconv.FormatFloat(value, 'f', -1, 64), nil
}

func offlineMaintenanceDateValue(raw json.RawMessage) (*string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, errors.New("date must be YYYY-MM-DD or null")
	}
	return normalizeOfflineMaintenanceDate(&value)
}

func offlineMaintenanceStringValue(raw json.RawMessage, field string) (string, error) {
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

func parseOfflineMaintenanceFieldValue(field string, raw json.RawMessage) (any, error) {
	codec, ok := offlineMaintenanceFieldCodecs[field]
	if !ok {
		return nil, errors.New("unsupported maintenance field " + field)
	}
	return codec.parse(raw)
}

func offlineMaintenanceValuesFromSnapshot(entry *OfflineSnapshotMaintenanceEntry) (offlineMaintenanceFields, error) {
	cost, costText, err := parseOfflineMaintenanceCost(entry.Cost)
	if err != nil {
		return offlineMaintenanceFields{}, err
	}
	return offlineMaintenanceFields{
		CompletedDate: entry.CompletedDate,
		ScheduledDate: entry.ScheduledDate,
		Name:          entry.Name,
		Description:   entry.Description,
		Cost:          cost,
		CostText:      costText,
	}, nil
}

func offlineMaintenanceValueForField(values offlineMaintenanceFields, field string) any {
	codec, ok := offlineMaintenanceFieldCodecs[field]
	if !ok {
		return nil
	}
	return codec.get(values)
}

func offlineMaintenanceValuesEqual(current, desired any) bool {
	if current == nil || desired == nil {
		return current == nil && desired == nil
	}
	return current == desired
}

func offlineMaintenanceSetField(values *offlineMaintenanceFields, field string, raw json.RawMessage) error {
	codec, ok := offlineMaintenanceFieldCodecs[field]
	if !ok {
		return errors.New("unsupported maintenance field " + field)
	}
	return codec.set(values, raw)
}

func findOfflineSnapshotMaintenance(
	snapshot OfflineCollectionSnapshot,
	id uuid.UUID,
) *OfflineSnapshotMaintenanceEntry {
	for i := range snapshot.MaintenanceEntries {
		if snapshot.MaintenanceEntries[i].ID == id {
			return &snapshot.MaintenanceEntries[i]
		}
	}
	return nil
}

func offlineMaintenanceSelection(entry *OfflineSnapshotMaintenanceEntry) offlineRecordSelection {
	selection := offlineRecordSelection{}
	if entry == nil {
		return selection
	}
	selection.MaintenanceEntryIDs = []uuid.UUID{entry.ID}
	if entry.EntityID != uuid.Nil {
		selection.EntityIDs = []uuid.UUID{entry.EntityID}
	}
	return selection
}

func offlineMaintenanceParentSelection(entityID uuid.UUID) offlineRecordSelection {
	if entityID == uuid.Nil {
		return offlineRecordSelection{}
	}
	return offlineRecordSelection{EntityIDs: []uuid.UUID{entityID}}
}

func offlineMaintenanceEntityMissing(entityID uuid.UUID) offlineCommandApplyResult {
	return offlineRecordMissingConflict(
		offlineEntityRecordType,
		entityID,
		offlineMaintenanceParentSelection(entityID),
	)
}

//nolint:gocyclo // strict create payload validation, duplicate ID conflict and atomic insert stay together
func handleOfflineMaintenanceCreate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineMaintenanceCreatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(
		envelope.Preconditions,
		map[string]bool{"entityExists": true, "maintenanceIdAbsent": true},
	); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.MaintenanceID == uuid.Nil || payload.EntityID == uuid.Nil {
		return offlineRejected("invalid_request", "maintenanceId_and_entityId_required"), nil
	}
	completedDate, err := normalizeOfflineMaintenanceDate(payload.CompletedDate)
	if err != nil {
		return offlineRejected("invalid_request", "invalid_completedDate"), nil
	}
	scheduledDate, err := normalizeOfflineMaintenanceDate(payload.ScheduledDate)
	if err != nil {
		return offlineRejected("invalid_request", "invalid_scheduledDate"), nil
	}
	cost, costText, err := parseOfflineMaintenanceCost(payload.Cost)
	if err != nil {
		return offlineRejected("invalid_request", "invalid_cost"), nil
	}
	values := offlineMaintenanceFields{
		CompletedDate: completedDate,
		ScheduledDate: scheduledDate,
		Name:          payload.Name,
		Description:   payload.Description,
		Cost:          cost,
		CostText:      costText,
	}
	if err := validateOfflineMaintenanceValues(values); err != nil {
		return offlineRejected("invalid_request", maintenanceValidationReason(err)), nil
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	target := findOfflineSnapshotEntity(snapshot, payload.EntityID)
	if target == nil {
		return offlineMaintenanceEntityMissing(payload.EntityID), nil
	}
	if existing := findOfflineSnapshotMaintenance(snapshot, payload.MaintenanceID); existing != nil {
		selection := offlineMaintenanceSelection(existing)
		// Include the conflict target even if its entity is outside the snapshot
		// selection; both records describe the existing ID.
		return offlineConflict(
			"record_id_conflict",
			"record_id_conflict",
			[]OfflineCommandConflict{{
				RecordType:     offlineMaintenanceRecordType,
				RecordID:       payload.MaintenanceID,
				Field:          offlineConflictFieldExists,
				Expected:       false,
				Current:        true,
				CurrentVersion: &existing.Version,
			}},
			selection,
		), nil
	}

	completed := offlineMaintenanceDateForStorage(completedDate)
	scheduled := offlineMaintenanceDateForStorage(scheduledDate)
	createdEntry, err := c.tx.MaintenanceEntry.Create().
		SetID(payload.MaintenanceID).
		SetEntityID(payload.EntityID).
		SetDate(completed.Time()).
		SetScheduledDate(scheduled.Time()).
		SetName(values.Name).
		SetDescription(values.Description).
		SetCost(values.Cost).
		Save(c.ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			// A concurrent create or entity delete may have committed after the
			// snapshot read; the retryable transaction lock makes this rare, and
			// the next call reports the authoritative conflict either way.
			return offlineConflict(
				"record_id_conflict",
				"record_id_conflict",
				[]OfflineCommandConflict{{
					RecordType: offlineMaintenanceRecordType,
					RecordID:   payload.MaintenanceID,
					Field:      offlineConflictFieldExists,
					Expected:   false,
					Current:    true,
				}},
				offlineMaintenanceParentSelection(payload.EntityID),
			), nil
		}
		return offlineCommandApplyResult{}, err
	}
	newSnapshot := maintenanceHistorySnapshotFromRow(createdEntry)
	changes := appendMaintenanceHistoryChange(nil, nil, &newSnapshot)
	if err := recordRelatedEntityHistory(c.ctx, c.tx, c.gid, payload.EntityID, changes); err != nil {
		return offlineCommandApplyResult{}, err
	}

	return offlineCommandApplyResult{
		Status:  offlineCommandStatusApplied,
		Changed: true,
		RecordSelection: offlineRecordSelection{
			EntityIDs:           []uuid.UUID{payload.EntityID},
			MaintenanceEntryIDs: []uuid.UUID{payload.MaintenanceID},
		},
	}, nil
}

func maintenanceValidationReason(err error) string {
	switch {
	case errors.Is(err, errOfflineMaintenanceDatesInvalid):
		return "maintenance_dates_required"
	case errors.Is(err, errOfflineMaintenanceCostInvalid):
		return "invalid_cost"
	case errors.Is(err, errOfflineMaintenanceDescriptionTooLong):
		return "description_too_long"
	default:
		return "invalid_name"
	}
}

type offlineMaintenanceUpdatePayload struct {
	MaintenanceID   uuid.UUID
	Set             map[string]json.RawMessage
	Expected        map[string]json.RawMessage
	ExpectedVersion string
	Fields          map[string]json.RawMessage
}

func parseOfflineMaintenanceUpdatePayload(raw json.RawMessage) (offlineMaintenanceUpdatePayload, error) {
	var top map[string]json.RawMessage
	if err := decodeOfflineStrictJSON(raw, &top); err != nil {
		return offlineMaintenanceUpdatePayload{}, err
	}
	var payload offlineMaintenanceUpdatePayload
	payload.Fields = map[string]json.RawMessage{}
	allowed := map[string]bool{
		"maintenanceId":   true,
		"set":             true,
		"expected":        true,
		"expectedVersion": true,
		"completedDate":   true,
		"scheduledDate":   true,
		"name":            true,
		"description":     true,
		"cost":            true,
	}
	for key, rawValue := range top {
		if !allowed[key] {
			return payload, errors.New("unexpected field " + key)
		}
		switch key {
		case "maintenanceId":
			var parsed uuid.UUID
			if err := json.Unmarshal(rawValue, &parsed); err != nil || parsed == uuid.Nil {
				return payload, errors.New("maintenanceId must be a UUID")
			}
			payload.MaintenanceID = parsed
		case "set":
			var value map[string]json.RawMessage
			if err := json.Unmarshal(rawValue, &value); err != nil || value == nil {
				return payload, errors.New("set must be an object")
			}
			payload.Set = value
		case "expected":
			var value map[string]json.RawMessage
			if err := json.Unmarshal(rawValue, &value); err != nil || value == nil {
				return payload, errors.New("expected must be an object")
			}
			payload.Expected = value
		case "expectedVersion":
			var value string
			if err := json.Unmarshal(rawValue, &value); err != nil || strings.TrimSpace(value) == "" {
				return payload, errors.New("expectedVersion must be a non-empty string")
			}
			payload.ExpectedVersion = value
		default:
			payload.Fields[key] = rawValue
		}
	}
	if payload.MaintenanceID == uuid.Nil {
		return payload, errors.New("maintenanceId is required")
	}
	addressed := payload.Set != nil || payload.Expected != nil
	replacement := payload.ExpectedVersion != "" || len(payload.Fields) > 0
	if addressed && replacement {
		return payload, errors.New("cannot mix addressed fields with whole replacement")
	}
	if addressed {
		if payload.Set == nil || payload.Expected == nil {
			return payload, errors.New("set and expected are both required")
		}
		if len(payload.Set) == 0 {
			return payload, errors.New("set must not be empty")
		}
		if len(payload.Set) != len(payload.Expected) {
			return payload, errors.New("expected must match set fields")
		}
		for field := range payload.Set {
			if _, ok := offlineMaintenanceFieldCodecs[field]; !ok {
				return payload, errors.New("unsupported maintenance field " + field)
			}
			if _, ok := payload.Expected[field]; !ok {
				return payload, errors.New("expected must match set fields")
			}
		}
		return payload, nil
	}
	if payload.ExpectedVersion == "" {
		return payload, errors.New("expectedVersion is required")
	}
	return payload, nil
}

func offlineMaintenanceReplacementValues(fields map[string]json.RawMessage) (offlineMaintenanceFields, error) {
	values := offlineMaintenanceFields{CostText: "0"}
	for field, raw := range fields {
		if err := offlineMaintenanceSetField(&values, field, raw); err != nil {
			return offlineMaintenanceFields{}, err
		}
	}
	return values, nil
}

func applyOfflineMaintenanceUpdate(
	c *offlineCommandTxContext,
	maintenanceID uuid.UUID,
	values offlineMaintenanceFields,
) error {
	current, err := c.tx.MaintenanceEntry.Query().
		Where(
			maintenanceentry.ID(maintenanceID),
			maintenanceentry.HasEntityWith(
				entity.HasGroupWith(group.ID(c.gid)),
			),
		).
		Only(c.ctx)
	if err != nil {
		return err
	}
	completed := offlineMaintenanceDateForStorage(values.CompletedDate)
	scheduled := offlineMaintenanceDateForStorage(values.ScheduledDate)
	affected, err := c.tx.MaintenanceEntry.Update().
		Where(
			maintenanceentry.ID(maintenanceID),
			maintenanceentry.HasEntityWith(
				entity.HasGroupWith(group.ID(c.gid)),
			),
		).
		SetDate(completed.Time()).
		SetScheduledDate(scheduled.Time()).
		SetName(values.Name).
		SetDescription(values.Description).
		SetCost(values.Cost).
		Save(c.ctx)
	if err != nil {
		return err
	}
	if affected == 0 {
		return &ent.NotFoundError{}
	}
	updated, err := c.tx.MaintenanceEntry.Query().
		Where(
			maintenanceentry.ID(maintenanceID),
			maintenanceentry.HasEntityWith(
				entity.HasGroupWith(group.ID(c.gid)),
			),
		).
		Only(c.ctx)
	if err != nil {
		return err
	}
	before := maintenanceHistorySnapshotFromRow(current)
	after := maintenanceHistorySnapshotFromRow(updated)
	changes := appendMaintenanceHistoryChange(nil, &before, &after)
	return recordRelatedEntityHistory(c.ctx, c.tx, c.gid, current.EntityID, changes)
}

//nolint:gocyclo // addressed/whole update forms, validation, conflict reporting and apply stay atomic
func handleOfflineMaintenanceUpdate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	payload, err := parseOfflineMaintenanceUpdatePayload(envelope.Payload)
	if err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(
		envelope.Preconditions,
		map[string]bool{"maintenanceExists": true},
	); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	currentEntry := findOfflineSnapshotMaintenance(snapshot, payload.MaintenanceID)
	if currentEntry == nil {
		return offlineMaintenanceRecordMissing(payload.MaintenanceID, offlineRecordSelection{}), nil
	}
	selection := offlineMaintenanceSelection(currentEntry)
	if findOfflineSnapshotEntity(snapshot, currentEntry.EntityID) == nil {
		return offlineMaintenanceEntityMissing(currentEntry.EntityID), nil
	}
	currentValues, err := offlineMaintenanceValuesFromSnapshot(currentEntry)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}

	addressed := payload.Set != nil
	var finalValues offlineMaintenanceFields
	if addressed {
		finalValues = currentValues
		fields := make([]string, 0, len(payload.Set))
		for field := range payload.Set {
			fields = append(fields, field)
		}
		sort.Strings(fields)
		conflicts := make([]OfflineCommandConflict, 0)
		changed := false
		for _, field := range fields {
			desired, parseErr := parseOfflineMaintenanceFieldValue(field, payload.Set[field])
			if parseErr != nil {
				return offlineRejected("invalid_request", "invalid_"+field), nil
			}
			current := offlineMaintenanceValueForField(currentValues, field)
			if offlineMaintenanceValuesEqual(current, desired) {
				continue
			}
			expected, parseErr := parseOfflineMaintenanceFieldValue(field, payload.Expected[field])
			if parseErr != nil {
				return offlineRejected("invalid_request", "invalid_expected_"+field), nil
			}
			if !offlineMaintenanceValuesEqual(current, expected) {
				version := currentEntry.Version
				conflicts = append(conflicts, OfflineCommandConflict{
					RecordType:     offlineMaintenanceRecordType,
					RecordID:       payload.MaintenanceID,
					Field:          field,
					Expected:       expected,
					Current:        current,
					CurrentVersion: &version,
				})
				continue
			}
			if err := offlineMaintenanceSetField(&finalValues, field, payload.Set[field]); err != nil {
				return offlineRejected("invalid_request", "invalid_"+field), nil
			}
			changed = true
		}
		if len(conflicts) > 0 {
			return offlineConflict("precondition_conflict", "field_mismatch", conflicts, selection), nil
		}
		if err := validateOfflineMaintenanceValues(finalValues); err != nil {
			return offlineRejected("invalid_request", maintenanceValidationReason(err)), nil
		}
		if !changed {
			return offlineCommandApplyResult{
				Status:          offlineCommandStatusUnchanged,
				RecordSelection: selection,
			}, nil
		}
	} else {
		if payload.ExpectedVersion != currentEntry.Version {
			return offlineMaintenanceVersionMismatch(
				payload.MaintenanceID,
				payload.ExpectedVersion,
				currentEntry.Version,
				selection,
			), nil
		}
		replacement, parseErr := offlineMaintenanceReplacementValues(payload.Fields)
		if parseErr != nil {
			return offlineRejected("invalid_request", "invalid_payload"), nil
		}
		if err := validateOfflineMaintenanceValues(replacement); err != nil {
			return offlineRejected("invalid_request", maintenanceValidationReason(err)), nil
		}
		finalValues = replacement
		unchanged := true
		for field := range offlineMaintenanceFieldCodecs {
			if !offlineMaintenanceValuesEqual(
				offlineMaintenanceValueForField(currentValues, field),
				offlineMaintenanceValueForField(replacement, field),
			) {
				unchanged = false
				break
			}
		}
		if unchanged {
			return offlineCommandApplyResult{
				Status:          offlineCommandStatusUnchanged,
				RecordSelection: selection,
			}, nil
		}
	}

	if err := applyOfflineMaintenanceUpdate(c, payload.MaintenanceID, finalValues); err != nil {
		if ent.IsNotFound(err) {
			return offlineMaintenanceRecordMissing(payload.MaintenanceID, offlineRecordSelection{}), nil
		}
		return offlineCommandApplyResult{}, err
	}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: selection,
	}, nil
}

//nolint:gocyclo // delete validation, scoped removal and updated parent result stay atomic
func handleOfflineMaintenanceDelete(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineMaintenanceDeletePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(
		envelope.Preconditions,
		map[string]bool{"maintenanceExists": true},
	); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.MaintenanceID == uuid.Nil || strings.TrimSpace(payload.ExpectedVersion) == "" {
		return offlineRejected("invalid_request", "invalid_delete_payload"), nil
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	currentEntry := findOfflineSnapshotMaintenance(snapshot, payload.MaintenanceID)
	if currentEntry == nil {
		return offlineMaintenanceRecordMissing(payload.MaintenanceID, offlineRecordSelection{}), nil
	}
	selection := offlineMaintenanceSelection(currentEntry)
	if currentEntry.Version != payload.ExpectedVersion {
		return offlineMaintenanceVersionMismatch(
			payload.MaintenanceID,
			payload.ExpectedVersion,
			currentEntry.Version,
			selection,
		), nil
	}
	currentRow, err := c.tx.MaintenanceEntry.Query().
		Where(
			maintenanceentry.ID(payload.MaintenanceID),
			maintenanceentry.HasEntityWith(
				entity.HasGroupWith(group.ID(c.gid)),
			),
		).
		Only(c.ctx)
	if ent.IsNotFound(err) {
		return offlineMaintenanceRecordMissing(payload.MaintenanceID, offlineRecordSelection{}), nil
	}
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	affected, err := c.tx.MaintenanceEntry.Delete().
		Where(
			maintenanceentry.ID(payload.MaintenanceID),
			maintenanceentry.HasEntityWith(
				entity.HasGroupWith(group.ID(c.gid)),
			),
		).
		Exec(c.ctx)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	if affected == 0 {
		return offlineMaintenanceRecordMissing(payload.MaintenanceID, offlineRecordSelection{}), nil
	}
	before := maintenanceHistorySnapshotFromRow(currentRow)
	changes := appendMaintenanceHistoryChange(nil, &before, nil)
	if err := recordRelatedEntityHistory(c.ctx, c.tx, c.gid, currentRow.EntityID, changes); err != nil {
		return offlineCommandApplyResult{}, err
	}
	removed := emptyOfflineRemovedRecords()
	removed.MaintenanceEntries = []uuid.UUID{payload.MaintenanceID}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		Removed:         &removed,
		RecordSelection: offlineRecordSelection{EntityIDs: []uuid.UUID{currentEntry.EntityID}},
	}, nil
}
