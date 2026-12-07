#!/usr/bin/env bash
# Stop the stand. Pass --volumes to delete the PostgreSQL, revocation-journal,
# application and Caddy data. Without --volumes the journal survives, so keep
# its generation counter and raise it on the next start.
set -euo pipefail

source "$(dirname "$0")/env.sh"
source "$STAND_DIR/app.sh"

compose down "$@"
if [[ " $* " == *" --volumes "* || " $* " == *" -v "* ]]; then
  rm -rf "$STAND_DIR/.runtime"
else
  # The stored collection ID is per run; the writer generation must outlive it.
  rm -f "$STAND_DIR/.runtime/collection-id"
fi
