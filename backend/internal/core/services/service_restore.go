package services

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

var (
	// ErrRestoreWritesClosed means the restored working copy has not finished
	// its shared reconciliation. Reads of verified collections stay available.
	ErrRestoreWritesClosed = errors.New("collection writes are closed until the instance restore is reconciled")
	// ErrRestoreFilesUnavailable means the restored files for this collection
	// could not be verified. Record reads stay available; file delivery does
	// not resume for that collection.
	ErrRestoreFilesUnavailable = errors.New("collection files could not be verified after the instance restore")
	// ErrRestoreBlocked reports a shared-accounting or queue discrepancy that
	// prevents write reconciliation.
	ErrRestoreBlocked = errors.New("instance restore reconciliation is blocked")
	// ErrRestoreMissing reports a reconcile request on an instance that has no
	// restore marker.
	ErrRestoreMissing = errors.New("no instance restore is in progress")
	// ErrRestoreMismatch reports a reconcile request for a different backup
	// than the one restored.
	ErrRestoreMismatch = errors.New("restore backup id does not match the restored instance")
)

// restoreState is the in-process view of the current restore marker. The
// database row stays authoritative across restarts; this only avoids a query on
// every request.
type restoreState struct {
	run        repo.RestoreRunOut
	files      map[uuid.UUID]bool
	writesOpen bool
}

// RestoreService owns the recovery gate. A restore is started explicitly with
// the backup identity on the restored copy, before the server accepts traffic.
// It ends restored sessions, cancels work started by the lost copy, verifies
// collection files, and keeps writes closed until the operator confirms the
// shared reconciliation.
type RestoreService struct {
	repos   *repo.AllRepos
	state   atomic.Pointer[restoreState]
	journal *revocations.Journal
}

func newRestoreService(repos *repo.AllRepos) *RestoreService {
	return &RestoreService{repos: repos}
}

// SetOfflineJournal attaches the hosted independent journal whose replay
// epoch gates offline writes. It is configured once at startup before traffic.
func (svc *RestoreService) SetOfflineJournal(journal *revocations.Journal) {
	svc.journal = journal
}

// offlineRestoreEpochOperationID makes the journal rotation idempotent across
// retries of the same restore start. The same backup identity represents the
// same recovery run and therefore reuses its recorded epoch rotation.
func offlineRestoreEpochOperationID(backupID string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("offline-restore-epoch:"+backupID))
}

// Start loads the current restore marker or prepares a new one. backupID and
// consistentPoint come from the operator's explicit restore configuration. An
// empty backupID means ordinary restart: an unfinished restore resumes closed,
// a reconciled one opens normally.
func (svc *RestoreService) Start(ctx context.Context, backupID string, consistentPoint time.Time) error {
	latest, err := svc.repos.Restore.Latest(ctx)
	if err != nil {
		return err
	}

	if backupID == "" {
		if latest == nil {
			return nil
		}
		if latest.PreparedAt == nil {
			return svc.prepare(ctx, *latest)
		}
		svc.activate(*latest)
		if latest.ReconciledAt == nil {
			log.Warn().Str("event", oplog.EventHostedRestore).Str("backup_id", latest.BackupID).
				Msg("instance restore is still waiting for reconciliation; writes stay closed")
		}
		return nil
	}

	if latest != nil && latest.BackupID == backupID {
		if latest.PreparedAt == nil {
			return svc.prepare(ctx, *latest)
		}
		svc.activate(*latest)
		if latest.ReconciledAt == nil {
			log.Warn().Str("event", oplog.EventHostedRestore).Str("backup_id", backupID).
				Msg("instance restore already prepared; writes stay closed until reconciliation")
		} else {
			log.Info().Str("event", oplog.EventHostedRestore).Str("backup_id", backupID).Msg("instance restore was already reconciled")
		}
		return nil
	}

	if latest != nil && latest.PreparedAt != nil && latest.ReconciledAt == nil {
		return fmt.Errorf(
			"instance restore for backup %q is not reconciled; finish it before starting restore %q",
			latest.BackupID, backupID,
		)
	}

	epoch := ""
	if svc.journal != nil {
		operationID := offlineRestoreEpochOperationID(backupID)
		rotatedEpoch, _, err := svc.journal.RotateEpoch(ctx, operationID)
		if err != nil {
			return fmt.Errorf("rotate offline replay epoch: %w", err)
		}
		epoch = rotatedEpoch
	}
	run, err := svc.repos.Restore.StartWithEpoch(ctx, backupID, consistentPoint, time.Now().UTC(), epoch)
	if err != nil {
		return err
	}
	return svc.prepare(ctx, *run)
}

func (svc *RestoreService) prepare(ctx context.Context, run repo.RestoreRunOut) error {
	// End every session and derived credential from the restored copy. A
	// restored cookie must never be accepted: the user signs in again and the
	// provider is asked about the new session. Logout receipts are cleared so
	// a redelivered back-channel logout still takes effect.
	if _, err := svc.repos.HostedSessions.DeleteAll(ctx); err != nil {
		return fmt.Errorf("end restored hosted sessions: %w", err)
	}
	if _, err := svc.repos.AuthTokens.DeleteAll(ctx); err != nil {
		return fmt.Errorf("delete restored session tokens: %w", err)
	}
	if _, err := svc.repos.HostedSessions.DeleteAllLogoutReceipts(ctx); err != nil {
		return fmt.Errorf("clear restored logout receipts: %w", err)
	}
	if _, err := svc.repos.AppKeys.DeleteAll(ctx); err != nil {
		return fmt.Errorf("delete restored hosted app keys: %w", err)
	}

	collections, err := svc.repos.Restore.HostedCollections(ctx)
	if err != nil {
		return fmt.Errorf("list restored collections: %w", err)
	}
	checks := make(map[string]string, len(collections))
	for _, id := range collections {
		reason, verifyErr := svc.repos.Attachments.VerifyCollectionAttachments(ctx, id)
		if verifyErr != nil {
			log.Error().Str("event", oplog.EventHostedRestore).Str("error_type", oplog.ErrorType(verifyErr)).Str("collection_id", id.String()).
				Msg("restored collection files could not be verified")
			reason = "file storage could not be verified"
		}
		checks[id.String()] = reason
	}

	accounting, blocking, queueFailed, err := svc.sharedReconciliation(ctx)
	if err != nil {
		return err
	}

	preparedAt := time.Now().UTC()
	if err := svc.repos.Restore.SetPrepared(ctx, run.ID, checks, accounting, blocking, queueFailed, preparedAt); err != nil {
		return fmt.Errorf("record restore preparation: %w", err)
	}
	run.PreparedAt = &preparedAt
	run.AttachmentChecks = checks
	run.Accounting = accounting
	run.BlockingReasons = blocking
	run.QueueFailed = queueFailed
	svc.activate(run)
	log.Info().Str("event", oplog.EventHostedRestore).
		Str("backup_id", run.BackupID).
		Int("count", len(collections)).
		Int("failed", queueFailed).
		Msg("instance restore prepared; writes stay closed until reconciliation")
	return nil
}

const restoreQueueCancelledReason = "instance restore: queued work was cancelled until reconciliation"

// sharedReconciliation cancels unfinished work and recomputes the usage and
// queue findings that both preparation and the operator reconciliation need.
func (svc *RestoreService) sharedReconciliation(ctx context.Context) ([]map[string]any, []string, int, error) {
	rows, err := svc.repos.Exports.FailUnfinishedRows(ctx, restoreQueueCancelledReason)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("reconcile restored export queue: %w", err)
	}
	for _, row := range rows {
		if err := svc.repos.Attachments.DeleteBlob(ctx, exportArtifactPath(row.GroupID, row.ID)); err != nil {
			log.Warn().Str("event", oplog.EventHostedRestore).Str("error_type", oplog.ErrorType(err)).
				Str("export_id", row.ID.String()).Msg("restore cleanup: failed to delete unfinished export archive")
		}
	}
	failed := len(rows)
	remaining, err := svc.repos.Exports.CountUnfinished(ctx)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("verify restored export queue: %w", err)
	}
	accounting, blocking, err := svc.repos.Restore.HostedAccounting(ctx)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("reconcile restored accounting: %w", err)
	}
	if remaining > 0 {
		blocking = append(blocking, fmt.Sprintf("%d export jobs remain unfinished after queue reconciliation", remaining))
	}
	return accounting, blocking, failed, nil
}

func (svc *RestoreService) activate(run repo.RestoreRunOut) {
	state := &restoreState{
		run:        run,
		files:      make(map[uuid.UUID]bool, len(run.AttachmentChecks)),
		writesOpen: run.ReconciledAt != nil,
	}
	for raw, reason := range run.AttachmentChecks {
		id, err := uuid.Parse(raw)
		if err != nil {
			continue
		}
		state.files[id] = reason == ""
	}
	svc.state.Store(state)
}

// WritesOpen reports whether ordinary collection writes may run. Reads are
// governed separately by the verified-collection checks.
func (svc *RestoreService) WritesOpen() bool {
	state := svc.state.Load()
	return state == nil || state.writesOpen
}

// FilesAllowed reports whether file delivery is verified for this collection.
// A previously unverified collection is rechecked on access, so an operator
// who restores a missing file does not have to restart the instance. The check
// is deliberately narrow: only a collection with a recorded failure pays for it.
func (svc *RestoreService) FilesAllowed(ctx context.Context, collectionID uuid.UUID) (bool, error) {
	state := svc.state.Load()
	if state == nil {
		return true, nil
	}
	if ok, known := state.files[collectionID]; known && ok {
		return true, nil
	}
	if _, known := state.files[collectionID]; !known {
		// A collection created after reconciliation has its own verified
		// files. While recovery is still open, an unknown collection must not
		// deliver files.
		return state.writesOpen, nil
	}
	reason, err := svc.repos.Attachments.VerifyCollectionAttachments(ctx, collectionID)
	if err != nil {
		log.Warn().Str("event", oplog.EventHostedRestore).Str("error_type", oplog.ErrorType(err)).Str("collection_id", collectionID.String()).
			Msg("restored collection files are still unverified")
		return false, nil
	}
	if reason != "" {
		log.Warn().Str("event", oplog.EventHostedRestore).Str("collection_id", collectionID.String()).
			Msg("restored collection files are still unverified")
		return false, nil
	}
	svc.recordFileVerified(ctx, collectionID)
	return true, nil
}

// recordFileVerified clears a stored file failure after a successful recheck.
// It publishes a new immutable state rather than mutating the maps other
// requests are reading.
func (svc *RestoreService) recordFileVerified(ctx context.Context, collectionID uuid.UUID) {
	current := svc.state.Load()
	if current == nil {
		return
	}
	files := maps.Clone(current.files)
	if files == nil {
		files = map[uuid.UUID]bool{}
	}
	files[collectionID] = true
	checks := maps.Clone(current.run.AttachmentChecks)
	if checks == nil {
		checks = map[string]string{}
	}
	checks[collectionID.String()] = ""
	run := current.run
	run.AttachmentChecks = checks
	svc.state.Store(&restoreState{run: run, files: files, writesOpen: current.writesOpen})
	if err := svc.repos.Restore.SetAttachmentChecks(ctx, current.run.ID, checks); err != nil {
		log.Warn().Str("event", oplog.EventHostedRestore).Str("error_type", oplog.ErrorType(err)).Str("collection_id", collectionID.String()).
			Msg("could not store verified file state")
	}
}

// Status returns the current restore marker and phase. It is safe before any
// restore ran.
func (svc *RestoreService) Status(ctx context.Context) (repo.RestoreRunOut, bool, error) {
	latest, err := svc.repos.Restore.Latest(ctx)
	if err != nil {
		return repo.RestoreRunOut{}, false, err
	}
	if latest == nil {
		return repo.RestoreRunOut{}, false, nil
	}
	return *latest, true, nil
}

// Reconcile confirms the shared reconciliation and opens writes. It re-reads
// the restored accounting and queue first so a discrepancy found now still
// blocks the result. Calling it again after success is an exact retry.
func (svc *RestoreService) Reconcile(ctx context.Context, backupID string) (repo.RestoreRunOut, error) {
	run, found, err := svc.recheck(ctx, backupID)
	if !found {
		return repo.RestoreRunOut{}, ErrRestoreMissing
	}
	return run, err
}

func (svc *RestoreService) recheck(ctx context.Context, backupID string) (repo.RestoreRunOut, bool, error) {
	latest, err := svc.repos.Restore.Latest(ctx)
	if err != nil {
		return repo.RestoreRunOut{}, false, err
	}
	if latest == nil {
		return repo.RestoreRunOut{}, false, nil
	}
	if backupID != "" && latest.BackupID != backupID {
		return repo.RestoreRunOut{}, true, ErrRestoreMismatch
	}
	if latest.ReconciledAt != nil {
		svc.activate(*latest)
		return *latest, true, nil
	}
	if latest.PreparedAt == nil {
		return repo.RestoreRunOut{}, true, repo.ErrRestoreNotPrepared
	}

	// Attachments may have been repaired since preparation. Recheck only the
	// failed collections so a fixed file opens; it never blocks writes.
	checks := make(map[string]string, len(latest.AttachmentChecks))
	for raw, reason := range latest.AttachmentChecks {
		checks[raw] = reason
	}
	for raw, reason := range latest.AttachmentChecks {
		if reason == "" {
			continue
		}
		id, parseErr := uuid.Parse(raw)
		if parseErr != nil {
			continue
		}
		if verified, verifyErr := svc.repos.Attachments.VerifyCollectionAttachments(ctx, id); verifyErr == nil && verified == "" {
			checks[raw] = ""
		}
	}

	accounting, blocking, failed, err := svc.sharedReconciliation(ctx)
	if err != nil {
		return repo.RestoreRunOut{}, true, err
	}
	if err := svc.repos.Restore.SetPrepared(ctx, latest.ID, checks, accounting, blocking, latest.QueueFailed+failed, time.Now().UTC()); err != nil {
		return repo.RestoreRunOut{}, true, err
	}
	if len(blocking) > 0 {
		latest.AttachmentChecks = checks
		latest.Accounting = accounting
		latest.BlockingReasons = blocking
		svc.activate(*latest)
		return *latest, true, ErrRestoreBlocked
	}

	reconciledAt := time.Now().UTC()
	if err := svc.repos.Restore.SetReconciled(ctx, latest.ID, reconciledAt); err != nil {
		return repo.RestoreRunOut{}, true, err
	}
	latest.AttachmentChecks = checks
	latest.Accounting = accounting
	latest.BlockingReasons = nil
	latest.ReconciledAt = &reconciledAt
	svc.activate(*latest)
	log.Info().Str("event", oplog.EventHostedRestore).Str("backup_id", latest.BackupID).Msg("instance restore reconciled; writes are open")
	return *latest, true, nil
}
