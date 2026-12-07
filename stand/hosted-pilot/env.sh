# Shared environment for the local hosted-pilot acceptance stand.
# shellcheck shell=bash

STAND_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$STAND_DIR/../.." && pwd)"

export STAND_DIR REPO_ROOT

# Operator token shared by the service API and the acceptance scenario.
export HBOX_CLOUD_SERVICE_TOKEN="${HBOX_CLOUD_SERVICE_TOKEN:-local-pilot-service-token-0123456789abcdef0123456789}"
export HOSTED_PILOT_SERVICE_TOKEN="$HBOX_CLOUD_SERVICE_TOKEN"

# Every application start must claim a strictly greater writer generation in
# the revocation journal. The stand records the last issued value under
# .runtime and starts this process at the default only when no value exists.
export HBOX_CLOUD_REVOCATION_WRITER_GENERATION="${HBOX_CLOUD_REVOCATION_WRITER_GENERATION:-1}"
export HBOX_CLOUD_REVOCATION_GENERATION_FILE="${HBOX_CLOUD_REVOCATION_GENERATION_FILE:-$STAND_DIR/.runtime/revocation-generation}"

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
#   docker build --build-arg COMMIT="$(git rev-parse HEAD)" \
#     --build-arg VERSION=local -t thingatlas-local:e54ea2a4 .
export THINGATLAS_IMAGE="${THINGATLAS_IMAGE:-thingatlas-local:e54ea2a4}"
export THINGATLAS_COMMIT="${THINGATLAS_COMMIT:-$(git -C "$REPO_ROOT" rev-parse HEAD 2>/dev/null || echo local)}"
export THINGATLAS_VERSION="${THINGATLAS_VERSION:-local}"
export THINGATLAS_BUILD_TIME="${THINGATLAS_BUILD_TIME:-local}"
