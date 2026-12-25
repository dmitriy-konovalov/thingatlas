package repo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/maintenanceentry"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

const (
	testMaintenanceIDField       = "maintenanceId"
	testMaintenanceExistsField   = "maintenanceExists"
	testMaintenanceIDAbsentField = "maintenanceIdAbsent"
)

func TestOfflineCommandMaintenanceSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandMaintenanceFlow(t, client, repos)
}

func TestOfflineCommandMaintenancePostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandMaintenanceFlow(t, client, repos)
}

func maintenanceCreatePayload(
	t *testing.T,
	fixture offlineCommandFixture,
	maintenanceID, entityID uuid.UUID,
	name string,
	completedDate, scheduledDate any,
	description, cost string,
) map[string]any {
	t.Helper()
	return map[string]any{
		testMaintenanceIDField:             maintenanceID.String(),
		"entityId":                         entityID.String(),
		offlineMaintenanceFieldCompleted:   completedDate,
		offlineMaintenanceFieldScheduled:   scheduledDate,
		"name":                             name,
		offlineMaintenanceFieldDescription: description,
		"cost":                             cost,
		testCollectionField:                fixture.group.ID.String(),
	}
}

func maintenanceCommandResultByID(
	t *testing.T,
	result OfflineCommandResult,
	id uuid.UUID,
) *OfflineSnapshotMaintenanceEntry {
	t.Helper()
	require.NotNil(t, result.Records)
	for i := range result.Records.MaintenanceEntries {
		if result.Records.MaintenanceEntries[i].ID == id {
			return &result.Records.MaintenanceEntries[i]
		}
	}
	return nil
}

func maintenanceResultEntity(
	t *testing.T,
	result OfflineCommandResult,
	id uuid.UUID,
) *OfflineSnapshotEntity {
	t.Helper()
	require.NotNil(t, result.Records)
	for i := range result.Records.Entities {
		if result.Records.Entities[i].ID == id {
			return &result.Records.Entities[i]
		}
	}
	return nil
}

//nolint:gocyclo // end-to-end transactional maintenance command coverage on both databases
func runOfflineCommandMaintenanceFlow(t *testing.T, client *ent.Client, repos *AllRepos) {
	t.Helper()
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "maintenance")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name:         "Lubrication rig",
		EntityTypeID: fixture.itemType.ID,
	})
	require.NoError(t, err)

	beforeSnapshot, err := repos.Entities.OfflineSnapshotWithWrite(
		ctx, fixture.group.ID, fixture.user.ID, fixture.epoch,
	)
	require.NoError(t, err)
	require.NotNil(t, beforeSnapshot.Write)
	require.Empty(t, beforeSnapshot.MaintenanceEntries)
	parentBefore := *findOfflineSnapshotEntity(beforeSnapshot, item.ID)

	today := types.DateFromTime(time.Now())
	todayText := today.String()
	maintenanceID := uuid.New()
	createCommandID := uuid.New()
	createPayload := maintenanceCreatePayload(
		t, fixture, maintenanceID, item.ID, "Lubricate chuck",
		nil, todayText, "Light oil", "12.5",
	)
	createEnvelope := parseOfflineCommandForTest(
		t, createCommandID, "maintenance.create", fixture.epoch, fixture.membership,
		createPayload, map[string]any{offlinePreconditionEntityExists: true, testMaintenanceIDAbsentField: true},
	)
	created := runOfflineCommand(t, repos, fixture, createEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	createResult := decodeOfflineCommandResult(t, created)
	assert.Equal(t, "applied", createResult.Status)
	require.NotNil(t, createResult.StateRevision)
	assert.Greater(t, *createResult.StateRevision, beforeSnapshot.Write.StateRevision)
	entry := maintenanceCommandResultByID(t, createResult, maintenanceID)
	require.NotNil(t, entry)
	assert.Equal(t, item.ID, entry.EntityID)
	assert.Equal(t, "Lubricate chuck", entry.Name)
	assert.Equal(t, "Light oil", entry.Description)
	assert.Equal(t, "12.5", entry.Cost)
	assert.Nil(t, entry.CompletedDate)
	require.NotNil(t, entry.ScheduledDate)
	assert.Equal(t, todayText, *entry.ScheduledDate)
	assert.NotEmpty(t, entry.Version)
	parentAfterCreate := maintenanceResultEntity(t, createResult, item.ID)
	require.NotNil(t, parentAfterCreate)
	assert.NotEqual(t, parentBefore.Version, parentAfterCreate.Version, "maintenance change bumps the parent entity version")
	require.NotNil(t, createResult.Removed)
	assert.Empty(t, createResult.Removed.MaintenanceEntries)

	rows, err := client.MaintenanceEntry.Query().Where(maintenanceentry.ID(maintenanceID)).All(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)

	afterCreateSnapshot, err := repos.Entities.OfflineSnapshot(ctx, fixture.group.ID)
	require.NoError(t, err)
	require.Len(t, afterCreateSnapshot.MaintenanceEntries, 1)
	assert.Equal(t, maintenanceID, afterCreateSnapshot.MaintenanceEntries[0].ID)
	scheduled, err := repos.MaintEntry.GetScheduled(ctx, fixture.group.ID, today)
	require.NoError(t, err)
	require.Len(t, scheduled, 1)
	assert.Equal(t, maintenanceID, scheduled[0].ID)
	count, err := repos.MaintEntry.CountScheduled(ctx, fixture.group.ID, today)
	require.NoError(t, err)
	assert.Equal(t, 1, count)

	// Lost response retry returns the exact recorded result and leaves one row.
	replay := runOfflineCommand(t, repos, fixture, createEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, created.Body, replay.Body)
	rowCount, err := client.MaintenanceEntry.Query().Where(maintenanceentry.EntityIDEQ(item.ID)).Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, rowCount)

	// The same command ID with different content is refused without a second row.
	changedPayload := maintenanceCreatePayload(
		t, fixture, maintenanceID, item.ID, "Changed chuck",
		nil, todayText, "", "0",
	)
	changedEnvelope := parseOfflineCommandForTest(
		t, createCommandID, "maintenance.create", fixture.epoch, fixture.membership,
		changedPayload, map[string]any{offlinePreconditionEntityExists: true, testMaintenanceIDAbsentField: true},
	)
	changed := runOfflineCommand(t, repos, fixture, changedEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(changed))
	assert.Equal(t, "command_id_conflict", decodeOfflineCommandResult(t, changed).Code)
	rowCount, err = client.MaintenanceEntry.Query().Where(maintenanceentry.EntityIDEQ(item.ID)).Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, rowCount)

	// A different command reusing the maintenance UUID reports an explicit ID conflict.
	duplicateIDEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.create", fixture.epoch, fixture.membership,
		maintenanceCreatePayload(t, fixture, maintenanceID, item.ID, "Duplicate id", nil, todayText, "", "0"),
		map[string]any{offlinePreconditionEntityExists: true, testMaintenanceIDAbsentField: true},
	)
	duplicateID := runOfflineCommand(t, repos, fixture, duplicateIDEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(duplicateID))
	duplicateIDResult := decodeOfflineCommandResult(t, duplicateID)
	assert.Equal(t, "record_id_conflict", duplicateIDResult.Code)
	require.NotNil(t, duplicateIDResult.Conflicts)
	require.Len(t, *duplicateIDResult.Conflicts, 1)
	assert.Equal(t, entry.Version, *(*duplicateIDResult.Conflicts)[0].CurrentVersion)

	// Addressed independent field edits merge; a stale edit of the same field conflicts.
	nameEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:         maintenanceID.String(),
			testCollectionField:            fixture.group.ID.String(),
			"set":                          map[string]any{"name": "Renamed chuck"},
			offlineAttachmentFieldExpected: map[string]any{"name": "Lubricate chuck"},
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	nameResponse := runOfflineCommand(t, repos, fixture, nameEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(nameResponse), string(nameResponse.Body))
	nameResult := decodeOfflineCommandResult(t, nameResponse)
	assert.Equal(t, "applied", nameResult.Status)
	renamedEntry := maintenanceCommandResultByID(t, nameResult, maintenanceID)
	require.NotNil(t, renamedEntry)
	assert.Equal(t, "Renamed chuck", renamedEntry.Name)
	assert.NotEqual(t, entry.Version, renamedEntry.Version)
	parentAfterRename := maintenanceResultEntity(t, nameResult, item.ID)
	require.NotNil(t, parentAfterRename)
	assert.NotEqual(t, parentAfterCreate.Version, parentAfterRename.Version)

	descriptionEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:         maintenanceID.String(),
			testCollectionField:            fixture.group.ID.String(),
			"set":                          map[string]any{offlineMaintenanceFieldDescription: "Grease bearing"},
			offlineAttachmentFieldExpected: map[string]any{offlineMaintenanceFieldDescription: "Light oil"},
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	descriptionResponse := runOfflineCommand(t, repos, fixture, descriptionEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(descriptionResponse), string(descriptionResponse.Body))
	descriptionResult := decodeOfflineCommandResult(t, descriptionResponse)
	merged := maintenanceCommandResultByID(t, descriptionResult, maintenanceID)
	require.NotNil(t, merged)
	assert.Equal(t, "Renamed chuck", merged.Name, "independent concurrent name edit is preserved")
	assert.Equal(t, "Grease bearing", merged.Description)

	staleNameEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:         maintenanceID.String(),
			testCollectionField:            fixture.group.ID.String(),
			"set":                          map[string]any{"name": "Stale chuck"},
			offlineAttachmentFieldExpected: map[string]any{"name": "Lubricate chuck"},
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	staleName := runOfflineCommand(t, repos, fixture, staleNameEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(staleName))
	staleNameResult := decodeOfflineCommandResult(t, staleName)
	assert.Equal(t, "precondition_conflict", staleNameResult.Code)
	require.NotNil(t, staleNameResult.Conflicts)
	require.Len(t, *staleNameResult.Conflicts, 1)
	assert.Equal(t, "name", (*staleNameResult.Conflicts)[0].Field)
	assert.Equal(t, "Renamed chuck", (*staleNameResult.Conflicts)[0].Current)
	require.NotNil(t, staleNameResult.Current)
	require.Len(t, staleNameResult.Current.MaintenanceEntries, 1)
	assert.Equal(t, "Renamed chuck", staleNameResult.Current.MaintenanceEntries[0].Name)

	// Reminder reads observe accepted date updates and completion.
	rescheduleEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:         maintenanceID.String(),
			testCollectionField:            fixture.group.ID.String(),
			"set":                          map[string]any{offlineMaintenanceFieldScheduled: today.Time().AddDate(0, 0, 1).Format("2006-01-02")},
			offlineAttachmentFieldExpected: map[string]any{offlineMaintenanceFieldScheduled: todayText},
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	rescheduled := runOfflineCommand(t, repos, fixture, rescheduleEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(rescheduled), string(rescheduled.Body))
	count, err = repos.MaintEntry.CountScheduled(ctx, fixture.group.ID, today)
	require.NoError(t, err)
	assert.Zero(t, count, "moving a scheduled date off today updates reminder data")
	countTomorrow, err := repos.MaintEntry.CountScheduled(ctx, fixture.group.ID, types.DateFromTime(today.Time().AddDate(0, 0, 1)))
	require.NoError(t, err)
	assert.Equal(t, 1, countTomorrow)

	completeEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:         maintenanceID.String(),
			testCollectionField:            fixture.group.ID.String(),
			"set":                          map[string]any{offlineMaintenanceFieldCompleted: todayText},
			offlineAttachmentFieldExpected: map[string]any{offlineMaintenanceFieldCompleted: nil},
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	completed := runOfflineCommand(t, repos, fixture, completeEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(completed), string(completed.Body))
	completedEntry := maintenanceCommandResultByID(t, decodeOfflineCommandResult(t, completed), maintenanceID)
	require.NotNil(t, completedEntry)
	require.NotNil(t, completedEntry.CompletedDate)
	assert.Equal(t, todayText, *completedEntry.CompletedDate)

	// Whole-payload updates compare expectedVersion and report a matched version conflict.
	currentVersion := completedEntry.Version
	unauthorizedVersionEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:             maintenanceID.String(),
			testCollectionField:                fixture.group.ID.String(),
			testExpectedVersionField:           entry.Version,
			offlineMaintenanceFieldCompleted:   todayText,
			offlineMaintenanceFieldScheduled:   nil,
			"name":                             "Whole stale",
			offlineMaintenanceFieldDescription: "",
			"cost":                             "0",
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	staleVersion := runOfflineCommand(t, repos, fixture, unauthorizedVersionEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(staleVersion))
	staleVersionResult := decodeOfflineCommandResult(t, staleVersion)
	assert.Equal(t, "precondition_conflict", staleVersionResult.Code)
	assert.Equal(t, "version_mismatch", staleVersionResult.Reason)

	wholeEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:             maintenanceID.String(),
			testCollectionField:                fixture.group.ID.String(),
			testExpectedVersionField:           currentVersion,
			offlineMaintenanceFieldCompleted:   nil,
			offlineMaintenanceFieldScheduled:   todayText,
			"name":                             "Whole replacement",
			offlineMaintenanceFieldDescription: "Full payload",
			"cost":                             "20",
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	wholeResponse := runOfflineCommand(t, repos, fixture, wholeEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(wholeResponse), string(wholeResponse.Body))
	wholeResult := decodeOfflineCommandResult(t, wholeResponse)
	wholeEntry := maintenanceCommandResultByID(t, wholeResult, maintenanceID)
	require.NotNil(t, wholeEntry)
	assert.Equal(t, "Whole replacement", wholeEntry.Name)
	assert.Equal(t, "Full payload", wholeEntry.Description)
	assert.Equal(t, "20", wholeEntry.Cost)
	assert.Nil(t, wholeEntry.CompletedDate)
	count, err = repos.MaintEntry.CountScheduled(ctx, fixture.group.ID, today)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "restoring the schedule makes the reminder data visible again")

	// An addressed no-op is accepted as unchanged and returns authoritative records.
	unchangedEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:         maintenanceID.String(),
			testCollectionField:            fixture.group.ID.String(),
			"set":                          map[string]any{"name": "Whole replacement"},
			offlineAttachmentFieldExpected: map[string]any{"name": "Whole replacement"},
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	unchanged := runOfflineCommand(t, repos, fixture, unchangedEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(unchanged), string(unchanged.Body))
	assert.Equal(t, "unchanged", decodeOfflineCommandResult(t, unchanged).Status)

	// One conflicting entry does not block independent operations on another entry.
	secondID := uuid.New()
	secondCreate := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.create", fixture.epoch, fixture.membership,
		maintenanceCreatePayload(t, fixture, secondID, item.ID, "Second check", nil, todayText, "", "0"),
		map[string]any{offlinePreconditionEntityExists: true, testMaintenanceIDAbsentField: true},
	)
	secondResponse := runOfflineCommand(t, repos, fixture, secondCreate, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(secondResponse), string(secondResponse.Body))
	secondEntry := maintenanceCommandResultByID(t, decodeOfflineCommandResult(t, secondResponse), secondID)
	require.NotNil(t, secondEntry)

	secondUpdate := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:         secondID.String(),
			testCollectionField:            fixture.group.ID.String(),
			"set":                          map[string]any{offlineMaintenanceFieldDescription: "Independent edit"},
			offlineAttachmentFieldExpected: map[string]any{offlineMaintenanceFieldDescription: ""},
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	secondUpdated := runOfflineCommand(t, repos, fixture, secondUpdate, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(secondUpdated), string(secondUpdated.Body))
	assert.Equal(t, "applied", decodeOfflineCommandResult(t, secondUpdated).Status)

	// Delete checks expectedVersion, removes the row and returns the updated parent.
	wrongDelete := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.delete", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:   secondID.String(),
			testCollectionField:      fixture.group.ID.String(),
			testExpectedVersionField: testStaleVersion,
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	wrongDeleteResponse := runOfflineCommand(t, repos, fixture, wrongDelete, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(wrongDeleteResponse))
	wrongDeleteResult := decodeOfflineCommandResult(t, wrongDeleteResponse)
	assert.Equal(t, "precondition_conflict", wrongDeleteResult.Code)
	assert.Equal(t, "version_mismatch", wrongDeleteResult.Reason)
	exists, err := client.MaintenanceEntry.Query().Where(maintenanceentry.ID(secondID)).Exist(ctx)
	require.NoError(t, err)
	assert.True(t, exists)

	secondVersion := maintenanceCommandResultByID(
		t, decodeOfflineCommandResult(t, secondUpdated), secondID,
	).Version
	deleteEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.delete", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:   secondID.String(),
			testCollectionField:      fixture.group.ID.String(),
			testExpectedVersionField: secondVersion,
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	deleted := runOfflineCommand(t, repos, fixture, deleteEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(deleted), string(deleted.Body))
	deleteResult := decodeOfflineCommandResult(t, deleted)
	assert.Equal(t, "applied", deleteResult.Status)
	require.NotNil(t, deleteResult.Removed)
	assert.Equal(t, []uuid.UUID{secondID}, deleteResult.Removed.MaintenanceEntries)
	deletedParent := maintenanceResultEntity(t, deleteResult, item.ID)
	require.NotNil(t, deletedParent)
	assert.NotEqual(t, parentAfterRename.Version, deletedParent.Version)
	exists, err = client.MaintenanceEntry.Query().Where(maintenanceentry.ID(secondID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists)
	deleteReplay := runOfflineCommand(t, repos, fixture, deleteEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(deleteReplay))
	assert.Equal(t, deleted.Body, deleteReplay.Body)
	secondDelete := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.delete", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:   secondID.String(),
			testCollectionField:      fixture.group.ID.String(),
			testExpectedVersionField: secondVersion,
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	secondDeleteResult := decodeOfflineCommandResult(
		t, runOfflineCommand(t, repos, fixture, secondDelete, OfflineCommandOptions{}),
	)
	assert.Equal(t, "record_missing", secondDeleteResult.Code)

	// Validation failures reject without a row.
	invalidID := uuid.New()
	invalidPayloads := []map[string]any{
		maintenanceCreatePayload(t, fixture, invalidID, item.ID, "Missing dates", nil, nil, "", "0"),
		maintenanceCreatePayload(t, fixture, invalidID, item.ID, " ", nil, todayText, "", "0"),
		maintenanceCreatePayload(t, fixture, invalidID, item.ID, "Too long description", nil, todayText,
			string(make([]rune, offlineMaintenanceDescriptionLimit+1)), "0"),
	}
	for _, payload := range invalidPayloads {
		invalid := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(
			t, uuid.New(), "maintenance.create", fixture.epoch, fixture.membership,
			payload, map[string]any{offlinePreconditionEntityExists: true, testMaintenanceIDAbsentField: true},
		), OfflineCommandOptions{})
		require.Equal(t, 409, offlineResponseHTTPStatus(invalid))
		invalidResult := decodeOfflineCommandResult(t, invalid)
		assert.Equal(t, "rejected", invalidResult.Status)
		assert.Equal(t, "invalid_request", invalidResult.Code)
	}
	invalidExists, err := client.MaintenanceEntry.Query().Where(maintenanceentry.ID(invalidID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, invalidExists)

	// Foreign collection maintenance entries are invisible to update/delete.
	foreignGroup, err := repos.Groups.GroupCreate(ctx, "Foreign maintenance", uuid.Nil)
	require.NoError(t, err)
	foreignType, err := repos.EntityTypes.GetDefault(ctx, foreignGroup.ID, false)
	require.NoError(t, err)
	foreignItem, err := repos.Entities.Create(ctx, foreignGroup.ID, EntityCreate{
		Name:         "Foreign item",
		EntityTypeID: foreignType.ID,
	})
	require.NoError(t, err)
	foreignEntry, err := repos.MaintEntry.Create(ctx, foreignGroup.ID, foreignItem.ID, MaintenanceEntryCreate{
		ScheduledDate: today,
		Name:          "Foreign secret maintenance",
	})
	require.NoError(t, err)
	foreignDelete := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.delete", fixture.epoch, fixture.membership,
		map[string]any{
			testMaintenanceIDField:   foreignEntry.ID.String(),
			testCollectionField:      fixture.group.ID.String(),
			testExpectedVersionField: "ver_any",
		},
		map[string]any{testMaintenanceExistsField: true},
	)
	foreignResult := decodeOfflineCommandResult(
		t, runOfflineCommand(t, repos, fixture, foreignDelete, OfflineCommandOptions{}),
	)
	assert.Equal(t, "record_missing", foreignResult.Code)
	foreignStillExists, err := client.MaintenanceEntry.Query().Where(maintenanceentry.ID(foreignEntry.ID)).Exist(ctx)
	require.NoError(t, err)
	assert.True(t, foreignStillExists)

	// Deleting the linked entity makes a queued maintenance create explicit.
	deletedItemID := uuid.New()
	deletedItemCommand := parseOfflineCommandForTest(
		t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(
			t, fixture, uuid.New(), deletedItemID, fixture.itemType.ID, &fixture.location.ID, nil, "Soon deleted",
		),
		map[string]any{"entityIdAbsent": true},
	)
	deletedItemResponse := runOfflineCommand(t, repos, fixture, deletedItemCommand, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(deletedItemResponse), string(deletedItemResponse.Body))
	require.NoError(t, repos.Entities.DeleteByGroup(ctx, fixture.group.ID, deletedItemID))
	missingParentCreate := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.create", fixture.epoch, fixture.membership,
		maintenanceCreatePayload(t, fixture, uuid.New(), deletedItemID, "Orphan work", nil, todayText, "", "0"),
		map[string]any{offlinePreconditionEntityExists: true, testMaintenanceIDAbsentField: true},
	)
	missingParentResponse := runOfflineCommand(t, repos, fixture, missingParentCreate, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(missingParentResponse))
	missingParentResult := decodeOfflineCommandResult(t, missingParentResponse)
	assert.Equal(t, "record_missing", missingParentResult.Code)
	require.NotNil(t, missingParentResult.Conflicts)
	assert.Equal(t, offlineEntityRecordType, (*missingParentResult.Conflicts)[0].RecordType)
	assert.Equal(t, deletedItemID, (*missingParentResult.Conflicts)[0].RecordID)
	orphanCount, err := client.MaintenanceEntry.Query().Where(maintenanceentry.NameEQ("Orphan work")).Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, orphanCount)

	// Deleting the item cascades its entries; later maintenance commands report
	// the entry as missing instead of recreating or modifying another record.
	require.NoError(t, repos.Entities.DeleteByGroup(ctx, fixture.group.ID, item.ID))
	cascaded, err := client.MaintenanceEntry.Query().
		Where(maintenanceentry.HasEntityWith(entity.HasGroupWith(group.ID(fixture.group.ID)))).
		Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, cascaded)
	count, err = repos.MaintEntry.CountScheduled(ctx, fixture.group.ID, today)
	require.NoError(t, err)
	assert.Zero(t, count)
}

func TestOfflineCommandMaintenanceAccessRulesSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandMaintenanceAccessRules(t, client, repos)
}

func TestOfflineCommandMaintenanceAccessRulesPostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandMaintenanceAccessRules(t, client, repos)
}

func runOfflineCommandMaintenanceAccessRules(t *testing.T, client *ent.Client, repos *AllRepos) {
	t.Helper()
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "maintenance-access")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name:         "Access item",
		EntityTypeID: fixture.itemType.ID,
	})
	require.NoError(t, err)
	envelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.create", fixture.epoch, fixture.membership,
		maintenanceCreatePayload(
			t, fixture, uuid.New(), item.ID, "Access check",
			nil, types.DateFromTime(time.Now()).String(), "", "0",
		),
		map[string]any{offlinePreconditionEntityExists: true, testMaintenanceIDAbsentField: true},
	)

	// Membership change stops old commands without a partial write.
	newMembership := uuid.New()
	_, err = client.UserGroup.Update().
		Where(
			usergroup.UserIDEQ(fixture.user.ID),
			usergroup.GroupIDEQ(fixture.group.ID),
		).
		SetMembershipID(newMembership).
		Save(ctx)
	require.NoError(t, err)
	changed := runOfflineCommand(t, repos, fixture, envelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(changed))
	changedResult := decodeOfflineCommandResult(t, changed)
	assert.Equal(t, "membership_changed", changedResult.Status)
	matches, err := client.MaintenanceEntry.Query().
		Where(maintenanceentry.HasEntityWith(entity.HasGroupWith(group.ID(fixture.group.ID)))).
		Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, matches)

	// A fresh command ID under the new membership can apply while the old
	// command stays stopped and produced no duplicate row.
	fixture.membership = newMembership.String()
	freshMaintenanceID := uuid.New()
	freshEnvelope := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.create", fixture.epoch, fixture.membership,
		maintenanceCreatePayload(
			t, fixture, freshMaintenanceID, item.ID, "Access check fresh",
			nil, types.DateFromTime(time.Now()).String(), "", "0",
		),
		map[string]any{offlinePreconditionEntityExists: true, testMaintenanceIDAbsentField: true},
	)
	fresh := runOfflineCommand(t, repos, fixture, freshEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(fresh), string(fresh.Body))
	assert.Equal(t, "applied", decodeOfflineCommandResult(t, fresh).Status)

	// Final access loss refuses the next command and keeps no new row.
	require.NoError(t, repos.Groups.RemoveMember(ctx, fixture.group.ID, fixture.user.ID))
	second := parseOfflineCommandForTest(
		t, uuid.New(), "maintenance.create", fixture.epoch, fixture.membership,
		maintenanceCreatePayload(
			t, fixture, uuid.New(), item.ID, "After removal",
			nil, types.DateFromTime(time.Now()).String(), "", "0",
		),
		map[string]any{offlinePreconditionEntityExists: true, testMaintenanceIDAbsentField: true},
	)
	_, err = repos.Entities.ExecuteOfflineCommand(
		ctx, fixture.group.ID, fixture.user.ID, second, fixture.epoch, OfflineCommandOptions{},
	)
	require.ErrorIs(t, err, ErrOfflineCollectionAccessLost)
	matches, err = client.MaintenanceEntry.Query().Where(maintenanceentry.NameEQ("After removal")).Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, matches)
}
