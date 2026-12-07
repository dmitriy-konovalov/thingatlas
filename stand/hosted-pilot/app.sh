#!/usr/bin/env bash
# Shared helpers for the local hosted-pilot stand.
# shellcheck shell=bash

compose() {
  docker compose -f "$STAND_DIR/docker-compose.yml" "$@"
}

# Claim a generation strictly greater than the last one this stand issued. The
# journal remembers its generation, so restarting with the same value would be
# fenced. Call this immediately before starting or recreating the application.
next_writer_generation() {
  local file="${HBOX_CLOUD_REVOCATION_GENERATION_FILE:-$STAND_DIR/.runtime/revocation-generation}"
  local requested="${HBOX_CLOUD_REVOCATION_WRITER_GENERATION:-1}"
  local previous=0
  local next

  if [[ -f "$file" ]]; then
    previous="$(<"$file")"
  fi
  [[ "$previous" =~ ^[0-9]+$ ]] || previous=0

  next=$((previous + 1))
  if (( next < requested )); then
    next="$requested"
  fi

  mkdir -p "$(dirname "$file")"
  printf '%s\n' "$next" >"$file"
  export HBOX_CLOUD_REVOCATION_WRITER_GENERATION="$next"
  echo "Revocation journal writer generation: $next"
}

wait_for_https() {
  for _ in $(seq 1 180); do
    if curl -fsSk "$E2E_BASE_URL/api/v1/status" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  echo "application did not answer over $E2E_BASE_URL" >&2
  compose logs --tail 40 app >&2 || true
  return 1
}
