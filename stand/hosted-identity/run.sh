#!/usr/bin/env bash
# Single entry point for the hosted identity stand: local developers and CI run
# exactly this script. It starts isolated containers, runs the Chromium
# scenario, collects token-free diagnostics on failure and removes all data.
set -euo pipefail

STAND_DIR="$(cd "$(dirname "$0")" && pwd)"

# Reset first: down.sh removes generated credentials, so env.sh must run after
# it or the containers and the scenario would use different values.
"$STAND_DIR/down.sh" --volumes >/dev/null 2>&1 || true
source "$STAND_DIR/env.sh"

compose() {
  docker compose -f "$STAND_DIR/docker-compose.yml" "$@"
}

collect_artifacts() {
  mkdir -p "$PLAYWRIGHT_ARTIFACTS"
  {
    echo "# compose ps"
    compose ps || true
    echo
    echo "# compose logs (redacted)"
    compose logs --no-color --tail 4000 2>&1 || true
  } >"$PLAYWRIGHT_ARTIFACTS/compose.log"
  {
    echo "# gateway state"
    stand_curl -fsS "$THINGATLAS_GATEWAY_URL/test/state" || true
    echo
    echo "# test client state"
    stand_curl -fsSk "$THINGATLAS_TEST_CLIENT_URL/test/state" || true
    echo
  } >"$PLAYWRIGHT_ARTIFACTS/session-state.json"
  # Remove bearer values, JWTs, authorization codes and passwords from the
  # collected logs. Nothing here needs a credential to diagnose a failure.
  for file in "$PLAYWRIGHT_ARTIFACTS"/*; do
    [[ -f "$file" ]] || continue
    case "$file" in
      *.log|*.json)
        tmp="$file.redacted"
        sed -E \
          -e 's/eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+/[jwt-redacted]/g' \
          -e 's/(access_token|refresh_token|id_token|logout_token|code|client_secret|password)=[^&"[:space:]]+/\1=[redacted]/g' \
          -e 's/(Bearer )[A-Za-z0-9._~+\/=-]+/\1[redacted]/g' \
          "$file" >"$tmp" && mv "$tmp" "$file" || rm -f "$tmp"
        ;;
    esac
  done
}

cleanup() {
  local status=$?
  if [[ $status -ne 0 ]]; then
    collect_artifacts || true
  fi
  "$STAND_DIR/down.sh" --volumes >/dev/null 2>&1 || true
  exit $status
}
trap cleanup EXIT

if [[ ! -d "$REPO_ROOT/frontend/node_modules/@playwright/test" ]]; then
  echo "frontend dependencies are missing; run 'cd frontend && pnpm install --frozen-lockfile'" >&2
  exit 1
fi

rm -rf "$PLAYWRIGHT_ARTIFACTS"
mkdir -p "$PLAYWRIGHT_ARTIFACTS"

"$STAND_DIR/up.sh"

cd "$REPO_ROOT/frontend"
NODE_OPTIONS="${NODE_OPTIONS:+$NODE_OPTIONS }--import=./test/support/hosted-stand-dns.mjs" \
  PLAYWRIGHT_ARTIFACTS="$PLAYWRIGHT_ARTIFACTS" \
  THINGATLAS_IDENTITY_PORT="$THINGATLAS_IDENTITY_PORT" \
  E2E_BASE_URL="$E2E_BASE_URL" \
  THINGATLAS_TEST_CLIENT_URL="$THINGATLAS_TEST_CLIENT_URL" \
  THINGATLAS_KEYCLOAK_URL="$THINGATLAS_KEYCLOAK_URL" \
  THINGATLAS_ISSUER="$THINGATLAS_ISSUER" \
  THINGATLAS_GATEWAY_URL="$THINGATLAS_GATEWAY_URL" \
  THINGATLAS_IDENTITY_REALM="$THINGATLAS_IDENTITY_REALM" \
  THINGATLAS_IDENTITY_USER="$THINGATLAS_IDENTITY_USER" \
  THINGATLAS_IDENTITY_PASSWORD="$THINGATLAS_TEST_USER_PASSWORD" \
  THINGATLAS_INVITEE_USER="$THINGATLAS_INVITEE_USER" \
  THINGATLAS_KEYCLOAK_ADMIN_PASSWORD="$THINGATLAS_KEYCLOAK_ADMIN_PASSWORD" \
  THINGATLAS_SESSION_LEASE="$THINGATLAS_SESSION_LEASE" \
  THINGATLAS_CLOUD_INSTANCE_ID="$THINGATLAS_CLOUD_INSTANCE_ID" \
  THINGATLAS_CLOUD_COMMERCIAL_TOKEN="$THINGATLAS_CLOUD_COMMERCIAL_TOKEN" \
  pnpm exec playwright test \
    --config test/playwright.hosted-identity.config.ts \
    test/e2e/hosted-identity.browser.spec.ts \
    --project=chromium --reporter=line

echo "Hosted identity stand scenario passed."
