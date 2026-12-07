#!/usr/bin/env bash
# Check the Corresponding Source offer against the running hosted stand.
# Requires up.sh to have been run.
set -euo pipefail

source "$(dirname "$0")/env.sh"
source "$STAND_DIR/app.sh"

wait_for_https

cd "$REPO_ROOT/frontend"
pnpm install --frozen-lockfile --store-dir "$HOME/.pnpm-store"
E2E_BASE_URL="$E2E_BASE_URL" pnpm exec playwright test \
  --config test/playwright.hosted.config.ts \
  test/e2e/hosted-offer.browser.spec.ts \
  --project=chromium --reporter=line
