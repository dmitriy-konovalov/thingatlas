#!/usr/bin/env bash
# Check the AGPLv3 section 5 notices in the repository, an archive, or an image.
#
# The repository tree must contain the modification and license notice, the
# full license text, and references from the README. Every packaging path that
# can distribute the core must carry LICENSE and NOTICE: the GoReleaser binary
# archives, the Corresponding Source archive, and the container images.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
INVOCATION_DIR="$PWD"
cd "$REPO_ROOT"

ARCHIVE=""
IMAGE=""
IMAGE_ONLY=false

ARCHIVE_TMP_DIR=""
IMAGE_TMP_DIR=""
IMAGE_CONTAINER=""

cleanup() {
  if [ -n "$ARCHIVE_TMP_DIR" ]; then
    rm -rf "$ARCHIVE_TMP_DIR" || true
  fi
  if [ -n "$IMAGE_TMP_DIR" ]; then
    rm -rf "$IMAGE_TMP_DIR" || true
  fi
  if [ -n "$IMAGE_CONTAINER" ]; then
    docker rm -f "$IMAGE_CONTAINER" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

usage() {
  cat <<'EOF'
Usage:
  verify-license-notices.sh
  verify-license-notices.sh --archive ARCHIVE
  verify-license-notices.sh --image IMAGE
  verify-license-notices.sh --image-only --image IMAGE

Without options, check the repository tree and its packaging configuration.
--archive also copies LICENSE and NOTICE from a .tar.gz or .zip archive.
--image also copies /app/LICENSE and /app/NOTICE out of a local container image.
--image-only skips the repository checks and requires --image.
EOF
}

fail() {
  echo "license-notices: $*" >&2
  exit 1
}

require_text() {
  local file="$1"
  local pattern="$2"
  grep -Eq "$pattern" "$file" || fail "$file does not contain: $pattern"
}

check_license() {
  local file="$1"
  [ -s "$file" ] || fail "license text is missing: $file"
  require_text "$file" "GNU AFFERO GENERAL PUBLIC LICENSE"
  require_text "$file" "Version 3"
}

check_notice() {
  local file="$1"
  [ -s "$file" ] || fail "modification notice is missing: $file"
  require_text "$file" "modified version of HomeBox"
  require_text "$file" "2026-12-02"
  require_text "$file" "GNU Affero General Public License"
  require_text "$file" "section 7"
  require_text "$file" "whole"
}

check_tree() {
  check_license LICENSE
  check_notice NOTICE

  require_text README.md "NOTICE"
  require_text README.md "AGPLv3"
  require_text docs/licensing.md "2026-12-02"

  local dockerfile
  for dockerfile in Dockerfile Dockerfile.rootless Dockerfile.hardened; do
    [ -f "$dockerfile" ] || fail "missing container definition: $dockerfile"
    require_text "$dockerfile" "COPY.*LICENSE.*NOTICE"
  done

  local config
  for config in \
    backend/.goreleaser.yaml \
    backend/.goreleaser.amd64.yaml \
    backend/.goreleaser.arm64.yaml \
    backend/.goreleaser.riscv64.yaml; do
    [ -f "$config" ] || fail "missing release configuration: $config"
    require_text "$config" "src: ../LICENSE"
    require_text "$config" "src: ../NOTICE"
  done
}

list_archive() {
  case "$1" in
    *.zip) unzip -Z1 "$1" ;;
    *) tar -tzf "$1" ;;
  esac
}

archive_member() {
  local archive="$1"
  local name="$2"
  list_archive "$archive" | awk -v name="$name" '
    $0 == name || $0 ~ ("(^|/)" name "$") {
      path = $0
      depth = gsub("/", "/", path)
      if (best == "" || depth < best_depth) {
        best = $0
        best_depth = depth
      }
    }
    END { if (best != "" && best_depth <= 1) print best }
  '
}

check_archive() {
  local archive="$1"
  [ -f "$archive" ] || fail "archive not found: $archive"

  ARCHIVE_TMP_DIR="$(mktemp -d)"
  local license_member notice_member
  license_member="$(archive_member "$archive" LICENSE)"
  notice_member="$(archive_member "$archive" NOTICE)"
  [ -n "$license_member" ] || fail "archive does not contain LICENSE: $archive"
  [ -n "$notice_member" ] || fail "archive does not contain NOTICE: $archive"

  case "$archive" in
    *.zip)
      command -v unzip >/dev/null 2>&1 || fail "unzip is required for .zip archives"
      unzip -p "$archive" "$license_member" > "$ARCHIVE_TMP_DIR/LICENSE" ||
        fail "could not read $license_member from $archive"
      unzip -p "$archive" "$notice_member" > "$ARCHIVE_TMP_DIR/NOTICE" ||
        fail "could not read $notice_member from $archive"
      ;;
    *)
      tar -xOzf "$archive" "$license_member" > "$ARCHIVE_TMP_DIR/LICENSE" ||
        fail "could not read $license_member from $archive"
      tar -xOzf "$archive" "$notice_member" > "$ARCHIVE_TMP_DIR/NOTICE" ||
        fail "could not read $notice_member from $archive"
      ;;
  esac

  check_license "$ARCHIVE_TMP_DIR/LICENSE"
  check_notice "$ARCHIVE_TMP_DIR/NOTICE"
  echo "Archive carries the AGPLv3 license and modification notices: $archive"
}

check_image() {
  command -v docker >/dev/null 2>&1 || fail "docker is required for --image"
  docker image inspect "$IMAGE" >/dev/null 2>&1 ||
    fail "image is not present locally: $IMAGE"

  IMAGE_TMP_DIR="$(mktemp -d)"
  IMAGE_CONTAINER="thingatlas-license-notices-$$"

  docker create --name "$IMAGE_CONTAINER" "$IMAGE" >/dev/null
  docker cp "$IMAGE_CONTAINER:/app/LICENSE" "$IMAGE_TMP_DIR/LICENSE" >/dev/null ||
    fail "image does not contain /app/LICENSE"
  docker cp "$IMAGE_CONTAINER:/app/NOTICE" "$IMAGE_TMP_DIR/NOTICE" >/dev/null ||
    fail "image does not contain /app/NOTICE"

  check_license "$IMAGE_TMP_DIR/LICENSE"
  check_notice "$IMAGE_TMP_DIR/NOTICE"
  echo "Image carries the AGPLv3 license and modification notices: $IMAGE"
}

while [ $# -gt 0 ]; do
  case "$1" in
    --archive)
      case "${2:-}" in
        ""|--*) fail "--archive needs a value" ;;
      esac
      ARCHIVE="$2"
      shift 2
      ;;
    --image)
      case "${2:-}" in
        ""|--*) fail "--image needs a value" ;;
      esac
      IMAGE="$2"
      shift 2
      ;;
    --image-only)
      IMAGE_ONLY=true
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      fail "unknown argument: $1"
      ;;
  esac
done

if [ "$IMAGE_ONLY" = true ]; then
  [ -n "$IMAGE" ] || fail "--image-only requires --image"
else
  check_tree
fi
if [ -n "$ARCHIVE" ]; then
  case "$ARCHIVE" in
    /*) ;;
    *) ARCHIVE="$INVOCATION_DIR/$ARCHIVE" ;;
  esac
  check_archive "$ARCHIVE"
fi
[ -z "$IMAGE" ] || check_image "$IMAGE"
echo "AGPLv3 notices are present."
