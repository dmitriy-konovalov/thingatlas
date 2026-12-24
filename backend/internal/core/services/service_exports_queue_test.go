package services

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/export"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

// newQueuedExportService builds an ExportService over the shared test database
// with explicit queue limits. It uses the same storage and dialect as tSvc so
// artifacts are readable by the other export tests.
func newQueuedExportService(t *testing.T, running, waiting int) *ExportService {
	t.Helper()
	svc := New(tRepos,
		WithExportPlumbing(tbus, tClient, config.Storage{
			PrefixPath: "/",
			ConnString: "file://" + t.TempDir(),
		}, "mem://{{ .Topic }}", "sqlite3"),
		WithExportQueue(config.ExportQueueConfig{Running: running, Waiting: waiting}),
	)
	return svc.Exports
}

// clearUnfinishedExports removes pending and running export rows left over by
// other tests so the instance-wide queue counters start from a known state.
func clearUnfinishedExports(t *testing.T) {
	t.Helper()
	_, err := tClient.Export.Delete().
		Where(
			export.KindEQ(export.KindExport),
			export.StatusIn(export.StatusPending, export.StatusRunning),
		).
		Exec(context.Background())
	require.NoError(t, err)
}

func newQueueTestGroup(t *testing.T) uuid.UUID {
	t.Helper()
	group, err := tRepos.Groups.GroupCreate(context.Background(), "export-queue-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := tClient.Export.Delete().Where(export.GroupID(group.ID)).Exec(context.Background())
		require.NoError(t, err)
	})
	return group.ID
}

func TestExportQueueAllowsOneUnfinishedExportPerCollection(t *testing.T) {
	ctx := context.Background()
	clearUnfinishedExports(t)
	svc := newQueuedExportService(t, 1, 10)
	gid := newQueueTestGroup(t)

	first, err := svc.Enqueue(ctx, gid)
	require.NoError(t, err)
	require.Equal(t, export.StatusPending.String(), first.Status)

	_, err = svc.Enqueue(ctx, gid)
	require.ErrorIs(t, err, ErrExportInProgress,
		"a collection must have at most one pending or running export")

	svc.processPending(ctx)

	completed, err := tRepos.Exports.Get(ctx, gid, first.ID)
	require.NoError(t, err)
	require.Equal(t, export.StatusCompleted.String(), completed.Status)

	next, err := svc.Enqueue(ctx, gid)
	require.NoError(t, err, "a completed export must not block a new one")
	require.NotEqual(t, first.ID, next.ID)
}

func TestExportUnfinishedUniqueIndexGuardsCrossProcessAdmission(t *testing.T) {
	ctx := context.Background()
	clearUnfinishedExports(t)
	gid := newQueueTestGroup(t)

	_, err := tRepos.Exports.Create(ctx, gid)
	require.NoError(t, err)
	_, err = tRepos.Exports.Create(ctx, gid)
	require.True(t, ent.IsConstraintError(err),
		"the database must reject a second pending export for one collection")

	rows, err := tRepos.Exports.ListByGroup(ctx, gid)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NoError(t, tRepos.Exports.SetFailed(ctx, gid, rows[0].ID, "test"))

	_, err = tRepos.Exports.Create(ctx, gid)
	require.NoError(t, err, "a failed export must not block a new one")

	_, err = tRepos.Exports.CreateImport(ctx, gid, gid.String()+"/imports/test.zip", 1, false)
	require.NoError(t, err, "imports are queued separately from exports")
}

func TestExportQueueRejectsRequestsWhenWaitingIsFull(t *testing.T) {
	ctx := context.Background()
	clearUnfinishedExports(t)
	svc := newQueuedExportService(t, 1, 2)

	firstGID := newQueueTestGroup(t)
	secondGID := newQueueTestGroup(t)
	thirdGID := newQueueTestGroup(t)

	_, err := svc.Enqueue(ctx, firstGID)
	require.NoError(t, err)
	_, err = svc.Enqueue(ctx, secondGID)
	require.NoError(t, err)

	_, err = svc.Enqueue(ctx, thirdGID)
	require.ErrorIs(t, err, ErrExportQueueFull,
		"a third waiting export must be refused while the waiting limit is two")

	svc.processPending(ctx)

	_, err = svc.Enqueue(ctx, thirdGID)
	require.NoError(t, err, "a drained queue must accept retries")
}

func TestExportQueueSerializesParallelRequestsForOneCollection(t *testing.T) {
	ctx := context.Background()
	clearUnfinishedExports(t)
	svc := newQueuedExportService(t, 1, 10)
	gid := newQueueTestGroup(t)

	const requests = 8
	start := make(chan struct{})
	errs := make([]error, requests)
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = svc.Enqueue(ctx, gid)
		}(i)
	}
	close(start)
	wg.Wait()

	accepted := 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, ErrExportInProgress):
		default:
			require.NoError(t, err, "parallel admission must not surface a storage error")
		}
	}
	require.Equal(t, 1, accepted, "exactly one parallel request may start an export")
}

func TestExportWorkerDrainsQueuedJobsOnStartup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clearUnfinishedExports(t)
	svc := newQueuedExportService(t, 1, 10)
	gid := newQueueTestGroup(t)

	queued, err := svc.Enqueue(ctx, gid)
	require.NoError(t, err)

	workerDone := make(chan error, 1)
	go func() {
		workerDone <- svc.RunWorker(ctx)
	}()

	require.Eventually(t, func() bool {
		job, err := tRepos.Exports.Get(ctx, gid, queued.ID)
		return err == nil && job.Status == export.StatusCompleted.String()
	}, 10*time.Second, 50*time.Millisecond,
		"the worker must pick up an export that was queued before it started")

	cancel()
	require.ErrorIs(t, <-workerDone, context.Canceled)
}

func TestExportRecoveryLeavesFreshRunningExportsAlone(t *testing.T) {
	ctx := context.Background()
	clearUnfinishedExports(t)
	svc := newQueuedExportService(t, 1, 10)
	gid := newQueueTestGroup(t)

	live, err := tRepos.Exports.Create(ctx, gid)
	require.NoError(t, err)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, gid, live.ID))

	recovered, err := svc.recoverInterrupted(ctx)
	require.NoError(t, err)
	require.Zero(t, recovered, "a live worker's fresh running row must not be failed")

	stillRunning, err := tRepos.Exports.Get(ctx, gid, live.ID)
	require.NoError(t, err)
	require.Equal(t, export.StatusRunning.String(), stillRunning.Status)
}

func TestExportRecoveryFailsStaleQueuedExportsWhenNoWorkerRuns(t *testing.T) {
	ctx := context.Background()
	clearUnfinishedExports(t)
	svc := newQueuedExportService(t, 1, 10)
	gid := newQueueTestGroup(t)

	queued, err := tRepos.Exports.Create(ctx, gid)
	require.NoError(t, err)
	_, err = tClient.Export.UpdateOneID(queued.ID).
		SetUpdatedAt(time.Now().Add(-time.Hour)).
		Save(ctx)
	require.NoError(t, err)

	recovered, err := svc.recoverStalePending(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)

	failed, err := tRepos.Exports.Get(ctx, gid, queued.ID)
	require.NoError(t, err)
	require.Equal(t, export.StatusFailed.String(), failed.Status)
	require.Contains(t, failed.Error, "worker unavailable")
}

func TestExportWorkerMarksInterruptedExportsFailedAndRunsQueuedOnes(t *testing.T) {
	ctx := context.Background()
	clearUnfinishedExports(t)
	svc := newQueuedExportService(t, 1, 10)

	interruptedGID := newQueueTestGroup(t)
	interrupted, err := tRepos.Exports.Create(ctx, interruptedGID)
	require.NoError(t, err)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, interruptedGID, interrupted.ID))
	// Simulate a process that stopped touching the row a while ago.
	_, err = tClient.Export.UpdateOneID(interrupted.ID).
		SetUpdatedAt(time.Now().Add(-time.Hour)).
		Save(ctx)
	require.NoError(t, err)

	queuedGID := newQueueTestGroup(t)
	queued, err := svc.Enqueue(ctx, queuedGID)
	require.NoError(t, err)

	recovered, err := svc.recoverInterrupted(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, recovered)

	failed, err := tRepos.Exports.Get(ctx, interruptedGID, interrupted.ID)
	require.NoError(t, err)
	require.Equal(t, export.StatusFailed.String(), failed.Status)
	require.Contains(t, failed.Error, "interrupted")

	_, err = svc.Enqueue(ctx, interruptedGID)
	require.NoError(t, err, "the owner must be able to retry after an interrupted export")

	svc.processPending(ctx)

	completed, err := tRepos.Exports.Get(ctx, queuedGID, queued.ID)
	require.NoError(t, err)
	require.Equal(t, export.StatusCompleted.String(), completed.Status,
		"a pending export must survive a restart and be processed from the database")
}
