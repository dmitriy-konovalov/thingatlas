#!/usr/bin/env bash
# Print isolated hosted stand ports for the current GitHub Actions run.
#
# Each run attempt owns four consecutive ports in 20000-29999, avoiding the
# block around the former CI PostgreSQL range 25432-25434. The identity stand
# uses offset 0 (HTTPS, gateway); the restore rehearsal uses offset 2 so both
# jobs of the same workflow run stay disjoint.
set -euo pipefail

offset="${1:-0}"
run_id="${GITHUB_RUN_ID:?GITHUB_RUN_ID is required}"
attempt="${GITHUB_RUN_ATTEMPT:-1}"

block=$(( (run_id * 2 + (attempt - 1)) % 2499 ))
if (( block >= 1358 )); then
  block=$(( block + 1 ))
fi
base=$(( 20000 + block * 4 + offset ))

echo "THINGATLAS_IDENTITY_PORT=$base"
echo "THINGATLAS_GATEWAY_PORT=$((base + 1))"
