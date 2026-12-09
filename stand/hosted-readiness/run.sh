#!/usr/bin/env bash
# One readiness run on the pilot configuration profile.
#
# It starts the hosted identity stand (real Keycloak, PostgreSQL, independent
# journal, private storage and the HTTPS boundary), runs the existing identity
# scenario and the pilot core checks, drives the pilot load profile, and
# verifies the Corresponding Source offer of the running build. An optional
# restore rehearsal covers the recovery criterion.
#
#   stand/hosted-readiness/run.sh
#   READINESS_PROFILE=full READINESS_RESTORE=1 stand/hosted-readiness/run.sh
#   READINESS_KEEP=1 stand/hosted-readiness/run.sh
#
# Results are written under .runtime/readiness.md and .runtime/readiness.json.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
IDENTITY_DIR="$SCRIPT_DIR/../hosted-identity"
RESTORE_DIR="$SCRIPT_DIR/../hosted-restore"
RUNTIME="$SCRIPT_DIR/.runtime"
STEPS="$RUNTIME/steps"
REPORT_MD="$RUNTIME/readiness.md"

PROFILE="${READINESS_PROFILE:-smoke}"
WITH_IDENTITY="${READINESS_IDENTITY:-1}"
WITH_RESTORE="${READINESS_RESTORE:-0}"
WITH_SELF_HOST="${READINESS_SELF_HOST:-0}"
KEEP="${READINESS_KEEP:-0}"
SOURCE_ARCHIVE="${READINESS_SOURCE_ARCHIVE:-}"
FAILED=0

compose() {
  docker compose -f "$IDENTITY_DIR/docker-compose.yml" "$@"
}

cleanup() {
  local status=$?
  if [[ $status -ne 0 ]]; then
    mkdir -p "$RUNTIME/artifacts"
    compose ps >"$RUNTIME/artifacts/compose-ps.log" 2>&1 || true
    compose logs --no-color --tail 4000 >"$RUNTIME/artifacts/compose.log" 2>&1 || true
    echo "Readiness run failed; diagnostics are under $RUNTIME/artifacts" >&2
  fi
  if [[ "$KEEP" != "1" ]]; then
    "$IDENTITY_DIR/down.sh" --volumes >/dev/null 2>&1 || true
  fi
  exit "$status"
}
trap cleanup EXIT

rm -rf "$RUNTIME"
mkdir -p "$STEPS"

record() {
  local name="$1" status="$2" detail="${3:-}"
  node - "$STEPS/$name.json" "$name" "$status" "$detail" <<'EOF'
const fs = require("fs");
const [file, name, status, detail] = process.argv.slice(2);
fs.writeFileSync(file, JSON.stringify({ name, status, detail }, null, 2));
EOF
}

step() {
  local name="$1"
  shift
  echo
  echo "==> $name"
  if "$@"; then
    record "$name" "passed" "finished $(date -u +%H:%M:%SZ)"
    echo "==> $name: passed"
    return 0
  else
    local status=$?
    record "$name" "failed" "exit $status at $(date -u +%H:%M:%SZ)"
    echo "==> $name: FAILED" >&2
    FAILED=1
    return 0
  fi
}

playwright() {
  local config="$1" spec="$2"
  shift 2
  (
    cd "$REPO_ROOT/frontend"
    PLAYWRIGHT_ARTIFACTS="$RUNTIME/artifacts/playwright" \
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
      THINGATLAS_CLOUD_SERVICE_TOKEN="$THINGATLAS_CLOUD_SERVICE_TOKEN" \
      THINGATLAS_COMMIT="$THINGATLAS_COMMIT" \
      pnpm exec playwright test --config "$config" "$spec" --project=chromium --reporter=line "$@"
  )
}

identity_scenario() {
  playwright test/playwright.hosted-identity.config.ts test/e2e/hosted-identity.browser.spec.ts
}

core_scenario() {
  playwright test/playwright.hosted-readiness.config.ts test/e2e/pilot-readiness.browser.spec.ts
}

load_profile() {
  (
    cd "$SCRIPT_DIR/loadgen"
    local -a extra=()
    if [[ -n "${READINESS_LOAD_ARGS:-}" ]]; then
      # The value is a list of extra flags supplied for a local run.
      read -r -a extra <<<"$READINESS_LOAD_ARGS"
    fi
    go run . -profile "$PROFILE" \
      -base "$E2E_BASE_URL" \
      -keycloak "$THINGATLAS_KEYCLOAK_URL" \
      -realm "$THINGATLAS_IDENTITY_REALM" \
      -issuer "$THINGATLAS_ISSUER" \
      -instance "$THINGATLAS_CLOUD_INSTANCE_ID" \
      -commercial-token "$THINGATLAS_CLOUD_COMMERCIAL_TOKEN" \
      -service-token "$THINGATLAS_CLOUD_SERVICE_TOKEN" \
      -admin-password "$THINGATLAS_KEYCLOAK_ADMIN_PASSWORD" \
      -report "$RUNTIME/load.json" \
      ${extra[@]+"${extra[@]}"}
  )
}

queue_checks() {
  (
    cd "$REPO_ROOT/backend"
    go test ./app/api/handlers/v1 -run TestHandleExportsCreateReturnsQueueOutcomes -count=1
    go test ./internal/core/services -run 'TestExportQueue|TestExportWorker|TestExportRecovery' -count=1
  )
}

source_offer() {
  local status
  status="$(curl -fsSk "$E2E_BASE_URL/api/v1/status")"
  if ! node - "$status" "$THINGATLAS_COMMIT" <<'EOF'
const [raw, commit] = process.argv.slice(2);
const status = JSON.parse(raw);
const offer = status.correspondingSource ?? status.corresponding_source;
const url = typeof offer === "string" ? offer : offer?.url;
if (!url || !url.includes(commit) || (offer.commit && offer.commit !== commit)) {
  console.error("status does not offer the exact build commit", { offer, commit });
  process.exit(1);
}
console.log(`Corresponding Source offer: ${url}`);
EOF
  then
    return 1
  fi
  if [[ -n "$SOURCE_ARCHIVE" ]]; then
    "$REPO_ROOT/.github/scripts/corresponding-source.sh" --verify "$SOURCE_ARCHIVE" --status "$E2E_BASE_URL/api/v1/status"
  else
    echo "Set READINESS_SOURCE_ARCHIVE to verify the release archive itself; the live offer is checked above."
  fi
}

self_host_regression() {
  if ! command -v task >/dev/null 2>&1; then
    echo "Task is required for the self-host regression; see https://taskfile.dev" >&2
    return 1
  fi
  # The autonomous self-host path keeps its own backend and browser suites.
  (
    cd "$REPO_ROOT"
    task go:test
    task test:e2e
  )
}

restore_rehearsal() {
  "$RESTORE_DIR/run.sh"
}

if [[ ! -d "$REPO_ROOT/frontend/node_modules/@playwright/test" ]]; then
  echo "frontend dependencies are missing; run 'cd frontend && pnpm install --frozen-lockfile'" >&2
  exit 1
fi

echo "==> reset and start the pilot profile (HTTPS, PostgreSQL, journal, Keycloak)"
# down.sh --volumes removes the generated credentials, so the environment must
# be sourced again before up.sh or the scenario would use the old ones.
"$IDENTITY_DIR/down.sh" --volumes >/dev/null 2>&1 || true
export STAND_DIR="$IDENTITY_DIR"
# shellcheck source=/dev/null
source "$IDENTITY_DIR/env.sh"
# The readiness scenario uses the lifecycle credential for closure and final
# deletion. It is the fixed stand value from the Compose file, not a secret.
export THINGATLAS_CLOUD_SERVICE_TOKEN="stand-service-token-0123456789abcdef0123456789abcdef"
export THINGATLAS_COMMIT
# Claim a generation strictly greater than the last one this stand issued. The
# journal remembers its generation, so a reset that leaves the volume behind
# (or a previous stack still shutting down) must not fence the new core.
generation_file="$SCRIPT_DIR/.data/revocation-generation"
previous=0
[[ -f "$generation_file" ]] && previous="$(<"$generation_file")"
[[ "$previous" =~ ^[0-9]+$ ]] || previous=0
export THINGATLAS_REVOCATION_GENERATION=$((previous + 1))
mkdir -p "$(dirname "$generation_file")"
printf '%s\n' "$THINGATLAS_REVOCATION_GENERATION" >"$generation_file"
"$IDENTITY_DIR/up.sh"

if [[ "$WITH_IDENTITY" == "1" ]]; then
  step identity identity_scenario
fi
step core core_scenario
step load load_profile
step queue queue_checks
step source source_offer
if [[ "$WITH_RESTORE" == "1" ]]; then
  step restore restore_rehearsal
fi
if [[ "$WITH_SELF_HOST" == "1" ]]; then
  step self-host self_host_regression
fi

node "$SCRIPT_DIR/report.mjs" "$RUNTIME" "$PROFILE" || FAILED=1
echo
cat "$REPORT_MD"
if [[ "$FAILED" == "1" ]]; then
  exit 1
fi
