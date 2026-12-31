package repo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/offlinecommandreceipt"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/offlinewritestate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/user"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

const (
	// OfflineCommandContractVersion is the write command contract version.
	OfflineCommandContractVersion = 1
	offlineFieldParentID          = "parentId"
	offlineFieldQuantity          = "quantity"
	offlineFieldBooleanValue      = "booleanValue"
	// OfflineCommandMaxBodyBytes bounds one offline command request.
	OfflineCommandMaxBodyBytes = 1 << 20
	// DefaultOfflineReplayWindow is the default 30-day replay window.
	DefaultOfflineReplayWindow = 30 * 24 * time.Hour

	offlineCommandStatusApplied        = "applied"
	offlineCommandStatusUnchanged      = "unchanged"
	offlineCommandStatusOutcomeUnknown = "outcome_unknown"

	offlinePlacementFieldParentID     = "parentId"
	offlinePlacementFieldLocationID   = "locationId"
	offlinePlacementFieldEntityTypeID = "entityTypeId"
	offlinePlacementFieldSyncChildren = "syncChildEntityLocations"

	offlineFieldDescription               = "description"
	offlineFieldEntityTypeID              = offlinePlacementFieldEntityTypeID
	offlineFieldIsLocation                = "isLocation"
	offlineFieldDefaultTemplateID         = "defaultTemplateId"
	offlineFieldExpectedVersion           = "expectedVersion"
	offlineFieldTagID                     = "tagId"
	offlineFieldColor                     = "color"
	offlinePreconditionTagIDAbsent        = "tagIdAbsent"
	offlinePreconditionTagExists          = "tagExists"
	offlinePreconditionEntityTypeIDAbsent = "entityTypeIdAbsent"
	offlinePreconditionEntityTypeExists   = "entityTypeExists"
)

var (
	// ErrOfflineCollectionAccessLost means the acting user no longer has an
	// active membership in the explicitly named collection.
	ErrOfflineCollectionAccessLost = errors.New("collection access is unavailable")
	// ErrOfflineInvalidCommandEnvelope means the request body is not a valid
	// contract v1 command envelope.
	ErrOfflineInvalidCommandEnvelope = errors.New("invalid offline command")
)

// OfflineCommandEnvelope is the parsed canonical form of one command request.
type OfflineCommandEnvelope struct {
	ContractVersion int             `json:"contractVersion"`
	CommandID       uuid.UUID       `json:"commandId"`
	BatchID         *uuid.UUID      `json:"batchId,omitempty"`
	CollectionID    uuid.UUID       `json:"collectionId"`
	InstanceEpoch   string          `json:"instanceEpoch"`
	MembershipID    string          `json:"membershipId"`
	Type            string          `json:"type"`
	Payload         json.RawMessage `json:"payload"           swaggertype:"object"`
	Preconditions   json.RawMessage `json:"preconditions"     swaggertype:"object"`
	ContentHash     string          `json:"-"`
}

// OfflineCommandResultRecords is the complete authoritative record set returned
// by accepted and conflict results in the snapshot-shaped contract format.
type OfflineCommandResultRecords struct {
	Entities           []OfflineSnapshotEntity           `json:"entities"`
	Tags               []OfflineSnapshotTag              `json:"tags"`
	EntityTypes        []OfflineSnapshotEntityType       `json:"entityTypes"`
	Templates          []OfflineSnapshotTemplate         `json:"templates"`
	MaintenanceEntries []OfflineSnapshotMaintenanceEntry `json:"maintenanceEntries"`
}

// OfflineCommandRemovedRecords lists every record removed by one command.
type OfflineCommandRemovedRecords struct {
	Entities           []uuid.UUID `json:"entities"`
	Tags               []uuid.UUID `json:"tags"`
	EntityTypes        []uuid.UUID `json:"entityTypes"`
	Templates          []uuid.UUID `json:"templates"`
	MaintenanceEntries []uuid.UUID `json:"maintenanceEntries"`
	Attachments        []uuid.UUID `json:"attachments"`
}

// OfflineCommandConflict describes one compared value that did not match.
type OfflineCommandConflict struct {
	RecordType     string    `json:"recordType"`
	RecordID       uuid.UUID `json:"recordId"`
	Field          string    `json:"field"`
	Expected       any       `json:"expected"`
	Current        any       `json:"current"`
	CurrentVersion *string   `json:"currentVersion"`
}

// OfflineCommandResult is the single result envelope for every command type.
type OfflineCommandResult struct {
	ContractVersion    int                           `json:"contractVersion"`
	CommandID          uuid.UUID                     `json:"commandId"`
	BatchID            *uuid.UUID                    `json:"batchId"`
	Status             string                        `json:"status"`
	Code               string                        `json:"code,omitempty"`
	Reason             string                        `json:"reason,omitempty"`
	StateRevision      *int64                        `json:"stateRevision,omitempty"`
	InstanceEpoch      string                        `json:"instanceEpoch,omitempty"`
	MembershipID       string                        `json:"membershipId,omitempty"`
	AcceptedAt         string                        `json:"acceptedAt,omitempty"`
	ReplayWindowEndsAt string                        `json:"replayWindowEndsAt,omitempty"`
	Records            *OfflineCommandResultRecords  `json:"records,omitempty"`
	Removed            *OfflineCommandRemovedRecords `json:"removed,omitempty"`
	Conflicts          *[]OfflineCommandConflict     `json:"conflicts,omitempty"`
	Current            *OfflineCommandResultRecords  `json:"current,omitempty"`
}

// OfflineCommandResponse is the domain outcome of one command. The API layer
// maps Status to an HTTP status and writes the recorded Body bytes unchanged.
type OfflineCommandResponse struct {
	Status string
	Body   []byte
}

// OfflineCommandOptions configures server-side assignment and replay window.
// Upload carries the verified staging descriptor for attachment.createFile.
type OfflineCommandOptions struct {
	AutoIncrementAssetID bool
	ReplayWindow         time.Duration
	Now                  func() time.Time
	Upload               *OfflineUploadStaging
}

func (o OfflineCommandOptions) now() time.Time {
	if o.Now != nil {
		return o.Now().UTC()
	}
	return time.Now().UTC()
}

func (o OfflineCommandOptions) replayEnd(acceptedAt time.Time) time.Time {
	if o.ReplayWindow > 0 {
		return acceptedAt.Add(o.ReplayWindow)
	}
	return acceptedAt.Add(DefaultOfflineReplayWindow)
}

// MarshalOfflineCommandResult encodes one result envelope once so a recorded
// receipt can return the exact same body bytes on every replay.
func MarshalOfflineCommandResult(result OfflineCommandResult) ([]byte, error) {
	return json.Marshal(result)
}

// OfflineCommandEpochClosedResult builds the outcome_unknown epoch_closed
// domain result for a command whose epoch no longer matches the server
// generation.
func OfflineCommandEpochClosedResult(envelope OfflineCommandEnvelope) OfflineCommandResult {
	return OfflineCommandResult{
		ContractVersion: OfflineCommandContractVersion,
		CommandID:       envelope.CommandID,
		BatchID:         envelope.BatchID,
		Status:          offlineCommandStatusOutcomeUnknown,
		Code:            "epoch_closed",
		InstanceEpoch:   envelope.InstanceEpoch,
		MembershipID:    envelope.MembershipID,
	}
}

func offlineEpochClosedResponse(envelope OfflineCommandEnvelope) (OfflineCommandResponse, error) {
	body, err := MarshalOfflineCommandResult(OfflineCommandEpochClosedResult(envelope))
	if err != nil {
		return OfflineCommandResponse{}, err
	}
	return OfflineCommandResponse{Status: offlineCommandStatusOutcomeUnknown, Body: body}, nil
}

// ParseOfflineCommandEnvelope validates the fixed v1 envelope shape, rejects
// local wire-only markers, and computes the canonical SHA-256 content hash.
//
//nolint:gocyclo // fixed envelope shape validation and canonicalization
func ParseOfflineCommandEnvelope(raw []byte) (OfflineCommandEnvelope, error) {
	if len(raw) == 0 || len(raw) > OfflineCommandMaxBodyBytes {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: body size", ErrOfflineInvalidCommandEnvelope)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	var top map[string]any
	if err := decoder.Decode(&top); err != nil || top == nil {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: malformed json", ErrOfflineInvalidCommandEnvelope)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: trailing data", ErrOfflineInvalidCommandEnvelope)
	}

	allowed := map[string]bool{
		"contractVersion": true,
		"commandId":       true,
		"batchId":         true,
		"collectionId":    true,
		"instanceEpoch":   true,
		"membershipId":    true,
		"type":            true,
		"payload":         true,
		"preconditions":   true,
	}
	for key := range top {
		if !allowed[key] {
			return OfflineCommandEnvelope{}, fmt.Errorf("%w: unexpected field %s", ErrOfflineInvalidCommandEnvelope, key)
		}
	}
	for _, key := range []string{
		"contractVersion", "commandId", "collectionId", "instanceEpoch",
		"membershipId", "type", "payload", "preconditions",
	} {
		if _, ok := top[key]; !ok {
			return OfflineCommandEnvelope{}, fmt.Errorf("%w: missing field %s", ErrOfflineInvalidCommandEnvelope, key)
		}
	}

	contractVersion, ok := offlineJSONInt(top["contractVersion"])
	if !ok || contractVersion < 1 {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: contractVersion", ErrOfflineInvalidCommandEnvelope)
	}
	commandID, ok := offlineJSONUUID(top["commandId"])
	if !ok {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: commandId", ErrOfflineInvalidCommandEnvelope)
	}
	collectionID, ok := offlineJSONUUID(top["collectionId"])
	if !ok {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: collectionId", ErrOfflineInvalidCommandEnvelope)
	}
	var batchID *uuid.UUID
	if rawBatch, present := top["batchId"]; present && rawBatch != nil {
		parsed, ok := offlineJSONUUID(rawBatch)
		if !ok {
			return OfflineCommandEnvelope{}, fmt.Errorf("%w: batchId", ErrOfflineInvalidCommandEnvelope)
		}
		batchID = &parsed
	}
	instanceEpoch, ok := offlineJSONNonEmptyString(top["instanceEpoch"])
	if !ok {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: instanceEpoch", ErrOfflineInvalidCommandEnvelope)
	}
	membershipID, ok := offlineJSONNonEmptyString(top["membershipId"])
	if !ok {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: membershipId", ErrOfflineInvalidCommandEnvelope)
	}
	commandType, ok := offlineJSONNonEmptyString(top["type"])
	if !ok || len(commandType) > 128 {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: type", ErrOfflineInvalidCommandEnvelope)
	}
	payload, ok := top["payload"].(map[string]any)
	if !ok || payload == nil {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: payload object required", ErrOfflineInvalidCommandEnvelope)
	}
	preconditions, ok := top["preconditions"].(map[string]any)
	if !ok || preconditions == nil {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: preconditions object required", ErrOfflineInvalidCommandEnvelope)
	}
	if containsOfflineWireLeak(payload) || containsOfflineWireLeak(preconditions) {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: wire-only fields are not allowed", ErrOfflineInvalidCommandEnvelope)
	}

	canonicalTop := map[string]any{
		"contractVersion": contractVersion,
		"commandId":       commandID.String(),
		"collectionId":    collectionID.String(),
		"instanceEpoch":   instanceEpoch,
		"membershipId":    membershipID,
		"type":            commandType,
		"payload":         payload,
		"preconditions":   preconditions,
	}
	if batchID != nil {
		canonicalTop["batchId"] = batchID.String()
	}
	canonicalEnvelope, err := offlineCanonicalJSON(canonicalTop)
	if err != nil {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: canonical envelope", ErrOfflineInvalidCommandEnvelope)
	}
	payloadBytes, err := offlineCanonicalJSON(payload)
	if err != nil {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: canonical payload", ErrOfflineInvalidCommandEnvelope)
	}
	preconditionBytes, err := offlineCanonicalJSON(preconditions)
	if err != nil {
		return OfflineCommandEnvelope{}, fmt.Errorf("%w: canonical preconditions", ErrOfflineInvalidCommandEnvelope)
	}
	sum := sha256.Sum256(canonicalEnvelope)
	return OfflineCommandEnvelope{
		ContractVersion: contractVersion,
		CommandID:       commandID,
		BatchID:         batchID,
		CollectionID:    collectionID,
		InstanceEpoch:   instanceEpoch,
		MembershipID:    membershipID,
		Type:            commandType,
		Payload:         payloadBytes,
		Preconditions:   preconditionBytes,
		ContentHash:     hex.EncodeToString(sum[:]),
	}, nil
}

func offlineCanonicalJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func offlineJSONInt(value any) (int, bool) {
	number, ok := value.(float64)
	if !ok || math.IsNaN(number) || math.IsInf(number, 0) || math.Trunc(number) != number {
		return 0, false
	}
	if number < math.MinInt32 || number > math.MaxInt32 {
		return 0, false
	}
	return int(number), true
}

func offlineJSONUUID(value any) (uuid.UUID, bool) {
	raw, ok := value.(string)
	if !ok || raw == "" {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

func offlineJSONNonEmptyString(value any) (string, bool) {
	raw, ok := value.(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return "", false
	}
	return raw, true
}

func containsOfflineWireLeak(value any) bool {
	switch current := value.(type) {
	case map[string]any:
		for key, entry := range current {
			switch key {
			case "$bind", "dependsOn", "localEffect", "localOverlay", "resolvedWire":
				return true
			}
			if containsOfflineWireLeak(entry) {
				return true
			}
		}
	case []any:
		for _, entry := range current {
			if containsOfflineWireLeak(entry) {
				return true
			}
		}
	}
	return false
}

type offlineRecordSelection struct {
	EntityIDs           []uuid.UUID
	TagIDs              []uuid.UUID
	EntityTypeIDs       []uuid.UUID
	TemplateIDs         []uuid.UUID
	MaintenanceEntryIDs []uuid.UUID
}

type offlineCommandApplyResult struct {
	Status           string
	Code             string
	Reason           string
	Conflicts        []OfflineCommandConflict
	IncludeCurrent   bool
	CurrentSelection offlineRecordSelection
	RecordSelection  offlineRecordSelection
	Removed          *OfflineCommandRemovedRecords
	Changed          bool
	// TagChanged asks the post-commit event publisher to emit the tag mutation
	// event in addition to the collection content mutation event.
	TagChanged bool
}

type offlineCommandHandler func(ctx *offlineCommandTxContext, envelope OfflineCommandEnvelope) (offlineCommandApplyResult, error)

var offlineCommandHandlers = map[string]offlineCommandHandler{
	"entity.create":                        handleOfflineEntityCreate,
	"entity.update":                        handleOfflineEntityUpdate,
	"entity.move":                          handleOfflineEntityMove,
	"entity.delete":                        handleOfflineEntityDelete,
	"entity.duplicate":                     handleOfflineEntityDuplicate,
	offlineCommandTypeAttachmentCreateFile: handleOfflineAttachmentCreateFile,
	"attachment.createLink":                handleOfflineAttachmentCreateLink,
	"attachment.update":                    handleOfflineAttachmentUpdate,
	"attachment.delete":                    handleOfflineAttachmentDelete,
	"maintenance.create":                   handleOfflineMaintenanceCreate,
	"maintenance.update":                   handleOfflineMaintenanceUpdate,
	"maintenance.delete":                   handleOfflineMaintenanceDelete,
	"template.create":                      handleOfflineTemplateCreate,
	"template.update":                      handleOfflineTemplateUpdate,
	"template.delete":                      handleOfflineTemplateDelete,
	"entity.createFromTemplate":            handleOfflineEntityCreateFromTemplate,
	"tag.create":                           handleOfflineTagCreate,
	"tag.update":                           handleOfflineTagUpdate,
	"tag.delete":                           handleOfflineTagDelete,
	"entityType.create":                    handleOfflineEntityTypeCreate,
	"entityType.update":                    handleOfflineEntityTypeUpdate,
	"entityType.delete":                    handleOfflineEntityTypeDelete,
}

type offlineCommandTxContext struct {
	ctx         context.Context
	repo        *EntityRepository
	tx          *ent.Tx
	gid         uuid.UUID
	principalID uuid.UUID
	envelope    OfflineCommandEnvelope
	epoch       string
	membership  string
	now         time.Time
	options     OfflineCommandOptions
}

func (c *offlineCommandTxContext) snapshot() (OfflineCollectionSnapshot, error) {
	return offlineSnapshotWithClient(c.ctx, c.tx.Client(), c.gid, c.principalID, c.epoch, true)
}

func (c *offlineCommandTxContext) stateRevision() (int64, error) {
	return currentOfflineStateRevision(c.ctx, c.tx, c.gid)
}

// ExecuteOfflineCommand runs the complete command path in one database
// transaction: collection lock, epoch and membership checks, receipt lookup,
// atomic business change and receipt insertion. SQLite busy and PostgreSQL
// serialization/deadlock errors retry the whole transaction safely because a
// rolled-back attempt recorded neither effect nor receipt.
func (r *EntityRepository) ExecuteOfflineCommand(
	ctx context.Context,
	gid, principalID uuid.UUID,
	envelope OfflineCommandEnvelope,
	expectedEpoch string,
	options OfflineCommandOptions,
) (OfflineCommandResponse, error) {
	if expectedEpoch == "" {
		return OfflineCommandResponse{}, errors.New("offline command requires an authoritative epoch")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	actor := HistoryActorFromContext(ctx)
	actor.Source = HistorySourceOffline
	ctx = WithHistoryActor(ctx, actor)
	if envelope.Type == "entity.duplicate" {
		if err := r.ensureOfflineDuplicateFileTask(ctx, gid, principalID, envelope); err != nil {
			return OfflineCommandResponse{}, err
		}
	}
	var lastErr error
	for attempt := 0; attempt < 8; attempt++ {
		response, retry, err := r.executeOfflineCommandOnce(ctx, gid, principalID, envelope, expectedEpoch, options)
		if err == nil {
			taskErr := r.processOfflineFileTasksForCommand(ctx, gid, principalID, envelope.CommandID)
			if taskErr != nil {
				if response.Status == offlineCommandStatusApplied || response.Status == offlineCommandStatusUnchanged {
					return OfflineCommandResponse{}, taskErr
				}
				if envelope.Type == "entity.duplicate" {
					_ = r.abandonOfflineVerifyFileTask(ctx, gid, principalID, envelope.CommandID)
				}
			}
			return response, nil
		}
		if !retry && !isRetryableOfflineCommandError(err) {
			r.finishOfflineFileTasksAfterError(ctx, gid, principalID, envelope)
			return OfflineCommandResponse{}, err
		}
		if errors.Is(err, ErrOfflineCollectionAccessLost) {
			r.finishOfflineFileTasksAfterError(ctx, gid, principalID, envelope)
			return OfflineCommandResponse{}, err
		}
		if ctx.Err() != nil {
			r.finishOfflineFileTasksAfterError(ctx, gid, principalID, envelope)
			return OfflineCommandResponse{}, ctx.Err()
		}
		lastErr = err
		time.Sleep(time.Duration(attempt+1) * 10 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = errors.New("offline command could not be recorded")
	}
	r.finishOfflineFileTasksAfterError(ctx, gid, principalID, envelope)
	return OfflineCommandResponse{}, lastErr
}

// LookupOfflineCommandReceipt returns a recorded replay, command-content
// conflict or closed-window outcome before an attachment upload body is
// staged. A missing receipt returns found=false so the caller can stream and
// verify the file. The check runs under the same collection/epoch/membership
// rules as ExecuteOfflineCommand.
func (r *EntityRepository) LookupOfflineCommandReceipt(
	ctx context.Context,
	gid, principalID uuid.UUID,
	envelope OfflineCommandEnvelope,
	expectedEpoch string,
	options OfflineCommandOptions,
) (OfflineCommandResponse, bool, error) {
	if expectedEpoch == "" {
		return OfflineCommandResponse{}, false, errors.New("offline command requires an authoritative epoch")
	}
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	locked, err := tx.ExecContext(ctx, `UPDATE groups SET state_revision = state_revision WHERE id = $1`, gid)
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	if affected, rowsErr := locked.RowsAffected(); rowsErr == nil && affected == 0 {
		return OfflineCommandResponse{}, false, ErrOfflineCollectionAccessLost
	}
	state, err := tx.OfflineWriteState.Query().
		Where(offlinewritestate.SingletonEQ(true)).
		Only(ctx)
	if ent.IsNotFound(err) {
		response, responseErr := offlineEpochClosedResponse(envelope)
		return response, true, responseErr
	}
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	if !state.ReplayOpen || state.InstanceEpoch != expectedEpoch || envelope.InstanceEpoch != state.InstanceEpoch {
		response, responseErr := offlineEpochClosedResponse(envelope)
		return response, true, responseErr
	}
	membershipRow, err := tx.UserGroup.Query().
		Where(usergroup.GroupID(gid), usergroup.UserID(principalID)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return OfflineCommandResponse{}, false, ErrOfflineCollectionAccessLost
	}
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	currentMembership := OfflineLegacyMembershipID
	if membershipRow.MembershipID != nil && *membershipRow.MembershipID != uuid.Nil {
		currentMembership = membershipRow.MembershipID.String()
	}
	if currentMembership != envelope.MembershipID {
		body, marshalErr := MarshalOfflineCommandResult(OfflineCommandResult{
			ContractVersion: OfflineCommandContractVersion,
			CommandID:       envelope.CommandID,
			BatchID:         envelope.BatchID,
			Status:          offlineCommandStatusMembershipChanged,
			Code:            offlineCommandStatusMembershipChanged,
			InstanceEpoch:   envelope.InstanceEpoch,
			MembershipID:    envelope.MembershipID,
		})
		if marshalErr != nil {
			return OfflineCommandResponse{}, false, marshalErr
		}
		return OfflineCommandResponse{Status: offlineCommandStatusMembershipChanged, Body: body}, true, nil
	}
	receipt, err := tx.OfflineCommandReceipt.Query().
		Where(
			offlinecommandreceipt.GroupIDEQ(gid),
			offlinecommandreceipt.PrincipalIDEQ(principalID),
			offlinecommandreceipt.CommandIDEQ(envelope.CommandID),
		).
		Only(ctx)
	if ent.IsNotFound(err) {
		return OfflineCommandResponse{}, false, nil
	}
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	response, _, err := r.replayOfflineCommandReceipt(
		ctx, tx, gid, envelope, state.InstanceEpoch, currentMembership, receipt, options.now(), &committed,
	)
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	return response, true, nil
}

func (r *EntityRepository) finishOfflineFileTasksAfterError(
	ctx context.Context,
	gid, principalID uuid.UUID,
	envelope OfflineCommandEnvelope,
) {
	taskErr := r.processOfflineFileTasksForCommand(ctx, gid, principalID, envelope.CommandID)
	if taskErr != nil && envelope.Type == "entity.duplicate" {
		_ = r.abandonOfflineVerifyFileTask(ctx, gid, principalID, envelope.CommandID)
	}
}

func lockOfflineCreateReferences(ctx context.Context, tx *ent.Tx, gid uuid.UUID, payload json.RawMessage) error {
	var refs struct {
		ParentID     *uuid.UUID  `json:"parentId"`
		LocationID   *uuid.UUID  `json:"locationId"`
		EntityTypeID *uuid.UUID  `json:"entityTypeId"`
		TagIDs       []uuid.UUID `json:"tagIds"`
	}
	if err := json.Unmarshal(payload, &refs); err != nil {
		return nil
	}
	lock := func(query string, id uuid.UUID) error {
		if id == uuid.Nil {
			return nil
		}
		_, err := tx.ExecContext(ctx, query, id, gid)
		return err
	}
	for _, id := range []*uuid.UUID{refs.ParentID, refs.LocationID} {
		if id != nil {
			if err := lock(`SELECT id FROM entities WHERE id = $1 AND group_entities = $2 FOR UPDATE`, *id); err != nil {
				return err
			}
		}
	}
	if refs.EntityTypeID != nil {
		if err := lock(`SELECT id FROM entity_types WHERE id = $1 AND group_entity_types = $2 FOR UPDATE`, *refs.EntityTypeID); err != nil {
			return err
		}
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range refs.TagIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if err := lock(`SELECT id FROM tags WHERE id = $1 AND group_tags = $2 FOR UPDATE`, id); err != nil {
			return err
		}
	}
	return nil
}

func isRetryableOfflineCommandError(err error) bool {
	if isRetryableSQLiteWriteError(err) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "40P01", "40001", "55P03":
			return true
		}
	}
	return false
}

//nolint:gocyclo // transactional state machine for replay, receipts and command dispatch
func (r *EntityRepository) executeOfflineCommandOnce(
	ctx context.Context,
	gid, principalID uuid.UUID,
	envelope OfflineCommandEnvelope,
	expectedEpoch string,
	options OfflineCommandOptions,
) (OfflineCommandResponse, bool, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	promotedPath := ""
	defer func() {
		if promotedPath == "" || committed {
			return
		}
		_ = tx.Rollback()
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancelCleanup()
		_ = r.attachments.cleanupOfflinePromotedBlob(cleanupCtx, promotedPath)
	}()

	// Lock create destinations and references before the collection row so a
	// concurrent ordinary REST delete or type conversion cannot commit between
	// validation and insert. SQLite serializes writers with its database write
	// lock instead.
	if r.db.Dialect() == "postgres" {
		switch envelope.Type {
		case "entity.create":
			if err := lockOfflineCreateReferences(ctx, tx, gid, envelope.Payload); err != nil {
				return OfflineCommandResponse{}, false, err
			}
		case "template.create":
			if err := lockOfflineTemplateCreateReferences(ctx, tx, gid, envelope.Payload); err != nil {
				return OfflineCommandResponse{}, false, err
			}
		case "template.update", "template.delete":
			if err := lockOfflineTemplateRow(ctx, tx, gid, envelope.Payload); err != nil {
				return OfflineCommandResponse{}, false, err
			}
		case "entity.createFromTemplate":
			if err := lockOfflineCreateFromTemplateReferences(ctx, tx, gid, envelope.Payload); err != nil {
				return OfflineCommandResponse{}, false, err
			}
		}
	}

	// Lock the addressed entity row before the collection row so a concurrent
	// ordinary REST scalar edit (entity row -> trigger collection row) and this
	// command acquire locks in the same order. SQLite serializes writers with
	// its database write lock instead.
	if envelope.Type == "entity.update" && r.db.Dialect() == "postgres" {
		var target struct {
			EntityID uuid.UUID `json:"entityId"`
		}
		if json.Unmarshal(envelope.Payload, &target) == nil && target.EntityID != uuid.Nil {
			if _, err := tx.ExecContext(
				ctx,
				`SELECT id FROM entities WHERE id = $1 AND group_entities = $2 FOR UPDATE`,
				target.EntityID,
				gid,
			); err != nil {
				return OfflineCommandResponse{}, false, err
			}
		}
	}

	// Maintenance rows trigger the same collection-row revision update, so a
	// maintenance update/delete locks its row before the group row to match the
	// ordinary REST write order and avoid opposite-order deadlocks on PostgreSQL.
	if (envelope.Type == "maintenance.update" || envelope.Type == "maintenance.delete") &&
		r.db.Dialect() == "postgres" {
		var target struct {
			MaintenanceID uuid.UUID `json:"maintenanceId"`
		}
		if json.Unmarshal(envelope.Payload, &target) == nil && target.MaintenanceID != uuid.Nil {
			if _, err := tx.ExecContext(
				ctx,
				`SELECT id FROM maintenance_entries
				 WHERE id = $1
				   AND entity_id IN (SELECT id FROM entities WHERE group_entities = $2)
				 FOR UPDATE`,
				target.MaintenanceID,
				gid,
			); err != nil {
				return OfflineCommandResponse{}, false, err
			}
		}
	}

	// One collection lock serializes offline commands with each other and with
	// every other channel whose trigger bumps the same group row.
	locked, err := tx.ExecContext(ctx, `UPDATE groups SET state_revision = state_revision WHERE id = $1`, gid)
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	if affected, rowsErr := locked.RowsAffected(); rowsErr == nil && affected == 0 {
		return OfflineCommandResponse{}, false, ErrOfflineCollectionAccessLost
	}

	state, err := tx.OfflineWriteState.Query().
		Where(offlinewritestate.SingletonEQ(true)).
		Only(ctx)
	if ent.IsNotFound(err) {
		response, responseErr := offlineEpochClosedResponse(envelope)
		if responseErr != nil {
			return OfflineCommandResponse{}, false, responseErr
		}
		return response, false, nil
	}
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	if !state.ReplayOpen || state.InstanceEpoch != expectedEpoch || envelope.InstanceEpoch != state.InstanceEpoch {
		response, responseErr := offlineEpochClosedResponse(envelope)
		if responseErr != nil {
			return OfflineCommandResponse{}, false, responseErr
		}
		return response, false, nil
	}
	currentEpoch := state.InstanceEpoch

	membershipRow, err := tx.UserGroup.Query().
		Where(usergroup.GroupID(gid), usergroup.UserID(principalID)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return OfflineCommandResponse{}, false, ErrOfflineCollectionAccessLost
	}
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	currentMembership := OfflineLegacyMembershipID
	if membershipRow.MembershipID != nil && *membershipRow.MembershipID != uuid.Nil {
		currentMembership = membershipRow.MembershipID.String()
	}
	if currentMembership != envelope.MembershipID {
		body, bodyErr := MarshalOfflineCommandResult(OfflineCommandResult{
			ContractVersion: OfflineCommandContractVersion,
			CommandID:       envelope.CommandID,
			BatchID:         envelope.BatchID,
			Status:          offlineCommandStatusMembershipChanged,
			Code:            offlineCommandStatusMembershipChanged,
			InstanceEpoch:   envelope.InstanceEpoch,
			MembershipID:    envelope.MembershipID,
		})
		if bodyErr != nil {
			return OfflineCommandResponse{}, false, bodyErr
		}
		return OfflineCommandResponse{Status: offlineCommandStatusMembershipChanged, Body: body}, false, nil
	}

	now := options.now()
	receipt, err := tx.OfflineCommandReceipt.Query().
		Where(
			offlinecommandreceipt.GroupIDEQ(gid),
			offlinecommandreceipt.PrincipalIDEQ(principalID),
			offlinecommandreceipt.CommandIDEQ(envelope.CommandID),
		).
		Only(ctx)
	if err == nil {
		return r.replayOfflineCommandReceipt(ctx, tx, gid, envelope, currentEpoch, currentMembership, receipt, now, &committed)
	}
	if !ent.IsNotFound(err) {
		return OfflineCommandResponse{}, false, err
	}

	if envelope.ContractVersion != OfflineCommandContractVersion {
		response, bodyErr := offlineRejectedResponse(ctx, tx, gid, envelope, currentEpoch, currentMembership, "unsupported_contract", "unsupported_contract")
		if bodyErr != nil {
			return OfflineCommandResponse{}, false, bodyErr
		}
		return response, false, nil
	}
	handler := offlineCommandHandlers[envelope.Type]
	if handler == nil {
		response, bodyErr := offlineRejectedResponse(ctx, tx, gid, envelope, currentEpoch, currentMembership, "invalid_request", "unsupported_command")
		if bodyErr != nil {
			return OfflineCommandResponse{}, false, bodyErr
		}
		return response, false, nil
	}
	if envelope.Type == offlineCommandTypeAttachmentCreateFile {
		if reason := precheckOfflineAttachmentUpload(envelope, options.Upload); reason != "" {
			response, bodyErr := offlineRejectedResponse(
				ctx, tx, gid, envelope, currentEpoch, currentMembership,
				"invalid_request", reason,
			)
			if bodyErr != nil {
				return OfflineCommandResponse{}, false, bodyErr
			}
			return response, false, nil
		}
	}

	var historyErr error
	ctx, historyErr = offlineHistoryContext(ctx, tx, principalID)
	if historyErr != nil {
		return OfflineCommandResponse{}, false, historyErr
	}
	txc := &offlineCommandTxContext{
		ctx:         ctx,
		repo:        r,
		tx:          tx,
		gid:         gid,
		principalID: principalID,
		envelope:    envelope,
		epoch:       currentEpoch,
		membership:  currentMembership,
		now:         now,
		options:     options,
	}
	apply, err := handler(txc, envelope)
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	if apply.Status == offlineCommandStatusApplied || apply.Status == offlineCommandStatusUnchanged {
		if envelope.Type == offlineCommandTypeAttachmentCreateFile && apply.Status == offlineCommandStatusApplied {
			if options.Upload == nil {
				return OfflineCommandResponse{}, false, errors.New("offline attachment upload is missing")
			}
			rechecked, handled, recheckErr := r.recheckOfflineUploadCommitState(
				ctx, tx, gid, principalID, currentEpoch, currentMembership, envelope,
			)
			if recheckErr != nil {
				return OfflineCommandResponse{}, false, recheckErr
			}
			if handled {
				return rechecked, false, nil
			}
			if !r.attachments.offlineUploadObjectExists(ctx, options.Upload.path) {
				promotedPath = options.Upload.path
			}
			if promoteErr := r.attachments.promoteOfflineUpload(ctx, options.Upload); promoteErr != nil {
				return OfflineCommandResponse{}, false, promoteErr
			}
		}
		snapshot, snapErr := txc.snapshot()
		if snapErr != nil {
			return OfflineCommandResponse{}, false, snapErr
		}
		if snapshot.Write == nil {
			return OfflineCommandResponse{}, false, errors.New("offline command lost write basis")
		}
		records := filterOfflineSnapshotRecords(snapshot, apply.RecordSelection)
		removed := emptyOfflineRemovedRecords()
		if apply.Removed != nil {
			removed = *apply.Removed
		}
		acceptedAt := now.Truncate(time.Second)
		replayEnd := options.replayEnd(acceptedAt)
		revision := snapshot.Write.StateRevision
		result := OfflineCommandResult{
			ContractVersion:    OfflineCommandContractVersion,
			CommandID:          envelope.CommandID,
			BatchID:            envelope.BatchID,
			Status:             apply.Status,
			StateRevision:      &revision,
			InstanceEpoch:      currentEpoch,
			MembershipID:       currentMembership,
			AcceptedAt:         acceptedAt.Format(time.RFC3339),
			ReplayWindowEndsAt: replayEnd.Format(time.RFC3339),
			Records:            &records,
			Removed:            &removed,
		}
		body, marshalErr := MarshalOfflineCommandResult(result)
		if marshalErr != nil {
			return OfflineCommandResponse{}, false, marshalErr
		}
		receiptStatus := offlinecommandreceipt.StatusApplied
		if apply.Status == offlineCommandStatusUnchanged {
			receiptStatus = offlinecommandreceipt.StatusUnchanged
		}
		_, createErr := tx.OfflineCommandReceipt.Create().
			SetGroupID(gid).
			SetPrincipalID(principalID).
			SetCommandID(envelope.CommandID).
			SetContentHash(envelope.ContentHash).
			SetCommandType(envelope.Type).
			SetInstanceEpoch(currentEpoch).
			SetMembershipID(currentMembership).
			SetStatus(receiptStatus).
			SetAcceptedAt(acceptedAt).
			SetReplayWindowEndsAt(replayEnd).
			SetStateRevision(revision).
			SetResultBody(string(body)).
			Save(ctx)
		if ent.IsConstraintError(createErr) {
			return OfflineCommandResponse{}, true, createErr
		}
		if createErr != nil {
			return OfflineCommandResponse{}, false, createErr
		}
		if err := tx.Commit(); err != nil {
			return OfflineCommandResponse{}, false, err
		}
		committed = true
		if apply.Changed {
			r.publishMutationEvent(gid)
			if apply.TagChanged {
				r.publishTagMutationEvent(gid)
			}
		}
		if apply.Changed && envelope.Type == offlineCommandTypeAttachmentCreateFile && options.Upload != nil {
			var notification struct {
				AttachmentID uuid.UUID `json:"attachmentId"`
				Title        string    `json:"title"`
			}
			if json.Unmarshal(envelope.Payload, &notification) == nil && notification.AttachmentID != uuid.Nil {
				r.attachments.notifyOfflineAttachmentCreated(
					context.WithoutCancel(ctx), gid,
					notification.AttachmentID, SanitizeAttachmentName(notification.Title), options.Upload.path,
				)
			}
		}
		return OfflineCommandResponse{Status: apply.Status, Body: body}, false, nil
	}

	revision, revErr := txc.stateRevision()
	if revErr != nil {
		return OfflineCommandResponse{}, false, revErr
	}
	result := OfflineCommandResult{
		ContractVersion: OfflineCommandContractVersion,
		CommandID:       envelope.CommandID,
		BatchID:         envelope.BatchID,
		Status:          apply.Status,
		Code:            apply.Code,
		Reason:          apply.Reason,
		StateRevision:   &revision,
		InstanceEpoch:   currentEpoch,
		MembershipID:    currentMembership,
	}
	if apply.Status == "conflict" {
		conflicts := apply.Conflicts
		if conflicts == nil {
			conflicts = []OfflineCommandConflict{}
		}
		result.Conflicts = &conflicts
	} else if len(apply.Conflicts) > 0 {
		conflicts := apply.Conflicts
		result.Conflicts = &conflicts
	}
	if apply.IncludeCurrent {
		snapshot, snapErr := txc.snapshot()
		if snapErr != nil {
			return OfflineCommandResponse{}, false, snapErr
		}
		current := filterOfflineSnapshotRecords(snapshot, apply.CurrentSelection)
		result.Current = &current
	}
	body, marshalErr := MarshalOfflineCommandResult(result)
	if marshalErr != nil {
		return OfflineCommandResponse{}, false, marshalErr
	}
	return OfflineCommandResponse{Status: apply.Status, Body: body}, false, nil
}

func offlineHistoryContext(ctx context.Context, tx *ent.Tx, principalID uuid.UUID) (context.Context, error) {
	actor := HistoryActorFromContext(ctx)
	if actor.Kind != HistoryActorUser {
		userRow, err := tx.User.Query().Where(user.ID(principalID)).Only(ctx)
		if err != nil {
			return ctx, err
		}
		actor = NewUserHistoryActor(userRow.ID, userRow.Name, userRow.Email, uuid.Nil, HistorySourceOffline)
	}
	actor.Source = HistorySourceOffline
	return WithHistoryActor(ctx, actor), nil
}

func offlineRejectedResponse(
	ctx context.Context,
	tx *ent.Tx,
	gid uuid.UUID,
	envelope OfflineCommandEnvelope,
	epoch, membership, code, reason string,
) (OfflineCommandResponse, error) {
	revision, err := currentOfflineStateRevision(ctx, tx, gid)
	if err != nil {
		return OfflineCommandResponse{}, err
	}
	body, err := MarshalOfflineCommandResult(OfflineCommandResult{
		ContractVersion: OfflineCommandContractVersion,
		CommandID:       envelope.CommandID,
		BatchID:         envelope.BatchID,
		Status:          "rejected",
		Code:            code,
		Reason:          reason,
		StateRevision:   &revision,
		InstanceEpoch:   epoch,
		MembershipID:    membership,
	})
	if err != nil {
		return OfflineCommandResponse{}, err
	}
	return OfflineCommandResponse{Status: "rejected", Body: body}, nil
}

func (r *EntityRepository) recheckOfflineUploadCommitState(
	ctx context.Context,
	tx *ent.Tx,
	gid, principalID uuid.UUID,
	currentEpoch, currentMembership string,
	envelope OfflineCommandEnvelope,
) (OfflineCommandResponse, bool, error) {
	groupExists, err := tx.Group.Query().
		Where(group.ID(gid), group.DeletionConfirmedAtIsNil()).
		Exist(ctx)
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	if !groupExists {
		return OfflineCommandResponse{}, false, ErrOfflineCollectionAccessLost
	}
	state, err := tx.OfflineWriteState.Query().
		Where(offlinewritestate.SingletonEQ(true)).
		Only(ctx)
	if ent.IsNotFound(err) {
		response, responseErr := offlineEpochClosedResponse(envelope)
		return response, true, responseErr
	}
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	if !state.ReplayOpen || state.InstanceEpoch != currentEpoch {
		response, responseErr := offlineEpochClosedResponse(envelope)
		return response, true, responseErr
	}
	membership, err := tx.UserGroup.Query().
		Where(usergroup.GroupID(gid), usergroup.UserID(principalID)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return OfflineCommandResponse{}, false, ErrOfflineCollectionAccessLost
	}
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	membershipID := OfflineLegacyMembershipID
	if membership.MembershipID != nil && *membership.MembershipID != uuid.Nil {
		membershipID = membership.MembershipID.String()
	}
	if membershipID != currentMembership {
		body, marshalErr := MarshalOfflineCommandResult(OfflineCommandResult{
			ContractVersion: OfflineCommandContractVersion,
			CommandID:       envelope.CommandID,
			BatchID:         envelope.BatchID,
			Status:          offlineCommandStatusMembershipChanged,
			Code:            offlineCommandStatusMembershipChanged,
			InstanceEpoch:   envelope.InstanceEpoch,
			MembershipID:    envelope.MembershipID,
		})
		if marshalErr != nil {
			return OfflineCommandResponse{}, false, marshalErr
		}
		return OfflineCommandResponse{Status: offlineCommandStatusMembershipChanged, Body: body}, true, nil
	}
	return OfflineCommandResponse{}, false, nil
}

func (r *EntityRepository) replayOfflineCommandReceipt(
	ctx context.Context,
	tx *ent.Tx,
	gid uuid.UUID,
	envelope OfflineCommandEnvelope,
	currentEpoch, currentMembership string,
	receipt *ent.OfflineCommandReceipt,
	now time.Time,
	committed *bool,
) (OfflineCommandResponse, bool, error) {
	revision, err := currentOfflineStateRevision(ctx, tx, gid)
	if err != nil {
		return OfflineCommandResponse{}, false, err
	}
	if receipt.InstanceEpoch != currentEpoch || receipt.MembershipID != currentMembership {
		body, err := MarshalOfflineCommandResult(OfflineCommandResult{
			ContractVersion: OfflineCommandContractVersion,
			CommandID:       envelope.CommandID,
			BatchID:         envelope.BatchID,
			Status:          offlineCommandStatusOutcomeUnknown,
			Code:            "receipt_closed",
			StateRevision:   &revision,
			InstanceEpoch:   envelope.InstanceEpoch,
			MembershipID:    envelope.MembershipID,
		})
		if err != nil {
			return OfflineCommandResponse{}, false, err
		}
		return OfflineCommandResponse{Status: offlineCommandStatusOutcomeUnknown, Body: body}, false, nil
	}
	if receipt.ContentHash != envelope.ContentHash {
		conflicts := []OfflineCommandConflict{}
		body, err := MarshalOfflineCommandResult(OfflineCommandResult{
			ContractVersion: OfflineCommandContractVersion,
			CommandID:       envelope.CommandID,
			BatchID:         envelope.BatchID,
			Status:          "conflict",
			Code:            "command_id_conflict",
			Reason:          "command_id_conflict",
			StateRevision:   &revision,
			InstanceEpoch:   currentEpoch,
			MembershipID:    currentMembership,
			Conflicts:       &conflicts,
		})
		if err != nil {
			return OfflineCommandResponse{}, false, err
		}
		return OfflineCommandResponse{Status: "conflict", Body: body}, false, nil
	}
	if receipt.Status == offlinecommandreceipt.StatusClosed {
		body, err := offlineReplayWindowClosedBody(envelope, revision, currentEpoch, currentMembership)
		if err != nil {
			return OfflineCommandResponse{}, false, err
		}
		return OfflineCommandResponse{Status: offlineCommandStatusOutcomeUnknown, Body: body}, false, nil
	}
	if !now.Before(receipt.ReplayWindowEndsAt) {
		body, err := offlineReplayWindowClosedBody(envelope, revision, currentEpoch, currentMembership)
		if err != nil {
			return OfflineCommandResponse{}, false, err
		}
		if _, updateErr := tx.OfflineCommandReceipt.UpdateOneID(receipt.ID).
			SetStatus(offlinecommandreceipt.StatusClosed).
			SetResultBody(string(body)).
			Save(ctx); updateErr != nil {
			return OfflineCommandResponse{}, false, updateErr
		}
		if err := tx.Commit(); err != nil {
			return OfflineCommandResponse{}, false, err
		}
		*committed = true
		return OfflineCommandResponse{Status: offlineCommandStatusOutcomeUnknown, Body: body}, false, nil
	}
	status := offlineCommandStatusApplied
	if receipt.Status == offlinecommandreceipt.StatusUnchanged {
		status = offlineCommandStatusUnchanged
	}
	return OfflineCommandResponse{Status: status, Body: []byte(receipt.ResultBody)}, false, nil
}

func offlineReplayWindowClosedBody(
	envelope OfflineCommandEnvelope,
	revision int64,
	epoch, membership string,
) ([]byte, error) {
	return MarshalOfflineCommandResult(OfflineCommandResult{
		ContractVersion: OfflineCommandContractVersion,
		CommandID:       envelope.CommandID,
		BatchID:         envelope.BatchID,
		Status:          offlineCommandStatusOutcomeUnknown,
		Code:            "replay_window_closed",
		StateRevision:   &revision,
		InstanceEpoch:   epoch,
		MembershipID:    membership,
	})
}

func currentOfflineStateRevision(ctx context.Context, tx *ent.Tx, gid uuid.UUID) (int64, error) {
	row, err := tx.Group.Query().Where(group.ID(gid)).Only(ctx)
	if err != nil {
		return 0, err
	}
	return row.StateRevision, nil
}

func emptyOfflineResultRecords() OfflineCommandResultRecords {
	return OfflineCommandResultRecords{
		Entities:           []OfflineSnapshotEntity{},
		Tags:               []OfflineSnapshotTag{},
		EntityTypes:        []OfflineSnapshotEntityType{},
		Templates:          []OfflineSnapshotTemplate{},
		MaintenanceEntries: []OfflineSnapshotMaintenanceEntry{},
	}
}

func emptyOfflineRemovedRecords() OfflineCommandRemovedRecords {
	return OfflineCommandRemovedRecords{
		Entities:           []uuid.UUID{},
		Tags:               []uuid.UUID{},
		EntityTypes:        []uuid.UUID{},
		Templates:          []uuid.UUID{},
		MaintenanceEntries: []uuid.UUID{},
		Attachments:        []uuid.UUID{},
	}
}

func uuidSet(ids []uuid.UUID) map[uuid.UUID]struct{} {
	out := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		if id != uuid.Nil {
			out[id] = struct{}{}
		}
	}
	return out
}

func filterOfflineSnapshotRecords(
	snapshot OfflineCollectionSnapshot,
	selection offlineRecordSelection,
) OfflineCommandResultRecords {
	records := emptyOfflineResultRecords()
	entityIDs := uuidSet(selection.EntityIDs)
	if len(entityIDs) > 0 {
		for _, entity := range snapshot.Entities {
			if _, ok := entityIDs[entity.ID]; ok {
				records.Entities = append(records.Entities, entity)
			}
		}
	}
	tagIDs := uuidSet(selection.TagIDs)
	if len(tagIDs) > 0 {
		for _, tag := range snapshot.Tags {
			if _, ok := tagIDs[tag.ID]; ok {
				records.Tags = append(records.Tags, tag)
			}
		}
	}
	typeIDs := uuidSet(selection.EntityTypeIDs)
	if len(typeIDs) > 0 {
		for _, entityType := range snapshot.EntityTypes {
			if _, ok := typeIDs[entityType.ID]; ok {
				records.EntityTypes = append(records.EntityTypes, entityType)
			}
		}
	}
	templateIDs := uuidSet(selection.TemplateIDs)
	if len(templateIDs) > 0 {
		for _, template := range snapshot.Templates {
			if _, ok := templateIDs[template.ID]; ok {
				records.Templates = append(records.Templates, template)
			}
		}
	}
	maintenanceIDs := uuidSet(selection.MaintenanceEntryIDs)
	if len(maintenanceIDs) > 0 {
		for _, entry := range snapshot.MaintenanceEntries {
			if _, ok := maintenanceIDs[entry.ID]; ok {
				records.MaintenanceEntries = append(records.MaintenanceEntries, entry)
			}
		}
	}
	return records
}

func findOfflineSnapshotEntity(snapshot OfflineCollectionSnapshot, id uuid.UUID) *OfflineSnapshotEntity {
	for i := range snapshot.Entities {
		if snapshot.Entities[i].ID == id {
			return &snapshot.Entities[i]
		}
	}
	return nil
}

func decodeOfflineStrictJSON(raw json.RawMessage, destination any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("trailing json data")
	}
	return nil
}

func validateOfflinePreconditions(raw json.RawMessage, allowed map[string]bool) error {
	var values map[string]json.RawMessage
	if err := decodeOfflineStrictJSON(raw, &values); err != nil {
		return err
	}
	if len(values) != len(allowed) {
		return errors.New("unexpected precondition set")
	}
	for key := range allowed {
		field, ok := values[key]
		if !ok {
			return fmt.Errorf("missing precondition %s", key)
		}
		var value bool
		if err := json.Unmarshal(field, &value); err != nil || !value {
			return fmt.Errorf("precondition %s must be true", key)
		}
	}
	return nil
}
