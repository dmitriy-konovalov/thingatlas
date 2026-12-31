package services

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func TestCollectionImportHistoryContextUsesImportSource(t *testing.T) {
	ctx := context.Background()
	user, err := tRepos.Users.GetOneID(ctx, tUser.ID)
	require.NoError(t, err)
	importCtx := tSvc.Exports.importHistoryContext(ctx, user.ID)
	actor := repo.HistoryActorFromContext(importCtx)
	assert.Equal(t, repo.HistorySourceImport, actor.Source)
	assert.Equal(t, repo.HistoryActorUser, actor.Kind)
	assert.Equal(t, user.Name, actor.Name)
	require.NotNil(t, actor.UserID)
	assert.Equal(t, user.ID, *actor.UserID)
}

func TestCSVImportHistoryUsesImportSource(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "csv-history-source-"+fk.Str(6), tUser.ID)
	require.NoError(t, err)
	user, err := tRepos.Users.GetOneID(ctx, tUser.ID)
	require.NoError(t, err)
	requestCtx := SetUserCtx(ctx, &user, "")

	csv := "HB.import_ref,HB.parent_import_ref,HB.location,HB.name\n" +
		"parent-ref,,Garage,Toolbox\n" +
		"child-ref,parent-ref,Garage,Screwdriver\n"
	imported, err := tSvc.Entities.CsvImport(requestCtx, group.ID, strings.NewReader(csv))
	require.NoError(t, err)
	require.Equal(t, 2, imported)

	child, err := tRepos.Entities.GetByRef(ctx, group.ID, "child-ref")
	require.NoError(t, err)
	page, err := tRepos.Entities.ListEntityHistory(ctx, group.ID, child.ID, repo.EntityHistoryQuery{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1, "internal parent-ref resolution must not add a move revision")
	event := page.Items[0]
	assert.Equal(t, repo.HistoryKindImported, event.Kind)
	assert.Equal(t, repo.HistorySourceImport, event.Source)
	assert.Equal(t, repo.HistoryActorUser, event.Actor.Kind)
	assert.Equal(t, user.Name, event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, user.ID, *event.Actor.ID)
}

func serviceHistoryChange(t *testing.T, payload map[string]any, key string) map[string]any {
	t.Helper()
	changes, ok := payload["changes"].([]any)
	require.True(t, ok, "payload changes must be an array: %#v", payload)
	for _, raw := range changes {
		change, ok := raw.(map[string]any)
		require.True(t, ok)
		if change["key"] == key {
			return change
		}
	}
	return nil
}

func TestCSVImportHistoryNewAndExistingRecord(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "csv-history-rows-"+fk.Str(6), tUser.ID)
	require.NoError(t, err)
	user, err := tRepos.Users.GetOneID(ctx, tUser.ID)
	require.NoError(t, err)
	requestCtx := SetUserCtx(ctx, &user, "")

	firstCSV := "HB.import_ref,HB.location,HB.name,HB.quantity\n" +
		"ref-1,Loc A,Widget,1\n"
	imported, err := tSvc.Entities.CsvImport(requestCtx, group.ID, strings.NewReader(firstCSV))
	require.NoError(t, err)
	require.Equal(t, 1, imported)

	entity, err := tRepos.Entities.GetByRef(ctx, group.ID, "ref-1")
	require.NoError(t, err)
	events := listServiceHistory(t, group.ID, entity.ID)
	require.Len(t, events, 1)
	created := events[0]
	assert.Equal(t, repo.HistoryKindImported, created.Kind)
	assert.Equal(t, repo.HistorySourceImport, created.Source)
	assert.Equal(t, repo.HistoryActorUser, created.Actor.Kind)
	assert.Equal(t, user.Name, created.Actor.Name)
	require.NotNil(t, created.Actor.ID)
	assert.Equal(t, user.ID, *created.Actor.ID)
	locationRef := created.Payload["location"].(map[string]any)
	parentRef := created.Payload["parent"].(map[string]any)
	assert.Equal(t, "Loc A", locationRef["name"])
	assert.Equal(t, "Loc A", parentRef["name"])

	// Re-importing the unchanged row writes no new revision.
	imported, err = tSvc.Entities.CsvImport(requestCtx, group.ID, strings.NewReader(firstCSV))
	require.NoError(t, err)
	require.Equal(t, 1, imported)
	require.Len(t, listServiceHistory(t, group.ID, entity.ID), 1)

	// Re-importing a changed row records the actual changes once, with no move
	// revision and no automatic assetId change.
	secondCSV := "HB.import_ref,HB.location,HB.name,HB.quantity\n" +
		"ref-1,Loc A,Renamed,2\n"
	imported, err = tSvc.Entities.CsvImport(requestCtx, group.ID, strings.NewReader(secondCSV))
	require.NoError(t, err)
	require.Equal(t, 1, imported)
	events = listServiceHistory(t, group.ID, entity.ID)
	require.Len(t, events, 2)
	updated := events[0]
	assert.Equal(t, repo.HistoryKindUpdated, updated.Kind)
	assert.Equal(t, repo.HistorySourceImport, updated.Source)
	assert.Equal(t, user.Name, updated.Actor.Name)
	nameChange := serviceHistoryChange(t, updated.Payload, "name")
	require.NotNil(t, nameChange)
	assert.Equal(t, "Widget", nameChange["old"])
	assert.Equal(t, "Renamed", nameChange["new"])
	quantityChange := serviceHistoryChange(t, updated.Payload, "quantity")
	require.NotNil(t, quantityChange)
	assert.InDelta(t, 1, quantityChange["old"], 0.0001)
	assert.InDelta(t, 2, quantityChange["new"], 0.0001)
	assert.Nil(t, serviceHistoryChange(t, updated.Payload, "assetId"))
	assert.Equal(t, repo.HistoryKindImported, events[1].Kind)
}

func TestEntityService_EnsureAssetIDAndImportRefWriteNoHistory(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "ensure-history-"+fk.Str(6), tUser.ID)
	require.NoError(t, err)
	itemType, err := tRepos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	entity, err := tRepos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "No asset id", EntityTypeID: itemType.ID, Quantity: 1,
	})
	require.NoError(t, err)
	require.True(t, entity.AssetID.Nil())
	events := listServiceHistory(t, group.ID, entity.ID)
	require.Len(t, events, 1)
	assert.Equal(t, repo.HistoryKindCreated, events[0].Kind)

	updated, err := tSvc.Entities.EnsureAssetID(ctx, group.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, updated)
	events = listServiceHistory(t, group.ID, entity.ID)
	require.Len(t, events, 1, "EnsureAssetID must not write history")
	assert.Equal(t, repo.HistoryKindCreated, events[0].Kind)

	patched, err := tSvc.Entities.EnsureImportRef(ctx, group.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, patched)
	events = listServiceHistory(t, group.ID, entity.ID)
	require.Len(t, events, 1, "EnsureImportRef must not write history")
	assert.Equal(t, repo.HistoryKindCreated, events[0].Kind)
}

func listServiceHistory(t *testing.T, gid, entityID uuid.UUID) []repo.EntityHistoryEvent {
	t.Helper()
	page, err := tRepos.Entities.ListEntityHistory(context.Background(), gid, entityID, repo.EntityHistoryQuery{Limit: repo.EntityHistoryMaxLimit})
	require.NoError(t, err)
	return page.Items
}
