#!/usr/bin/env bash
# Stop the stand. --volumes also removes run-local data, certificates and
# generated credentials. Diagnostic artifacts under .runtime/artifacts survive
# so a failed CI run can upload them.
set -euo pipefail

source "$(dirname "$0")/env.sh"

docker compose -f "$STAND_DIR/docker-compose.yml" down --remove-orphans "$@"

if [[ " $* " == *" --volumes "* || " $* " == *" -v "* ]]; then
  rm -rf "$DATA_DIR" "$RUNTIME_DIR/keycloak-import" "$RUNTIME_DIR/secrets.env"
fi
