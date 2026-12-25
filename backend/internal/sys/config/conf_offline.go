package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// OfflineEpochMarker is the operator-managed self-host replay epoch file. It
// lives outside the database backup scope and records both the epoch and
// whether offline writes are open.
type OfflineEpochMarker struct {
	Epoch string
	Open  bool
}

// ResolveOfflineEpochFile returns the configured marker path or, for local
// harnesses that construct services without config.New, the standard
// HBOX_OFFLINE_EPOCH_FILE environment value.
func ResolveOfflineEpochFile(configured string) string {
	if trimmed := strings.TrimSpace(configured); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(os.Getenv("HBOX_OFFLINE_EPOCH_FILE"))
}

// ReadOfflineEpochMarker parses the marker file. Any missing or malformed
// marker is an error, which callers treat as write-closed.
func ReadOfflineEpochMarker(path string) (OfflineEpochMarker, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return OfflineEpochMarker{}, err
	}
	var marker OfflineEpochMarker
	var replaySeen bool
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return OfflineEpochMarker{}, errors.New("malformed offline epoch marker line")
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch key {
		case "epoch":
			if marker.Epoch != "" || value == "" {
				return OfflineEpochMarker{}, errors.New("invalid offline epoch marker epoch")
			}
			marker.Epoch = value
		case "replay":
			if replaySeen {
				return OfflineEpochMarker{}, errors.New("duplicate offline epoch marker replay field")
			}
			replaySeen = true
			switch value {
			case "open":
				marker.Open = true
			case "closed":
				marker.Open = false
			default:
				return OfflineEpochMarker{}, fmt.Errorf("unknown offline replay marker value %q", value)
			}
		default:
			return OfflineEpochMarker{}, fmt.Errorf("unknown offline epoch marker field %q", key)
		}
	}
	if marker.Epoch == "" || !replaySeen {
		return OfflineEpochMarker{}, errors.New("offline epoch marker is incomplete")
	}
	return marker, nil
}
