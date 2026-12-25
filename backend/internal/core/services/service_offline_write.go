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
