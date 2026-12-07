# Self-hosted runner

Repository checks run on the self-hosted runner registered with the labels
`self-hosted`, `Linux`, `X64`. One runner serves every job, so the matrix runs
sequentially.

## Required once per runner

GitHub Actions installs Go, Node, pnpm, Task and the Playwright browsers, but
Playwright's **system** libraries (GTK, GStreamer, Vulkan, and others) need
root. Install them once on the runner machine:

```bash
sudo npx -y playwright@1.63.0 install-deps
```

The version must match `@playwright/test` in `frontend/pnpm-lock.yaml`. After a
Playwright upgrade, run the same command with the new version.

CI sets `PLAYWRIGHT_SKIP_INSTALL_DEPS=1` for the E2E job and does not call
`playwright install-deps` per run: that step requires `sudo`, which
non-interactive jobs cannot supply.

## Docker

The frontend integration jobs use service containers for PostgreSQL, so the
runner needs Docker and the runner user must be able to use it.

## Publishing

Docker publishing stays disabled until the image namespace is moved off the
upstream `sysadminsmedia` repositories and registry credentials are configured.
The `Docker publish*` and `Docker Cleanup` workflows are disabled in the
repository settings.

## E2E frontend

The frontend is built once in the `build-frontend` job and passed to the four
Playwright shards as the `frontend-static` artifact (~5 MB). Each shard
downloads it into `backend/app/api/static/public`, which `//go:embed` bakes
into the server when `go run` compiles. The artifact must be in place before
the server starts.

## Hosted identity stand

`hosted-identity-stand.yaml` runs one unsharded job and needs Docker Compose
and Playwright's Chromium (`~/.cache/ms-playwright`). It uses the same
`stand/hosted-identity/run.sh` entry point as a local developer, publishes only
`127.0.0.1:18081` (the delivery gateway) and `9443` (the stand's HTTPS
boundary), and removes its containers and volumes on exit. On failure it
uploads `stand/hosted-identity/.runtime/artifacts`, which contain redacted
Compose logs and client counters, not tokens.

The stand builds the core image from the checked-out commit, so the first run
after a large backend change spends a few minutes in the Docker build. Later
runs reuse the layer cache.

## Limits of a single runner

A full pull-request matrix (backend, five frontend jobs, four E2E shards and
the report merge) occupies the runner for a long time. Superseded runs on the
same ref are cancelled by the `concurrency` group in `pull-requests.yaml`.

## Caching

- **Go:** `~/go/pkg/mod` and `~/.cache/go-build` persist on the runner.
  `actions/setup-go` caching is disabled (`cache: false`): it re-extracted a
  ~1 GB archive into the already-warm module cache in every job, adding about
  a minute per job and tens of thousands of `File exists` log lines.
- **pnpm:** the store is `~/.pnpm-store`, passed explicitly with
  `--store-dir`. `pnpm/action-setup` deletes `~/setup-pnpm` at the start of
  every job, so a store under it is always empty and every job re-downloads
  all packages.
- **Playwright browsers:** `~/.cache/ms-playwright`; only the version in
  `frontend/pnpm-lock.yaml` is kept.
- **PostgreSQL:** service images (`postgres:15`, `postgres:16`, `postgres:17`)
  stay in the Docker daemon. A fresh runner pulls them on first use, which can
  take several minutes; pre-pull them with `docker pull`.

