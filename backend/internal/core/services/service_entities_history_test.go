package services

import (
	"context"
	"strings"
	"testing"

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
	require.Len(t, page.Items, 1)
	event := page.Items[0]
	assert.Equal(t, repo.HistoryKindMoved, event.Kind)
	assert.Equal(t, repo.HistorySourceImport, event.Source)
	assert.Equal(t, repo.HistoryActorUser, event.Actor.Kind)
	assert.Equal(t, user.Name, event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, user.ID, *event.Actor.ID)
}
