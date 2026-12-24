#!/usr/bin/env bash
# Shared environment for the hosted identity stand. Test-only values only.
# shellcheck shell=bash

STAND_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$STAND_DIR/../.." && pwd)"
RUNTIME_DIR="$STAND_DIR/.runtime"
DATA_DIR="$STAND_DIR/.data"

export STAND_DIR REPO_ROOT RUNTIME_DIR DATA_DIR

mkdir -p "$RUNTIME_DIR" "$DATA_DIR"

SECRETS_FILE="$RUNTIME_DIR/secrets.env"
if [[ ! -s "$SECRETS_FILE" ]]; then
  umask_before="$(umask)"
  umask 077
  {
    printf 'THINGATLAS_CORE_CLIENT_SECRET=%s\n' "$(openssl rand -hex 24)"
    printf 'THINGATLAS_TEST_CLIENT_SECRET=%s\n' "$(openssl rand -hex 24)"
    printf 'THINGATLAS_ACCOUNT_STATUS_CLIENT_SECRET=%s\n' "$(openssl rand -hex 24)"
    printf 'THINGATLAS_TEST_USER_PASSWORD=%s\n' "$(openssl rand -hex 16)"
    printf 'THINGATLAS_KEYCLOAK_ADMIN_PASSWORD=%s\n' "$(openssl rand -hex 16)"
  } >"$SECRETS_FILE"
  umask "$umask_before"
fi
if ! grep -q '^THINGATLAS_ACCOUNT_STATUS_CLIENT_SECRET=' "$SECRETS_FILE"; then
  umask_before="$(umask)"
  umask 077
  printf 'THINGATLAS_ACCOUNT_STATUS_CLIENT_SECRET=%s\n' "$(openssl rand -hex 24)" >>"$SECRETS_FILE"
  umask "$umask_before"
fi
# shellcheck source=/dev/null
source "$SECRETS_FILE"

export THINGATLAS_CORE_CLIENT_SECRET THINGATLAS_TEST_CLIENT_SECRET THINGATLAS_ACCOUNT_STATUS_CLIENT_SECRET
export THINGATLAS_TEST_USER_PASSWORD THINGATLAS_KEYCLOAK_ADMIN_PASSWORD

export THINGATLAS_IDENTITY_REALM="thingatlas-identity-test"
export THINGATLAS_IDENTITY_USER="identity@example.test"
export THINGATLAS_INVITEE_USER="${THINGATLAS_INVITEE_USER:-invitee@example.test}"
# Second hosted owner for the instance-restore rehearsal: one collection whose
# snapshot is redelivered and one whose snapshot is not, in the same run.
export THINGATLAS_RESTORE_OWNER2="${THINGATLAS_RESTORE_OWNER2:-restore-owner@example.test}"
export THINGATLAS_CORE_CLIENT_ID="thingatlas-core"
export THINGATLAS_TEST_CLIENT_ID="thingatlas-test-client"

# One Caddy origin for browser-facing HTTPS. The whole stand defaults to port
# 9443 so *.localhost resolves without changing system DNS; CI overrides it
# per run so concurrent stands do not share the Docker host port.
export THINGATLAS_IDENTITY_PORT="${THINGATLAS_IDENTITY_PORT:-9443}"
export E2E_BASE_URL="https://localhost:${THINGATLAS_IDENTITY_PORT}"
export THINGATLAS_TEST_CLIENT_URL="https://client.localhost:${THINGATLAS_IDENTITY_PORT}"
export THINGATLAS_KEYCLOAK_URL="https://keycloak.localhost:${THINGATLAS_IDENTITY_PORT}"
export THINGATLAS_ISSUER="${THINGATLAS_KEYCLOAK_URL}/realms/${THINGATLAS_IDENTITY_REALM}"
export THINGATLAS_GATEWAY_PORT="${THINGATLAS_GATEWAY_PORT:-18081}"
export THINGATLAS_GATEWAY_URL="${THINGATLAS_GATEWAY_URL:-http://127.0.0.1:${THINGATLAS_GATEWAY_PORT}}"

# The lease is deliberately shorter than the contract ceiling so CI can prove
# the protected route stops access without a five-minute wait. The Go suite
# verifies the exact 300-second boundary with a controlled clock.
export THINGATLAS_SESSION_LEASE="${THINGATLAS_SESSION_LEASE:-45s}"

# Test-only commercial delivery credential and instance identity. The invitation
# scenario needs an owner snapshot before it can create a hosted collection.
export THINGATLAS_CLOUD_INSTANCE_ID="11111111-1111-4111-8111-111111111111"
export THINGATLAS_CLOUD_COMMERCIAL_TOKEN="stand-commercial-token-0123456789abcdef0123456789abcdef"

export THINGATLAS_COMMIT="${THINGATLAS_COMMIT:-$(git -C "$REPO_ROOT" rev-parse HEAD 2>/dev/null || true)}"
if [[ ! "$THINGATLAS_COMMIT" =~ ^[0-9a-fA-F]{7,64}$ ]]; then
  echo "THINGATLAS_COMMIT must be the Git commit under test, got '$THINGATLAS_COMMIT'" >&2
  exit 1
fi
export THINGATLAS_VERSION="${THINGATLAS_VERSION:-stand}"
export THINGATLAS_BUILD_TIME="${THINGATLAS_BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"

export THINGATLAS_IDENTITY_PROJECT="${THINGATLAS_IDENTITY_PROJECT:-thingatlas-hosted-identity}"
export PLAYWRIGHT_ARTIFACTS="$RUNTIME_DIR/artifacts"

# Call curl with *.localhost resolved to loopback on host-side scripts. Some
# Linux runners do not map wildcard localhost names in every resolver, while
# the URL Host header and TLS SNI must stay unchanged for Caddy routing.
stand_curl() {
  local url="" arg host port authority rest
  for arg in "$@"; do
    case "$arg" in
      http://*|https://*) url="$arg" ;;
    esac
  done
  local -a resolve_args=()
  if [[ -n "$url" ]]; then
    rest="${url#*://}"
    authority="${rest%%/*}"
    if [[ "$authority" == *:* ]]; then
      host="${authority%%:*}"
      port="${authority##*:}"
      if [[ "$host" == "localhost" || "$host" == *.localhost ]]; then
        resolve_args=(--resolve "$host:$port:127.0.0.1")
      fi
    fi
  fi
  curl ${resolve_args[@]+"${resolve_args[@]}"} "$@"
}
