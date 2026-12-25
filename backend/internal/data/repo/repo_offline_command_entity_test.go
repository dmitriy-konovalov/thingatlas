package repo

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityfield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/offlinecommandreceipt"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

const (
	testCollectionField    = "_collectionId"
	testEntityIDField      = "entityId"
	testNotesField         = "notes"
	testScalarsField       = "scalars"
	testExpectedField      = "expected"
	testVoltageName        = "Voltage"
	testTextValueField     = "textValue"
	testFieldsField        = "fields"
	testTimeValueField     = "timeValue"
	testCheckedField       = "Checked"
	testNumberValueField   = "numberValue"
	testCyclesField        = "Cycles"
	testDescriptionField   = "description"
	testEntityTypeField    = "entityTypeId"
	testParentIDField      = "parentId"
	testQuantityField      = "quantity"
	testTagIDsField        = "tagIds"
	testTemplateIDField    = "templateId"
	testTemplateVerField   = "templateVersion"
	testTemplateBasisField = "templateBasis"
	testValuesField        = "values"
	testBooleanValueField  = "booleanValue"
)

type offlineCommandFixture struct {
	group        Group
	user         UserOut
	location     EntityOut
	itemType     EntityTypeSummary
	locationType EntityTypeSummary
	tag          TagOut
	epoch        string
	membership   string
}

func seedOfflineCommandFixture(t *testing.T, repos *AllRepos, prefix string) offlineCommandFixture {
	t.Helper()
	ctx := context.Background()
	group, err := repos.Groups.GroupCreate(ctx, "Offline commands "+prefix, uuid.Nil)
	require.NoError(t, err)
	user, err := repos.Users.Create(ctx, UserCreate{
		Name:           "Command owner " + prefix,
		Email:          uuid.NewString() + "@example.test",
		DefaultGroupID: group.ID,
		IsOwner:        true,
	})
	require.NoError(t, err)
	locationType, err := repos.EntityTypes.GetDefault(ctx, group.ID, true)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	location, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
		Name:         "Workshop " + prefix,
		EntityTypeID: locationType.ID,
	})
	require.NoError(t, err)
	tag, err := repos.Tags.Create(ctx, group.ID, TagCreate{Name: "Tools " + prefix})
	require.NoError(t, err)
	membership, ok, err := repos.Groups.OfflineMembershipIncarnation(ctx, group.ID, user.ID)
	require.NoError(t, err)
	require.True(t, ok)
	state, err := repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	return offlineCommandFixture{
		group:        group,
		user:         user,
		location:     location,
		itemType:     itemType,
		locationType: locationType,
		tag:          tag,
		epoch:        state.InstanceEpoch,
		membership:   membership,
	}
}

func parseOfflineCommandForTest(
	t *testing.T,
	commandID uuid.UUID,
	commandType string,
	epoch, membership string,
	payload map[string]any,
	preconditions map[string]any,
) OfflineCommandEnvelope {
	t.Helper()
	if preconditions == nil {
		switch commandType {
		case "entity.create":
			preconditions = map[string]any{"entityIdAbsent": true}
		case "entity.update":
			preconditions = map[string]any{"entityExists": true}
		case "template.create":
			preconditions = map[string]any{"templateIdAbsent": true}
		case "template.update", "template.delete":
			preconditions = map[string]any{"templateExists": true}
		case "entity.createFromTemplate":
			preconditions = map[string]any{"entityIdAbsent": true, "templateVersionMatches": true}
		}
	}
	collectionID := payload[testCollectionField]
	wirePayload := make(map[string]any, len(payload))
	for key, value := range payload {
		if key == testCollectionField {
			continue
		}
		wirePayload[key] = value
	}
	body, err := json.Marshal(map[string]any{
		"contractVersion": 1,
		"commandId":       commandID.String(),
		"collectionId":    collectionID,
		"instanceEpoch":   epoch,
		"membershipId":    membership,
		"type":            commandType,
		"payload":         wirePayload,
		"preconditions":   preconditions,
	})
	require.NoError(t, err)
	envelope, err := ParseOfflineCommandEnvelope(body)
	require.NoError(t, err)
	return envelope
}

func offlineResponseHTTPStatus(response OfflineCommandResponse) int {
	if response.Status == offlineCommandStatusApplied || response.Status == offlineCommandStatusUnchanged {
		return 200
	}
	return 409
}

func decodeOfflineCommandResult(t *testing.T, response OfflineCommandResponse) OfflineCommandResult {
	t.Helper()
	var result OfflineCommandResult
	require.NoError(t, json.Unmarshal(response.Body, &result))
	return result
}

func createOfflineEntityCommandBody(
	t *testing.T,
	fixture offlineCommandFixture,
	commandID, entityID uuid.UUID,
	entityTypeID uuid.UUID,
	parentID *uuid.UUID,
	locationID *uuid.UUID,
	name string,
) map[string]any {
	t.Helper()
	payload := map[string]any{
		testEntityIDField:    entityID.String(),
		testEntityTypeField:  entityTypeID.String(),
		testParentIDField:    nil,
		locationField:        nil,
		"name":               name,
		testDescriptionField: "",
		testQuantityField:    1,
		"insured":            false,
		"archived":           false,
		testNotesField:       "",
		"serialNumber":       "",
		"modelNumber":        "",
		"manufacturer":       "",
		"purchaseDate":       nil,
		"purchaseFrom":       "",
		"purchasePrice":      0,
		"soldDate":           nil,
		"soldTo":             "",
		"soldPrice":          0,
		"soldNotes":          "",
		"lifetimeWarranty":   false,
		"warrantyExpires":    nil,
		"warrantyDetails":    "",
		testTagIDsField:      []uuid.UUID{},
		testFieldsField:      []any{},
		testCollectionField:  fixture.group.ID.String(),
	}
	if parentID != nil {
		payload[testParentIDField] = parentID.String()
	}
	if locationID != nil {
		payload[locationField] = locationID.String()
	}
	return payload
}

func runOfflineCommand(
	t *testing.T,
	repos *AllRepos,
	fixture offlineCommandFixture,
	envelope OfflineCommandEnvelope,
	options OfflineCommandOptions,
) OfflineCommandResponse {
	t.Helper()
	if !options.AutoIncrementAssetID {
		options.AutoIncrementAssetID = true
	}
	response, err := repos.Entities.ExecuteOfflineCommand(
		context.Background(), fixture.group.ID, fixture.user.ID, envelope, fixture.epoch, options,
	)
	require.NoError(t, err)
	return response
}

func TestOfflineCommandEntityCreateUpdateReplaySQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandEntityFlow(t, client, repos)
}

func TestOfflineCommandEntityCreateUpdateReplayPostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandEntityFlow(t, client, repos)
}

func runOfflineCommandEntityFlow(t *testing.T, client *ent.Client, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "flow")
	firstID := uuid.New()
	parentID := fixture.location.ID
	createEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), firstID, fixture.itemType.ID, &parentID, nil, "Hex keys"), nil)
	created := runOfflineCommand(t, repos, fixture, createEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	createResult := decodeOfflineCommandResult(t, created)
	assert.Equal(t, offlineCommandStatusApplied, createResult.Status)
	require.NotNil(t, createResult.Records)
	require.Len(t, createResult.Records.Entities, 2, "new entity and changed parent are returned")
	var createdEntity, parentEntity *OfflineSnapshotEntity
	for i := range createResult.Records.Entities {
		switch createResult.Records.Entities[i].ID {
		case firstID:
			createdEntity = &createResult.Records.Entities[i]
		case fixture.location.ID:
			parentEntity = &createResult.Records.Entities[i]
		}
	}
	require.NotNil(t, createdEntity)
	require.NotNil(t, parentEntity)
	assert.Equal(t, "Hex keys", createdEntity.Name)
	assert.NotEmpty(t, createdEntity.AssetID)
	assert.NotEmpty(t, createdEntity.Version)
	assert.Equal(t, fixture.location.ID, *createdEntity.ParentID)
	assert.Equal(t, "000-001", createdEntity.AssetID)
	assert.Contains(t, createdEntity.Version, "ver_")
	require.NotNil(t, createResult.Removed)
	assert.Empty(t, createResult.Removed.Entities)

	// Exact replay after lost response returns the exact recorded body and
	// never creates a second entity.
	replay := runOfflineCommand(t, repos, fixture, createEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, created.Body, replay.Body)
	entityCount, err := client.Entity.Query().Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, entityCount, "location plus the one created item")

	// The same command ID with different content is refused without effect.
	otherPayload := createOfflineEntityCommandBody(t, fixture, uuid.New(), firstID, fixture.itemType.ID, &parentID, nil, "Changed content")
	otherEnvelope := parseOfflineCommandForTest(t, createEnvelope.CommandID, "entity.create", fixture.epoch, fixture.membership, otherPayload, nil)
	conflict := runOfflineCommand(t, repos, fixture, otherEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(conflict))
	conflictResult := decodeOfflineCommandResult(t, conflict)
	assert.Equal(t, "conflict", conflictResult.Status)
	assert.Equal(t, "command_id_conflict", conflictResult.Code)
	require.NotNil(t, conflictResult.Conflicts)
	assert.Empty(t, *conflictResult.Conflicts)
	entityCount, err = client.Entity.Query().Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, entityCount)

	// Independent name and notes edits merge; a same-field conflict returns
	// the authoritative current value without overwriting it.
	updateName := parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   firstID.String(),
		testScalarsField: map[string]any{
			"set":             map[string]any{"name": "Hex keys set"},
			testExpectedField: map[string]any{"name": "Hex keys"},
		},
	}, nil)
	nameResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, updateName, OfflineCommandOptions{}))
	assert.Equal(t, offlineCommandStatusApplied, nameResult.Status)
	require.NotNil(t, nameResult.Records)
	require.Len(t, nameResult.Records.Entities, 1)
	assert.Equal(t, "Hex keys set", nameResult.Records.Entities[0].Name)

	updateNotes := parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   firstID.String(),
		testScalarsField: map[string]any{
			"set":             map[string]any{testNotesField: "Battery is in the case."},
			testExpectedField: map[string]any{testNotesField: ""},
		},
	}, nil)
	notesResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, updateNotes, OfflineCommandOptions{}))
	assert.Equal(t, offlineCommandStatusApplied, notesResult.Status)
	require.Len(t, notesResult.Records.Entities, 1)
	assert.Equal(t, "Hex keys set", notesResult.Records.Entities[0].Name)
	assert.Equal(t, "Battery is in the case.", notesResult.Records.Entities[0].Notes)

	conflictName := parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   firstID.String(),
		testScalarsField: map[string]any{
			"set":             map[string]any{"name": "Stale update"},
			testExpectedField: map[string]any{"name": "Hex keys"},
		},
	}, nil)
	nameConflict := runOfflineCommand(t, repos, fixture, conflictName, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(nameConflict))
	nameConflictResult := decodeOfflineCommandResult(t, nameConflict)
	assert.Equal(t, "conflict", nameConflictResult.Status)
	assert.Equal(t, "precondition_conflict", nameConflictResult.Code)
	assert.Equal(t, "field_mismatch", nameConflictResult.Reason)
	require.NotNil(t, nameConflictResult.Conflicts)
	require.Len(t, *nameConflictResult.Conflicts, 1)
	entry := (*nameConflictResult.Conflicts)[0]
	assert.Equal(t, "entity", entry.RecordType)
	assert.Equal(t, firstID, entry.RecordID)
	assert.Equal(t, "name", entry.Field)
	assert.Equal(t, "Hex keys", entry.Expected)
	assert.Equal(t, "Hex keys set", entry.Current)
	require.NotNil(t, entry.CurrentVersion)
	require.NotNil(t, notesResult.Records)
	require.Len(t, notesResult.Records.Entities, 1)
	assert.Equal(t, notesResult.Records.Entities[0].Version, *entry.CurrentVersion)
	require.NotNil(t, nameConflictResult.Current)
	require.Len(t, nameConflictResult.Current.Entities, 1)
	assert.Equal(t, "Hex keys set", nameConflictResult.Current.Entities[0].Name)
	assert.Equal(t, "Battery is in the case.", nameConflictResult.Current.Entities[0].Notes)

	// A same-field online edit committed before the command forces a conflict;
	// an independent online edit is preserved.
	onlineNotes := "online notes"
	require.NoError(t, repos.Entities.Patch(ctx, fixture.group.ID, firstID, EntityPatch{Notes: &onlineNotes}))
	applyName := parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   firstID.String(),
		testScalarsField: map[string]any{
			"set":             map[string]any{"name": "Merged name"},
			testExpectedField: map[string]any{"name": "Hex keys set"},
		},
	}, nil)
	merged := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, applyName, OfflineCommandOptions{}))
	assert.Equal(t, offlineCommandStatusApplied, merged.Status)
	require.Len(t, merged.Records.Entities, 1)
	assert.Equal(t, "Merged name", merged.Records.Entities[0].Name)
	assert.Equal(t, "online notes", merged.Records.Entities[0].Notes)
	onlineNotesV2 := "online notes v2"
	require.NoError(t, repos.Entities.Patch(ctx, fixture.group.ID, firstID, EntityPatch{Notes: &onlineNotesV2}))
	staleNotes := parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   firstID.String(),
		testScalarsField: map[string]any{
			"set":             map[string]any{testNotesField: "stale notes update"},
			testExpectedField: map[string]any{testNotesField: "online notes"},
		},
	}, nil)
	staleNotesResponse := runOfflineCommand(t, repos, fixture, staleNotes, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(staleNotesResponse), string(staleNotesResponse.Body))
	staleNotesResult := decodeOfflineCommandResult(t, staleNotesResponse)
	assert.Equal(t, "precondition_conflict", staleNotesResult.Code)
	require.NotNil(t, staleNotesResult.Current)
	require.Len(t, staleNotesResult.Current.Entities, 1)
	assert.Equal(t, onlineNotesV2, staleNotesResult.Current.Entities[0].Notes)
	onlineName := "online name"
	require.NoError(t, repos.Entities.Patch(ctx, fixture.group.ID, firstID, EntityPatch{Name: &onlineName}))

	// The same conflict is observed when the online name edit races the
	// command: the command must not check, wait for the online writer and then
	// overwrite it.
	onlineTx, err := client.Tx(ctx)
	require.NoError(t, err)
	_, err = onlineTx.Entity.UpdateOneID(firstID).SetName("Race winner").Save(ctx)
	require.NoError(t, err)
	raceCommand := parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   firstID.String(),
		testScalarsField: map[string]any{
			"set":             map[string]any{"name": "Loser"},
			testExpectedField: map[string]any{"name": "online name"},
		},
	}, nil)
	type raceOutcome struct {
		response OfflineCommandResponse
		err      error
	}
	done := make(chan raceOutcome, 1)
	go func() {
		response, raceErr := repos.Entities.ExecuteOfflineCommand(
			ctx, fixture.group.ID, fixture.user.ID, raceCommand, fixture.epoch, OfflineCommandOptions{AutoIncrementAssetID: true},
		)
		done <- raceOutcome{response: response, err: raceErr}
	}()
	select {
	case outcome := <-done:
		t.Fatalf("command completed before concurrent online transaction committed: %+v", outcome)
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, onlineTx.Commit())
	outcome := <-done
	require.NoError(t, outcome.err)
	require.Equal(t, 409, offlineResponseHTTPStatus(outcome.response))
	raceResult := decodeOfflineCommandResult(t, outcome.response)
	assert.Equal(t, "conflict", raceResult.Status)
	assert.Equal(t, "precondition_conflict", raceResult.Code)
	current, err := repos.Entities.GetOneByGroup(ctx, fixture.group.ID, firstID)
	require.NoError(t, err)
	assert.Equal(t, "Race winner", current.Name)
}

func TestOfflineCommandReplayWindowAndEpochSQLite(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandReplayWindowAndEpoch(t, repos)
}

func TestOfflineCommandReplayWindowAndEpochPostgres(t *testing.T) {
	_, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandReplayWindowAndEpoch(t, repos)
}

func runOfflineCommandReplayWindowAndEpoch(t *testing.T, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "replay")
	entityID := uuid.New()
	parentID := fixture.location.ID
	envelope := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), entityID, fixture.itemType.ID, &parentID, nil, "Window item"), nil)
	start := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	options := OfflineCommandOptions{
		AutoIncrementAssetID: true,
		ReplayWindow:         time.Hour,
		Now:                  func() time.Time { return start },
	}
	created := runOfflineCommand(t, repos, fixture, envelope, options)
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	createdResult := decodeOfflineCommandResult(t, created)
	assert.Equal(t, "2026-12-21T12:00:00Z", createdResult.AcceptedAt)
	assert.Equal(t, "2026-12-21T13:00:00Z", createdResult.ReplayWindowEndsAt)

	inWindow := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		AutoIncrementAssetID: true,
		ReplayWindow:         time.Hour,
		Now:                  func() time.Time { return start.Add(30 * time.Minute) },
	})
	require.Equal(t, 200, offlineResponseHTTPStatus(inWindow))
	assert.Equal(t, created.Body, inWindow.Body)

	expired := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		AutoIncrementAssetID: true,
		ReplayWindow:         time.Hour,
		Now:                  func() time.Time { return start.Add(2 * time.Hour) },
	})
	require.Equal(t, 409, offlineResponseHTTPStatus(expired))
	expiredResult := decodeOfflineCommandResult(t, expired)
	assert.Equal(t, offlineCommandStatusOutcomeUnknown, expiredResult.Status)
	assert.Equal(t, "replay_window_closed", expiredResult.Code)
	require.NotNil(t, expiredResult.StateRevision)

	again := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{
		AutoIncrementAssetID: true,
		ReplayWindow:         time.Hour,
		Now:                  func() time.Time { return start.Add(3 * time.Hour) },
	})
	require.Equal(t, 409, offlineResponseHTTPStatus(again))
	assert.Equal(t, "replay_window_closed", decodeOfflineCommandResult(t, again).Code)

	receipt, err := repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, receipt)
	var receipts []*ent.OfflineCommandReceipt
	receiptRows, err := repos.Entities.db.OfflineCommandReceipt.Query().
		Where(offlinecommandreceipt.CommandIDEQ(envelope.CommandID)).
		All(ctx)
	require.NoError(t, err)
	receipts = receiptRows
	require.Len(t, receipts, 1)
	assert.Equal(t, offlinecommandreceipt.StatusClosed, receipts[0].Status)

	// A command carrying a non-current epoch is refused as epoch_closed and
	// has no effect, even for an ID not seen before.
	wrongEpochID := uuid.New()
	wrongEpoch := parseOfflineCommandForTest(t, uuid.New(), "entity.create", "epoch_old", fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), wrongEpochID, fixture.itemType.ID, &parentID, nil, "Wrong epoch"), nil)
	wrongEpochResponse, err := repos.Entities.ExecuteOfflineCommand(
		ctx, fixture.group.ID, fixture.user.ID, wrongEpoch, fixture.epoch, OfflineCommandOptions{AutoIncrementAssetID: true},
	)
	require.NoError(t, err)
	require.Equal(t, 409, offlineResponseHTTPStatus(wrongEpochResponse))
	wrongEpochResult := decodeOfflineCommandResult(t, wrongEpochResponse)
	assert.Equal(t, offlineCommandStatusOutcomeUnknown, wrongEpochResult.Status)
	assert.Equal(t, "epoch_closed", wrongEpochResult.Code)
	exists, err := repos.Entities.db.Entity.Query().Where(entity.ID(wrongEpochID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists)
}

func TestOfflineCommandMembershipAndDependenciesSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandMembershipAndDependencies(t, client, repos)
}

func TestOfflineCommandMembershipAndDependenciesPostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandMembershipAndDependencies(t, client, repos)
}

func runOfflineCommandMembershipAndDependencies(t *testing.T, client *ent.Client, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "membership")
	missingLocation := uuid.New()
	itemID := uuid.New()
	itemPayload := createOfflineEntityCommandBody(t, fixture, uuid.New(), itemID, fixture.itemType.ID, &missingLocation, nil, "Placed item")
	itemEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership, itemPayload, nil)
	missing := runOfflineCommand(t, repos, fixture, itemEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(missing))
	missingResult := decodeOfflineCommandResult(t, missing)
	assert.Equal(t, "conflict", missingResult.Status)
	assert.Equal(t, "dependency_missing", missingResult.Code)
	require.NotNil(t, missingResult.Conflicts)
	require.Len(t, *missingResult.Conflicts, 1)
	assert.Equal(t, missingLocation, (*missingResult.Conflicts)[0].RecordID)
	exists, err := client.Entity.Query().Where(entity.ID(itemID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists)

	// Creating the location first and then creating the item inside it is
	// allowed after the location is accepted.
	locationID := uuid.New()
	locationEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), locationID, fixture.locationType.ID, nil, nil, "New shelf"), nil)
	locationCreated := runOfflineCommand(t, repos, fixture, locationEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(locationCreated), string(locationCreated.Body))
	itemPayload[testParentIDField] = locationID.String()
	itemPayload[testCollectionField] = fixture.group.ID.String()
	itemRetry := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership, itemPayload, nil)
	placed := runOfflineCommand(t, repos, fixture, itemRetry, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(placed), string(placed.Body))
	placedResult := decodeOfflineCommandResult(t, placed)
	assert.Equal(t, offlineCommandStatusApplied, placedResult.Status)
	require.NotNil(t, placedResult.Records)
	found := false
	for _, entityRecord := range placedResult.Records.Entities {
		if entityRecord.ID == itemID {
			found = true
			require.NotNil(t, entityRecord.ParentID)
			assert.Equal(t, locationID, *entityRecord.ParentID)
		}
	}
	assert.True(t, found)

	// An ID already owned by another collection is refused without reading or
	// modifying that collection; the savepoint keeps the transaction usable
	// for the conflict response and later commands.
	collisionGroup, err := repos.Groups.GroupCreate(ctx, "Foreign collision collection", uuid.Nil)
	require.NoError(t, err)
	foreignType, err := repos.EntityTypes.GetDefault(ctx, collisionGroup.ID, false)
	require.NoError(t, err)
	foreignEntity, err := repos.Entities.Create(ctx, collisionGroup.ID, EntityCreate{
		Name: "Foreign collision entity", EntityTypeID: foreignType.ID,
	})
	require.NoError(t, err)
	collisionID := uuid.New()
	foreignFieldID := uuid.New()
	_, err = client.EntityField.Create().
		SetID(foreignFieldID).
		SetEntityID(foreignEntity.ID).
		SetType(entityfield.TypeText).
		SetName("Foreign field").
		SetTextValue("secret").
		Save(ctx)
	require.NoError(t, err)
	foreignCollisionCommand := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), foreignEntity.ID, fixture.itemType.ID, &fixture.location.ID, nil, "Collision entity"), nil)
	foreignCollision := runOfflineCommand(t, repos, fixture, foreignCollisionCommand, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(foreignCollision), string(foreignCollision.Body))
	collisionResult := decodeOfflineCommandResult(t, foreignCollision)
	assert.Equal(t, "record_id_conflict", collisionResult.Code)
	require.NotNil(t, collisionResult.Current)
	assert.Empty(t, collisionResult.Current.Entities)
	fieldCollisionPayload := createOfflineEntityCommandBody(t, fixture, uuid.New(), collisionID, fixture.itemType.ID, &fixture.location.ID, nil, "Collision field entity")
	fieldCollisionPayload[testFieldsField] = []map[string]any{{
		"id": foreignFieldID.String(), "type": "text", "name": "Collision field", testTextValueField: "x",
	}}
	fieldCollisionEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		fieldCollisionPayload, nil)
	fieldCollision := runOfflineCommand(t, repos, fixture, fieldCollisionEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(fieldCollision), string(fieldCollision.Body))
	assert.Equal(t, "record_id_conflict", decodeOfflineCommandResult(t, fieldCollision).Code)
	stillAbsent, err := client.Entity.Query().Where(entity.ID(collisionID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, stillAbsent)

	// A new membership incarnation returns membership_changed for old work and
	// allows a fresh command under the new membership.
	oldMembership := fixture.membership
	newMembershipID := uuid.New()
	_, err = client.UserGroup.Update().
		Where(usergroup.UserID(fixture.user.ID), usergroup.GroupID(fixture.group.ID)).
		SetMembershipID(newMembershipID).
		Save(ctx)
	require.NoError(t, err)
	oldCommandID := uuid.New()
	oldMembershipCommand := parseOfflineCommandForTest(t, oldCommandID, "entity.create", fixture.epoch, oldMembership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), uuid.New(), fixture.itemType.ID, &fixture.location.ID, nil, "Old membership item"), nil)
	changed := runOfflineCommand(t, repos, fixture, oldMembershipCommand, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(changed))
	changedResult := decodeOfflineCommandResult(t, changed)
	assert.Equal(t, "membership_changed", changedResult.Status)
	assert.Equal(t, "membership_changed", changedResult.Code)
	assert.Equal(t, oldMembership, changedResult.MembershipID)
	notCreated, err := client.Entity.Query().Where(entity.NameEQ("Old membership item")).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, notCreated)

	fixture.membership = newMembershipID.String()
	newMembershipCommand := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), uuid.New(), fixture.itemType.ID, &fixture.location.ID, nil, "New membership item"), nil)
	created := runOfflineCommand(t, repos, fixture, newMembershipCommand, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	assert.Equal(t, offlineCommandStatusApplied, decodeOfflineCommandResult(t, created).Status)

	// A removed membership is a final access loss before any effect.
	require.NoError(t, repos.Groups.RemoveMember(ctx, fixture.group.ID, fixture.user.ID))
	removedCommand := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), uuid.New(), fixture.itemType.ID, &fixture.location.ID, nil, "Removed member item"), nil)
	_, err = repos.Entities.ExecuteOfflineCommand(
		ctx, fixture.group.ID, fixture.user.ID, removedCommand, fixture.epoch, OfflineCommandOptions{AutoIncrementAssetID: true},
	)
	require.ErrorIs(t, err, ErrOfflineCollectionAccessLost)
	foreignGroup, err := repos.Groups.GroupCreate(ctx, "Foreign offline collection", uuid.Nil)
	require.NoError(t, err)
	_, err = repos.Entities.ExecuteOfflineCommand(
		ctx, foreignGroup.ID, fixture.user.ID, removedCommand, fixture.epoch, OfflineCommandOptions{AutoIncrementAssetID: true},
	)
	require.ErrorIs(t, err, ErrOfflineCollectionAccessLost)
}

func TestOfflineCommandCommercialLimitSQLite(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandCommercialLimit(t, repos)
}

func TestOfflineCommandCommercialLimitPostgres(t *testing.T) {
	_, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandCommercialLimit(t, repos)
}

func runOfflineCommandCommercialLimit(t *testing.T, repos *AllRepos) {
	ctx := context.Background()
	owner, err := repos.Users.CreateHostedProfile(
		ctx, "Commercial owner", uuid.NewString()+"@example.test",
		"https://identity.example.test", uuid.NewString(),
	)
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Second)
	_, _, err = repos.Commercial.RecordCommercialSnapshot(ctx, CommercialSnapshot{
		InstanceID:           testCloudInstanceForRepo,
		Issuer:               "https://identity.example.test",
		Subject:              *owner.OidcSubject,
		Version:              1,
		Revision:             1,
		IssuedAt:             now.Add(-time.Minute),
		ExpiresAt:            now.Add(time.Hour),
		ReceivedAt:           now,
		OwnedStatus:          CommercialEnabled,
		PersonalStatus:       CommercialEnabled,
		CollectionSlots:      1,
		ItemsLimit:           0,
		AttachmentBytesLimit: 1 << 30,
		CanonicalContent:     uuid.NewString(),
	})
	require.NoError(t, err)
	group, err := repos.Groups.CreateHostedCollection(ctx, owner.ID, "Commercial collection")
	require.NoError(t, err)
	locationType, err := repos.EntityTypes.GetDefault(ctx, group.ID, true)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	membership, ok, err := repos.Groups.OfflineMembershipIncarnation(ctx, group.ID, owner.ID)
	require.NoError(t, err)
	require.True(t, ok)
	state, err := repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	fixture := offlineCommandFixture{
		group:      group,
		user:       owner,
		itemType:   itemType,
		epoch:      state.InstanceEpoch,
		membership: membership,
	}

	// Locations do not consume the hosted item allowance.
	locationCommand := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), uuid.New(), locationType.ID, nil, nil, "Allowed location"), nil)
	locationResponse := runOfflineCommand(t, repos, fixture, locationCommand, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(locationResponse), string(locationResponse.Body))

	itemCommand := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), uuid.New(), itemType.ID, nil, nil, "Blocked item"), nil)
	itemResponse := runOfflineCommand(t, repos, fixture, itemCommand, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(itemResponse), string(itemResponse.Body))
	itemResult := decodeOfflineCommandResult(t, itemResponse)
	assert.Equal(t, "rejected", itemResult.Status)
	assert.Equal(t, "itemLimitReached", itemResult.Code)
	exists, err := repos.Entities.db.Entity.Query().Where(entity.NameEQ("Blocked item")).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists)
}

func TestOfflineCommandConcurrentReplaySQLite(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandConcurrentReplay(t, repos)
}

func TestOfflineCommandConcurrentReplayPostgres(t *testing.T) {
	_, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandConcurrentReplay(t, repos)
}

func runOfflineCommandConcurrentReplay(t *testing.T, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "concurrent")
	entityID := uuid.New()
	parentID := fixture.location.ID
	envelope := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), entityID, fixture.itemType.ID, &parentID, nil, "Concurrent create"), nil)
	type result struct {
		response OfflineCommandResponse
		err      error
	}
	const workers = 4
	results := make(chan result, workers)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		go func() {
			<-start
			response, err := repos.Entities.ExecuteOfflineCommand(
				ctx, fixture.group.ID, fixture.user.ID, envelope, fixture.epoch, OfflineCommandOptions{AutoIncrementAssetID: true},
			)
			results <- result{response: response, err: err}
		}()
	}
	close(start)
	var firstBody []byte
	for i := 0; i < workers; i++ {
		outcome := <-results
		require.NoError(t, outcome.err)
		require.Equal(t, 200, offlineResponseHTTPStatus(outcome.response), string(outcome.response.Body))
		if firstBody == nil {
			firstBody = outcome.response.Body
		}
		assert.Equal(t, firstBody, outcome.response.Body)
	}
	count, err := repos.Entities.db.Entity.Query().Where(entity.ID(entityID)).Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	receipts, err := repos.Entities.db.OfflineCommandReceipt.Query().Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, receipts)

	// Concurrent same-ID requests with different content all observe the
	// recorded command conflict and never apply another effect.
	conflicting := parseOfflineCommandForTest(t, envelope.CommandID, "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), entityID, fixture.itemType.ID, &parentID, nil, "Concurrent different"), nil)
	conflictResults := make(chan result, workers)
	startConflict := make(chan struct{})
	for i := 0; i < workers; i++ {
		go func() {
			<-startConflict
			response, err := repos.Entities.ExecuteOfflineCommand(
				ctx, fixture.group.ID, fixture.user.ID, conflicting, fixture.epoch, OfflineCommandOptions{AutoIncrementAssetID: true},
			)
			conflictResults <- result{response: response, err: err}
		}()
	}
	close(startConflict)
	for i := 0; i < workers; i++ {
		outcome := <-conflictResults
		require.NoError(t, outcome.err)
		require.Equal(t, 409, offlineResponseHTTPStatus(outcome.response), string(outcome.response.Body))
		decoded := decodeOfflineCommandResult(t, outcome.response)
		assert.Equal(t, "command_id_conflict", decoded.Code)
	}
	stored, err := repos.Entities.GetOneByGroup(ctx, fixture.group.ID, entityID)
	require.NoError(t, err)
	assert.Equal(t, "Concurrent create", stored.Name)
}

func TestOfflineCommandFieldsAndTagsSQLite(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandFieldsAndTags(t, repos)
}

func TestOfflineCommandFieldsAndTagsPostgres(t *testing.T) {
	_, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandFieldsAndTags(t, repos)
}

func runOfflineCommandFieldsAndTags(t *testing.T, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "fields")
	targetID := uuid.New()
	parentID := fixture.location.ID
	fieldID := uuid.New()
	brandNewFieldID := uuid.New()
	createPayload := createOfflineEntityCommandBody(t, fixture, uuid.New(), targetID, fixture.itemType.ID, &parentID, nil, "Field item")
	createPayload["fields"] = []map[string]any{{
		"id": fieldID.String(), "type": "text", "name": testVoltageName,
		testTextValueField: "18 V",
	}}
	createPayload[testTagIDsField] = []string{fixture.tag.ID.String()}
	created := runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership, createPayload, nil),
		OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))

	tagAdd := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		"tags":              map[string]any{"add": []string{}, "remove": []string{fixture.tag.ID.String()}},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(tagAdd), string(tagAdd.Body))

	fieldMismatch := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": fieldID.String(), "type": "text", "name": testVoltageName,
				testTextValueField: "20 V", testExpectedField: map[string]any{
					"id": fieldID.String(), "type": "text", "name": testVoltageName,
					testTextValueField: "16 V",
				},
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(fieldMismatch), string(fieldMismatch.Body))
	fieldMismatchResult := decodeOfflineCommandResult(t, fieldMismatch)
	assert.Equal(t, "precondition_conflict", fieldMismatchResult.Code)

	staleFieldExpectation := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": fieldID.String(), "type": "text", "name": "RenamedVoltage",
				testTextValueField: "18 V", testExpectedField: map[string]any{
					"id": fieldID.String(), "type": "text", "name": "OldVoltage",
					testTextValueField: "18 V",
				},
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(staleFieldExpectation), string(staleFieldExpectation.Body))
	staleFieldResult := decodeOfflineCommandResult(t, staleFieldExpectation)
	assert.Equal(t, "conflict", staleFieldResult.Status)
	assert.Equal(t, "precondition_conflict", staleFieldResult.Code)

	extraFieldValue := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": fieldID.String(), "type": "text", "name": testVoltageName,
				testTextValueField: "18 V", testNumberValueField: 0,
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(extraFieldValue), string(extraFieldValue.Body))
	assert.Equal(t, "invalid_request", decodeOfflineCommandResult(t, extraFieldValue).Code)

	missingValue := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": fieldID.String(), "type": "text", "name": testVoltageName,
				testExpectedField: map[string]any{
					"id": fieldID.String(), "type": "text", "name": testVoltageName,
					testTextValueField: "18 V",
				},
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(missingValue), string(missingValue.Body))
	assert.Equal(t, "invalid_request", decodeOfflineCommandResult(t, missingValue).Code)

	missingExpected := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": fieldID.String(), "type": "text", "name": testVoltageName,
				testTextValueField: "20 V",
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(missingExpected), string(missingExpected.Body))
	assert.Equal(t, "invalid_request", decodeOfflineCommandResult(t, missingExpected).Code)

	fieldUpdate := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": fieldID.String(), "type": "text", "name": testVoltageName,
				testTextValueField: "20 V", testExpectedField: map[string]any{
					"id": fieldID.String(), "type": "text", "name": testVoltageName,
					testTextValueField: "18 V",
				},
			}, {
				"id": brandNewFieldID.String(), "type": fieldTypeNumber, "name": testCyclesField,
				testNumberValueField: 3,
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(fieldUpdate), string(fieldUpdate.Body))
	updateResult := decodeOfflineCommandResult(t, fieldUpdate)
	require.Len(t, updateResult.Records.Entities, 1)
	assert.Len(t, updateResult.Records.Entities[0].Fields, 2)
	for _, field := range updateResult.Records.Entities[0].Fields {
		switch field.ID {
		case fieldID:
			assert.Equal(t, "20 V", field.TextValue)
		case brandNewFieldID:
			assert.Equal(t, testCyclesField, field.Name)
			assert.Equal(t, 3, field.NumberValue)
		}
	}

	duplicateName := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": fieldID.String(), "type": "text", "name": "SharedName",
				testTextValueField: "20 V", testExpectedField: map[string]any{
					"id": fieldID.String(), "type": "text", "name": testVoltageName,
					testTextValueField: "20 V",
				},
			}, {
				"id": uuid.NewString(), "type": "text", "name": "SharedName",
				testTextValueField: "other",
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(duplicateName), string(duplicateName.Body))
	duplicateResult := decodeOfflineCommandResult(t, duplicateName)
	assert.Equal(t, "conflict", duplicateResult.Status)
	assert.Equal(t, "precondition_conflict", duplicateResult.Code)

	foreignGroup, err := repos.Groups.GroupCreate(ctx, "Field collision group", uuid.Nil)
	require.NoError(t, err)
	foreignType, err := repos.EntityTypes.GetDefault(ctx, foreignGroup.ID, false)
	require.NoError(t, err)
	foreignEntity, err := repos.Entities.Create(ctx, foreignGroup.ID, EntityCreate{Name: "Foreign field owner", EntityTypeID: foreignType.ID})
	require.NoError(t, err)
	foreignFieldID := uuid.New()
	_, err = repos.Entities.db.EntityField.Create().
		SetID(foreignFieldID).
		SetEntityID(foreignEntity.ID).
		SetType(entityfield.TypeText).
		SetName("Foreign field").
		SetTextValue("secret").
		Save(ctx)
	require.NoError(t, err)
	rollbackConflict := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testScalarsField: map[string]any{
			"set":             map[string]any{"name": "Should rollback"},
			testExpectedField: map[string]any{"name": "Field item"},
		},
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": foreignFieldID.String(), "type": "text", "name": "Foreign collision",
				testTextValueField: "x",
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(rollbackConflict), string(rollbackConflict.Body))
	rollbackResult := decodeOfflineCommandResult(t, rollbackConflict)
	assert.Equal(t, "conflict", rollbackResult.Status)
	assert.Equal(t, "precondition_conflict", rollbackResult.Code)
	assert.Equal(t, "field_id_conflict", rollbackResult.Reason)
	require.NotNil(t, rollbackResult.Current)
	require.Len(t, rollbackResult.Current.Entities, 1)
	assert.Equal(t, "Field item", rollbackResult.Current.Entities[0].Name)
	assert.Len(t, rollbackResult.Current.Entities[0].Fields, 2)

	removeWithoutExpected := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"remove": []any{brandNewFieldID.String()},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(removeWithoutExpected), string(removeWithoutExpected.Body))
	assert.Equal(t, "invalid_request", decodeOfflineCommandResult(t, removeWithoutExpected).Code)

	fieldRemove := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"remove": []map[string]any{{
				"id": brandNewFieldID.String(), "type": fieldTypeNumber, "name": testCyclesField, testNumberValueField: 3,
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(fieldRemove), string(fieldRemove.Body))
	removeResult := decodeOfflineCommandResult(t, fieldRemove)
	require.Len(t, removeResult.Records.Entities, 1)
	assert.Len(t, removeResult.Records.Entities[0].Fields, 1)
	assert.Equal(t, fieldID, removeResult.Records.Entities[0].Fields[0].ID)

	resurrectDeleted := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": brandNewFieldID.String(), "type": fieldTypeNumber, "name": testCyclesField,
				testNumberValueField: 4, testExpectedField: map[string]any{
					"id": brandNewFieldID.String(), "type": fieldTypeNumber, "name": testCyclesField,
					testNumberValueField: 3,
				},
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(resurrectDeleted), string(resurrectDeleted.Body))
	resurrectResult := decodeOfflineCommandResult(t, resurrectDeleted)
	assert.Equal(t, "conflict", resurrectResult.Status)
	assert.Equal(t, "record_missing", resurrectResult.Code)
	require.NotNil(t, resurrectResult.Current)
	require.Len(t, resurrectResult.Current.Entities, 1)
	assert.Len(t, resurrectResult.Current.Entities[0].Fields, 1)

	blankName := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": uuid.NewString(), "type": "text", "name": "   ",
				testTextValueField: "x",
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(blankName), string(blankName.Body))
	assert.Equal(t, "invalid_request", decodeOfflineCommandResult(t, blankName).Code)

	timeFieldID := uuid.New()
	timeCreate := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": timeFieldID.String(), "type": "time", "name": testCheckedField,
				testTimeValueField: "2026-06-01T10:00:00Z",
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(timeCreate), string(timeCreate.Body))

	timeUpdate := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": timeFieldID.String(), "type": "time", "name": testCheckedField,
				testTimeValueField: "2026-06-02T10:00:00Z", testExpectedField: map[string]any{
					"id": timeFieldID.String(), "type": "time", "name": testCheckedField,
					testTimeValueField: "2026-06-01T12:00:00+02:00",
				},
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(timeUpdate), string(timeUpdate.Body))
	timeUpdateResult := decodeOfflineCommandResult(t, timeUpdate)
	require.Len(t, timeUpdateResult.Records.Entities, 1)
	var timeValue *string
	for _, field := range timeUpdateResult.Records.Entities[0].Fields {
		if field.ID == timeFieldID {
			timeValue = field.TimeValue
		}
	}
	require.NotNil(t, timeValue)
	assert.Equal(t, "2026-06-02T10:00:00Z", *timeValue)

	emptyTimeExpected := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   targetID.String(),
		testFieldsField: map[string]any{
			"set": []map[string]any{{
				"id": timeFieldID.String(), "type": "time", "name": testCheckedField,
				testTimeValueField: "2026-06-03T10:00:00Z", testExpectedField: map[string]any{
					"id": timeFieldID.String(), "type": "time", "name": testCheckedField,
					testTimeValueField: "",
				},
			}},
		},
	}, nil), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(emptyTimeExpected), string(emptyTimeExpected.Body))
	assert.Equal(t, "invalid_request", decodeOfflineCommandResult(t, emptyTimeExpected).Code)
}
