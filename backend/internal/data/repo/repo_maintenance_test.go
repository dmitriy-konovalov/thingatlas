package repo

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

func TestMaintenanceEntryRepository_GetAllMaintenanceStatusFilters(t *testing.T) {
	item := useEntities(t, 1)[0]
	ctx := context.Background()

	scheduled, err := tRepos.MaintEntry.Create(ctx, tGroup.ID, item.ID, MaintenanceEntryCreate{
		ScheduledDate: types.DateFromTime(time.Now().AddDate(0, 0, 7)),
		Name:          "scheduled entry",
	})
	require.NoError(t, err)
	completed, err := tRepos.MaintEntry.Create(ctx, tGroup.ID, item.ID, MaintenanceEntryCreate{
		CompletedDate: types.DateFromTime(time.Now().AddDate(0, 0, -7)),
		Name:          "completed entry",
	})
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = tRepos.MaintEntry.Delete(ctx, tGroup.ID, scheduled.ID)
		_ = tRepos.MaintEntry.Delete(ctx, tGroup.ID, completed.ID)
	})

	tests := []struct {
		name   string
		status MaintenanceFilterStatus
		want   []string
	}{
		{name: "omitted status returns all entries", status: "", want: []string{"scheduled entry", "completed entry"}},
		{name: "both returns all entries", status: MaintenanceFilterStatusBoth, want: []string{"scheduled entry", "completed entry"}},
		{name: "scheduled returns only scheduled entries", status: MaintenanceFilterStatusScheduled, want: []string{"scheduled entry"}},
		{name: "completed returns only completed entries", status: MaintenanceFilterStatusCompleted, want: []string{"completed entry"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries, err := tRepos.MaintEntry.GetAllMaintenance(ctx, tGroup.ID, MaintenanceFilters{Status: tc.status})
			require.NoError(t, err)

			names := make([]string, 0, len(entries))
			for _, entry := range entries {
				names = append(names, entry.Name)
			}
			assert.ElementsMatch(t, tc.want, names)
		})
	}

	t.Run("invalid status returns an invalid status error", func(t *testing.T) {
		_, err := tRepos.MaintEntry.GetAllMaintenance(ctx, tGroup.ID, MaintenanceFilters{Status: "bad"})
		require.ErrorIs(t, err, ErrInvalidMaintenanceStatus)
	})
}
