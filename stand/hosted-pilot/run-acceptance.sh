#!/usr/bin/env bash
# Run the acceptance scenario, restart the application, then verify that the
# confirmed state survived. Requires up.sh to have been run.
set -euo pipefail

source "$(dirname "$0")/env.sh"
source "$STAND_DIR/app.sh"

STATE_FILE="$STAND_DIR/.runtime/collection-id"
mkdir -p "$STAND_DIR/.runtime"

playwright() {
  (
    cd "$REPO_ROOT/frontend"
    HOSTED_PILOT_STATE_FILE="$STATE_FILE" \
      pnpm exec playwright test --config test/playwright.hosted-pilot.config.ts \
      test/e2e/hosted-pilot.browser.spec.ts \
      --project=chromium --reporter=line --grep "$1"
  )
}

wait_for_https

echo "== Phase 1: first provisioning, owner confirmation, activity and replay =="
playwright "@before-restart"

echo "== Restarting the application with the next journal generation =="
# A plain restart would keep the fenced generation and fail at startup, so
# recreate the container with a strictly greater writer generation.
next_writer_generation
compose up -d --wait --wait-timeout 240 app
wait_for_https

echo "== Phase 2: confirmed state after restart =="
playwright "@after-restart"

echo "Acceptance scenario passed."
