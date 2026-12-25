package services

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

type offlineEpochMarker struct {
	Epoch string
	Open  bool
}

func readOfflineEpochMarker(path string) (offlineEpochMarker, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return offlineEpochMarker{}, err
	}
	var marker offlineEpochMarker
	var replaySeen bool
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return offlineEpochMarker{}, errors.New("malformed offline epoch marker line")
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch key {
		case "epoch":
			if marker.Epoch != "" || value == "" {
				return offlineEpochMarker{}, errors.New("invalid offline epoch marker epoch")
			}
			marker.Epoch = value
		case "replay":
			if replaySeen {
				return offlineEpochMarker{}, errors.New("duplicate offline epoch marker replay field")
			}
			replaySeen = true
			switch value {
			case "open":
				marker.Open = true
			case "closed":
				marker.Open = false
			default:
				return offlineEpochMarker{}, fmt.Errorf("unknown offline replay marker value %q", value)
			}
		default:
			return offlineEpochMarker{}, fmt.Errorf("unknown offline epoch marker field %q", key)
		}
	}
	if marker.Epoch == "" || !replaySeen {
		return offlineEpochMarker{}, errors.New("offline epoch marker is incomplete")
	}
	return marker, nil
}

func (svc *GroupService) offlineEpochMarkerPath() string {
	if strings.TrimSpace(svc.offlineEpochFile) != "" {
		return strings.TrimSpace(svc.offlineEpochFile)
	}
	return strings.TrimSpace(os.Getenv("HBOX_OFFLINE_EPOCH_FILE"))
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
		if svc.revocations != nil && svc.revocations.journal != nil {
			journalEpoch, err := svc.revocations.journal.Epoch(auth.Context)
			if err != nil {
				return "", false, err
			}
			if journalEpoch == "" || journalEpoch != state.InstanceEpoch {
				return "", false, nil
			}
		}
		return state.InstanceEpoch, true, nil
	}

	markerPath := svc.offlineEpochMarkerPath()
	if markerPath == "" {
		return "", false, nil
	}
	marker, err := readOfflineEpochMarker(markerPath)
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
