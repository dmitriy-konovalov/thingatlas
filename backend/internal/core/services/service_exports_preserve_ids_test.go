package services

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	"github.com/sysadminsmedia/homebox/backend/internal/testutil/homeboxfixture"
)

func TestRunImportHandlesPersistedPreserveIDsFlag(t *testing.T) {
	ctx := context.Background()
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)

	for _, tc := range []struct {
		name        string
		preserveIDs bool
	}{
		{name: "default false", preserveIDs: false},
		{name: "opt-in true", preserveIDs: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newQueuedExportService(t, 1, 10)

			dst, err := tRepos.Groups.GroupCreate(ctx, "import-preserve-flag-"+fk.Str(6), uuid.Nil)
			require.NoError(t, err)
			t.Cleanup(func() {
				// Preserve-IDs imports keep fixed fixture UUIDs; remove them so
				// later tests in the shared SQLite database do not collide.
				require.NoError(t, wipeGroup(ctx, tClient.Sql(), "sqlite3", dst.ID))
			})
			importKey := dst.ID.String() + "/imports/" + uuid.NewString() + ".zip"
			bucket, err := blob.OpenBucket(ctx, tRepos.Attachments.GetConnString())
			require.NoError(t, err)
			require.NoError(t, bucket.WriteAll(ctx, tRepos.Attachments.GetFullPath(importKey), archive, nil))
			require.NoError(t, bucket.Close())

			row, err := tRepos.Exports.CreateImport(ctx, dst.ID, importKey, int64(len(archive)), tc.preserveIDs)
			require.NoError(t, err)
			require.Equal(t, tc.preserveIDs, row.PreserveIDs)

			svc.RunImport(ctx, dst.ID, tUser.ID, row.ID)

			finished, err := tRepos.Exports.Get(ctx, dst.ID, row.ID)
			require.NoError(t, err)
			require.Equal(t, "completed", finished.Status, "import failed: %s", finished.Error)
			assert.Equal(t, tc.preserveIDs, finished.PreserveIDs, "the worker must leave the persisted flag intact")
		})
	}
}
