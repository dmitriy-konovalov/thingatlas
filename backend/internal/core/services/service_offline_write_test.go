package services

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOfflineWriteBasisCSVImportChangesVersions(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "csv-write-basis-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)

	beforeGroup, err := tRepos.Groups.GroupByID(ctx, group.ID)
	require.NoError(t, err)
	before, err := tRepos.Entities.OfflineSnapshot(ctx, group.ID)
	require.NoError(t, err)
	assert.Empty(t, before.Entities)

	imported, err := tSvc.Entities.CsvImport(ctx, group.ID, strings.NewReader(
		"HB.location,HB.name,HB.quantity\nloc,Imported item,1\n",
	))
	require.NoError(t, err)
	assert.Greater(t, imported, 0)

	afterGroup, err := tRepos.Groups.GroupByID(ctx, group.ID)
	require.NoError(t, err)
	assert.Greater(t, afterGroup.StateRevision, beforeGroup.StateRevision)
	after, err := tRepos.Entities.OfflineSnapshot(ctx, group.ID)
	require.NoError(t, err)
	require.NotEmpty(t, after.Entities)
	for _, entity := range after.Entities {
		assert.Contains(t, entity.Version, "ver_")
	}
}

func TestOfflineWriteBasisZipImportChangesVersions(t *testing.T) {
	ctx := context.Background()
	dst, err := tRepos.Groups.GroupCreate(ctx, "zip-write-basis-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)

	beforeGroup, err := tRepos.Groups.GroupByID(ctx, dst.ID)
	require.NoError(t, err)
	before, err := tRepos.Entities.OfflineSnapshot(ctx, dst.ID)
	require.NoError(t, err)
	assert.Empty(t, before.Entities)

	importHomeBoxFixtureForTest(t, ctx, tRepos, tSvc.Exports, dst.ID, tUser.ID, "sqlite3", false)

	afterGroup, err := tRepos.Groups.GroupByID(ctx, dst.ID)
	require.NoError(t, err)
	assert.Greater(t, afterGroup.StateRevision, beforeGroup.StateRevision)
	after, err := tRepos.Entities.OfflineSnapshot(ctx, dst.ID)
	require.NoError(t, err)
	require.NotEmpty(t, after.Entities)
	for _, entity := range after.Entities {
		assert.Contains(t, entity.Version, "ver_")
	}
	require.NotEmpty(t, after.Templates)
	for _, template := range after.Templates {
		assert.Contains(t, template.Version, "ver_")
	}
	require.NotEmpty(t, after.MaintenanceEntries)
	for _, entry := range after.MaintenanceEntries {
		assert.Contains(t, entry.Version, "ver_")
	}
}
