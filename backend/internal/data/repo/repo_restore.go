package repo

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/offlinewritestate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/restorerun"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

// RestoreRun is the working copy's record of the restore it came from. Only the
// latest row is current; a later restore rewrites it.
type RestoreRunOut struct {
	ID               uuid.UUID         `json:"id"`
	BackupID         string            `json:"backupId"`
	ConsistentPoint  time.Time         `json:"consistentPoint"`
	StartedAt        time.Time         `json:"startedAt"`
	PreparedAt       *time.Time        `json:"preparedAt,omitempty"`
	ReconciledAt     *time.Time        `json:"reconciledAt,omitempty"`
	AttachmentChecks map[string]string `json:"attachmentChecks"`
	Accounting       []map[string]any  `json:"accounting"`
	BlockingReasons  []string          `json:"blockingReasons"`
	QueueFailed      int               `json:"queueFailed"`
}

// WritesOpen reports whether the working copy's writes have been reconciled.
func (r RestoreRunOut) WritesOpen() bool {
	return r.ReconciledAt != nil
}

// Phase names the recovery stage: reads and verified files are open while
// waiting for reconciliation, and writes open only after it.
func (r RestoreRunOut) Phase() string {
	if r.WritesOpen() {
		return "write"
	}
	return "read"
}

func mapRestoreRun(run *ent.RestoreRun) RestoreRunOut {
	checks := run.AttachmentChecks
	if checks == nil {
		checks = map[string]string{}
	}
	accounting := run.Accounting
	if accounting == nil {
		accounting = []map[string]any{}
	}
	blocking := run.BlockingReasons
	if blocking == nil {
		blocking = []string{}
	}
	return RestoreRunOut{
		ID:               run.ID,
		BackupID:         run.BackupID,
		ConsistentPoint:  run.ConsistentPoint,
		StartedAt:        run.StartedAt,
		PreparedAt:       run.PreparedAt,
		ReconciledAt:     run.ReconciledAt,
		AttachmentChecks: checks,
		Accounting:       accounting,
		BlockingReasons:  blocking,
		QueueFailed:      run.QueueFailed,
	}
}

// RestoreRepository owns the restore marker. It never stores session or file
// content; verification results only name a collection and a refusal reason.
type RestoreRepository struct {
	db *ent.Client
}

// restoreRunQuerier is satisfied by both the ent client and a transaction's
// restorerun client, so the current marker is read in the caller's view.
type restoreRunQuerier interface {
	Query() *ent.RestoreRunQuery
}

// latestRestoreRun returns the current restore marker, or nil when the instance
// was never restored. The query is the one provenance read used by both the
// restore repository and the commercial recovery floor.
func latestRestoreRun(ctx context.Context, q restoreRunQuerier) (*ent.RestoreRun, error) {
	run, err := q.Query().
		Order(ent.Desc(restorerun.FieldStartedAt), ent.Desc(restorerun.FieldCreatedAt)).
		First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return run, nil
}

// Latest returns the current restore run, if the instance was ever restored.
func (r *RestoreRepository) Latest(ctx context.Context) (*RestoreRunOut, error) {
	run, err := latestRestoreRun(ctx, r.db.RestoreRun)
	if err != nil || run == nil {
		return nil, err
	}
	out := mapRestoreRun(run)
	return &out, nil
}

// Start records a new restore run, replacing the previous marker. The old run
// is history without value for recovery: the new backup defines the current
// provenance.
func (r *RestoreRepository) Start(ctx context.Context, backupID string, consistentPoint, startedAt time.Time) (*RestoreRunOut, error) {
	return r.StartWithEpoch(ctx, backupID, consistentPoint, startedAt, "")
}

// StartWithEpoch starts a restore run and rotates the offline replay epoch in
// the same transaction. An empty epoch asks the repository to generate one;
// hosted deployments pass the epoch already recorded in the independent
// journal so both generations match.
func (r *RestoreRepository) StartWithEpoch(
	ctx context.Context,
	backupID string,
	consistentPoint, startedAt time.Time,
	epoch string,
) (*RestoreRunOut, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.RestoreRun.Delete().Exec(ctx); err != nil {
		return nil, err
	}
	run, err := tx.RestoreRun.Create().
		SetBackupID(backupID).
		SetConsistentPoint(consistentPoint).
		SetStartedAt(startedAt).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := rotateOfflineWriteStateTx(ctx, tx.Client(), epoch, false, nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := mapRestoreRun(run)
	return &out, nil
}

// SetPrepared stores the completed preparation results. A run is usable for
// reconciliation only after this write.
func (r *RestoreRepository) SetPrepared(
	ctx context.Context,
	id uuid.UUID,
	attachmentChecks map[string]string,
	accounting []map[string]any,
	blockingReasons []string,
	queueFailed int,
	preparedAt time.Time,
) error {
	if attachmentChecks == nil {
		attachmentChecks = map[string]string{}
	}
	if accounting == nil {
		accounting = []map[string]any{}
	}
	if blockingReasons == nil {
		blockingReasons = []string{}
	}
	return r.db.RestoreRun.UpdateOneID(id).
		SetPreparedAt(preparedAt).
		SetAttachmentChecks(attachmentChecks).
		SetAccounting(accounting).
		SetBlockingReasons(blockingReasons).
		SetQueueFailed(queueFailed).
		Exec(ctx)
}

// SetAttachmentChecks updates only the stored file verification map. It is
// used when a failed collection is rechecked successfully on access.
func (r *RestoreRepository) SetAttachmentChecks(ctx context.Context, id uuid.UUID, checks map[string]string) error {
	if checks == nil {
		checks = map[string]string{}
	}
	return r.db.RestoreRun.UpdateOneID(id).
		SetAttachmentChecks(checks).
		Exec(ctx)
}

// SetReconciled opens writes. It refuses a run that was not prepared first.
func (r *RestoreRepository) SetReconciled(ctx context.Context, id uuid.UUID, reconciledAt time.Time) error {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	n, err := tx.RestoreRun.Update().
		Where(restorerun.ID(id), restorerun.PreparedAtNotNil()).
		SetReconciledAt(reconciledAt).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrRestoreNotPrepared
	}
	if _, err := tx.OfflineWriteState.Update().
		Where(offlinewritestate.SingletonEQ(true)).
		SetReplayOpen(true).
		Save(ctx); err != nil {
		return err
	}
	return tx.Commit()
}

// ErrRestoreNotPrepared reports a reconcile attempt before preparation
// completed.
var ErrRestoreNotPrepared = errors.New("restore preparation is not complete")

// HostedCollections lists collections whose ordinary access depends on the
// journal and commercial reconciliation. A collection with a confirmed final
// deletion is excluded: its data is already closed and the cleanup path owns
// it.
func (r *RestoreRepository) HostedCollections(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := r.db.Group.Query().
		Where(group.HostedEQ(true), group.DeletionConfirmedAtIsNil()).
		Select(group.FieldID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids, nil
}

// HostedAccounting recomputes, from the restored rows, the usage the core uses
// for commercial limits. It also reports hosted collections without exactly one
// owner, which is a blocking discrepancy: those collections cannot be
// authorized consistently.
func (r *RestoreRepository) HostedAccounting(ctx context.Context) ([]map[string]any, []string, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	hosted, err := tx.Group.Query().
		Where(group.HostedEQ(true), group.DeletionConfirmedAtIsNil()).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}

	blocking := make([]string, 0)
	owners := make(map[uuid.UUID]struct{})
	for _, g := range hosted {
		rows, err := tx.UserGroup.Query().
			Where(usergroup.GroupID(g.ID), usergroup.RoleEQ(usergroup.RoleOwner)).
			All(ctx)
		if err != nil {
			return nil, nil, err
		}
		if len(rows) != 1 {
			blocking = append(blocking, "collection "+g.ID.String()+" does not have exactly one owner membership")
			continue
		}
		owners[rows[0].UserID] = struct{}{}
	}

	accounting := make([]map[string]any, 0, len(owners))
	for ownerID := range owners {
		places, err := tx.UserGroup.Query().
			Where(
				usergroup.UserID(ownerID),
				usergroup.RoleEQ(usergroup.RoleOwner),
				usergroup.HasGroupWith(group.HostedEQ(true), group.DeletionConfirmedAtIsNil()),
			).
			Count(ctx)
		if err != nil {
			return nil, nil, err
		}
		items, err := commercialItemCount(ctx, tx, ownerID)
		if err != nil {
			return nil, nil, err
		}
		bytes, err := commercialAttachmentBytes(ctx, tx, ownerID)
		if err != nil {
			return nil, nil, err
		}
		accounting = append(accounting, map[string]any{
			"ownerId":          ownerID.String(),
			"collectionPlaces": places,
			"items":            items,
			"attachmentBytes":  bytes,
		})
	}
	return accounting, blocking, nil
}
