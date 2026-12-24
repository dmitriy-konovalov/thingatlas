package repo

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExportCreateImportStoresPreserveIDsFlag(t *testing.T) {
	ctx := context.Background()

	group, err := tRepos.Groups.GroupCreate(ctx, "export-import-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)

	defaultRow, err := tRepos.Exports.CreateImport(ctx, group.ID, group.ID.String()+"/imports/default.zip", 128, false)
	require.NoError(t, err)
	assert.Equal(t, "import", defaultRow.Kind)
	assert.False(t, defaultRow.PreserveIDs, "CreateImport must default the preserve flag to false when not requested")

	preserveRow, err := tRepos.Exports.CreateImport(ctx, group.ID, group.ID.String()+"/imports/preserve.zip", 256, true)
	require.NoError(t, err)
	assert.True(t, preserveRow.PreserveIDs, "CreateImport must store the requested preserve flag")

	stored, err := tRepos.Exports.Get(ctx, group.ID, preserveRow.ID)
	require.NoError(t, err)
	assert.True(t, stored.PreserveIDs, "the stored import row must keep preserve_ids=true")

	listed, err := tRepos.Exports.ListByGroup(ctx, group.ID)
	require.NoError(t, err)
	flags := make(map[uuid.UUID]bool, len(listed))
	for _, row := range listed {
		flags[row.ID] = row.PreserveIDs
	}
	assert.False(t, flags[defaultRow.ID])
	assert.True(t, flags[preserveRow.ID])

	exportRow, err := tRepos.Exports.Create(ctx, group.ID)
	require.NoError(t, err)
	assert.False(t, exportRow.PreserveIDs, "server exports must keep preserve_ids=false")
}

func TestExportCreateImportForOriginStoresProvenance(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "export-import-origin-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	sessionID := uuid.New()
	appKeyID := uuid.New()

	created, err := tRepos.Exports.CreateImportForOrigin(
		ctx, group.ID, group.ID.String()+"/imports/origin.zip", 512, true, &sessionID, &appKeyID, ExportOriginREST)
	require.NoError(t, err)
	require.NotNil(t, created.SessionID)
	require.Equal(t, sessionID, *created.SessionID)
	require.NotNil(t, created.AppKeyID)
	require.Equal(t, appKeyID, *created.AppKeyID)
	require.Equal(t, ExportOriginREST, created.Origin)

	stored, err := tRepos.Exports.Get(ctx, group.ID, created.ID)
	require.NoError(t, err)
	require.NotNil(t, stored.SessionID)
	assert.Equal(t, sessionID, *stored.SessionID)
	require.NotNil(t, stored.AppKeyID)
	assert.Equal(t, appKeyID, *stored.AppKeyID)
	assert.Equal(t, ExportOriginREST, stored.Origin)
	assert.True(t, stored.PreserveIDs)
}
