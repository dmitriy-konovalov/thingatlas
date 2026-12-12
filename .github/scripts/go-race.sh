#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "$0")/../.." && pwd)"
task_bin="$(command -v task)"
go_cache="$(go env GOCACHE)"
go_modules="$(go env GOMODCACHE)"
mkdir -p "$go_cache" "$go_modules"

# Use the image's C compiler without writing root-owned files to the runner.
exec docker run --rm \
  --user "$(id -u):$(id -g)" \
  --network "${GO_RACE_NETWORK:?set to the PostgreSQL service network}" \
  --mount "type=bind,src=$repo_root,dst=/workspace" \
  --mount "type=bind,src=$task_bin,dst=/usr/local/bin/task,readonly" \
  --mount "type=bind,src=$go_cache,dst=/go-cache" \
  --mount "type=bind,src=$go_modules,dst=/go/pkg/mod" \
  --env HOME=/tmp \
  --env GOCACHE=/go-cache \
  --env CGO_ENABLED=1 \
  --env TEST_POSTGRES_URL \
  --workdir /workspace/backend \
  golang:1.27-bookworm "$@"
