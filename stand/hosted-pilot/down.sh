#!/usr/bin/env bash
# Stop the stand. Pass --volumes to delete the PostgreSQL, application and
# Caddy data.
set -euo pipefail

source "$(dirname "$0")/env.sh"
source "$STAND_DIR/app.sh"

compose down "$@"
rm -rf "$STAND_DIR/.runtime"
