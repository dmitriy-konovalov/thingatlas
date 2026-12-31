package repo

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityfield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"gocloud.dev/blob"
)

const (
	testParentIDField         = "parentId"
	testLocationIDField       = "locationId"
	testEntityTypeIDField     = "entityTypeId"
	testSyncChildrenField     = "syncChildEntityLocations"
	testEntityExistsField     = "entityExists"
	testExpectedVersionField  = "expectedVersion"
	testStaleVersion          = "ver_stale"
	testSourceIDField         = "sourceId"
	testNewEntityIDField      = "newEntityId"
	testCopyPrefixField       = "copyPrefix"
	testCopyAttachmentsField  = "copyAttachments"
	testCopyMaintenanceField  = "copyMaintenance"
	testCopyCustomFieldsField = "copyCustomFields"
	testDefaultCopyPrefix     = "Copy of "
	testPhotoFileName         = "photo.png"
	testVoltageFieldName      = "Voltage"
	testBadStorageURL         = "unknown://bucket"
)

func TestOfflineCommandEntityMutationsSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandEntityMutations(t, client, repos)
}

func TestOfflineCommandEntityMutationsPostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandEntityMutations(t, client, repos)
}

func runOfflineCommandEntityMutations(t *testing.T, client *ent.Client, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "mutations")
	repos.Attachments.thumbnail = config.Thumbnail{Width: 16, Height: 16}

	secondLocation, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Basement " + uuid.NewString()[:4], EntityTypeID: fixture.locationType.ID,
	})
	require.NoError(t, err)
	itemID := uuid.New()
	parentLocation := fixture.location.ID
	itemCreate := parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership,
		createOfflineEntityCommandBody(t, fixture, uuid.New(), itemID, fixture.itemType.ID, &parentLocation, nil, "Movable item"), nil)
	require.Equal(t, 200, offlineResponseHTTPStatus(runOfflineCommand(t, repos, fixture, itemCreate, OfflineCommandOptions{})))

	// Move conflict, missing destination, cycle and explicit child versions.
	movePayload := func(set, expected map[string]any, children any) map[string]any {
		payload := map[string]any{
			testCollectionField: fixture.group.ID.String(),
			testEntityIDField:   itemID.String(),
			"set":               set,
			testExpectedField:   expected,
		}
		if children != nil {
			payload["children"] = children
		}
		return payload
	}
	movePreconditions := map[string]any{testEntityExistsField: true}
	missingID := uuid.New()
	missingMove := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, movePayload(
		map[string]any{testParentIDField: missingID.String()},
		map[string]any{
			testParentIDField:     fixture.location.ID.String(),
			testLocationIDField:   nil,
			testEntityTypeIDField: fixture.itemType.ID.String(),
			testSyncChildrenField: false,
		}, nil), movePreconditions)
	missingResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, missingMove, OfflineCommandOptions{}))
	assert.Equal(t, "conflict", missingResult.Status)
	assert.Equal(t, "dependency_missing", missingResult.Code)
	assert.Equal(t, "destination_missing", missingResult.Reason)
	require.NotNil(t, missingResult.Conflicts)
	require.Len(t, *missingResult.Conflicts, 1)
	assert.Equal(t, missingID, (*missingResult.Conflicts)[0].RecordID)
	require.NotNil(t, missingResult.Current)
	assert.NotEmpty(t, missingResult.Current.Entities)

	staleMove := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, movePayload(
		map[string]any{testParentIDField: secondLocation.ID.String()},
		map[string]any{
			testParentIDField:     uuid.NewString(),
			testLocationIDField:   nil,
			testEntityTypeIDField: fixture.itemType.ID.String(),
			testSyncChildrenField: false,
		}, nil), movePreconditions)
	staleResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, staleMove, OfflineCommandOptions{}))
	assert.Equal(t, "conflict", staleResult.Status)
	assert.Equal(t, "precondition_conflict", staleResult.Code)
	stillInAttic, err := client.Entity.Query().Where(entity.ID(itemID)).QueryParent().OnlyID(ctx)
	require.NoError(t, err)
	assert.Equal(t, fixture.location.ID, stillInAttic)

	// Cycle refusal: moving a location under its descendant location is rejected.
	childLocation, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Child location", EntityTypeID: fixture.locationType.ID, ParentID: fixture.location.ID,
	})
	require.NoError(t, err)
	cycleMove := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   fixture.location.ID.String(),
		"set":               map[string]any{testParentIDField: childLocation.ID.String()},
		testExpectedField: map[string]any{
			testParentIDField:     nil,
			testLocationIDField:   nil,
			testEntityTypeIDField: fixture.locationType.ID.String(),
			testSyncChildrenField: false,
		},
	}, movePreconditions)
	cycleResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, cycleMove, OfflineCommandOptions{}))
	assert.Equal(t, "rejected", cycleResult.Status)
	assert.Equal(t, "rule_violation", cycleResult.Code)
	assert.Equal(t, "cycle", cycleResult.Reason)

	// Sync children clears only explicitly listed children with current versions;
	// a child added or left out of the frozen list is never touched.
	firstChild, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Listed child", EntityTypeID: fixture.itemType.ID, ParentID: itemID, LocationID: secondLocation.ID,
	})
	require.NoError(t, err)
	secondChild, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Unlisted child", EntityTypeID: fixture.itemType.ID, ParentID: itemID, LocationID: secondLocation.ID,
	})
	require.NoError(t, err)
	beforeMove := mustSnapshot(t, repos, fixture)
	listedVersion := findSnapshotEntity(t, beforeMove, firstChild.ID).Version
	moveWithChildren := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, movePayload(
		map[string]any{testParentIDField: secondLocation.ID.String(), testSyncChildrenField: true},
		map[string]any{
			testParentIDField:     fixture.location.ID.String(),
			testLocationIDField:   nil,
			testEntityTypeIDField: fixture.itemType.ID.String(),
			testSyncChildrenField: false,
		}, []map[string]any{{"id": firstChild.ID.String(), "version": listedVersion}}), movePreconditions)
	staleChildMove := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, movePayload(
		map[string]any{testSyncChildrenField: true},
		map[string]any{
			testParentIDField:     fixture.location.ID.String(),
			testLocationIDField:   nil,
			testEntityTypeIDField: fixture.itemType.ID.String(),
			testSyncChildrenField: false,
		}, []map[string]any{{"id": firstChild.ID.String(), "version": "ver_wrong"}}), movePreconditions)
	staleChildResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, staleChildMove, OfflineCommandOptions{}))
	assert.Equal(t, "conflict", staleChildResult.Status)
	assert.Equal(t, "precondition_conflict", staleChildResult.Code)
	assert.Equal(t, "child_changed", staleChildResult.Reason)
	require.NotNil(t, staleChildResult.Conflicts)
	require.Len(t, *staleChildResult.Conflicts, 1)
	assert.Equal(t, firstChild.ID, (*staleChildResult.Conflicts)[0].RecordID)

	moved := runOfflineCommand(t, repos, fixture, moveWithChildren, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(moved), string(moved.Body))
	moveResult := decodeOfflineCommandResult(t, moved)
	assert.Equal(t, "applied", moveResult.Status)
	require.NotNil(t, moveResult.Records)
	recordsByID := map[uuid.UUID]OfflineSnapshotEntity{}
	for _, record := range moveResult.Records.Entities {
		recordsByID[record.ID] = record
	}
	require.Contains(t, recordsByID, itemID)
	require.NotNil(t, recordsByID[itemID].ParentID)
	assert.Equal(t, secondLocation.ID, *recordsByID[itemID].ParentID)
	assert.True(t, recordsByID[itemID].SyncChildEntityLocations)
	require.Contains(t, recordsByID, firstChild.ID)
	assert.Nil(t, recordsByID[firstChild.ID].LocationID)
	require.Contains(t, recordsByID, fixture.location.ID)
	require.Contains(t, recordsByID, secondLocation.ID)
	assert.NotContains(t, recordsByID, secondChild.ID)
	unlistedAfter, err := repos.Entities.GetOneByGroup(ctx, fixture.group.ID, secondChild.ID)
	require.NoError(t, err)
	require.NotNil(t, unlistedAfter.LocationID)
	assert.Equal(t, secondLocation.ID, *unlistedAfter.LocationID)
	listedAfter, err := repos.Entities.GetOneByGroup(ctx, fixture.group.ID, firstChild.ID)
	require.NoError(t, err)
	assert.Nil(t, listedAfter.LocationID)

	// With syncChildEntityLocations already true, a placement move still
	// requires and clears the explicitly frozen child list.
	thirdChild, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Sync child after move", EntityTypeID: fixture.itemType.ID,
		ParentID: itemID, LocationID: fixture.location.ID,
	})
	require.NoError(t, err)
	thirdVersion := findSnapshotEntity(t, mustSnapshot(t, repos, fixture), thirdChild.ID).Version
	syncTrueParent := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, movePayload(
		map[string]any{testParentIDField: secondLocation.ID.String()},
		map[string]any{
			testParentIDField:     secondLocation.ID.String(),
			testLocationIDField:   nil,
			testEntityTypeIDField: fixture.itemType.ID.String(),
			testSyncChildrenField: true,
		}, nil), movePreconditions)
	missingList := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, syncTrueParent, OfflineCommandOptions{}))
	assert.Equal(t, "rejected", missingList.Status)
	assert.Equal(t, "invalid_request", missingList.Code)
	assert.Equal(t, "children_required", missingList.Reason)
	syncTrueMove := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, movePayload(
		map[string]any{testParentIDField: secondLocation.ID.String()},
		map[string]any{
			testParentIDField:     secondLocation.ID.String(),
			testLocationIDField:   nil,
			testEntityTypeIDField: fixture.itemType.ID.String(),
			testSyncChildrenField: true,
		}, []map[string]any{{"id": thirdChild.ID.String(), "version": thirdVersion}}), movePreconditions)
	syncTrueResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, syncTrueMove, OfflineCommandOptions{}))
	assert.Equal(t, "applied", syncTrueResult.Status)
	require.NotNil(t, syncTrueResult.Records)
	thirdAfter := findSnapshotEntity(t, repoSnapshotFromResult(syncTrueResult), thirdChild.ID)
	assert.Nil(t, thirdAfter.LocationID)

	// Delete: stale version conflict then cascade with shared blob preservation.
	attachA, err := repos.Attachments.Create(ctx, itemID, ItemCreateAttachment{
		Title: "shared.txt", Content: strings.NewReader("same bytes"),
	}, attachment.TypeAttachment, false)
	require.NoError(t, err)
	otherEntity, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Keep shared blob", EntityTypeID: fixture.itemType.ID, ParentID: secondLocation.ID,
	})
	require.NoError(t, err)
	_, err = repos.Attachments.Create(ctx, otherEntity.ID, ItemCreateAttachment{
		Title: "shared-copy.txt", Content: strings.NewReader("same bytes"),
	}, attachment.TypeAttachment, false)
	require.NoError(t, err)

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(2, 2, color.RGBA{R: 255, A: 255})
	var pngBytes bytes.Buffer
	require.NoError(t, png.Encode(&pngBytes, img))
	photo, err := repos.Attachments.Create(ctx, itemID, ItemCreateAttachment{
		Title: testPhotoFileName, Content: bytes.NewReader(pngBytes.Bytes()),
	}, attachment.TypePhoto, true)
	require.NoError(t, err)
	require.NoError(t, repos.Attachments.CreateThumbnail(ctx, fixture.group.ID, photo.ID))
	photoRow, err := client.Attachment.Query().Where(attachment.ID(photo.ID)).WithThumbnail().Only(ctx)
	require.NoError(t, err)
	require.NotNil(t, photoRow.Edges.Thumbnail)
	thumbnailRow := photoRow.Edges.Thumbnail
	maintenance, err := repos.MaintEntry.Create(ctx, fixture.group.ID, itemID, MaintenanceEntryCreate{
		ScheduledDate: types.DateFromString("2027-02-01"), Name: "Check", Description: "", Cost: 5,
	})
	require.NoError(t, err)

	deleteCommand := func(commandID uuid.UUID, expectedVersion string) OfflineCommandEnvelope {
		return parseOfflineCommandForTest(t, commandID, "entity.delete", fixture.epoch, fixture.membership, map[string]any{
			testCollectionField:      fixture.group.ID.String(),
			testEntityIDField:        itemID.String(),
			testExpectedVersionField: expectedVersion,
		}, movePreconditions)
	}
	beforeDelete := findSnapshotEntity(t, mustSnapshot(t, repos, fixture), itemID)
	staleDelete := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		deleteCommand(uuid.New(), testStaleVersion), OfflineCommandOptions{}))
	assert.Equal(t, "conflict", staleDelete.Status)
	assert.Equal(t, "precondition_conflict", staleDelete.Code)
	assert.Equal(t, "version_mismatch", staleDelete.Reason)

	groupBeforeDelete, err := client.Group.Query().Where(group.ID(fixture.group.ID)).Only(ctx)
	require.NoError(t, err)
	deleteEnvelope := deleteCommand(uuid.New(), beforeDelete.Version)
	deletedResponse := runOfflineCommand(t, repos, fixture, deleteEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(deletedResponse), string(deletedResponse.Body))
	deleteResult := decodeOfflineCommandResult(t, deletedResponse)
	assert.Equal(t, "applied", deleteResult.Status)
	require.NotNil(t, deleteResult.Removed)
	assert.Contains(t, deleteResult.Removed.Entities, itemID)
	assert.Contains(t, deleteResult.Removed.Attachments, attachA.ID)
	assert.Contains(t, deleteResult.Removed.Attachments, photo.ID)
	assert.Contains(t, deleteResult.Removed.Attachments, thumbnailRow.ID)
	assert.Contains(t, deleteResult.Removed.MaintenanceEntries, maintenance.ID)
	require.NotNil(t, deleteResult.Records)
	deletedRecords := map[uuid.UUID]OfflineSnapshotEntity{}
	for _, record := range deleteResult.Records.Entities {
		deletedRecords[record.ID] = record
	}
	require.Contains(t, deletedRecords, firstChild.ID)
	assert.Nil(t, deletedRecords[firstChild.ID].ParentID)
	assert.Nil(t, deletedRecords[firstChild.ID].LocationID)
	require.Contains(t, deletedRecords, secondChild.ID)
	assert.Nil(t, deletedRecords[secondChild.ID].ParentID)
	require.NotNil(t, deletedRecords[secondChild.ID].LocationID)
	assert.Equal(t, secondLocation.ID, *deletedRecords[secondChild.ID].LocationID)
	require.Contains(t, deletedRecords, secondLocation.ID)

	_, err = repos.Entities.GetOneByGroup(ctx, fixture.group.ID, itemID)
	require.Error(t, err)
	assert.True(t, fileExistsInTestStorage(t, repos, fixture.group.ID, attachA.Path), "shared blob remains until its last row is deleted")
	assert.False(t, fileExistsInTestStorage(t, repos, fixture.group.ID, photo.Path))
	assert.False(t, fileExistsInTestStorage(t, repos, fixture.group.ID, thumbnailRow.Path))
	sharedRows, err := client.Attachment.Query().Where(attachment.PathEQ(attachA.Path)).WithEntity().All(ctx)
	require.NoError(t, err)
	require.Len(t, sharedRows, 1)
	require.NotNil(t, sharedRows[0].Edges.Entity)
	assert.Equal(t, otherEntity.ID, sharedRows[0].Edges.Entity.ID)
	assert.True(t, fileExistsInTestStorage(t, repos, fixture.group.ID, attachA.Path))
	groupAfterDelete, err := client.Group.Query().Where(group.ID(fixture.group.ID)).Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, groupBeforeDelete.AttachmentBytes-photo.SizeBytes-thumbnailRow.SizeBytes, groupAfterDelete.AttachmentBytes)
	assert.Zero(t, countOfflineFileTasksForTest(t, client, fixture.group.ID, ""))

	// Exact replay returns the recorded body and does not touch the surviving
	// shared blob.
	replayDelete := runOfflineCommand(t, repos, fixture, deleteEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replayDelete))
	assert.Equal(t, deletedResponse.Body, replayDelete.Body)
	assert.True(t, fileExistsInTestStorage(t, repos, fixture.group.ID, attachA.Path))
	missingDelete := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		deleteCommand(uuid.New(), beforeDelete.Version), OfflineCommandOptions{}))
	assert.Equal(t, "conflict", missingDelete.Status)
	assert.Equal(t, "record_missing", missingDelete.Code)
}

func mustSnapshot(t *testing.T, repos *AllRepos, fixture offlineCommandFixture) OfflineCollectionSnapshot {
	t.Helper()
	snapshot, err := repos.Entities.OfflineSnapshot(context.Background(), fixture.group.ID)
	require.NoError(t, err)
	return snapshot
}

func fileExistsInTestStorage(t *testing.T, repos *AllRepos, gid uuid.UUID, relativePath string) bool {
	t.Helper()
	ctx := context.Background()
	canonical, ok := canonicalCollectionPath(gid, relativePath)
	if !ok {
		canonical = relativePath
	}
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	exists, err := bucket.Exists(ctx, repos.Attachments.fullPath(canonical))
	require.NoError(t, err)
	return exists
}

func TestOfflineCommandEntityDuplicateSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandEntityDuplicate(t, client, repos)
}

func TestOfflineCommandEntityDuplicatePostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandEntityDuplicate(t, client, repos)
}

func runOfflineCommandEntityDuplicate(t *testing.T, client *ent.Client, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "duplicate")
	repos.Attachments.thumbnail = config.Thumbnail{Width: 16, Height: 16}

	source, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Source drill", EntityTypeID: fixture.itemType.ID, ParentID: fixture.location.ID,
		TagIDs: []uuid.UUID{fixture.tag.ID}, Quantity: 2,
	})
	require.NoError(t, err)
	fieldTextID := uuid.New()
	fieldTimeID := uuid.New()
	timeValue := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	_, err = client.EntityField.Create().
		SetID(fieldTextID).SetEntityID(source.ID).SetType(entityfield.TypeText).
		SetName(testVoltageFieldName).SetTextValue("18 V").Save(ctx)
	require.NoError(t, err)
	_, err = client.EntityField.Create().
		SetID(fieldTimeID).SetEntityID(source.ID).SetType(entityfield.TypeTime).
		SetName("Checked").SetTimeValue(timeValue).Save(ctx)
	require.NoError(t, err)

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(2, 2, color.RGBA{R: 255, A: 255})
	var pngBytes bytes.Buffer
	require.NoError(t, png.Encode(&pngBytes, img))
	photo, err := repos.Attachments.Create(ctx, source.ID, ItemCreateAttachment{
		Title: testPhotoFileName, Content: bytes.NewReader(pngBytes.Bytes()),
	}, attachment.TypePhoto, true)
	require.NoError(t, err)
	require.NoError(t, repos.Attachments.CreateThumbnail(ctx, fixture.group.ID, photo.ID))
	photoRow, err := client.Attachment.Query().Where(attachment.ID(photo.ID)).WithThumbnail().Only(ctx)
	require.NoError(t, err)
	require.NotNil(t, photoRow.Edges.Thumbnail)
	thumbnail := photoRow.Edges.Thumbnail
	external, err := repos.Attachments.CreateExternalLink(
		ctx, source.ID, "https://example.com/manual", "Manual", MimeTypeLinkURL, attachment.TypeManual,
	)
	require.NoError(t, err)
	maintenance, err := repos.MaintEntry.Create(ctx, fixture.group.ID, source.ID, MaintenanceEntryCreate{
		ScheduledDate: types.DateFromString("2027-03-01"), Name: "Lubricate", Description: "Chuck", Cost: 10,
	})
	require.NoError(t, err)
	sourceSnapshot := findSnapshotEntity(t, mustSnapshot(t, repos, fixture), source.ID)
	sourcePhoto := findSnapshotAttachment(t, sourceSnapshot, photo.ID)
	require.NotNil(t, sourcePhoto)

	duplicatePayload := func(newEntityID uuid.UUID, copyAttachments, copyMaintenance, copyCustomFields bool, prefix string) map[string]any {
		return map[string]any{
			testCollectionField:       fixture.group.ID.String(),
			testSourceIDField:         source.ID.String(),
			testExpectedVersionField:  sourceSnapshot.Version,
			testNewEntityIDField:      newEntityID.String(),
			testCopyPrefixField:       prefix,
			testCopyAttachmentsField:  copyAttachments,
			testCopyMaintenanceField:  copyMaintenance,
			testCopyCustomFieldsField: copyCustomFields,
		}
	}
	duplicatePreconditions := map[string]any{testSourceExistsPrecond: true, testNewEntityIdAbsentPrecond: true}

	missingSource := parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership,
		map[string]any{
			testCollectionField:       fixture.group.ID.String(),
			testSourceIDField:         uuid.NewString(),
			testExpectedVersionField:  sourceSnapshot.Version,
			testNewEntityIDField:      uuid.NewString(),
			testCopyPrefixField:       testDefaultCopyPrefix,
			testCopyAttachmentsField:  true,
			testCopyMaintenanceField:  true,
			testCopyCustomFieldsField: true,
		}, duplicatePreconditions)
	missingResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, missingSource, OfflineCommandOptions{}))
	assert.Equal(t, "conflict", missingResult.Status)
	assert.Equal(t, "record_missing", missingResult.Code)

	existingID := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership,
			duplicatePayload(source.ID, true, true, true, testDefaultCopyPrefix), duplicatePreconditions), OfflineCommandOptions{}))
	assert.Equal(t, "conflict", existingID.Status)
	assert.Equal(t, "record_id_conflict", existingID.Code)

	staleDuplicate := parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership,
		map[string]any{
			testCollectionField:       fixture.group.ID.String(),
			testSourceIDField:         source.ID.String(),
			testExpectedVersionField:  testStaleVersion,
			testNewEntityIDField:      uuid.NewString(),
			testCopyPrefixField:       testDefaultCopyPrefix,
			testCopyAttachmentsField:  true,
			testCopyMaintenanceField:  true,
			testCopyCustomFieldsField: true,
		}, duplicatePreconditions)
	staleResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, staleDuplicate, OfflineCommandOptions{}))
	assert.Equal(t, "conflict", staleResult.Status)
	assert.Equal(t, "precondition_conflict", staleResult.Code)

	groupBefore, err := client.Group.Query().Where(group.ID(fixture.group.ID)).Only(ctx)
	require.NoError(t, err)
	repos.Attachments.SetSizeLimit(groupBefore.AttachmentBytes + 1)
	quotaID := uuid.New()
	quotaResponse := runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership,
			duplicatePayload(quotaID, true, true, true, testDefaultCopyPrefix), duplicatePreconditions), OfflineCommandOptions{})
	quotaResult := decodeOfflineCommandResult(t, quotaResponse)
	assert.Equal(t, "rejected", quotaResult.Status)
	assert.Equal(t, "attachment_storage_full", quotaResult.Code)
	exists, err := client.Entity.Query().Where(entity.ID(quotaID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists)
	groupAfterQuota, err := client.Group.Query().Where(group.ID(fixture.group.ID)).Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, groupBefore.AttachmentBytes, groupAfterQuota.AttachmentBytes)
	repos.Attachments.SetSizeLimit(0)
	assert.Zero(t, countOfflineFileTasksForTest(t, client, fixture.group.ID, ""))

	// A storage failure during the copy leaves no rows and a durable cleanup
	// task; retrying the same command after storage recovers completes once.
	goodStorage := repos.Attachments.storage
	repos.Attachments.storage = config.Storage{PrefixPath: "/", ConnString: testBadStorageURL}
	newID := uuid.New()
	duplicateEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership,
		duplicatePayload(newID, true, true, true, testDefaultCopyPrefix), duplicatePreconditions)
	copyFailure := runOfflineCommand(t, repos, fixture, duplicateEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(copyFailure), string(copyFailure.Body))
	copyFailureResult := decodeOfflineCommandResult(t, copyFailure)
	assert.Equal(t, "rejected", copyFailureResult.Status)
	assert.Equal(t, "file_storage_unavailable", copyFailureResult.Code)
	exists, err = client.Entity.Query().Where(entity.ID(newID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists)
	groupAfterCopyFailure, err := client.Group.Query().Where(group.ID(fixture.group.ID)).Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, groupBefore.AttachmentBytes, groupAfterCopyFailure.AttachmentBytes)
	assert.Equal(t, 1, countOfflineFileTasksForTest(t, client, fixture.group.ID, offlineFileTaskKindCleanupDuplicate))

	repos.Attachments.storage = goodStorage
	recovered := runOfflineCommand(t, repos, fixture, duplicateEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(recovered), string(recovered.Body))
	duplicateResult := decodeOfflineCommandResult(t, recovered)
	assert.Equal(t, "applied", duplicateResult.Status)
	require.NotNil(t, duplicateResult.Records)
	dupRecord := findSnapshotEntity(t, OfflineCollectionSnapshot{Entities: duplicateResult.Records.Entities}, newID)
	assert.Equal(t, "Copy of Source drill", dupRecord.Name)
	require.NotNil(t, dupRecord.ParentID)
	assert.Equal(t, fixture.location.ID, *dupRecord.ParentID)
	assert.Equal(t, []uuid.UUID{fixture.tag.ID}, dupRecord.TagIDs)
	assert.Len(t, dupRecord.Fields, 2)
	for _, field := range dupRecord.Fields {
		assert.NotEqual(t, fieldTextID, field.ID)
		assert.NotEqual(t, fieldTimeID, field.ID)
		switch field.Name {
		case testVoltageFieldName:
			assert.Equal(t, "18 V", field.TextValue)
		case "Checked":
			require.NotNil(t, field.TimeValue)
			assert.Equal(t, "2026-06-01T10:00:00Z", *field.TimeValue)
		}
	}
	require.Len(t, dupRecord.Attachments, 3)
	assert.Contains(t, mapResultEntityIDs(duplicateResult.Records.Entities), fixture.location.ID)
	require.NotNil(t, duplicateResult.Records.MaintenanceEntries)
	require.Len(t, duplicateResult.Records.MaintenanceEntries, 1)
	copiedMaintenance := duplicateResult.Records.MaintenanceEntries[0]
	assert.NotEqual(t, maintenance.ID, copiedMaintenance.ID)
	assert.Equal(t, newID, copiedMaintenance.EntityID)
	assert.Equal(t, "Lubricate", copiedMaintenance.Name)
	assert.Equal(t, "2027-03-01", *copiedMaintenance.ScheduledDate)

	var newPhoto, newThumb, newExternal *OfflineSnapshotAttachment
	for i := range dupRecord.Attachments {
		entry := &dupRecord.Attachments[i]
		switch entry.Kind {
		case "original":
			if entry.ExternalLink {
				newExternal = entry
			} else {
				newPhoto = entry
			}
		case "thumbnail":
			newThumb = entry
		}
	}
	require.NotNil(t, newPhoto)
	require.NotNil(t, newThumb)
	require.NotNil(t, newExternal)
	assert.NotEqual(t, photo.ID, newPhoto.ID)
	assert.NotEqual(t, thumbnail.ID, newThumb.ID)
	assert.NotEqual(t, external.ID, newExternal.ID)
	require.NotNil(t, newPhoto.ThumbnailID)
	assert.Equal(t, newThumb.ID, *newPhoto.ThumbnailID)
	require.NotNil(t, newExternal.URL)
	assert.Equal(t, "https://example.com/manual", *newExternal.URL)
	assert.Equal(t, external.Path, *newExternal.URL)

	newPhotoRow, err := client.Attachment.Query().Where(attachment.ID(newPhoto.ID)).Only(ctx)
	require.NoError(t, err)
	newThumbRow, err := client.Attachment.Query().Where(attachment.ID(newThumb.ID)).Only(ctx)
	require.NoError(t, err)
	assert.NotEqual(t, photo.Path, newPhotoRow.Path)
	assert.NotEqual(t, thumbnail.Path, newThumbRow.Path)
	assert.Equal(t, pngBytes.Bytes(), readBlobBytesForTest(t, repos, fixture.group.ID, newPhotoRow.Path))
	assert.Equal(t, readBlobBytesForTest(t, repos, fixture.group.ID, thumbnail.Path),
		readBlobBytesForTest(t, repos, fixture.group.ID, newThumbRow.Path))
	assert.True(t, fileExistsInTestStorage(t, repos, fixture.group.ID, photo.Path))
	assert.True(t, fileExistsInTestStorage(t, repos, fixture.group.ID, newPhotoRow.Path))
	groupAfterCopy, err := client.Group.Query().Where(group.ID(fixture.group.ID)).Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, groupBefore.AttachmentBytes+photo.SizeBytes+thumbnail.SizeBytes, groupAfterCopy.AttachmentBytes)
	assert.Zero(t, countOfflineFileTasksForTest(t, client, fixture.group.ID, ""))

	replay := runOfflineCommand(t, repos, fixture, duplicateEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, recovered.Body, replay.Body)
	entityCount, err := client.Entity.Query().Where(entity.NameEQ("Copy of Source drill")).Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, entityCount)
	groupAfterReplay, err := client.Group.Query().Where(group.ID(fixture.group.ID)).Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, groupAfterCopy.AttachmentBytes, groupAfterReplay.AttachmentBytes)

	changedContent := parseOfflineCommandForTest(t, duplicateEnvelope.CommandID, "entity.duplicate", fixture.epoch, fixture.membership,
		duplicatePayload(newID, true, true, true, "Copy: "), duplicatePreconditions)
	changedResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, changedContent, OfflineCommandOptions{}))
	assert.Equal(t, "conflict", changedResult.Status)
	assert.Equal(t, "command_id_conflict", changedResult.Code)

	// Options off omit fields, maintenance, attachments and use the REST
	// default prefix when none is supplied.
	plainID := uuid.New()
	plainResponse := runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership,
			duplicatePayload(plainID, false, false, false, ""), duplicatePreconditions), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(plainResponse), string(plainResponse.Body))
	plain := findSnapshotEntity(t, mustSnapshot(t, repos, fixture), plainID)
	assert.Equal(t, "Copy of Source drill", plain.Name)
	assert.Empty(t, plain.Fields)
	assert.Empty(t, plain.Attachments)
	assert.Empty(t, duplicateMaintenanceIDsForTest(t, mustSnapshot(t, repos, fixture), plainID))

	// A new command with a different ID sweeps an abandoned duplicate copy
	// task instead of relying on the rejected command ID being retried.
	badNewID := uuid.New()
	repos.Attachments.storage = config.Storage{PrefixPath: "/", ConnString: testBadStorageURL}
	badFailure := runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership,
			duplicatePayload(badNewID, true, true, false, "Copy of "), duplicatePreconditions), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(badFailure), string(badFailure.Body))
	assert.Equal(t, 1, countOfflineFileTasksForTest(t, client, fixture.group.ID, offlineFileTaskKindCleanupDuplicate))
	repos.Attachments.storage = goodStorage
	updateName := parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   source.ID.String(),
		testScalarsField: map[string]any{
			"set":             map[string]any{"name": "Source drill renamed"},
			testExpectedField: map[string]any{"name": "Source drill"},
		},
	}, map[string]any{testEntityExistsField: true})
	updateResponse := runOfflineCommand(t, repos, fixture, updateName, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(updateResponse), string(updateResponse.Body))
	assert.Zero(t, countOfflineFileTasksForTest(t, client, fixture.group.ID, ""))
	badExists, err := client.Entity.Query().Where(entity.ID(badNewID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, badExists)
}

func findSnapshotAttachment(t *testing.T, entity OfflineSnapshotEntity, id uuid.UUID) *OfflineSnapshotAttachment {
	t.Helper()
	for i := range entity.Attachments {
		if entity.Attachments[i].ID == id {
			return &entity.Attachments[i]
		}
	}
	return nil
}

func mapResultEntityIDs(entities []OfflineSnapshotEntity) map[uuid.UUID]bool {
	out := make(map[uuid.UUID]bool, len(entities))
	for _, entity := range entities {
		out[entity.ID] = true
	}
	return out
}

func duplicateMaintenanceIDsForTest(t *testing.T, snapshot OfflineCollectionSnapshot, entityID uuid.UUID) []uuid.UUID {
	t.Helper()
	ids := []uuid.UUID{}
	for _, entry := range snapshot.MaintenanceEntries {
		if entry.EntityID == entityID {
			ids = append(ids, entry.ID)
		}
	}
	return ids
}

func readBlobBytesForTest(t *testing.T, repos *AllRepos, gid uuid.UUID, relativePath string) []byte {
	t.Helper()
	ctx := context.Background()
	canonical, ok := canonicalCollectionPath(gid, relativePath)
	require.True(t, ok)
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	data, err := bucket.ReadAll(ctx, repos.Attachments.fullPath(canonical))
	require.NoError(t, err)
	return data
}

func TestOfflineCommandDeleteFileCleanupRetrySQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandDeleteFileCleanupRetry(t, client, repos)
}

func TestOfflineCommandDeleteFileCleanupRetryPostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandDeleteFileCleanupRetry(t, client, repos)
}

func runOfflineCommandDeleteFileCleanupRetry(t *testing.T, client *ent.Client, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "delete-retry")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Delete with file", EntityTypeID: fixture.itemType.ID, ParentID: fixture.location.ID,
	})
	require.NoError(t, err)
	file, err := repos.Attachments.Create(ctx, item.ID, ItemCreateAttachment{
		Title: "file.txt", Content: strings.NewReader("cleanup bytes"),
	}, attachment.TypeAttachment, false)
	require.NoError(t, err)
	require.True(t, fileExistsInTestStorage(t, repos, fixture.group.ID, file.Path))
	snapshot := mustSnapshot(t, repos, fixture)
	itemSnapshot := findSnapshotEntity(t, snapshot, item.ID)
	groupBefore, err := client.Group.Query().Where(group.ID(fixture.group.ID)).Only(ctx)
	require.NoError(t, err)

	deleteEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entity.delete", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField:      fixture.group.ID.String(),
		testEntityIDField:        item.ID.String(),
		testExpectedVersionField: itemSnapshot.Version,
	}, map[string]any{testEntityExistsField: true})

	goodStorage := repos.Attachments.storage
	repos.Attachments.storage = config.Storage{PrefixPath: "/", ConnString: testBadStorageURL}
	_, err = repos.Entities.ExecuteOfflineCommand(
		ctx, fixture.group.ID, fixture.user.ID, deleteEnvelope, fixture.epoch, OfflineCommandOptions{AutoIncrementAssetID: true},
	)
	require.Error(t, err, "failed blob cleanup keeps the command retryable")
	entityExists, lookupErr := client.Entity.Query().Where(entity.ID(item.ID)).Exist(ctx)
	require.NoError(t, lookupErr)
	assert.False(t, entityExists)
	assert.Equal(t, 1, countOfflineFileTasksForTest(t, client, fixture.group.ID, offlineFileTaskKindCleanupDelete))

	repos.Attachments.storage = goodStorage
	replayed := runOfflineCommand(t, repos, fixture, deleteEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replayed), string(replayed.Body))
	result := decodeOfflineCommandResult(t, replayed)
	assert.Equal(t, "applied", result.Status)
	assert.False(t, fileExistsInTestStorage(t, repos, fixture.group.ID, file.Path))
	assert.Zero(t, countOfflineFileTasksForTest(t, client, fixture.group.ID, ""))
	groupAfter, err := client.Group.Query().Where(group.ID(fixture.group.ID)).Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, groupBefore.AttachmentBytes-file.SizeBytes, groupAfter.AttachmentBytes)

	// A different command also finishes a pending delete cleanup task.
	second, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Delete cleanup sweep item", EntityTypeID: fixture.itemType.ID, ParentID: fixture.location.ID,
	})
	require.NoError(t, err)
	secondFile, err := repos.Attachments.Create(ctx, second.ID, ItemCreateAttachment{
		Title: "second.txt", Content: strings.NewReader("second cleanup"),
	}, attachment.TypeAttachment, false)
	require.NoError(t, err)
	secondSnapshot := findSnapshotEntity(t, mustSnapshot(t, repos, fixture), second.ID)
	secondDelete := parseOfflineCommandForTest(t, uuid.New(), "entity.delete", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField:      fixture.group.ID.String(),
		testEntityIDField:        second.ID.String(),
		testExpectedVersionField: secondSnapshot.Version,
	}, map[string]any{testEntityExistsField: true})
	repos.Attachments.storage = config.Storage{PrefixPath: "/", ConnString: testBadStorageURL}
	_, err = repos.Entities.ExecuteOfflineCommand(
		ctx, fixture.group.ID, fixture.user.ID, secondDelete, fixture.epoch, OfflineCommandOptions{AutoIncrementAssetID: true},
	)
	require.Error(t, err)
	repos.Attachments.storage = goodStorage
	renameLocation := parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   fixture.location.ID.String(),
		testScalarsField: map[string]any{
			"set":             map[string]any{"name": "Workshop renamed"},
			testExpectedField: map[string]any{"name": fixture.location.Name},
		},
	}, map[string]any{testEntityExistsField: true})
	renameResponse := runOfflineCommand(t, repos, fixture, renameLocation, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(renameResponse), string(renameResponse.Body))
	assert.Zero(t, countOfflineFileTasksForTest(t, client, fixture.group.ID, ""))
	assert.False(t, fileExistsInTestStorage(t, repos, fixture.group.ID, secondFile.Path))
}

func TestOfflineCommandEntityMutationsCommercialLimitSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandEntityMutationsCommercialLimit(t, client, repos)
}

func TestOfflineCommandEntityMutationsCommercialLimitPostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandEntityMutationsCommercialLimit(t, client, repos)
}

func runOfflineCommandEntityMutationsCommercialLimit(t *testing.T, client *ent.Client, repos *AllRepos) {
	ctx := context.Background()
	owner, err := repos.Users.CreateHostedProfile(
		ctx, "Mutation commercial owner", uuid.NewString()+"@example.test",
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
		ItemsLimit:           1,
		AttachmentBytesLimit: 1 << 30,
		CanonicalContent:     uuid.NewString(),
	})
	require.NoError(t, err)
	collection, err := repos.Groups.CreateHostedCollection(ctx, owner.ID, "Mutation limit collection")
	require.NoError(t, err)
	locationType, err := repos.EntityTypes.GetDefault(ctx, collection.ID, true)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, collection.ID, false)
	require.NoError(t, err)
	membership, ok, err := repos.Groups.OfflineMembershipIncarnation(ctx, collection.ID, owner.ID)
	require.NoError(t, err)
	require.True(t, ok)
	state, err := repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	fixture := offlineCommandFixture{
		group: collection, user: owner, itemType: itemType, locationType: locationType,
		epoch: state.InstanceEpoch, membership: membership,
	}
	source, err := repos.Entities.Create(ctx, collection.ID, EntityCreate{
		Name: "Limited source", EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)
	location, err := repos.Entities.Create(ctx, collection.ID, EntityCreate{
		Name: "Limited location", EntityTypeID: locationType.ID,
	})
	require.NoError(t, err)
	snapshot := mustSnapshot(t, repos, fixture)

	duplicateEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField:       collection.ID.String(),
		testSourceIDField:         source.ID.String(),
		testExpectedVersionField:  findSnapshotEntity(t, snapshot, source.ID).Version,
		testNewEntityIDField:      uuid.NewString(),
		testCopyPrefixField:       testDefaultCopyPrefix,
		testCopyAttachmentsField:  false,
		testCopyMaintenanceField:  false,
		testCopyCustomFieldsField: false,
	}, map[string]any{testSourceExistsPrecond: true, testNewEntityIdAbsentPrecond: true})
	duplicateResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, duplicateEnvelope, OfflineCommandOptions{}))
	assert.Equal(t, "rejected", duplicateResult.Status)
	assert.Equal(t, "itemLimitReached", duplicateResult.Code)

	locationSnapshot := findSnapshotEntity(t, snapshot, location.ID)
	moveConvert := parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: collection.ID.String(),
		testEntityIDField:   location.ID.String(),
		"set":               map[string]any{testEntityTypeIDField: itemType.ID.String()},
		testExpectedField: map[string]any{
			testParentIDField:     nil,
			testLocationIDField:   nil,
			testEntityTypeIDField: locationType.ID.String(),
			testSyncChildrenField: false,
		},
	}, map[string]any{testEntityExistsField: true})
	moveResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, moveConvert, OfflineCommandOptions{}))
	assert.Equal(t, "rejected", moveResult.Status)
	assert.Equal(t, "itemLimitReached", moveResult.Code)
	unchangedLocation, err := repos.Entities.GetOneByGroup(ctx, collection.ID, location.ID)
	require.NoError(t, err)
	require.NotNil(t, unchangedLocation.EntityType)
	assert.Equal(t, locationType.ID, unchangedLocation.EntityType.ID)
	assert.Equal(t, locationSnapshot.Version, findSnapshotEntity(t, mustSnapshot(t, repos, fixture), location.ID).Version)

	// Deleting the existing item frees the allowance for the same operations.
	require.NoError(t, client.Entity.DeleteOneID(source.ID).Exec(ctx))
	duplicateAccepted := runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership, map[string]any{
			testCollectionField:       collection.ID.String(),
			testSourceIDField:         source.ID.String(),
			testExpectedVersionField:  findSnapshotEntity(t, snapshot, source.ID).Version,
			testNewEntityIDField:      uuid.NewString(),
			testCopyPrefixField:       testDefaultCopyPrefix,
			testCopyAttachmentsField:  false,
			testCopyMaintenanceField:  false,
			testCopyCustomFieldsField: false,
		}, map[string]any{testSourceExistsPrecond: true, testNewEntityIdAbsentPrecond: true}), OfflineCommandOptions{})
	// The source no longer exists, so this is a record_missing conflict.
	assert.Equal(t, "record_missing", decodeOfflineCommandResult(t, duplicateAccepted).Code)
	// A location duplicate does not consume the item allowance.
	locationDuplicate := runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.duplicate", fixture.epoch, fixture.membership, map[string]any{
			testCollectionField:       collection.ID.String(),
			testSourceIDField:         location.ID.String(),
			testExpectedVersionField:  locationSnapshot.Version,
			testNewEntityIDField:      uuid.NewString(),
			testCopyPrefixField:       testDefaultCopyPrefix,
			testCopyAttachmentsField:  false,
			testCopyMaintenanceField:  false,
			testCopyCustomFieldsField: false,
		}, map[string]any{testSourceExistsPrecond: true, testNewEntityIdAbsentPrecond: true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(locationDuplicate), string(locationDuplicate.Body))
	// The freed place allows converting the location to an item.
	moveAccepted := runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.move", fixture.epoch, fixture.membership, map[string]any{
			testCollectionField: collection.ID.String(),
			testEntityIDField:   location.ID.String(),
			"set":               map[string]any{testEntityTypeIDField: itemType.ID.String()},
			testExpectedField: map[string]any{
				testParentIDField:     nil,
				testLocationIDField:   nil,
				testEntityTypeIDField: locationType.ID.String(),
				testSyncChildrenField: false,
			},
		}, map[string]any{testEntityExistsField: true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(moveAccepted), string(moveAccepted.Body))
}

func countOfflineFileTasksForTest(t *testing.T, client *ent.Client, gid uuid.UUID, kind string) int {
	t.Helper()
	query := `SELECT count(*) FROM offline_file_tasks WHERE group_id = $1`
	args := []any{gid}
	if kind != "" {
		query += ` AND kind = $2`
		args = append(args, kind)
	}
	var count int
	require.NoError(t, client.Sql().QueryRowContext(context.Background(), query, args...).Scan(&count))
	return count
}

func repoSnapshotFromResult(result OfflineCommandResult) OfflineCollectionSnapshot {
	if result.Records == nil {
		return OfflineCollectionSnapshot{}
	}
	return OfflineCollectionSnapshot{Entities: result.Records.Entities}
}

func TestOfflineCommandFileTaskStartupReconciliationSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandFileTaskStartupReconciliation(t, client, repos)
}

func TestOfflineCommandFileTaskStartupReconciliationPostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandFileTaskStartupReconciliation(t, client, repos)
}

func runOfflineCommandFileTaskStartupReconciliation(t *testing.T, client *ent.Client, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "startup-sweep")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Startup cleanup item", EntityTypeID: fixture.itemType.ID, ParentID: fixture.location.ID,
	})
	require.NoError(t, err)
	file, err := repos.Attachments.Create(ctx, item.ID, ItemCreateAttachment{
		Title: "startup.txt", Content: strings.NewReader("startup cleanup"),
	}, attachment.TypeAttachment, false)
	require.NoError(t, err)
	itemSnapshot := findSnapshotEntity(t, mustSnapshot(t, repos, fixture), item.ID)
	deleteEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entity.delete", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField:      fixture.group.ID.String(),
		testEntityIDField:        item.ID.String(),
		testExpectedVersionField: itemSnapshot.Version,
	}, map[string]any{testEntityExistsField: true})
	goodStorage := repos.Attachments.storage
	repos.Attachments.storage = config.Storage{PrefixPath: "/", ConnString: testBadStorageURL}
	_, err = repos.Entities.ExecuteOfflineCommand(
		ctx, fixture.group.ID, fixture.user.ID, deleteEnvelope, fixture.epoch, OfflineCommandOptions{AutoIncrementAssetID: true},
	)
	require.Error(t, err)
	assert.Equal(t, 1, countOfflineFileTasksForTest(t, client, fixture.group.ID, offlineFileTaskKindCleanupDelete))

	New(client, tbus, goodStorage, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	repos.Attachments.storage = goodStorage
	assert.Zero(t, countOfflineFileTasksForTest(t, client, fixture.group.ID, ""))
	assert.False(t, fileExistsInTestStorage(t, repos, fixture.group.ID, file.Path))
}
