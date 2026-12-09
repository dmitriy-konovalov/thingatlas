#!/usr/bin/env bash
# Stop the restore rehearsal and remove its target volumes.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=env.sh
source "$SCRIPT_DIR/env.sh"

BASE_COMPOSE="$SCRIPT_DIR/../hosted-identity/docker-compose.yml"
RESTORE_COMPOSE="$SCRIPT_DIR/docker-compose.restore.yml"

docker compose -f "$BASE_COMPOSE" -f "$RESTORE_COMPOSE" down --remove-orphans --volumes >/dev/null 2>&1 || true
docker volume rm "$RESTORE_POSTGRES_VOLUME" "$RESTORE_FILES_VOLUME" >/dev/null 2>&1 || true

if [[ " $* " == *" --volumes "* || " $* " == *" -v "* || $# -eq 0 ]]; then
  "$SCRIPT_DIR/../hosted-identity/down.sh" --volumes >/dev/null 2>&1 || true
fi
