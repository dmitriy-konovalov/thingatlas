#!/usr/bin/env bash
# Start the hosted identity stand behind the run-local HTTPS boundary.
set -euo pipefail

source "$(dirname "$0")/env.sh"
compose() {
  docker compose -f "$STAND_DIR/docker-compose.yml" "$@"
}

"$STAND_DIR/certs.sh"

IMPORT_DIR="$RUNTIME_DIR/keycloak-import"
mkdir -p "$IMPORT_DIR"
sed \
  -e "s/__CORE_SECRET__/$THINGATLAS_CORE_CLIENT_SECRET/g" \
  -e "s/__TEST_CLIENT_SECRET__/$THINGATLAS_TEST_CLIENT_SECRET/g" \
  -e "s/__ACCOUNT_STATUS_SECRET__/$THINGATLAS_ACCOUNT_STATUS_CLIENT_SECRET/g" \
  -e "s/__USER_PASSWORD__/$THINGATLAS_TEST_USER_PASSWORD/g" \
  -e "s/__INVITEE_EMAIL__/$THINGATLAS_INVITEE_USER/g" \
  -e "s|__E2E_BASE_URL__|$E2E_BASE_URL|g" \
  -e "s|__TEST_CLIENT_URL__|$THINGATLAS_TEST_CLIENT_URL|g" \
  "$STAND_DIR/keycloak/realm.template.json" >"$IMPORT_DIR/realm.json"

compose up -d --build --wait --wait-timeout 900

wait_for_url() {
  local url="$1"
  local name="$2"
  for _ in $(seq 1 240); do
    if stand_curl -fsSk "$url" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  echo "$name did not become ready at $url" >&2
  compose logs --tail 80 "$name" >&2 || true
  return 1
}

wait_for_url "$E2E_BASE_URL/api/v1/status" core
wait_for_url "$THINGATLAS_TEST_CLIENT_URL/healthz" testclient
wait_for_url "$THINGATLAS_ISSUER/.well-known/openid-configuration" keycloak
# The account-status stand-in authenticates with a read-only service account.
# Only this stand provisioning step uses the local admin bootstrap credential.
python3 "$STAND_DIR/scripts/grant-account-status-role.py"

cat <<EOF
Hosted identity stand is up (test only).

  Core:        $E2E_BASE_URL
  Test client: $THINGATLAS_TEST_CLIENT_URL
  Provider:    $THINGATLAS_KEYCLOAK_URL
  Gateway:     $THINGATLAS_GATEWAY_URL
  Lease:       $THINGATLAS_SESSION_LEASE

Run the scenario with: stand/hosted-identity/run.sh
Stop and remove data with: stand/hosted-identity/down.sh --volumes
EOF
