# Self-hosted runner

Repository checks run on the self-hosted runners registered with the labels
`self-hosted`, `Linux`, `X64` (`Fibonacci`, `great-gray`, `mbp`, `runner01`).
Each runner executes one job at a time, but several runners can execute jobs of
the same or different workflow runs concurrently. They share the Docker host:
published container ports, Compose project names and Docker volumes are visible
to every runner, while each runner has its own checkout workspace (for example
`/home/dos095-russ/_work/...` and
`/home/dos095-russ/actions-runner/_work/...`). Jobs must not assume that a
fixed host port, Compose project or volume name is exclusive to them.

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

The frontend integration jobs use service containers for PostgreSQL, so every
runner needs Docker and the runner user must be able to use it. The Docker
daemon is shared by the runners, so host port publications, Compose project
names and named volumes collide across parallel jobs regardless of which
runner started them.

## CI PostgreSQL ports

The `integration-tests-pgsql` matrix in `partial-frontend.yaml` does not bind
PostgreSQL to `5432` or to any fixed host port. Each job publishes the service
container port as `5432/tcp`, so Docker assigns a free host port on the shared
Docker host and the step reads it from
`${{ job.services.postgres.ports['5432'] }}`. This avoids both a system
PostgreSQL on `5432` (`address already in use`) and collisions between
concurrent PR runs, without serializing the matrix or cancelling other PRs.
The selected port is passed to `task test:ci:postgresql` through
`HBOX_DATABASE_PORT`; when it is unset, `test:ci:postgresql` defaults to `5432`
for local and GitLab CI PostgreSQL containers.

The stand allocator stays clear of `5432`, `25432-25434` and the other ports
used by local tools and jobs: `1125`, `7711`, `7745`, `8125`, `8543`, `9443`,
`11025`, `15433`, `15434`, `18081`, `55432` and `55433`.

The workflow-level concurrency group in `pull-requests.yaml` is keyed by ref
with `cancel-in-progress: true`, so superseded runs of the same PR are still
cancelled while different PRs can run in parallel.

## Hosted stand isolation

`hosted-identity-stand.yaml`, `hosted-restore-stand.yaml` and
`hosted-readiness.yaml` give every workflow run and attempt a unique Compose
project name (`thingatlas-identity-<run_id>-<attempt>`,
`thingatlas-restore-<run_id>-<attempt>`, or
`thingatlas-readiness-<run_id>-<attempt>`) through
`THINGATLAS_IDENTITY_PROJECT`. A step runs
`.github/scripts/allocate-stand-ports.sh` to assign four consecutive ports per
run attempt in `20000-29999`, skipping the block containing `25432-25434`
(`25432-25435`):

- the identity stand uses the first two ports for
  `THINGATLAS_IDENTITY_PORT` (HTTPS) and `THINGATLAS_GATEWAY_PORT`;
- the restore rehearsal uses the next two ports and its own project name, so
  it can start its source and target stacks in one job while another identity
  or restore job runs on the same Docker host.

Restore volume names derive from `THINGATLAS_IDENTITY_PROJECT`
(`<project>-restore-postgres`, `<project>-restore-files`), and `down.sh`
removes only the resources of its own project. Local defaults remain project
`thingatlas-hosted-identity`, HTTPS `9443` and gateway `18081`; all three can
be overridden with `THINGATLAS_IDENTITY_PROJECT`,
`THINGATLAS_IDENTITY_PORT` and `THINGATLAS_GATEWAY_PORT`.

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

Shards can run on different runners with different checkout paths, so blob
reports record different absolute test directories. `merge-reports` therefore
uses `frontend/playwright.merge.config.ts` to resolve test paths against the
merge job's checkout instead of failing on the recorded workspace paths.

## Hosted identity stand and instance restore

`hosted-identity-stand.yaml` runs one unsharded job and needs Docker Compose
and Playwright's Chromium (`~/.cache/ms-playwright`). It uses the same
`stand/hosted-identity/run.sh` entry point as a local developer, publishes only
the delivery gateway on loopback and the stand's HTTPS boundary on the run's
allocated ports, and removes its own containers and volumes on exit. On failure
it uploads `stand/hosted-identity/.runtime/artifacts`, which contain redacted
Compose logs and client counters, not tokens. `hosted-restore-stand.yaml` uses
the same entry point pattern through `stand/hosted-restore/run.sh` with a
separate project and port pair.

The stands build the core image from the checked-out commit, so the first run
after a large backend change spends a few minutes in the Docker build. Later
runs reuse the layer cache.

## Multiple runners and cancellation

A full pull-request matrix (backend, five frontend jobs, four E2E shards and
the report merge) occupies several runners for a long time and different PRs
can run concurrently. Superseded runs on the same ref are cancelled by the
`concurrency` group in `pull-requests.yaml`; shared Docker host resources are
isolated per run (dynamic PostgreSQL port, per-run stand project/volumes/ports)
instead of serializing all PRs.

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

