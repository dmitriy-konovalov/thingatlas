package services

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

// ErrOfflineEpochUnavailable reports a hosted deployment without an attached
// independent replay journal.
var ErrOfflineEpochUnavailable = errors.New("offline replay epoch is unavailable")

// ErrOfflineWritePaused reports that restore reconciliation closed writes.
var ErrOfflineWritePaused = errors.New("collection writes are closed until restore reconciliation")

// ErrOfflineEpochClosed reports that the command epoch is not the open server generation.
var ErrOfflineEpochClosed = errors.New("offline replay epoch is closed")

func (svc *GroupService) offlineEpochMarkerPath() string {
	return config.ResolveOfflineEpochFile(svc.offlineEpochFile)
}

// OfflineWriteEpoch reports the current replay epoch when this deployment,
// collection restore state and (for self-host) marker file currently permit
// offline writes. A false result is not an error: the snapshot stays readable
// and omits its write basis.
func (svc *GroupService) OfflineWriteEpoch(auth Context, hosted bool) (string, bool, error) {
	if svc.restore != nil && !svc.restore.WritesOpen() {
		return "", false, nil
	}
	state, err := svc.repos.Offline.Current(auth.Context)
	if err != nil {
		return "", false, err
	}
	if state == nil || strings.TrimSpace(state.InstanceEpoch) == "" || !state.ReplayOpen {
		return "", false, nil
	}
	if hosted {
		// Production hosted startup always attaches the independent journal
		// (Cloud.Validate requires its URL and setupMembershipRevocations fails
		// startup on error). The working-database epoch is kept in sync with
		// that journal; reduced in-process harnesses without a journal may use
		// it directly only when production enforcement was not requested.
		if svc.revocations == nil || svc.revocations.journal == nil {
			if svc.offlineRequireJournal {
				return "", false, nil
			}
			return state.InstanceEpoch, true, nil
		}
		journalEpoch, err := svc.revocations.journal.Epoch(auth.Context)
		if err != nil {
			return "", false, err
		}
		if journalEpoch == "" || journalEpoch != state.InstanceEpoch {
			return "", false, nil
		}
		return state.InstanceEpoch, true, nil
	}

	markerPath := svc.offlineEpochMarkerPath()
	if markerPath == "" {
		return "", false, nil
	}
	marker, err := config.ReadOfflineEpochMarker(markerPath)
	if err != nil {
		return "", false, nil
	}
	if !marker.Open || marker.Epoch != state.InstanceEpoch {
		return "", false, nil
	}
	return state.InstanceEpoch, true, nil
}

// OfflineSnapshot builds the collection snapshot for the acting user. When
// offline writes are permitted it includes the write basis and membership
// incarnation; otherwise the same data is returned as a read-only snapshot
// without a write section.
func (svc *GroupService) OfflineSnapshot(auth Context, hosted bool) (repo.OfflineCollectionSnapshot, error) {
	epoch, writeAllowed, err := svc.OfflineWriteEpoch(auth, hosted)
	if err != nil {
		return repo.OfflineCollectionSnapshot{}, err
	}
	if writeAllowed {
		return svc.repos.Entities.OfflineSnapshotWithWrite(auth.Context, auth.GID, auth.UID, epoch)
	}
	return svc.repos.Entities.OfflineSnapshot(auth.Context, auth.GID)
}

// OfflineCommand applies one durable offline domain command when the current
// restore gate, replay epoch, membership and collection access permit it.
func (svc *GroupService) OfflineCommand(
	auth Context,
	hosted bool,
	envelope repo.OfflineCommandEnvelope,
) (repo.OfflineCommandResponse, error) {
	if svc.restore != nil && !svc.restore.WritesOpen() {
		return repo.OfflineCommandResponse{}, ErrOfflineWritePaused
	}
	epoch, writable, err := svc.currentOfflineCommandEpoch(auth, hosted)
	if err != nil {
		return repo.OfflineCommandResponse{}, err
	}
	if !writable || envelope.InstanceEpoch != epoch {
		return repo.OfflineCommandResponse{}, ErrOfflineEpochClosed
	}
	return svc.repos.Entities.ExecuteOfflineCommand(
		auth.Context,
		auth.GID,
		auth.UID,
		envelope,
		epoch,
		repo.OfflineCommandOptions{
			AutoIncrementAssetID: svc.autoIncrementAssetID,
			ReplayWindow:         svc.offlineReplayWindow,
		},
	)
}

func (svc *GroupService) currentOfflineCommandEpoch(auth Context, hosted bool) (string, bool, error) {
	state, err := svc.repos.Offline.Current(auth.Context)
	if err != nil {
		return "", false, err
	}
	if state == nil || strings.TrimSpace(state.InstanceEpoch) == "" || !state.ReplayOpen {
		return "", false, nil
	}
	if hosted {
		if svc.revocations == nil || svc.revocations.journal == nil {
			if svc.offlineRequireJournal {
				return "", false, nil
			}
			return state.InstanceEpoch, true, nil
		}
		journalEpoch, err := svc.revocations.journal.Epoch(auth.Context)
		if err != nil {
			return "", false, err
		}
		if journalEpoch == "" || journalEpoch != state.InstanceEpoch {
			return "", false, nil
		}
		return state.InstanceEpoch, true, nil
	}
	markerPath := svc.offlineEpochMarkerPath()
	if markerPath == "" {
		return "", false, nil
	}
	marker, err := config.ReadOfflineEpochMarker(markerPath)
	if err != nil || !marker.Open || marker.Epoch != state.InstanceEpoch {
		return "", false, nil
	}
	return state.InstanceEpoch, true, nil
}

// RotateOfflineReplayEpoch durably records a fresh hosted replay epoch in the
// independent journal and synchronizes the working-database mirror. Repeating
// the same operation ID returns the original epoch.
func (svc *GroupService) RotateOfflineReplayEpoch(ctx context.Context, operationID uuid.UUID) (string, time.Time, error) {
	if svc.revocations == nil || svc.revocations.journal == nil {
		return "", time.Time{}, ErrOfflineEpochUnavailable
	}
	epoch, rotatedAt, err := svc.revocations.journal.RotateEpoch(ctx, operationID)
	if err != nil {
		return "", time.Time{}, err
	}
	if err := svc.repos.Offline.SyncEpochWithOperationID(ctx, epoch, operationID); err != nil {
		return "", time.Time{}, err
	}
	return epoch, rotatedAt, nil
}
