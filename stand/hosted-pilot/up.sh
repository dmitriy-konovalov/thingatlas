#!/usr/bin/env bash
# Start the whole hosted-pilot stack behind HTTPS.
set -euo pipefail

source "$(dirname "$0")/env.sh"
source "$STAND_DIR/app.sh"

mkdir -p "$STAND_DIR/.runtime"
"$STAND_DIR/certs.sh"

next_writer_generation
compose up -d --wait --wait-timeout 240
wait_for_https

cat <<EOF
Hosted-pilot stand is up.

  Application (HTTPS):  $E2E_BASE_URL
  Mailpit UI:           $HOSTED_PILOT_MAILPIT_URL
  PostgreSQL:           localhost:15433 (thingatlas/thingatlas)

Deliver a commercial snapshot to:
  PUT $E2E_BASE_URL/api/service/v1/commercial-snapshots
  Authorization: Bearer $HBOX_CLOUD_COMMERCIAL_TOKEN
EOF
