# Shared environment for the local hosted-pilot acceptance stand.
# shellcheck shell=bash

STAND_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$STAND_DIR/../.." && pwd)"

export STAND_DIR REPO_ROOT

# Operator token shared by the service API and the acceptance scenario.
export HBOX_CLOUD_SERVICE_TOKEN="${HBOX_CLOUD_SERVICE_TOKEN:-local-pilot-service-token-0123456789abcdef0123456789}"
export HOSTED_PILOT_SERVICE_TOKEN="$HBOX_CLOUD_SERVICE_TOKEN"

export E2E_BASE_URL="${E2E_BASE_URL:-https://localhost:8543}"
export HOSTED_PILOT_MAILPIT_URL="${HOSTED_PILOT_MAILPIT_URL:-http://localhost:8125}"

# Owner used by the browser scenario.
export HOSTED_PILOT_OWNER_EMAIL="${HOSTED_PILOT_OWNER_EMAIL:-owner@example.test}"
export HOSTED_PILOT_OWNER_NAME="${HOSTED_PILOT_OWNER_NAME:-Pilot Owner}"
# Must pass the registration form's strength check. The frontend rejects
# passwords containing flagged words such as "password", even if long enough.
export HOSTED_PILOT_OWNER_PASSWORD="${HOSTED_PILOT_OWNER_PASSWORD:-Pilot-Owner-2026!}"
export HOSTED_PILOT_OPERATION_ID="${HOSTED_PILOT_OPERATION_ID:-acceptance-household}"

# Image built from this repository. Rebuild with:
#   docker build -t thingatlas-local:e54ea2a4 .
export THINGATLAS_IMAGE="${THINGATLAS_IMAGE:-thingatlas-local:e54ea2a4}"
