package main

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"gocloud.dev/blob"
)

const (
	apiTestExpectedField         = "expected"
	apiTestParentIDField         = "parentId"
	apiTestLocationIDField       = "locationId"
	apiTestEntityTypeIDField     = "entityTypeId"
	apiTestSyncChildrenField     = "syncChildEntityLocations"
	apiTestEntityExistsField     = "entityExists"
	apiTestExpectedVersionField  = "expectedVersion"
	apiTestSourceIDField         = "sourceId"
	apiTestNewEntityIDField      = "newEntityId"
	apiTestCopyPrefixField       = "copyPrefix"
	apiTestCopyAttachmentsField  = "copyAttachments"
	apiTestCopyMaintenanceField  = "copyMaintenance"
	apiTestCopyCustomFieldsField = "copyCustomFields"
)

func TestOfflineCommandMutationsSelfHostAPI(t *testing.T) {
	a, token, router, group, _, snapshot, _ := selfHostOfflineFixture(t)
	itemType, err := a.repos.EntityTypes.GetDefault(context.Background(), group.ID, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(context.Background(), group.ID, repo.EntityCreate{
		Name: "API move source", EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)
	runOfflineCommandMutationsAPI(t, a, token, router, group, item, snapshot.Write)
}

func TestOfflineCommandMutationsPostgresAPI(t *testing.T) {
	a, token := newOfflinePostgresAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, token)
	require.NoError(t, err)
	group, _ := seedOfflineCollection(t, a, "Postgres mutation API", profile.ID)
	state, err := a.repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	markerPath := t.TempDir() + "/offline-epoch"
	t.Setenv("HBOX_OFFLINE_EPOCH_FILE", markerPath)
	writeOfflineMarker(t, markerPath, state.InstanceEpoch, true)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "Postgres API move source", EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)
	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), token, nil))
	require.NotNil(t, snapshot.Write)
	runOfflineCommandMutationsAPI(t, a, token, router, group, item, snapshot.Write)
}

func runOfflineCommandMutationsAPI(
	t *testing.T,
	a *app,
	token string,
	router http.Handler,
	group repo.Group,
	item repo.EntityOut,
	write *repo.OfflineSnapshotWrite,
) {
	t.Helper()
	ctx := context.Background()
	locationType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, true)
	require.NoError(t, err)
	location, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "API destination", EntityTypeID: locationType.ID,
	})
	require.NoError(t, err)
	attachmentRow := createOfflineTestAttachment(t, a, item.ID, "api.txt", []byte("api bytes"))

	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), token, nil))
	require.NotNil(t, snapshot.Write)
	itemRecord := *findOfflineSnapshotEntityForAPITest(t, snapshot, item.ID)
	require.NotNil(t, itemRecord.EntityTypeID)

	missingID := uuid.New()
	missingMove := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.move", map[string]any{
		testCommandEntityIDField: item.ID.String(),
		"set":                    map[string]any{apiTestParentIDField: missingID.String()},
		apiTestExpectedField: map[string]any{
			apiTestParentIDField:     nil,
			apiTestLocationIDField:   nil,
			apiTestEntityTypeIDField: itemRecord.EntityTypeID.String(),
			apiTestSyncChildrenField: false,
		},
	}, map[string]any{apiTestEntityExistsField: true})
	missingResponse := offlineCommandPOST(t, router, token, group.ID, missingMove)
	require.Equal(t, http.StatusConflict, missingResponse.Code, missingResponse.Body.String())
	missingResult := decodeOfflineCommandAPIResult(t, missingResponse)
	assert.Equal(t, "dependency_missing", missingResult.Code)
	assert.Equal(t, "destination_missing", missingResult.Reason)

	moveBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.move", map[string]any{
		testCommandEntityIDField: item.ID.String(),
		"set":                    map[string]any{apiTestParentIDField: location.ID.String()},
		apiTestExpectedField: map[string]any{
			apiTestParentIDField:     nil,
			apiTestLocationIDField:   nil,
			apiTestEntityTypeIDField: itemRecord.EntityTypeID.String(),
			apiTestSyncChildrenField: false,
		},
	}, map[string]any{apiTestEntityExistsField: true})
	moveResponse := offlineCommandPOST(t, router, token, group.ID, moveBody)
	require.Equal(t, http.StatusOK, moveResponse.Code, moveResponse.Body.String())
	assertOfflineNoStore(t, moveResponse)
	moveResult := decodeOfflineCommandAPIResult(t, moveResponse)
	assert.Equal(t, "applied", moveResult.Status)
	require.NotNil(t, moveResult.Records)
	movedRecord := *findOfflineSnapshotEntityForAPITest(t, repo.OfflineCollectionSnapshot{Entities: moveResult.Records.Entities}, item.ID)
	require.NotNil(t, movedRecord.ParentID)
	assert.Equal(t, location.ID, *movedRecord.ParentID)

	newEntityID := uuid.New()
	duplicateBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.duplicate", map[string]any{
		apiTestSourceIDField:         item.ID.String(),
		apiTestExpectedVersionField:  movedRecord.Version,
		apiTestNewEntityIDField:      newEntityID.String(),
		apiTestCopyPrefixField:       "API copy ",
		apiTestCopyAttachmentsField:  true,
		apiTestCopyMaintenanceField:  true,
		apiTestCopyCustomFieldsField: true,
	}, map[string]any{"sourceExists": true, "newEntityIdAbsent": true})
	duplicateResponse := offlineCommandPOST(t, router, token, group.ID, duplicateBody)
	require.Equal(t, http.StatusOK, duplicateResponse.Code, duplicateResponse.Body.String())
	duplicateResult := decodeOfflineCommandAPIResult(t, duplicateResponse)
	assert.Equal(t, "applied", duplicateResult.Status)
	require.NotNil(t, duplicateResult.Records)
	copiedRecord := *findOfflineSnapshotEntityForAPITest(t, repo.OfflineCollectionSnapshot{Entities: duplicateResult.Records.Entities}, newEntityID)
	assert.Equal(t, "API copy "+item.Name, copiedRecord.Name)
	require.Len(t, copiedRecord.Attachments, 1)
	copiedAttachmentID := copiedRecord.Attachments[0].ID
	copiedRow, err := a.db.Attachment.Query().Where(attachment.ID(copiedAttachmentID)).Only(ctx)
	require.NoError(t, err)
	assert.NotEqual(t, attachmentRow.Path, copiedRow.Path)

	fileExists := func(path string) bool {
		t.Helper()
		bucket, openErr := blob.OpenBucket(ctx, a.repos.Attachments.GetConnString())
		require.NoError(t, openErr)
		defer func() { _ = bucket.Close() }()
		ok, existsErr := bucket.Exists(ctx, a.repos.Attachments.GetFullPath(path))
		require.NoError(t, existsErr)
		return ok
	}
	assert.True(t, fileExists(attachmentRow.Path))
	assert.True(t, fileExists(copiedRow.Path))

	deleteBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID, "entity.delete", map[string]any{
		testCommandEntityIDField:    newEntityID.String(),
		apiTestExpectedVersionField: copiedRecord.Version,
	}, map[string]any{apiTestEntityExistsField: true})
	deleteResponse := offlineCommandPOST(t, router, token, group.ID, deleteBody)
	require.Equal(t, http.StatusOK, deleteResponse.Code, deleteResponse.Body.String())
	deleteResult := decodeOfflineCommandAPIResult(t, deleteResponse)
	assert.Equal(t, "applied", deleteResult.Status)
	require.NotNil(t, deleteResult.Removed)
	assert.Contains(t, deleteResult.Removed.Entities, newEntityID)
	assert.Contains(t, deleteResult.Removed.Attachments, copiedAttachmentID)
	assert.False(t, fileExists(copiedRow.Path))
	assert.True(t, fileExists(attachmentRow.Path))
	rows, err := a.db.QueryContext(ctx, `SELECT count(*) FROM offline_file_tasks WHERE group_id = $1`, group.ID)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	require.True(t, rows.Next())
	var tasks int
	require.NoError(t, rows.Scan(&tasks))
	assert.Zero(t, tasks)
}

func findOfflineSnapshotEntityForAPITest(
	t *testing.T,
	snapshot repo.OfflineCollectionSnapshot,
	id uuid.UUID,
) *repo.OfflineSnapshotEntity {
	t.Helper()
	for i := range snapshot.Entities {
		if snapshot.Entities[i].ID == id {
			return &snapshot.Entities[i]
		}
	}
	t.Fatalf("entity %s missing from snapshot", id)
	return nil
}
