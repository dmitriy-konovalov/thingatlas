#!/usr/bin/env bash
# Shared helpers for the local hosted-pilot stand.
# shellcheck shell=bash

compose() {
  docker compose -f "$STAND_DIR/docker-compose.yml" "$@"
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
