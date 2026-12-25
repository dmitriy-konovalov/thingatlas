package main

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

const (
	testCommandExpectedField          = "expected"
	testCommandEntityTypeIDField      = "entityTypeId"
	testCommandParentIDField          = "parentId"
	testCommandTagIDField             = "tagId"
	testCommandDescriptionField       = "description"
	testCommandColorField             = "color"
	testCommandIsLocationField        = "isLocation"
	testCommandDefaultTemplateIDField = "defaultTemplateId"
	testCommandExpectedVersionField   = "expectedVersion"
	testCommandTagIDAbsent            = "tagIdAbsent"
	testCommandTagExists              = "tagExists"
	testCommandEntityTypeIDAbsent     = "entityTypeIdAbsent"
	testCommandEntityTypeExists       = "entityTypeExists"
	testCommandAppliedStatus          = "applied"
)

func TestOfflineCommandTagsAndEntityTypesAPI(t *testing.T) {
	a, token, router, group, _, snapshot, _ := selfHostOfflineFixture(t)
	ctx := context.Background()
	epoch := snapshot.Write.InstanceEpoch
	membership := snapshot.Write.MembershipID

	// tag.create returns the authoritative tag, replays byte-identically, and
	// refuses the same ID with different content.
	tagID := uuid.New()
	createID := uuid.New()
	createBody := offlineCommandBody(t, createID, group.ID, epoch, membership, "tag.create", map[string]any{
		testCommandTagIDField:       tagID.String(),
		"name":                      "Roof",
		testCommandDescriptionField: "",
		testCommandColorField:       "#123456",
		"icon":                      "home",
		testCommandParentIDField:    nil,
	}, map[string]any{testCommandTagIDAbsent: true})
	createdResponse := offlineCommandPOST(t, router, token, group.ID, createBody)
	require.Equal(t, http.StatusOK, createdResponse.Code, createdResponse.Body.String())
	assertOfflineNoStore(t, createdResponse)
	created := decodeOfflineCommandAPIResult(t, createdResponse)
	assert.Equal(t, testCommandAppliedStatus, created.Status)
	require.NotNil(t, created.Records)
	require.Len(t, created.Records.Tags, 1)
	assert.Equal(t, tagID, created.Records.Tags[0].ID)
	assert.Equal(t, "Roof", created.Records.Tags[0].Name)
	assert.NotEmpty(t, created.Records.Tags[0].Version)

	replayResponse := offlineCommandPOST(t, router, token, group.ID, createBody)
	require.Equal(t, http.StatusOK, replayResponse.Code, replayResponse.Body.String())
	assert.Equal(t, createdResponse.Body.Bytes(), replayResponse.Body.Bytes())

	changedBody := offlineCommandBody(t, createID, group.ID, epoch, membership, "tag.create", map[string]any{
		testCommandTagIDField:       tagID.String(),
		"name":                      "Changed",
		testCommandDescriptionField: "",
		testCommandColorField:       "",
		"icon":                      "",
		testCommandParentIDField:    nil,
	}, map[string]any{testCommandTagIDAbsent: true})
	changedResponse := offlineCommandPOST(t, router, token, group.ID, changedBody)
	require.Equal(t, http.StatusConflict, changedResponse.Code, changedResponse.Body.String())
	assert.Equal(t, "command_id_conflict", decodeOfflineCommandAPIResult(t, changedResponse).Code)

	// tag.update merges an addressed field and resolves conflicts explicitly.
	updateBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "tag.update", map[string]any{
		testCommandTagIDField:    tagID.String(),
		"set":                    map[string]any{testCommandDescriptionField: "Hand tools"},
		testCommandExpectedField: map[string]any{testCommandDescriptionField: ""},
	}, map[string]any{testCommandTagExists: true})
	updatedResponse := offlineCommandPOST(t, router, token, group.ID, updateBody)
	require.Equal(t, http.StatusOK, updatedResponse.Code, updatedResponse.Body.String())
	updated := decodeOfflineCommandAPIResult(t, updatedResponse)
	assert.Equal(t, testCommandAppliedStatus, updated.Status)
	require.Len(t, updated.Records.Tags, 1)
	assert.Equal(t, "Hand tools", updated.Records.Tags[0].Description)

	staleBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "tag.update", map[string]any{
		testCommandTagIDField:    tagID.String(),
		"set":                    map[string]any{testCommandDescriptionField: "Stale"},
		testCommandExpectedField: map[string]any{testCommandDescriptionField: ""},
	}, map[string]any{testCommandTagExists: true})
	staleResponse := offlineCommandPOST(t, router, token, group.ID, staleBody)
	require.Equal(t, http.StatusConflict, staleResponse.Code, staleResponse.Body.String())
	stale := decodeOfflineCommandAPIResult(t, staleResponse)
	assert.Equal(t, "precondition_conflict", stale.Code)
	require.NotNil(t, stale.Conflicts)
	assert.Equal(t, testCommandDescriptionField, (*stale.Conflicts)[0].Field)

	// entityType.delete of a type in use is refused with current records.
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	_, err = a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name:         "Uses item type",
		EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)
	itemTypeSnapshot, err := a.repos.Entities.OfflineSnapshot(ctx, group.ID)
	require.NoError(t, err)
	var itemTypeVersion string
	for _, record := range itemTypeSnapshot.EntityTypes {
		if record.ID == itemType.ID {
			itemTypeVersion = record.Version
		}
	}
	require.NotEmpty(t, itemTypeVersion)
	inUseBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "entityType.delete", map[string]any{
		testCommandEntityTypeIDField:    itemType.ID.String(),
		testCommandExpectedVersionField: itemTypeVersion,
	}, map[string]any{testCommandEntityTypeExists: true})
	inUseResponse := offlineCommandPOST(t, router, token, group.ID, inUseBody)
	require.Equal(t, http.StatusConflict, inUseResponse.Code, inUseResponse.Body.String())
	inUse := decodeOfflineCommandAPIResult(t, inUseResponse)
	assert.Equal(t, "conflict", inUse.Status)
	assert.Equal(t, "type_in_use", inUse.Code)
	require.NotNil(t, inUse.Current)
	require.Len(t, inUse.Current.EntityTypes, 1)
	assert.Equal(t, itemType.ID, inUse.Current.EntityTypes[0].ID)

	// Unused type creation and deletion through the same route.
	typeID := uuid.New()
	typeBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "entityType.create", map[string]any{
		testCommandEntityTypeIDField:      typeID.String(),
		"name":                            "Gadget",
		testCommandIsLocationField:        false,
		"icon":                            "wrench",
		testCommandDefaultTemplateIDField: nil,
	}, map[string]any{testCommandEntityTypeIDAbsent: true})
	typeResponse := offlineCommandPOST(t, router, token, group.ID, typeBody)
	require.Equal(t, http.StatusOK, typeResponse.Code, typeResponse.Body.String())
	typeResult := decodeOfflineCommandAPIResult(t, typeResponse)
	require.NotNil(t, typeResult.Records)
	require.Len(t, typeResult.Records.EntityTypes, 1)
	typeVersion := typeResult.Records.EntityTypes[0].Version
	deleteBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "entityType.delete", map[string]any{
		testCommandEntityTypeIDField:    typeID.String(),
		testCommandExpectedVersionField: typeVersion,
	}, map[string]any{testCommandEntityTypeExists: true})
	deleteResponse := offlineCommandPOST(t, router, token, group.ID, deleteBody)
	require.Equal(t, http.StatusOK, deleteResponse.Code, deleteResponse.Body.String())
	deleted := decodeOfflineCommandAPIResult(t, deleteResponse)
	assert.Equal(t, testCommandAppliedStatus, deleted.Status)
	require.NotNil(t, deleted.Removed)
	assert.Equal(t, []uuid.UUID{typeID}, deleted.Removed.EntityTypes)
}
