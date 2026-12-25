package repo

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
)

func TestOfflineCommandTagsSQLite(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandTags(t, repos)
}

func TestOfflineCommandTagsPostgres(t *testing.T) {
	_, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandTags(t, repos)
}

func TestOfflineCommandEntityTypesSQLite(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandEntityTypes(t, repos)
}

func TestOfflineCommandEntityTypesPostgres(t *testing.T) {
	_, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandEntityTypes(t, repos)
}

func runOfflineCommandTags(t *testing.T, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "tags")
	foreignGroup, err := repos.Groups.GroupCreate(ctx, "Foreign tags", uuid.Nil)
	require.NoError(t, err)
	foreignTag, err := repos.Tags.Create(ctx, foreignGroup.ID, TagCreate{Name: "Foreign secret tag"})
	require.NoError(t, err)

	collectionField := testCollectionField

	// Create a root tag with a client ID, replay the exact body, and refuse the
	// same ID with different content or an existing own ID.
	rootID := uuid.New()
	rootPayload := map[string]any{
		offlineFieldTagID:       rootID.String(),
		"name":                  "Roof",
		offlineFieldDescription: "Top level",
		offlineFieldColor:       "#123456",
		"icon":                  "home",
		offlineTagFieldParentID: nil,
		collectionField:         fixture.group.ID.String(),
	}
	rootEnvelope := parseOfflineCommandForTest(t, uuid.New(), "tag.create", fixture.epoch, fixture.membership,
		rootPayload, map[string]any{offlinePreconditionTagIDAbsent: true})
	created := runOfflineCommand(t, repos, fixture, rootEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	createdResult := decodeOfflineCommandResult(t, created)
	assert.Equal(t, offlineCommandStatusApplied, createdResult.Status)
	require.NotNil(t, createdResult.Records)
	require.Len(t, createdResult.Records.Tags, 1)
	assert.Equal(t, rootID, createdResult.Records.Tags[0].ID)
	assert.Equal(t, "Roof", createdResult.Records.Tags[0].Name)
	assert.Equal(t, uuid.Nil, createdResult.Records.Tags[0].ParentID)
	assert.NotEmpty(t, createdResult.Records.Tags[0].Version)

	replay := runOfflineCommand(t, repos, fixture, rootEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, created.Body, replay.Body)

	changedPayload := cloneMap(rootPayload)
	changedPayload["name"] = "Changed"
	changedEnvelope := parseOfflineCommandForTest(t, rootEnvelope.CommandID, "tag.create", fixture.epoch, fixture.membership,
		changedPayload, map[string]any{offlinePreconditionTagIDAbsent: true})
	changedResponse := runOfflineCommand(t, repos, fixture, changedEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(changedResponse))
	assert.Equal(t, "command_id_conflict", decodeOfflineCommandResult(t, changedResponse).Code)

	duplicateEnvelope := parseOfflineCommandForTest(t, uuid.New(), "tag.create", fixture.epoch, fixture.membership,
		rootPayload, map[string]any{offlinePreconditionTagIDAbsent: true})
	duplicateResponse := runOfflineCommand(t, repos, fixture, duplicateEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(duplicateResponse))
	duplicateResult := decodeOfflineCommandResult(t, duplicateResponse)
	assert.Equal(t, "record_id_conflict", duplicateResult.Code)
	require.NotNil(t, duplicateResult.Current)
	require.Len(t, duplicateResult.Current.Tags, 1)
	assert.Equal(t, rootID, duplicateResult.Current.Tags[0].ID)

	// Missing and foreign parents are rejected without creating a tag.
	missingParentID := uuid.New()
	missingParent := parseOfflineCommandForTest(t, uuid.New(), "tag.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID:       uuid.NewString(),
		"name":                  "Orphan",
		offlineFieldDescription: "",
		offlineFieldColor:       "",
		"icon":                  "",
		offlineTagFieldParentID: missingParentID.String(),
		collectionField:         fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagIDAbsent: true})
	missingParentResponse := runOfflineCommand(t, repos, fixture, missingParent, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(missingParentResponse))
	missingParentResult := decodeOfflineCommandResult(t, missingParentResponse)
	assert.Equal(t, "dependency_missing", missingParentResult.Code)
	require.NotNil(t, missingParentResult.Conflicts)
	assert.Equal(t, missingParentID, (*missingParentResult.Conflicts)[0].RecordID)

	foreignParentID := uuid.New()
	foreignParent := parseOfflineCommandForTest(t, uuid.New(), "tag.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID:       foreignParentID.String(),
		"name":                  "Foreign child",
		offlineFieldDescription: "",
		offlineFieldColor:       "",
		"icon":                  "",
		offlineTagFieldParentID: foreignTag.ID.String(),
		collectionField:         fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagIDAbsent: true})
	foreignParentResponse := runOfflineCommand(t, repos, fixture, foreignParent, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(foreignParentResponse))
	foreignParentResult := decodeOfflineCommandResult(t, foreignParentResponse)
	assert.Equal(t, "dependency_missing", foreignParentResult.Code)
	foreignChildExists, err := repos.Entities.db.Tag.Query().Where(tag.ID(foreignParentID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, foreignChildExists)

	// Child creation returns the changed parent tag as well.
	childID := uuid.New()
	childEnvelope := parseOfflineCommandForTest(t, uuid.New(), "tag.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID:       childID.String(),
		"name":                  "Gutter",
		offlineFieldDescription: "",
		offlineFieldColor:       "",
		"icon":                  "",
		offlineTagFieldParentID: rootID.String(),
		collectionField:         fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagIDAbsent: true})
	childResponse := runOfflineCommand(t, repos, fixture, childEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(childResponse), string(childResponse.Body))
	childResult := decodeOfflineCommandResult(t, childResponse)
	require.NotNil(t, childResult.Records)
	require.Len(t, childResult.Records.Tags, 2)
	parentChanged := false
	for _, record := range childResult.Records.Tags {
		if record.ID == rootID {
			parentChanged = true
			assert.NotEqual(t, createdResult.Records.Tags[0].Version, record.Version)
		}
	}
	assert.True(t, parentChanged, "parent tag version changes when a child is added")

	// Maximum depth of five levels rejects the sixth level.
	parentID := rootID
	depthTags := []uuid.UUID{}
	for depth := 2; depth <= 5; depth++ {
		depthID := uuid.New()
		depthTags = append(depthTags, depthID)
		response := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.create", fixture.epoch, fixture.membership, map[string]any{
			offlineFieldTagID:       depthID.String(),
			"name":                  "Level " + string(rune('0'+depth)),
			offlineFieldDescription: "",
			offlineFieldColor:       "",
			"icon":                  "",
			offlineTagFieldParentID: parentID.String(),
			collectionField:         fixture.group.ID.String(),
		}, map[string]any{offlinePreconditionTagIDAbsent: true}), OfflineCommandOptions{})
		require.Equal(t, 200, offlineResponseHTTPStatus(response), string(response.Body))
		parentID = depthID
	}
	tooDeep := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID:       uuid.NewString(),
		"name":                  "Level 6",
		offlineFieldDescription: "",
		offlineFieldColor:       "",
		"icon":                  "",
		offlineTagFieldParentID: parentID.String(),
		collectionField:         fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagIDAbsent: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(tooDeep))
	tooDeepResult := decodeOfflineCommandResult(t, tooDeep)
	assert.Equal(t, "rule_violation", tooDeepResult.Code)
	assert.Equal(t, "max_depth_exceeded", tooDeepResult.Reason)

	// Update an addressed field, replay, merge independent fields, and conflict
	// on a stale same-field or parent change.
	updateID := uuid.New()
	updateEnvelope := parseOfflineCommandForTest(t, updateID, "tag.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID: rootID.String(),
		"set":             map[string]any{offlineFieldDescription: "Hand tools"},
		testExpectedField: map[string]any{offlineFieldDescription: "Top level"},
		collectionField:   fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true})
	updated := runOfflineCommand(t, repos, fixture, updateEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(updated), string(updated.Body))
	updatedResult := decodeOfflineCommandResult(t, updated)
	assert.Equal(t, offlineCommandStatusApplied, updatedResult.Status)
	require.Len(t, updatedResult.Records.Tags, 1)
	assert.Equal(t, "Hand tools", updatedResult.Records.Tags[0].Description)
	replayUpdate := runOfflineCommand(t, repos, fixture, updateEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replayUpdate))
	assert.Equal(t, updated.Body, replayUpdate.Body)

	// Online independent field edit merges with an offline update of another field.
	inexistentName := "Roof renamed"
	onlineUpdate := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID: rootID.String(),
		"set":             map[string]any{"name": inexistentName},
		testExpectedField: map[string]any{"name": "Roof"},
		collectionField:   fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(onlineUpdate), string(onlineUpdate.Body))
	mergedEnvelope := parseOfflineCommandForTest(t, uuid.New(), "tag.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID: rootID.String(),
		"set":             map[string]any{offlineFieldColor: "#abcdef"},
		testExpectedField: map[string]any{offlineFieldColor: "#123456"},
		collectionField:   fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true})
	merged := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, mergedEnvelope, OfflineCommandOptions{}))
	assert.Equal(t, offlineCommandStatusApplied, merged.Status)
	require.Len(t, merged.Records.Tags, 1)
	assert.Equal(t, inexistentName, merged.Records.Tags[0].Name)
	assert.Equal(t, "Hand tools", merged.Records.Tags[0].Description)
	assert.Equal(t, "#abcdef", merged.Records.Tags[0].Color)

	staleName := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID: rootID.String(),
		"set":             map[string]any{"name": "Stale name"},
		testExpectedField: map[string]any{"name": "Roof"},
		collectionField:   fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(staleName))
	staleResult := decodeOfflineCommandResult(t, staleName)
	assert.Equal(t, "conflict", staleResult.Status)
	assert.Equal(t, "precondition_conflict", staleResult.Code)
	require.NotNil(t, staleResult.Conflicts)
	assert.Equal(t, "name", (*staleResult.Conflicts)[0].Field)
	assert.Equal(t, "Roof", (*staleResult.Conflicts)[0].Expected)
	assert.Equal(t, inexistentName, (*staleResult.Conflicts)[0].Current)
	require.NotNil(t, staleResult.Current)
	require.Len(t, staleResult.Current.Tags, 1)
	assert.Equal(t, inexistentName, staleResult.Current.Tags[0].Name)

	secondParentID := uuid.New()
	secondParent := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID:       secondParentID.String(),
		"name":                  "Second parent",
		offlineFieldDescription: "",
		offlineFieldColor:       "",
		"icon":                  "",
		offlineTagFieldParentID: nil,
		collectionField:         fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagIDAbsent: true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(secondParent), string(secondParent.Body))

	// Stale expected parent conflicts without moving the tag.
	parentConflict := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID: childID.String(),
		"set":             map[string]any{offlineTagFieldParentID: secondParentID.String()},
		testExpectedField: map[string]any{offlineTagFieldParentID: uuid.Nil.String()},
		collectionField:   fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(parentConflict))
	parentConflictResult := decodeOfflineCommandResult(t, parentConflict)
	assert.Equal(t, "precondition_conflict", parentConflictResult.Code)
	require.NotNil(t, parentConflictResult.Conflicts)
	assert.Equal(t, offlineTagFieldParentID, (*parentConflictResult.Conflicts)[0].Field)

	movedChild := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID: childID.String(),
		"set":             map[string]any{offlineTagFieldParentID: secondParentID.String()},
		testExpectedField: map[string]any{offlineTagFieldParentID: rootID.String()},
		collectionField:   fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(movedChild), string(movedChild.Body))
	movedResult := decodeOfflineCommandResult(t, movedChild)
	require.NotNil(t, movedResult.Records)
	assert.Len(t, movedResult.Records.Tags, 3, "tag, old parent and new parent are returned with new versions")

	// Moving a root under its descendant is a cycle; missing/foreign parent
	// references are rejected by the contract.
	cycleMove := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID: rootID.String(),
		"set":             map[string]any{offlineTagFieldParentID: depthTags[0].String()},
		testExpectedField: map[string]any{offlineTagFieldParentID: uuid.Nil.String()},
		collectionField:   fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(cycleMove))
	cycleResult := decodeOfflineCommandResult(t, cycleMove)
	assert.Equal(t, "rule_violation", cycleResult.Code)
	assert.Equal(t, "cycle_detected", cycleResult.Reason)

	foreignMove := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID: rootID.String(),
		"set":             map[string]any{offlineTagFieldParentID: foreignTag.ID.String()},
		testExpectedField: map[string]any{offlineTagFieldParentID: uuid.Nil.String()},
		collectionField:   fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(foreignMove))
	assert.Equal(t, "dependency_missing", decodeOfflineCommandResult(t, foreignMove).Code)

	missingMoveParent := uuid.New()
	missingMove := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID: rootID.String(),
		"set":             map[string]any{offlineTagFieldParentID: missingMoveParent.String()},
		testExpectedField: map[string]any{offlineTagFieldParentID: uuid.Nil.String()},
		collectionField:   fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(missingMove))
	assert.Equal(t, "dependency_missing", decodeOfflineCommandResult(t, missingMove).Code)

	// Delete: stale version conflicts, correct version detaches children,
	// removes entity associations and returns every affected record.
	deleteStale := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.delete", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID:           rootID.String(),
		offlineFieldExpectedVersion: testStaleVersion,
		collectionField:             fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(deleteStale))
	assert.Equal(t, "precondition_conflict", decodeOfflineCommandResult(t, deleteStale).Code)

	associatedEntityID := uuid.New()
	tagAssociated := []string{rootID.String()}
	entityPayload := createOfflineEntityCommandBody(t, fixture, uuid.New(), associatedEntityID, fixture.itemType.ID, &fixture.location.ID, nil, "Tagged entity")
	entityPayload["tagIds"] = tagAssociated
	associated := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership, entityPayload, nil), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(associated), string(associated.Body))

	secondTagID := uuid.New()
	secondTag := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID:       secondTagID.String(),
		"name":                  "Independent tag",
		offlineFieldDescription: "",
		offlineFieldColor:       "",
		"icon":                  "",
		offlineTagFieldParentID: nil,
		collectionField:         fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagIDAbsent: true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(secondTag), string(secondTag.Body))

	// Another channel adds a different tag to the entity; the addressed offline
	// tag remove/add must preserve that independent tag.
	require.NoError(t, repos.Entities.Patch(ctx, fixture.group.ID, associatedEntityID, EntityPatch{
		TagIDs: []uuid.UUID{rootID, secondTagID},
	}))
	// Keep the child under root so deleting root detaches it.
	childToRoot := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID: childID.String(),
		"set":             map[string]any{offlineTagFieldParentID: rootID.String()},
		testExpectedField: map[string]any{offlineTagFieldParentID: secondParentID.String()},
		collectionField:   fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(childToRoot), string(childToRoot.Body))
	rootSnapshotTag := findSnapshotTag(t, repos, fixture.group.ID, rootID)

	deleteEnvelope := parseOfflineCommandForTest(t, uuid.New(), "tag.delete", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID:           rootID.String(),
		offlineFieldExpectedVersion: rootSnapshotTag.Version,
		collectionField:             fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true})
	deleted := runOfflineCommand(t, repos, fixture, deleteEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(deleted), string(deleted.Body))
	deletedResult := decodeOfflineCommandResult(t, deleted)
	assert.Equal(t, offlineCommandStatusApplied, deletedResult.Status)
	require.NotNil(t, deletedResult.Removed)
	assert.Equal(t, []uuid.UUID{rootID}, deletedResult.Removed.Tags)
	require.NotNil(t, deletedResult.Records)
	require.Len(t, deletedResult.Records.Tags, 2, "both detached child tags are returned")
	detachedIDs := map[uuid.UUID]bool{}
	for _, record := range deletedResult.Records.Tags {
		detachedIDs[record.ID] = true
		assert.Equal(t, uuid.Nil, record.ParentID)
	}
	assert.True(t, detachedIDs[childID])
	assert.True(t, detachedIDs[depthTags[0]])
	require.Len(t, deletedResult.Records.Entities, 1)
	assert.Equal(t, associatedEntityID, deletedResult.Records.Entities[0].ID)
	assert.Equal(t, []uuid.UUID{secondTagID}, deletedResult.Records.Entities[0].TagIDs)

	_, err = repos.Tags.GetOne(ctx, fixture.group.ID, rootID)
	require.Error(t, err)
	detached, err := repos.Tags.GetOne(ctx, fixture.group.ID, childID)
	require.NoError(t, err)
	assert.Equal(t, uuid.Nil, detached.ParentID)

	// An addressed tag add preserves a different tag added by another channel.
	thirdTagID := uuid.New()
	thirdTag := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID:       thirdTagID.String(),
		"name":                  "Third tag",
		offlineFieldDescription: "",
		offlineFieldColor:       "",
		"icon":                  "",
		offlineTagFieldParentID: nil,
		collectionField:         fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagIDAbsent: true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(thirdTag), string(thirdTag.Body))
	addressedAdd := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.update", fixture.epoch, fixture.membership, map[string]any{
		testCollectionField: fixture.group.ID.String(),
		testEntityIDField:   associatedEntityID.String(),
		"tags":              map[string]any{"add": []string{thirdTagID.String()}, "remove": []string{}},
	}, map[string]any{"entityExists": true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(addressedAdd), string(addressedAdd.Body))
	addressedResult := decodeOfflineCommandResult(t, addressedAdd)
	require.NotNil(t, addressedResult.Records)
	require.Len(t, addressedResult.Records.Entities, 1)
	assert.ElementsMatch(t, []uuid.UUID{secondTagID, thirdTagID}, addressedResult.Records.Entities[0].TagIDs)

	// Deleting a missing tag is a record_missing conflict.
	missingDelete := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "tag.delete", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldTagID:           uuid.NewString(),
		offlineFieldExpectedVersion: "ver_any",
		collectionField:             fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionTagExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(missingDelete))
	assert.Equal(t, "record_missing", decodeOfflineCommandResult(t, missingDelete).Code)

	replayDelete := runOfflineCommand(t, repos, fixture, deleteEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replayDelete))
	assert.Equal(t, deleted.Body, replayDelete.Body)
}

func findSnapshotTag(t *testing.T, repos *AllRepos, gid, tagID uuid.UUID) OfflineSnapshotTag {
	t.Helper()
	snapshot, err := repos.Entities.OfflineSnapshot(context.Background(), gid)
	require.NoError(t, err)
	for _, record := range snapshot.Tags {
		if record.ID == tagID {
			return record
		}
	}
	t.Fatalf("tag %s not found in snapshot", tagID)
	return OfflineSnapshotTag{}
}

func runOfflineCommandEntityTypes(t *testing.T, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "types")
	foreignGroup, err := repos.Groups.GroupCreate(ctx, "Foreign entity types", uuid.Nil)
	require.NoError(t, err)
	foreignTemplate, err := repos.EntityTemplates.Create(ctx, foreignGroup.ID, EntityTemplateCreate{Name: "Foreign template"})
	require.NoError(t, err)
	foreignType, err := repos.EntityTypes.Create(ctx, foreignGroup.ID, EntityTypeCreate{Name: "Foreign secret type"})
	require.NoError(t, err)
	ownTemplate, err := repos.EntityTemplates.Create(ctx, fixture.group.ID, EntityTemplateCreate{Name: "Own template"})
	require.NoError(t, err)

	collectionField := testCollectionField

	// Create a type with a template, replay, and reject duplicate/missing
	// template/foreign template references.
	typeID := uuid.New()
	typePayload := map[string]any{
		offlineFieldEntityTypeID:      typeID.String(),
		"name":                        "Gadget",
		offlineFieldIsLocation:        false,
		"icon":                        "wrench",
		offlineFieldDefaultTemplateID: ownTemplate.ID.String(),
		collectionField:               fixture.group.ID.String(),
	}
	typeEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entityType.create", fixture.epoch, fixture.membership,
		typePayload, map[string]any{offlinePreconditionEntityTypeIDAbsent: true})
	created := runOfflineCommand(t, repos, fixture, typeEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	createdResult := decodeOfflineCommandResult(t, created)
	require.NotNil(t, createdResult.Records)
	require.Len(t, createdResult.Records.EntityTypes, 1)
	assert.Equal(t, typeID, createdResult.Records.EntityTypes[0].ID)
	assert.Equal(t, "Gadget", createdResult.Records.EntityTypes[0].Name)
	require.NotNil(t, createdResult.Records.EntityTypes[0].DefaultTemplateID)
	assert.Equal(t, ownTemplate.ID, *createdResult.Records.EntityTypes[0].DefaultTemplateID)

	replay := runOfflineCommand(t, repos, fixture, typeEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay))
	assert.Equal(t, created.Body, replay.Body)

	duplicate := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.create", fixture.epoch, fixture.membership,
		typePayload, map[string]any{offlinePreconditionEntityTypeIDAbsent: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(duplicate))
	assert.Equal(t, "record_id_conflict", decodeOfflineCommandResult(t, duplicate).Code)

	missingTemplateID := uuid.New()
	missingTemplate := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID:      uuid.NewString(),
		"name":                        "No template type",
		offlineFieldIsLocation:        false,
		"icon":                        "",
		offlineFieldDefaultTemplateID: missingTemplateID.String(),
		collectionField:               fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeIDAbsent: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(missingTemplate))
	missingTemplateResult := decodeOfflineCommandResult(t, missingTemplate)
	assert.Equal(t, "dependency_missing", missingTemplateResult.Code)
	require.NotNil(t, missingTemplateResult.Conflicts)
	assert.Equal(t, missingTemplateID, (*missingTemplateResult.Conflicts)[0].RecordID)

	foreignTemplateType := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID:      uuid.NewString(),
		"name":                        "Foreign template type",
		offlineFieldIsLocation:        false,
		"icon":                        "",
		offlineFieldDefaultTemplateID: foreignTemplate.ID.String(),
		collectionField:               fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeIDAbsent: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(foreignTemplateType))
	assert.Equal(t, "dependency_missing", decodeOfflineCommandResult(t, foreignTemplateType).Code)

	// Foreign ID collision is refused without reading or modifying another collection.
	foreignTypeCollision := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID:      foreignType.ID.String(),
		"name":                        "Colliding foreign id",
		offlineFieldIsLocation:        false,
		"icon":                        "",
		offlineFieldDefaultTemplateID: nil,
		collectionField:               fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeIDAbsent: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(foreignTypeCollision))
	foreignCollisionResult := decodeOfflineCommandResult(t, foreignTypeCollision)
	assert.Equal(t, "record_id_conflict", foreignCollisionResult.Code)
	require.NotNil(t, foreignCollisionResult.Current)
	assert.Empty(t, foreignCollisionResult.Current.EntityTypes)

	// Update addressed fields, clear default template, merge independent edits,
	// and reject stale/foreign references.
	updated := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID: typeID.String(),
		"set":                    map[string]any{"icon": "hammer", offlineFieldDefaultTemplateID: nil},
		testExpectedField:        map[string]any{"icon": "wrench", offlineFieldDefaultTemplateID: ownTemplate.ID.String()},
		collectionField:          fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeExists: true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(updated), string(updated.Body))
	updatedResult := decodeOfflineCommandResult(t, updated)
	assert.Equal(t, offlineCommandStatusApplied, updatedResult.Status)
	require.Len(t, updatedResult.Records.EntityTypes, 1)
	assert.Equal(t, "hammer", updatedResult.Records.EntityTypes[0].Icon)
	assert.Nil(t, updatedResult.Records.EntityTypes[0].DefaultTemplateID)

	// Independent name update while another field changed online merges.
	require.NoError(t, repos.Entities.db.EntityType.UpdateOneID(typeID).SetIcon("screwdriver").Exec(ctx))
	merged := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID: typeID.String(),
		"set":                    map[string]any{"name": "Gadget renamed"},
		testExpectedField:        map[string]any{"name": "Gadget"},
		collectionField:          fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeExists: true}), OfflineCommandOptions{}))
	assert.Equal(t, offlineCommandStatusApplied, merged.Status)
	require.Len(t, merged.Records.EntityTypes, 1)
	assert.Equal(t, "Gadget renamed", merged.Records.EntityTypes[0].Name)
	assert.Equal(t, "screwdriver", merged.Records.EntityTypes[0].Icon)

	stale := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID: typeID.String(),
		"set":                    map[string]any{"name": "Stale gadget"},
		testExpectedField:        map[string]any{"name": "Gadget"},
		collectionField:          fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(stale))
	staleResult := decodeOfflineCommandResult(t, stale)
	assert.Equal(t, "precondition_conflict", staleResult.Code)
	require.NotNil(t, staleResult.Conflicts)
	assert.Equal(t, "name", (*staleResult.Conflicts)[0].Field)
	assert.Equal(t, "Gadget renamed", (*staleResult.Conflicts)[0].Current)

	foreignTemplateUpdate := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.update", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID: typeID.String(),
		"set":                    map[string]any{offlineFieldDefaultTemplateID: foreignTemplate.ID.String()},
		testExpectedField:        map[string]any{offlineFieldDefaultTemplateID: nil},
		collectionField:          fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(foreignTemplateUpdate))
	assert.Equal(t, "dependency_missing", decodeOfflineCommandResult(t, foreignTemplateUpdate).Code)

	// A type used by an entity cannot be deleted; the conflict returns current records.
	usedItemID := uuid.New()
	usedPayload := createOfflineEntityCommandBody(t, fixture, uuid.New(), usedItemID, typeID, &fixture.location.ID, nil, "Uses type")
	used := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entity.create", fixture.epoch, fixture.membership, usedPayload, nil), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(used), string(used.Body))

	typeSnapshot := findSnapshotEntityType(t, repos, fixture.group.ID, typeID)
	deleteInUse := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.delete", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID:    typeID.String(),
		offlineFieldExpectedVersion: typeSnapshot.Version,
		collectionField:             fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(deleteInUse))
	useResult := decodeOfflineCommandResult(t, deleteInUse)
	assert.Equal(t, "conflict", useResult.Status)
	assert.Equal(t, "type_in_use", useResult.Code)
	assert.Equal(t, "type_in_use", useResult.Reason)
	require.NotNil(t, useResult.Conflicts)
	require.Len(t, *useResult.Conflicts, 1)
	assert.Equal(t, "inUse", (*useResult.Conflicts)[0].Field)
	assert.Equal(t, false, (*useResult.Conflicts)[0].Expected)
	assert.Equal(t, true, (*useResult.Conflicts)[0].Current)
	require.NotNil(t, useResult.Current)
	require.Len(t, useResult.Current.EntityTypes, 1)
	assert.Equal(t, typeID, useResult.Current.EntityTypes[0].ID)

	// Stale version and missing type conflicts.
	staleDelete := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.delete", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID:    typeID.String(),
		offlineFieldExpectedVersion: testStaleVersion,
		collectionField:             fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(staleDelete))
	assert.Equal(t, "precondition_conflict", decodeOfflineCommandResult(t, staleDelete).Code)

	missingDelete := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.delete", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID:    uuid.NewString(),
		offlineFieldExpectedVersion: "ver_any",
		collectionField:             fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeExists: true}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(missingDelete))
	assert.Equal(t, "record_missing", decodeOfflineCommandResult(t, missingDelete).Code)

	// Unused type deletion succeeds and is replayable.
	unusedID := uuid.New()
	unusedCreate := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "entityType.create", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID:      unusedID.String(),
		"name":                        "Unused type",
		offlineFieldIsLocation:        true,
		"icon":                        "",
		offlineFieldDefaultTemplateID: nil,
		collectionField:               fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeIDAbsent: true}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(unusedCreate), string(unusedCreate.Body))
	unusedSnapshot := findSnapshotEntityType(t, repos, fixture.group.ID, unusedID)
	unusedDelete := parseOfflineCommandForTest(t, uuid.New(), "entityType.delete", fixture.epoch, fixture.membership, map[string]any{
		offlineFieldEntityTypeID:    unusedID.String(),
		offlineFieldExpectedVersion: unusedSnapshot.Version,
		collectionField:             fixture.group.ID.String(),
	}, map[string]any{offlinePreconditionEntityTypeExists: true})
	deleted := runOfflineCommand(t, repos, fixture, unusedDelete, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(deleted), string(deleted.Body))
	deletedResult := decodeOfflineCommandResult(t, deleted)
	assert.Equal(t, offlineCommandStatusApplied, deletedResult.Status)
	require.NotNil(t, deletedResult.Removed)
	assert.Equal(t, []uuid.UUID{unusedID}, deletedResult.Removed.EntityTypes)
	exists, err := repos.Entities.db.EntityType.Query().Where(entitytype.ID(unusedID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists)

	replayDelete := runOfflineCommand(t, repos, fixture, unusedDelete, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replayDelete))
	assert.Equal(t, deleted.Body, replayDelete.Body)
}

func findSnapshotEntityType(t *testing.T, repos *AllRepos, gid, typeID uuid.UUID) OfflineSnapshotEntityType {
	t.Helper()
	snapshot, err := repos.Entities.OfflineSnapshot(context.Background(), gid)
	require.NoError(t, err)
	for _, record := range snapshot.EntityTypes {
		if record.ID == typeID {
			return record
		}
	}
	t.Fatalf("entity type %s not found in snapshot", typeID)
	return OfflineSnapshotEntityType{}
}

func cloneMap(source map[string]any) map[string]any {
	out := make(map[string]any, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}
