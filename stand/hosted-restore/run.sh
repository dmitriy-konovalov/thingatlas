#!/usr/bin/env bash
# Reproducible instance-restore rehearsal on the hosted identity stand.
#
#   1. start the source stack and create two owners' data through the browser;
#   2. stop writers and take one consistent PostgreSQL + private-files copy
#      with its SHA-256;
#   3. make post-backup closures, deletion and a membership revocation;
#   4. restore the copy into a separate database and file volume, with the
#      current journal and a higher writer generation;
#   5. verify restored sessions, deleted/revoked access, per-collection reads
#      and files, and the closed write phase through the real HTTPS boundary.
#
# It prints the timings and fails when the pilot bounds are missed. Test-only
# data; see README.md for what is real and what is simulated.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=env.sh
source "$SCRIPT_DIR/env.sh"

BASE_COMPOSE="$SCRIPT_DIR/../hosted-identity/docker-compose.yml"
RESTORE_COMPOSE="$SCRIPT_DIR/docker-compose.restore.yml"

compose() {
  docker compose -f "$BASE_COMPOSE" "$@"
}
compose_restore() {
  docker compose -f "$BASE_COMPOSE" -f "$RESTORE_COMPOSE" "$@"
}

collect_artifacts() {
  mkdir -p "$RESTORE_RUNTIME_DIR/artifacts"
  compose ps >"$RESTORE_RUNTIME_DIR/artifacts/compose-ps.log" 2>&1 || true
  compose logs --no-color --tail 4000 >"$RESTORE_RUNTIME_DIR/artifacts/compose.log" 2>&1 || true
  for file in "$RESTORE_RUNTIME_DIR"/*.json; do
    [[ -f "$file" ]] || continue
    cp "$file" "$RESTORE_RUNTIME_DIR/artifacts/" || true
  done
}

cleanup() {
  local status=$?
  if [[ $status -ne 0 ]]; then
    echo "Restore rehearsal failed; diagnostics are under $RESTORE_RUNTIME_DIR/artifacts" >&2
    collect_artifacts || true
  fi
  # A successful run leaves the stacks up for inspection when KEEP is set.
  if [[ "${RESTORE_KEEP:-0}" != "1" ]]; then
    "$SCRIPT_DIR/down.sh" >/dev/null 2>&1 || true
  fi
  exit $status
}
trap cleanup EXIT

node_available() {
  command -v node >/dev/null 2>&1
}

run_phase() {
  local name="$1"
  echo "==> phase $name"
  (
    cd "$REPO_ROOT/frontend"
    NODE_OPTIONS="${NODE_OPTIONS:+$NODE_OPTIONS }--import=./test/support/hosted-stand-dns.mjs" \
      RESTORE_PHASE="$name" \
      THINGATLAS_IDENTITY_PASSWORD="$THINGATLAS_TEST_USER_PASSWORD" \
      pnpm exec playwright test \
      --config test/playwright.hosted-restore.config.ts \
      test/e2e/hosted-restore.browser.spec.ts \
      --project=chromium --reporter=line -g "${name}:"
  )
}

write_timing() {
  local key="$1"
  local value="$2"
  node - "$RESTORE_TIMINGS_FILE" "$key" "$value" <<'EOF'
const fs = require("fs");
const [file, key, value] = process.argv.slice(2);
let data = {};
try { data = JSON.parse(fs.readFileSync(file, "utf8")); } catch {}
data[key] = value;
fs.writeFileSync(file, JSON.stringify(data, null, 2));
EOF
}

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1"
  else
    shasum -a 256 "$1"
  fi
}

verify_checksum() {
  local archive="$1" checksum_file="$2"
  local expected actual
  expected="$(cut -d' ' -f1 <"$checksum_file")"
  actual="$(sha256_file "$archive" | cut -d' ' -f1)"
  [[ "$expected" == "$actual" ]]
}

next_generation() {
  local next=$((THINGATLAS_REVOCATION_GENERATION + 1))
  THINGATLAS_REVOCATION_GENERATION=$next
  export THINGATLAS_REVOCATION_GENERATION
  mkdir -p "$(dirname "$GENERATION_FILE")"
  printf '%s\n' "$next" >"$GENERATION_FILE"
}

wait_for_https() {
  for _ in $(seq 1 240); do
    if curl -fsSk "$E2E_BASE_URL/api/v1/status" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  echo "core did not become ready at $E2E_BASE_URL" >&2
  return 1
}

if ! node_available; then
  echo "node is required for the restore rehearsal" >&2
  exit 1
fi
if [[ ! -d "$REPO_ROOT/frontend/node_modules/@playwright/test" ]]; then
  echo "frontend dependencies are missing; run 'cd frontend && pnpm install --frozen-lockfile'" >&2
  exit 1
fi

# Reset the stand and the restore target the same way their own down scripts
# do, then take the exported credentials from the fresh files.
"$SCRIPT_DIR/down.sh" --volumes >/dev/null 2>&1 || true
rm -rf "$RESTORE_RUNTIME_DIR" "$SCRIPT_DIR/../hosted-identity/.data" "$GENERATION_FILE"
source "$SCRIPT_DIR/env.sh"
source "$SCRIPT_DIR/../hosted-identity/env.sh"

echo "==> start source stack"
"$SCRIPT_DIR/../hosted-identity/up.sh"
wait_for_https

echo "==> prepare data through Keycloak and the real HTTPS boundary"
run_phase prepare
STATE_FILE="$RESTORE_STATE_FILE"

echo "==> quiesce writers and take one consistent copy"
compose stop core >/dev/null
COPY_POINT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
export RESTORE_CONSISTENT_POINT="$COPY_POINT"
echo "$COPY_POINT" >"$RESTORE_WORK_DIR/copy-point"
mkdir -p "$RESTORE_WORK_DIR/backup"
compose exec -T postgres pg_dump -U thingatlas -d thingatlas -Fc >"$RESTORE_WORK_DIR/backup/db.dump"
docker run --rm \
  -v "${THINGATLAS_IDENTITY_PROJECT}_core-data:/data:ro" \
  -v "$RESTORE_WORK_DIR/backup:/backup" \
  postgres:17-alpine tar -C /data -cf /backup/files.tar .
tar -C "$RESTORE_WORK_DIR/backup" -cf "$RESTORE_WORK_DIR/instance-backup.tar" db.dump files.tar
sha256_file "$RESTORE_WORK_DIR/instance-backup.tar" >"$RESTORE_WORK_DIR/instance-backup.tar.sha256"
if ! verify_checksum "$RESTORE_WORK_DIR/instance-backup.tar" "$RESTORE_WORK_DIR/instance-backup.tar.sha256"; then
  echo "consistent copy checksum did not verify" >&2
  exit 1
fi
# A damaged archive must be rejected before extraction.
cp "$RESTORE_WORK_DIR/instance-backup.tar" "$RESTORE_WORK_DIR/corrupt.tar"
printf 'damage' >>"$RESTORE_WORK_DIR/corrupt.tar"
cp "$RESTORE_WORK_DIR/instance-backup.tar.sha256" "$RESTORE_WORK_DIR/corrupt.tar.sha256"
if verify_checksum "$RESTORE_WORK_DIR/corrupt.tar" "$RESTORE_WORK_DIR/corrupt.tar.sha256"; then
  echo "a corrupt archive passed its checksum" >&2
  exit 1
fi
echo "==> checksum rejects a damaged archive"

echo "==> resume the source with a higher generation and change access after the copy"
next_generation
compose up -d --force-recreate --wait --wait-timeout 300 core >/dev/null
wait_for_https
run_phase restrict
FAILURE_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
write_timing consistentPoint "$COPY_POINT"
write_timing failureAt "$FAILURE_AT"
compose stop core >/dev/null

echo "==> start the isolated target: restored database and files, current journal"
docker volume create "$RESTORE_FILES_VOLUME" >/dev/null
compose_restore up -d --wait --wait-timeout 240 postgres-restored
compose_restore exec -T postgres-restored pg_restore -U thingatlas -d thingatlas \
  --clean --if-exists --no-owner --no-privileges <"$RESTORE_WORK_DIR/backup/db.dump"
docker run --rm \
  -v "${RESTORE_FILES_VOLUME}:/data" \
  -v "$RESTORE_WORK_DIR/backup:/backup" \
  postgres:17-alpine tar -C /data -xf /backup/files.tar

# Lose one restored file while keeping its row, to prove record reads stay
# available while that collection's file delivery is closed.
ATTACHMENT_C="$(node -e "process.stdout.write(require('$STATE_FILE').attachmentC)")"
BLOB_PATH="$(compose_restore exec -T postgres-restored psql -U thingatlas -d thingatlas -Atc \
  "select path from attachments where id = '$ATTACHMENT_C'")"
if [[ -n "$BLOB_PATH" ]]; then
  docker run --rm -v "${RESTORE_FILES_VOLUME}:/data" postgres:17-alpine rm -f "/data/$BLOB_PATH"
fi

next_generation
export RESTORE_CONSISTENT_POINT="$COPY_POINT"
export RESTORE_BACKUP_ID
compose_restore up -d --force-recreate --wait --wait-timeout 300 core
wait_for_https
write_timing restoreStartAt "$(date -u +%Y-%m-%dT%H:%M:%SZ)"

echo "==> the old writer is fenced by the journal"
OLD_GENERATION=$((THINGATLAS_REVOCATION_GENERATION - 1))
if compose run --rm --no-deps -e THINGATLAS_REVOCATION_WRITER_GENERATION="$OLD_GENERATION" core; then
  echo "an old writer generation was accepted by the journal" >&2
  exit 1
fi
echo "==> old writer refused"

echo "==> verify restored access through the real HTTPS boundary"
run_phase verify

echo "==> reconcile shared accounting and queue"
HTTP_CODE="$(curl -sSk -o "$RESTORE_RUNTIME_DIR/reconcile.json" -w '%{http_code}' \
  -X POST \
  -H "Authorization: Bearer ${THINGATLAS_CLOUD_SERVICE_TOKEN}" \
  -H 'Content-Type: application/json' \
  --data "{\"backupId\":\"${RESTORE_BACKUP_ID}\"}" \
  "$E2E_BASE_URL/api/service/v1/restore/reconcile")"
if [[ "$HTTP_CODE" != "200" ]]; then
  echo "reconcile returned $HTTP_CODE: $(cat "$RESTORE_RUNTIME_DIR/reconcile.json")" >&2
  exit 1
fi
run_phase verify-write

echo "==> measurements"
node - "$RESTORE_TIMINGS_FILE" <<'EOF'
const fs = require("fs");
const file = process.argv[2];
const data = JSON.parse(fs.readFileSync(file, "utf8"));
const at = key => {
  if (!data[key]) throw new Error(`missing timing ${key}`);
  return new Date(data[key]).getTime();
};
const hours = ms => ms / 3_600_000;
const copy = at("consistentPoint");
const failure = at("failureAt");
const read = at("readOpenAt");
const files = at("filesOpenAt");
const write = at("writeOpenAt");
const report = {
  ...data,
  lostOrdinaryChangesHours: Number(hours(failure - copy).toFixed(3)),
  readOpenHoursAfterFailure: Number(hours(read - failure).toFixed(3)),
  filesOpenHoursAfterFailure: Number(hours(files - failure).toFixed(3)),
  writeOpenHoursAfterFailure: Number(hours(write - failure).toFixed(3)),
};
fs.writeFileSync(file, JSON.stringify(report, null, 2));
console.log(JSON.stringify(report, null, 2));
if (report.lostOrdinaryChangesHours > 24) throw new Error("lost changes exceed 24 hours");
if (report.writeOpenHoursAfterFailure > 24) throw new Error("write return exceeds 24 hours");
EOF

echo "Instance restore rehearsal passed."
