package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

type offlineEpochRotateResponse struct {
	InstanceEpoch string `json:"instanceEpoch"`
	RotatedAt     string `json:"rotatedAt"`
}

// runOfflineEpochCLI handles `homebox offline-epoch rotate`. It is the
// self-host operator procedure for opening a fresh replay epoch after a data
// rollback: it updates the working database epoch and rewrites the configured
// marker file with replay=open. The server must be quiesced by the operator.
func runOfflineEpochCLI(args []string) (handled bool, exitCode int) {
	if len(args) < 2 || args[1] != "offline-epoch" {
		return false, 0
	}
	fs := flag.NewFlagSet("offline-epoch", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: homebox offline-epoch rotate")
		fmt.Fprintln(os.Stderr)
		fmt.Fprintln(os.Stderr, "Generates a fresh self-host offline replay epoch, updates the working")
		fmt.Fprintln(os.Stderr, "database and writes HBOX_OFFLINE_EPOCH_FILE with replay=open.")
	}
	if err := fs.Parse(args[2:]); err != nil {
		return true, 2
	}
	if fs.NArg() != 1 || fs.Arg(0) != "rotate" {
		fs.Usage()
		return true, 2
	}

	cfg, err := config.New(build(), "Homebox inventory management system")
	if err != nil {
		fmt.Fprintln(os.Stderr, "failed to load configuration")
		return true, 1
	}
	if cfg.Cloud.Enabled {
		fmt.Fprintln(os.Stderr, "hosted deployments rotate the epoch with POST /api/service/v1/offline/epoch/rotate")
		return true, 1
	}
	markerPath := config.ResolveOfflineEpochFile(cfg.OfflineEpochFile)
	if markerPath == "" {
		fmt.Fprintln(os.Stderr, "HBOX_OFFLINE_EPOCH_FILE is required")
		return true, 1
	}

	response, err := rotateSelfHostOfflineEpoch(context.Background(), cfg, markerPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "failed to rotate offline epoch")
		return true, 1
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		fmt.Fprintln(os.Stderr, "failed to encode offline epoch result")
		return true, 1
	}
	fmt.Println(string(encoded))
	return true, 0
}

func rotateSelfHostOfflineEpoch(
	ctx context.Context,
	cfg *config.Config,
	markerPath string,
) (offlineEpochRotateResponse, error) {
	c, _, err := openConfiguredDatabase(cfg)
	if err != nil {
		return offlineEpochRotateResponse{}, err
	}
	defer func() { _ = c.Close() }()

	repos := repo.New(c, eventbus.New(), cfg.Storage, cfg.Database.PubSubConnString, cfg.Thumbnail, nil)
	rotated, err := repos.Offline.RotateEpoch(ctx)
	if err != nil {
		return offlineEpochRotateResponse{}, err
	}
	if err := writeOfflineEpochMarker(markerPath, rotated.InstanceEpoch); err != nil {
		return offlineEpochRotateResponse{}, err
	}
	return offlineEpochRotateResponse{
		InstanceEpoch: rotated.InstanceEpoch,
		RotatedAt:     rotated.RotatedAt.UTC().Format(time.RFC3339),
	}, nil
}

func writeOfflineEpochMarker(path string, epoch string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".offline-epoch-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	if _, err := tmp.WriteString("epoch=" + epoch + "\nreplay=open\n"); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
