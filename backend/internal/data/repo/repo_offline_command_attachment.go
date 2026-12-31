package repo

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
)

const offlineAttachmentRecordType = "attachment"

type offlineAttachmentCreateFilePayload struct {
	AttachmentID           uuid.UUID       `json:"attachmentId"`
	EntityID               uuid.UUID       `json:"entityId"`
	AttachmentType         string          `json:"attachmentType"`
	Title                  string          `json:"title"`
	Primary                bool            `json:"primary"`
	MimeType               string          `json:"mimeType"`
	SizeBytes              int64           `json:"sizeBytes"`
	SHA256                 string          `json:"sha256"`
	ExpectedPrimaryPhotoID json.RawMessage `json:"expectedPrimaryPhotoId,omitempty"`
}

type offlineAttachmentCreateLinkPayload struct {
	AttachmentID   uuid.UUID `json:"attachmentId"`
	EntityID       uuid.UUID `json:"entityId"`
	SourceType     string    `json:"sourceType"`
	ExternalID     string    `json:"externalId"`
	Title          string    `json:"title"`
	AttachmentType string    `json:"attachmentType"`
}

type offlineAttachmentUpdatePayload struct {
	EntityID               uuid.UUID                  `json:"entityId"`
	AttachmentID           uuid.UUID                  `json:"attachmentId"`
	Set                    map[string]json.RawMessage `json:"set,omitempty"`
	Expected               map[string]json.RawMessage `json:"expected,omitempty"`
	Scalars                *offlineScalarPatch        `json:"scalars,omitempty"`
	Metadata               *offlineScalarPatch        `json:"metadata,omitempty"`
	ExpectedPrimaryPhotoID json.RawMessage            `json:"expectedPrimaryPhotoId,omitempty"`
}

type offlineAttachmentDeletePayload struct {
	EntityID        uuid.UUID `json:"entityId"`
	AttachmentID    uuid.UUID `json:"attachmentId"`
	ExpectedVersion string    `json:"expectedVersion"`
}

// precheckOfflineAttachmentUpload validates the exact staged file metadata
// against the createFile payload and selects the stored MIME type. It runs
// after the receipt lookup so replay/conflict semantics remain authoritative.
func precheckOfflineAttachmentUpload(
	envelope OfflineCommandEnvelope,
	upload *OfflineUploadStaging,
) string {
	if envelope.Type != offlineCommandTypeAttachmentCreateFile {
		return ""
	}
	if upload == nil {
		return "file_part_required"
	}
	var payload struct {
		SizeBytes int64  `json:"sizeBytes"`
		SHA256    string `json:"sha256"`
		MimeType  string `json:"mimeType"`
	}
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ""
	}
	if payload.SizeBytes != upload.sizeBytes {
		return "size_mismatch"
	}
	if payload.SHA256 != upload.sha256 {
		return "sha256_mismatch"
	}
	stored, ok := normalizeOfflineUploadMimeType(payload.MimeType, upload.detectedMimeType)
	if !ok {
		return "mime_type_mismatch"
	}
	upload.storedMimeType = stored
	return ""
}

func parseOfflineAttachmentType(raw string) (attachment.Type, bool) {
	switch attachment.Type(strings.ToLower(strings.TrimSpace(raw))) {
	case attachment.TypePhoto:
		return attachment.TypePhoto, true
	case attachment.TypeManual:
		return attachment.TypeManual, true
	case attachment.TypeWarranty:
		return attachment.TypeWarranty, true
	case attachment.TypeAttachment:
		return attachment.TypeAttachment, true
	case attachment.TypeReceipt:
		return attachment.TypeReceipt, true
	default:
		return "", false
	}
}

func parseOfflineJSONString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", false
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return "", false
	}
	return value, true
}

func parseOfflineJSONBool(raw json.RawMessage) (bool, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false, false
	}
	var value bool
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return false, false
	}
	return value, true
}

func parseOfflineOptionalUUIDField(raw json.RawMessage) (*uuid.UUID, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, true, nil
	}
	var value string
	if err := json.Unmarshal(trimmed, &value); err != nil {
		return nil, true, err
	}
	parsed, err := uuid.Parse(value)
	if err != nil || parsed == uuid.Nil {
		return nil, true, errors.New("expectedPrimaryPhotoId must be a UUID or null")
	}
	return &parsed, true, nil
}

func offlineUUIDValue(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return id.String()
}

func offlineUUIDsEqual(left, right *uuid.UUID) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func offlineLowerHexSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		switch {
		case char >= '0' && char <= '9':
		case char >= 'a' && char <= 'f':
		default:
			return false
		}
	}
	return true
}

func offlineMissingRecordConflict(
	recordType string,
	recordID uuid.UUID,
	currentSelection offlineRecordSelection,
) offlineCommandApplyResult {
	return offlineConflict(
		"record_missing",
		"record_missing",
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

func offlineAttachmentVersionByID(entity OfflineSnapshotEntity, attachmentID uuid.UUID) *string {
	for _, entry := range entity.Attachments {
		if entry.ID == attachmentID {
			version := entry.Version
			return &version
		}
	}
	return nil
}

func offlineEntityPrimaryPhotoID(entity OfflineSnapshotEntity) *uuid.UUID {
	for _, entry := range entity.Attachments {
		if entry.Kind != offlineAttachmentKindOriginal || entry.Type != attachment.TypePhoto.String() || !entry.Primary {
			continue
		}
		id := entry.ID
		return &id
	}
	return nil
}

func offlineEntityPhotoCount(entity OfflineSnapshotEntity) int {
	count := 0
	for _, entry := range entity.Attachments {
		if entry.Kind == offlineAttachmentKindOriginal && entry.Type == attachment.TypePhoto.String() {
			count++
		}
	}
	return count
}

func offlineAttachmentExistsConflict(
	c *offlineCommandTxContext,
	snapshot OfflineCollectionSnapshot,
	attachmentID uuid.UUID,
) (offlineCommandApplyResult, bool, error) {
	existing, err := c.tx.Attachment.Query().
		Where(
			attachment.ID(attachmentID),
			attachment.HasEntityWith(entity.HasGroupWith(group.ID(c.gid))),
		).
		WithEntity().
		Only(c.ctx)
	if ent.IsNotFound(err) {
		return offlineCommandApplyResult{}, false, nil
	}
	if err != nil {
		return offlineCommandApplyResult{}, false, err
	}
	parentID := uuid.Nil
	var version *string
	if existing.Edges.Entity != nil {
		parentID = existing.Edges.Entity.ID
		if parent := findOfflineSnapshotEntity(snapshot, parentID); parent != nil {
			version = offlineAttachmentVersionByID(*parent, attachmentID)
		}
	}
	return offlineRecordIDConflict(offlineAttachmentRecordType, attachmentID, parentID, version), true, nil
}

// handleOfflineAttachmentCreateFile stores a verified staged blob-backed
// attachment and its metadata in the same transaction as its receipt.
//
//nolint:gocyclo // strict payload, primary-race, quota and savepoint handling stay transactional
func handleOfflineAttachmentCreateFile(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineAttachmentCreateFilePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.AttachmentID == uuid.Nil || payload.EntityID == uuid.Nil {
		return offlineRejected("invalid_request", "entityId_and_attachmentId_required"), nil
	}
	if payload.SizeBytes < 0 || !offlineLowerHexSHA256(payload.SHA256) {
		return offlineRejected("invalid_request", "invalid_file_metadata"), nil
	}
	if strings.TrimSpace(payload.Title) == "" {
		return offlineRejected("invalid_request", "title_required"), nil
	}
	title := SanitizeAttachmentName(payload.Title)
	if strings.TrimSpace(title) == "" {
		return offlineRejected("invalid_request", "title_required"), nil
	}
	attachmentType, typeOK := parseOfflineAttachmentType(payload.AttachmentType)
	if strings.TrimSpace(payload.AttachmentType) == "" {
		attachmentType = InferAttachmentTypeFromName(title)
		typeOK = true
	}
	if !typeOK {
		return offlineRejected("invalid_request", "invalid_attachment_type"), nil
	}
	if payload.Primary && attachmentType != attachment.TypePhoto {
		return offlineRejected("invalid_request", "primary_requires_photo"), nil
	}
	upload := c.options.Upload
	if upload == nil {
		return offlineRejected("invalid_request", "file_part_required"), nil
	}
	if upload.storedMimeType == "" {
		stored, ok := normalizeOfflineUploadMimeType(payload.MimeType, upload.detectedMimeType)
		if !ok {
			return offlineRejected("invalid_request", "mime_type_mismatch"), nil
		}
		upload.storedMimeType = stored
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	parent := findOfflineSnapshotEntity(snapshot, payload.EntityID)
	if parent == nil {
		return offlineMissingRecordConflict(offlineEntityRecordType, payload.EntityID, offlineRecordSelection{}), nil
	}
	targetSelection := offlineRecordSelection{EntityIDs: []uuid.UUID{payload.EntityID}}
	if conflict, exists, lookupErr := offlineAttachmentExistsConflict(c, snapshot, payload.AttachmentID); lookupErr != nil {
		return offlineCommandApplyResult{}, lookupErr
	} else if exists {
		return conflict, nil
	}

	currentPrimary := offlineEntityPrimaryPhotoID(*parent)
	if payload.Primary {
		expectedPrimary, present, parseErr := parseOfflineOptionalUUIDField(payload.ExpectedPrimaryPhotoID)
		if !present {
			return offlineRejected("invalid_request", "expectedPrimaryPhotoId_required"), nil
		}
		if parseErr != nil {
			return offlineRejected("invalid_request", "invalid_expected_primary_photo_id"), nil
		}
		if !offlineUUIDsEqual(expectedPrimary, currentPrimary) {
			conflicts := []OfflineCommandConflict{{
				RecordType:     offlineEntityRecordType,
				RecordID:       payload.EntityID,
				Field:          "primaryPhotoId",
				Expected:       offlineUUIDValue(expectedPrimary),
				Current:        offlineUUIDValue(currentPrimary),
				CurrentVersion: &parent.Version,
			}}
			return offlineConflict("precondition_conflict", "field_mismatch", conflicts, targetSelection), nil
		}
	} else {
		if _, _, parseErr := parseOfflineOptionalUUIDField(payload.ExpectedPrimaryPhotoID); parseErr != nil {
			return offlineRejected("invalid_request", "invalid_expected_primary_photo_id"), nil
		}
	}

	primary := payload.Primary
	if attachmentType == attachment.TypePhoto && !primary && offlineEntityPhotoCount(*parent) == 0 {
		primary = true
	}

	const savepoint = "offline_command_attachment_create"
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

	var previousPrimary []*ent.Attachment
	if primary {
		var queryErr error
		previousPrimary, queryErr = c.tx.Attachment.Query().
			Where(
				attachment.HasEntityWith(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid))),
				attachment.IDNEQ(payload.AttachmentID),
				attachment.Primary(true),
				attachment.TypeNEQ(attachment.TypeThumbnail),
			).
			All(c.ctx)
		if queryErr != nil {
			return offlineCommandApplyResult{}, queryErr
		}
		if err := c.tx.Attachment.Update().
			Where(
				attachment.HasEntityWith(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid))),
				attachment.IDNEQ(payload.AttachmentID),
			).
			SetPrimary(false).
			Exec(c.ctx); err != nil {
			return offlineCommandApplyResult{}, err
		}
	}

	if growthErr := ensureCommercialAttachmentGrowth(c.ctx, c.tx, c.gid, upload.path, upload.sizeBytes); growthErr != nil {
		if result, ok := offlineLimitFailure(growthErr); ok {
			if rbErr := rollback(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return result, nil
		}
		return offlineCommandApplyResult{}, growthErr
	}
	rowBytes, _, reserveErr := c.repo.attachments.reserveBytes(c.ctx, c.tx, c.gid, upload.path, upload.sizeBytes)
	if reserveErr != nil {
		if errors.Is(reserveErr, ErrAttachmentQuotaExceeded) {
			if rbErr := rollback(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return offlineRejected("attachment_storage_full", "attachment_storage_full"), nil
		}
		return offlineCommandApplyResult{}, reserveErr
	}

	createdAttachment, createErr := c.tx.Attachment.Create().
		SetID(payload.AttachmentID).
		SetType(attachmentType).
		SetTitle(title).
		SetEntityID(payload.EntityID).
		SetPath(upload.path).
		SetMimeType(upload.storedMimeType).
		SetSizeBytes(rowBytes).
		SetPrimary(primary).
		Save(c.ctx)
	if createErr != nil {
		if ent.IsConstraintError(createErr) {
			if rbErr := rollback(); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			return offlineRecordIDConflict(offlineAttachmentRecordType, payload.AttachmentID, uuid.Nil, nil), nil
		}
		return offlineCommandApplyResult{}, createErr
	}
	if err := recordAttachmentCreatedHistory(c.ctx, c.tx, c.gid, payload.EntityID, previousPrimary, createdAttachment); err != nil {
		return offlineCommandApplyResult{}, err
	}
	if _, err := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+savepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: targetSelection,
	}, nil
}

// handleOfflineAttachmentCreateLink stores external-link metadata without
// reading, fetching or writing any file bytes.
func handleOfflineAttachmentCreateLink(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineAttachmentCreateLinkPayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.AttachmentID == uuid.Nil || payload.EntityID == uuid.Nil {
		return offlineRejected("invalid_request", "entityId_and_attachmentId_required"), nil
	}
	sourceType := strings.TrimSpace(payload.SourceType)
	if sourceType == "" {
		return offlineRejected("invalid_request", "sourceType_required"), nil
	}
	mimeType, ok := MimeTypeForSourceType(sourceType)
	if !ok {
		return offlineRejected("invalid_request", "invalid_source_type"), nil
	}
	externalID := strings.TrimSpace(payload.ExternalID)
	if externalID == "" {
		return offlineRejected("invalid_request", "externalId_required"), nil
	}
	if sourceType == "link" {
		if _, valid := ParseExternalAttachmentURL(externalID); !valid {
			return offlineRejected("invalid_request", "invalid_external_id"), nil
		}
	}
	title := strings.TrimSpace(payload.Title)
	if title == "" {
		title = SanitizeExternalAttachmentTitle(externalID)
	}
	attachmentType := attachment.TypeAttachment
	if strings.TrimSpace(payload.AttachmentType) != "" {
		parsed, valid := parseOfflineAttachmentType(payload.AttachmentType)
		if !valid {
			return offlineRejected("invalid_request", "invalid_attachment_type"), nil
		}
		attachmentType = parsed
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	parent := findOfflineSnapshotEntity(snapshot, payload.EntityID)
	if parent == nil {
		return offlineMissingRecordConflict(offlineEntityRecordType, payload.EntityID, offlineRecordSelection{}), nil
	}
	targetSelection := offlineRecordSelection{EntityIDs: []uuid.UUID{payload.EntityID}}
	if conflict, exists, lookupErr := offlineAttachmentExistsConflict(c, snapshot, payload.AttachmentID); lookupErr != nil {
		return offlineCommandApplyResult{}, lookupErr
	} else if exists {
		return conflict, nil
	}

	createdAttachment, createErr := c.tx.Attachment.Create().
		SetID(payload.AttachmentID).
		SetType(attachmentType).
		SetTitle(title).
		SetEntityID(payload.EntityID).
		SetPath(externalID).
		SetMimeType(mimeType).
		SetPrimary(false).
		SetSizeBytes(0).
		Save(c.ctx)
	if createErr != nil {
		if ent.IsConstraintError(createErr) {
			return offlineRecordIDConflict(offlineAttachmentRecordType, payload.AttachmentID, uuid.Nil, nil), nil
		}
		return offlineCommandApplyResult{}, createErr
	}
	newSnapshot := attachmentHistorySnapshotFromRow(createdAttachment)
	changes := appendAttachmentHistoryChange(nil, nil, &newSnapshot)
	if err := recordRelatedEntityHistory(c.ctx, c.tx, c.gid, payload.EntityID, nil, changes); err != nil {
		return offlineCommandApplyResult{}, err
	}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: targetSelection,
	}, nil
}

func offlineAttachmentUpdatePatch(
	payload offlineAttachmentUpdatePayload,
) (setOps, expectedOps map[string]json.RawMessage, ok bool) {
	sources := 0
	if payload.Set != nil || payload.Expected != nil {
		sources++
		setOps = payload.Set
		expectedOps = payload.Expected
	}
	if payload.Scalars != nil {
		sources++
		setOps = payload.Scalars.Set
		expectedOps = payload.Scalars.Expected
	}
	if payload.Metadata != nil {
		sources++
		setOps = payload.Metadata.Set
		expectedOps = payload.Metadata.Expected
	}
	if sources != 1 || setOps == nil || len(setOps) == 0 {
		return nil, nil, false
	}
	for key := range setOps {
		switch key {
		case offlineAttachmentFieldTitle, "type", offlineAttachmentFieldPrimary:
		default:
			return nil, nil, false
		}
	}
	for key := range expectedOps {
		if _, present := setOps[key]; !present {
			return nil, nil, false
		}
	}
	return setOps, expectedOps, true
}

// handleOfflineAttachmentUpdate applies addressed metadata edits and an atomic
// primary-photo switch while clearing other photos' primary flag.
//
//nolint:gocyclo // addressed metadata planning and primary-photo expectations share one transaction
func handleOfflineAttachmentUpdate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineAttachmentUpdatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.EntityID == uuid.Nil || payload.AttachmentID == uuid.Nil {
		return offlineRejected("invalid_request", "entityId_and_attachmentId_required"), nil
	}
	setOps, expectedOps, patchOK := offlineAttachmentUpdatePatch(payload)
	if !patchOK {
		return offlineRejected("invalid_request", "invalid_patch"), nil
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	parent := findOfflineSnapshotEntity(snapshot, payload.EntityID)
	if parent == nil {
		return offlineMissingRecordConflict(offlineEntityRecordType, payload.EntityID, offlineRecordSelection{}), nil
	}
	targetSelection := offlineRecordSelection{EntityIDs: []uuid.UUID{payload.EntityID}}
	var current *OfflineSnapshotAttachment
	for i := range parent.Attachments {
		entry := &parent.Attachments[i]
		if entry.ID == payload.AttachmentID && entry.Kind == offlineAttachmentKindOriginal {
			current = entry
			break
		}
	}
	if current == nil {
		return offlineMissingRecordConflict(offlineAttachmentRecordType, payload.AttachmentID, targetSelection), nil
	}

	desiredTitle := current.Title
	desiredType := current.Type
	desiredPrimary := current.Primary
	if raw, present := setOps[offlineAttachmentFieldTitle]; present {
		value, valid := parseOfflineJSONString(raw)
		if !valid {
			return offlineRejected("invalid_request", "invalid_title"), nil
		}
		desiredTitle = value
	}
	if raw, present := setOps["type"]; present {
		value, valid := parseOfflineJSONString(raw)
		if !valid {
			return offlineRejected("invalid_request", "invalid_attachment_type"), nil
		}
		parsedType, typeOK := parseOfflineAttachmentType(value)
		if !typeOK {
			return offlineRejected("invalid_request", "invalid_attachment_type"), nil
		}
		desiredType = parsedType.String()
	}
	primarySet := false
	if raw, present := setOps[offlineAttachmentFieldPrimary]; present {
		value, valid := parseOfflineJSONBool(raw)
		if !valid {
			return offlineRejected("invalid_request", "invalid_primary"), nil
		}
		desiredPrimary = value
		primarySet = true
	}
	if primarySet && desiredPrimary && desiredType != attachment.TypePhoto.String() {
		return offlineRejected("invalid_request", "primary_requires_photo"), nil
	}
	if desiredType != attachment.TypePhoto.String() {
		desiredPrimary = false
	}

	conflicts := make([]OfflineCommandConflict, 0, 3)
	attachmentVersion := current.Version
	if desiredTitle != current.Title {
		rawExpected, present := expectedOps[offlineAttachmentFieldTitle]
		if !present {
			return offlineRejected("invalid_request", "expected_required"), nil
		}
		expectedTitle, valid := parseOfflineJSONString(rawExpected)
		if !valid {
			return offlineRejected("invalid_request", "invalid_expected_value"), nil
		}
		if expectedTitle != current.Title {
			conflicts = append(conflicts, OfflineCommandConflict{
				RecordType:     offlineAttachmentRecordType,
				RecordID:       payload.AttachmentID,
				Field:          offlineAttachmentFieldTitle,
				Expected:       expectedTitle,
				Current:        current.Title,
				CurrentVersion: &attachmentVersion,
			})
		}
	}
	if desiredType != current.Type {
		rawExpected, present := expectedOps["type"]
		if !present {
			return offlineRejected("invalid_request", "expected_required"), nil
		}
		expectedType, valid := parseOfflineJSONString(rawExpected)
		if !valid {
			return offlineRejected("invalid_request", "invalid_expected_value"), nil
		}
		if expectedType != current.Type {
			conflicts = append(conflicts, OfflineCommandConflict{
				RecordType:     offlineAttachmentRecordType,
				RecordID:       payload.AttachmentID,
				Field:          "type",
				Expected:       expectedType,
				Current:        current.Type,
				CurrentVersion: &attachmentVersion,
			})
		}
	}
	if primarySet && desiredPrimary != current.Primary {
		rawExpected, present := expectedOps[offlineAttachmentFieldPrimary]
		if !present {
			return offlineRejected("invalid_request", "expected_required"), nil
		}
		expectedPrimary, valid := parseOfflineJSONBool(rawExpected)
		if !valid {
			return offlineRejected("invalid_request", "invalid_expected_value"), nil
		}
		if expectedPrimary != current.Primary {
			conflicts = append(conflicts, OfflineCommandConflict{
				RecordType:     offlineAttachmentRecordType,
				RecordID:       payload.AttachmentID,
				Field:          offlineAttachmentFieldPrimary,
				Expected:       expectedPrimary,
				Current:        current.Primary,
				CurrentVersion: &attachmentVersion,
			})
		}
	}
	if primarySet && desiredPrimary {
		expectedPrimaryPhoto, present, parseErr := parseOfflineOptionalUUIDField(payload.ExpectedPrimaryPhotoID)
		if !present {
			return offlineRejected("invalid_request", "expectedPrimaryPhotoId_required"), nil
		}
		if parseErr != nil {
			return offlineRejected("invalid_request", "invalid_expected_primary_photo_id"), nil
		}
		currentPrimaryPhoto := offlineEntityPrimaryPhotoID(*parent)
		if !offlineUUIDsEqual(expectedPrimaryPhoto, currentPrimaryPhoto) {
			conflicts = append(conflicts, OfflineCommandConflict{
				RecordType:     offlineEntityRecordType,
				RecordID:       payload.EntityID,
				Field:          "primaryPhotoId",
				Expected:       offlineUUIDValue(expectedPrimaryPhoto),
				Current:        offlineUUIDValue(currentPrimaryPhoto),
				CurrentVersion: &parent.Version,
			})
		}
	}
	if len(conflicts) > 0 {
		return offlineConflict("precondition_conflict", "field_mismatch", conflicts, targetSelection), nil
	}
	if desiredTitle == current.Title && desiredType == current.Type && desiredPrimary == current.Primary {
		return offlineCommandApplyResult{
			Status:          offlineCommandStatusUnchanged,
			RecordSelection: targetSelection,
		}, nil
	}

	oldTargetRow, err := c.tx.Attachment.Query().
		Where(
			attachment.ID(payload.AttachmentID),
			attachment.TypeNEQ(attachment.TypeThumbnail),
			attachment.HasEntityWith(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid))),
		).
		Only(c.ctx)
	if ent.IsNotFound(err) {
		return offlineMissingRecordConflict(offlineAttachmentRecordType, payload.AttachmentID, targetSelection), nil
	}
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	var oldPrimarySiblings []*ent.Attachment
	if desiredPrimary && desiredType == attachment.TypePhoto.String() {
		oldPrimarySiblings, err = c.tx.Attachment.Query().
			Where(
				attachment.HasEntityWith(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid))),
				attachment.TypeEQ(attachment.TypePhoto),
				attachment.IDNEQ(payload.AttachmentID),
				attachment.Primary(true),
			).
			All(c.ctx)
		if err != nil {
			return offlineCommandApplyResult{}, err
		}
	}

	updated, err := c.tx.Attachment.Update().
		Where(
			attachment.ID(payload.AttachmentID),
			attachment.HasEntityWith(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid))),
		).
		SetTitle(desiredTitle).
		SetType(attachment.Type(desiredType)).
		SetPrimary(desiredPrimary).
		Save(c.ctx)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	if updated == 0 {
		return offlineMissingRecordConflict(offlineAttachmentRecordType, payload.AttachmentID, targetSelection), nil
	}
	if desiredPrimary && desiredType == attachment.TypePhoto.String() {
		if err := c.tx.Attachment.Update().
			Where(
				attachment.HasEntityWith(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid))),
				attachment.TypeEQ(attachment.TypePhoto),
				attachment.IDNEQ(payload.AttachmentID),
			).
			SetPrimary(false).
			Exec(c.ctx); err != nil {
			return offlineCommandApplyResult{}, err
		}
	}

	newTargetRow, err := c.tx.Attachment.Query().
		Where(attachment.ID(payload.AttachmentID)).
		Only(c.ctx)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	changes := attachmentUpdateHistoryChanges(oldTargetRow, newTargetRow, oldPrimarySiblings)
	if err := recordRelatedEntityHistory(c.ctx, c.tx, c.gid, payload.EntityID, nil, changes); err != nil {
		return offlineCommandApplyResult{}, err
	}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: targetSelection,
	}, nil
}

// handleOfflineAttachmentDelete removes one attachment through the existing
// shared-blob and thumbnail deletion rules and reports the removed IDs.
func handleOfflineAttachmentDelete(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineAttachmentDeletePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.EntityID == uuid.Nil || payload.AttachmentID == uuid.Nil || strings.TrimSpace(payload.ExpectedVersion) == "" {
		return offlineRejected("invalid_request", "entityId_attachmentId_and_expectedVersion_required"), nil
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	parent := findOfflineSnapshotEntity(snapshot, payload.EntityID)
	if parent == nil {
		return offlineMissingRecordConflict(offlineEntityRecordType, payload.EntityID, offlineRecordSelection{}), nil
	}
	targetSelection := offlineRecordSelection{EntityIDs: []uuid.UUID{payload.EntityID}}
	var current *OfflineSnapshotAttachment
	for i := range parent.Attachments {
		entry := &parent.Attachments[i]
		if entry.ID == payload.AttachmentID && entry.Kind == offlineAttachmentKindOriginal {
			current = entry
			break
		}
	}
	if current == nil {
		return offlineMissingRecordConflict(offlineAttachmentRecordType, payload.AttachmentID, targetSelection), nil
	}
	if current.Version != payload.ExpectedVersion {
		conflicts := []OfflineCommandConflict{{
			RecordType:     offlineAttachmentRecordType,
			RecordID:       payload.AttachmentID,
			Field:          offlineConflictFieldVersion,
			Expected:       payload.ExpectedVersion,
			Current:        current.Version,
			CurrentVersion: &current.Version,
		}}
		return offlineConflict("precondition_conflict", "version_mismatch", conflicts, targetSelection), nil
	}

	doc, err := c.tx.Attachment.Query().
		Where(
			attachment.ID(payload.AttachmentID),
			attachment.TypeNEQ(attachment.TypeThumbnail),
			attachment.HasEntityWith(entity.ID(payload.EntityID), entity.HasGroupWith(group.ID(c.gid))),
		).
		WithThumbnail().
		Only(c.ctx)
	if ent.IsNotFound(err) {
		return offlineMissingRecordConflict(offlineAttachmentRecordType, payload.AttachmentID, targetSelection), nil
	}
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	var thumbnailID *uuid.UUID
	if doc.Edges.Thumbnail != nil {
		id := doc.Edges.Thumbnail.ID
		thumbnailID = &id
	}

	inner := *c.repo.attachments
	inner.db = c.tx.Client()
	inner.inTx = true
	if err := inner.deleteWithin(c.ctx, c.tx, c.gid, payload.AttachmentID, true); err != nil {
		if ent.IsNotFound(err) {
			return offlineMissingRecordConflict(offlineAttachmentRecordType, payload.AttachmentID, targetSelection), nil
		}
		return offlineCommandApplyResult{}, err
	}
	removed := []uuid.UUID{payload.AttachmentID}
	if thumbnailID != nil {
		exists, existsErr := c.tx.Attachment.Query().Where(attachment.ID(*thumbnailID)).Exist(c.ctx)
		if existsErr != nil {
			return offlineCommandApplyResult{}, existsErr
		}
		if !exists {
			removed = append(removed, *thumbnailID)
		}
	}
	removedRecords := emptyOfflineRemovedRecords()
	removedRecords.Attachments = removed
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: targetSelection,
		Removed:         &removedRecords,
	}, nil
}
