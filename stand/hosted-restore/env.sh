#!/usr/bin/env bash
# Shared environment for the instance-restore rehearsal. Test-only values only.
# shellcheck shell=bash

RESTORE_STAND_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# Reuse the hosted identity stand's credentials, ports and Keycloak realm.
# shellcheck source=../hosted-identity/env.sh
source "$RESTORE_STAND_DIR/../hosted-identity/env.sh"

export RESTORE_STAND_DIR
export RESTORE_RUNTIME_DIR="$RESTORE_STAND_DIR/.runtime"
export RESTORE_WORK_DIR="$RESTORE_RUNTIME_DIR/work"
mkdir -p "$RESTORE_RUNTIME_DIR" "$RESTORE_WORK_DIR"

# The backup set identity is written once per run. A fresh run resets it so a
# previous rehearsal's marker cannot make the new backup look reconciled.
RESTORE_BACKUP_ID="${THINGATLAS_RESTORE_BACKUP_ID:-restore-$(date -u +%Y%m%dT%H%M%SZ)}"
export RESTORE_BACKUP_ID

# Generation bookkeeping lives in the hosted identity stand's runtime. The
# rehearsal stops and restarts the source core once before the failure and then
# starts the restored core with a higher generation, fencing both old writers.
GENERATION_FILE="$RUNTIME_DIR/revocation-generation"
THINGATLAS_REVOCATION_GENERATION="${THINGATLAS_REVOCATION_GENERATION:-$(cat "$GENERATION_FILE" 2>/dev/null || echo 1)}"
export THINGATLAS_REVOCATION_GENERATION

export RESTORE_STATE_FILE="$RESTORE_RUNTIME_DIR/state.json"
export RESTORE_TIMINGS_FILE="$RESTORE_RUNTIME_DIR/timings.json"
export RESTORE_OWNER_STATE="$RESTORE_RUNTIME_DIR/owner.storage.json"
export RESTORE_INVITEE_STATE="$RESTORE_RUNTIME_DIR/invitee.storage.json"

export RESTORE_POSTGRES_VOLUME="${RESTORE_POSTGRES_VOLUME:-${THINGATLAS_IDENTITY_PROJECT}-restore-postgres}"
export RESTORE_FILES_VOLUME="${RESTORE_FILES_VOLUME:-${THINGATLAS_IDENTITY_PROJECT}-restore-files}"

# The identity stand's compose file already uses these test-only credentials.
export THINGATLAS_CLOUD_SERVICE_TOKEN="stand-service-token-0123456789abcdef0123456789abcdef"
