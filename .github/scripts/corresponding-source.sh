#!/usr/bin/env bash
# Build or verify the Corresponding Source archive for one ThingAtlas build.
#
# The archive is produced from a Git commit, so it is exactly the source that
# the release build used. It carries a manifest that records the version and
# full commit and a short build/installation guide.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
cd "$REPO_ROOT"

MODE=build
VERSION=""
COMMIT="HEAD"
OUTPUT_DIR="dist"
ARCHIVE=""
STATUS_URL=""
VERIFIED_VERSION=""
VERIFIED_COMMIT=""

TMP_DIRS=()
cleanup() {
  if [ "${#TMP_DIRS[@]}" -gt 0 ]; then
    rm -rf "${TMP_DIRS[@]}"
  fi
}
trap cleanup EXIT

new_tmp_dir() {
  local dir
  dir="$(mktemp -d)"
  TMP_DIRS+=("$dir")
  printf '%s' "$dir"
}

usage() {
  cat <<'EOF'
Usage:
  corresponding-source.sh [--version VERSION] [--commit COMMIT] [--output DIR]
  corresponding-source.sh --verify ARCHIVE [--commit COMMIT] [--status URL]

Build mode creates thingatlas-corresponding-source-<version>-<commit>.tar.gz
and its .sha256 file from the given Git commit (default HEAD).

Verify mode extracts an existing archive, checks its checksum, manifest and
required build material, and optionally checks that the manifest commit equals
--commit. With --status, it reads GET <URL>/api/v1/status and checks the
archive against the exact build the instance reports, including the commit in
its correspondingSource offer.
EOF
}

fail() {
  echo "corresponding-source: $*" >&2
  exit 1
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@"
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$@"
  else
    fail "sha256sum or shasum is required"
  fi
}

write_checksum() {
  local archive="$1"
  (cd "$(dirname "$archive")" && sha256 "$(basename "$archive")" > "$(basename "$archive").sha256")
}

verify_checksum() {
  local archive="$1"
  local checksum="${archive}.sha256"
  [ -f "$checksum" ] || fail "checksum file not found: $checksum"
  (cd "$(dirname "$archive")" && sha256 -c "$(basename "$checksum")")
}

manifest_value() {
  local manifest="$1"
  local key="$2"
  sed -n "s/.*\"${key}\": \"\\([^\"]*\\)\".*/\\1/p" "$manifest" | head -n 1
}

check_notices() {
  local root="$1"
  [ -s "$root/LICENSE" ] || fail "LICENSE is empty"
  [ -s "$root/NOTICE" ] || fail "NOTICE is empty"
  grep -q "GNU AFFERO GENERAL PUBLIC LICENSE" "$root/LICENSE" ||
    fail "LICENSE does not contain the AGPLv3 text"
  grep -q "Version 3" "$root/LICENSE" ||
    fail "LICENSE does not name version 3"
  grep -q "modified version of HomeBox" "$root/NOTICE" ||
    fail "NOTICE does not identify the modified work"
  grep -Eq "20[0-9]{2}-[0-9]{2}-[0-9]{2}" "$root/NOTICE" ||
    fail "NOTICE does not carry a modification date"
  grep -q "GNU Affero General Public License" "$root/NOTICE" ||
    fail "NOTICE does not name the AGPLv3 license"
  grep -q "section 7" "$root/NOTICE" ||
    fail "NOTICE does not state the section 7 position"
}

verify_archive() {
  local archive="$1"
  local expected_commit="${2:-}"

  [ -f "$archive" ] || fail "archive not found: $archive"
  verify_checksum "$archive"

  local tmp
  tmp="$(new_tmp_dir)"

  tar -xzf "$archive" -C "$tmp"
  local manifest
  manifest="$(find "$tmp" -maxdepth 2 -name SOURCE_MANIFEST.json -print -quit)"
  [ -n "$manifest" ] || fail "SOURCE_MANIFEST.json is missing from $archive"

  local manifest_version manifest_commit
  manifest_version="$(manifest_value "$manifest" version)"
  manifest_commit="$(manifest_value "$manifest" commit)"
  [ -n "$manifest_version" ] || fail "SOURCE_MANIFEST.json has no version"
  [ -n "$manifest_commit" ] || fail "SOURCE_MANIFEST.json has no commit"

  if [ -n "$expected_commit" ]; then
    local resolved
    resolved="$(git rev-parse --verify "${expected_commit}^{commit}")"
    [ "$manifest_commit" = "$resolved" ] ||
      fail "manifest commit $manifest_commit does not match $resolved"
  fi

  local root
  root="$(dirname "$manifest")"
  local required=(
    CORRESPONDING_SOURCE.md
    LICENSE
    NOTICE
    Dockerfile
    Taskfile.yml
    backend/go.mod
    backend/app/api/cloud.go
    backend/internal/sys/config/conf_cloud.go
    backend/internal/core/services/service_cloud.go
    backend/internal/core/services/service_commercial.go
    backend/internal/data/repo/repo_cloud.go
    backend/internal/data/repo/repo_commercial.go
    frontend/package.json
    frontend/pnpm-lock.yaml
    frontend/components/App/CorrespondingSourceOffer.vue
    docs/hosted-pilot.md
  )
  local path
  for path in "${required[@]}"; do
    [ -e "$root/$path" ] || fail "required build material is missing: $path"
  done

  check_notices "$root"

  VERIFIED_VERSION="$manifest_version"
  VERIFIED_COMMIT="$manifest_commit"

  echo "Verified Corresponding Source archive:"
  echo "  archive: $archive"
  echo "  version: $manifest_version"
  echo "  commit:  $manifest_commit"
}

verify_status() {
  local url="$1"
  command -v curl >/dev/null 2>&1 || fail "curl is required for --status"
  [ -n "$VERIFIED_COMMIT" ] || fail "verify an archive before checking a deployment"

  local json
  json="$(curl -fsS --max-time 30 "${url%/}/api/v1/status")" ||
    fail "could not read /api/v1/status from $url"

  local build status_version status_commit
  build="$(printf '%s' "$json" | sed -n 's/.*"build":\({[^}]*}\).*/\1/p')"
  status_version="$(printf '%s' "$build" | sed -n 's/.*"version":"\([^"]*\)".*/\1/p')"
  status_commit="$(printf '%s' "$build" | sed -n 's/.*"commit":"\([^"]*\)".*/\1/p')"
  [ -n "$status_version" ] || fail "deployment status has no build version"
  [ -n "$status_commit" ] || fail "deployment status has no build commit"

  [ "$status_commit" = "$VERIFIED_COMMIT" ] ||
    fail "archive commit $VERIFIED_COMMIT does not match deployed build commit $status_commit"
  [ "$status_version" = "$VERIFIED_VERSION" ] ||
    fail "archive version $VERIFIED_VERSION does not match deployed build version $status_version"

  local source source_commit source_version
  source="$(printf '%s' "$json" | sed -n 's/.*"correspondingSource":\({[^}]*}\).*/\1/p')"
  [ -n "$source" ] || fail "deployment status has no correspondingSource offer"
  source_commit="$(printf '%s' "$source" | sed -n 's/.*"commit":"\([^"]*\)".*/\1/p')"
  source_version="$(printf '%s' "$source" | sed -n 's/.*"version":"\([^"]*\)".*/\1/p')"
  [ "$source_commit" = "$status_commit" ] ||
    fail "source offer commit $source_commit does not match deployed build commit $status_commit"
  [ "$source_version" = "$status_version" ] ||
    fail "source offer version $source_version does not match deployed build version $status_version"

  echo "Verified against deployed build:"
  echo "  endpoint: $url"
  echo "  version:  $status_version"
  echo "  commit:   $status_commit"
}

build_archive() {
  [ -n "$VERSION" ] || VERSION="$(git describe --tags --always --dirty)"
  case "$VERSION" in
    *dirty*) fail "refusing to build from a dirty description: $VERSION" ;;
  esac

  local resolved
  resolved="$(git rev-parse --verify "${COMMIT}^{commit}")"
  local short
  short="$(git rev-parse --short=12 "$resolved")"

  local safe_version
  safe_version="$(printf '%s' "$VERSION" | tr '/ ' '__')"
  local name="thingatlas-corresponding-source-${safe_version}-${short}"

  mkdir -p "$OUTPUT_DIR"
  local output
  output="$(cd "$OUTPUT_DIR" && pwd)/${name}.tar.gz"

  local tmp
  tmp="$(new_tmp_dir)"

  mkdir -p "$tmp/$name"
  git archive --format=tar "$resolved" | tar -xf - -C "$tmp/$name"

  cat > "$tmp/$name/CORRESPONDING_SOURCE.md" <<EOF
# ThingAtlas Corresponding Source

This archive contains the complete source for the ThingAtlas build identified
below. It is the source from the Git commit that the deployed release used,
including the hosted integration code.

- Version: \`${VERSION}\`
- Commit: \`${resolved}\`
- License: GNU Affero General Public License v3.0 (see \`LICENSE\`)
- Modification and license notices: \`NOTICE\`

ThingAtlas is a modified version of HomeBox. \`NOTICE\` records the date of the
modification, licenses the entire work as a whole under AGPLv3, and states the
position on AGPLv3 section 7 additional terms. No additional section 7 terms
currently apply.

## Build and installation

The repository root contains the normal build entry points:

- \`Dockerfile\` builds the combined server and web client image.
- \`backend/go.mod\` and \`frontend/pnpm-lock.yaml\` pin every dependency.
- \`Taskfile.yml\` lists the development and verification commands.
- \`docs/hosted-pilot.md\` describes the optional hosted configuration.

A normal self-hosted build uses only the public toolchain and pinned
dependencies in this archive. It does not require a ThingAtlas subscription,
payment service, or any other commercial service.

## Verification

Compare the commit above with \`build.commit\` from \`GET /api/v1/status\` on the
running instance. The release also publishes this archive's SHA-256 checksum.

The archive covers ThingAtlas itself. Landing pages, subscription portals,
billing, and operator tooling are separate deployments; whether they are
separate works, and their licensing status, is not determined by this archive.
EOF

  cat > "$tmp/$name/SOURCE_MANIFEST.json" <<EOF
{
  "product": "ThingAtlas",
  "version": "${VERSION}",
  "commit": "${resolved}",
  "sourceArchive": "${name}.tar.gz",
  "license": "AGPL-3.0",
  "buildInstructions": "CORRESPONDING_SOURCE.md"
}
EOF

  # bsdtar (macOS) otherwise adds AppleDouble files for extended attributes.
  local copyfile_disable=0
  if tar --version 2>/dev/null | grep -q "bsdtar"; then
    copyfile_disable=1
  fi
  ( cd "$tmp" && COPYFILE_DISABLE="$copyfile_disable" tar --exclude='.DS_Store' -czf "$output" "$name" )

  write_checksum "$output"
  verify_archive "$output" "$resolved"

  echo "Built Corresponding Source archive: $output"
}

while [ $# -gt 0 ]; do
  case "$1" in
    --version)
      VERSION="${2:?--version needs a value}"
      shift 2
      ;;
    --commit)
      COMMIT="${2:?--commit needs a value}"
      shift 2
      ;;
    --output)
      OUTPUT_DIR="${2:?--output needs a value}"
      shift 2
      ;;
    --verify)
      MODE=verify
      ARCHIVE="${2:?--verify needs an archive path}"
      shift 2
      ;;
    --status)
      STATUS_URL="${2:?--status needs a base URL}"
      shift 2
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

if [ "$MODE" = verify ]; then
  verify_archive "$ARCHIVE" "$COMMIT"
  if [ -n "$STATUS_URL" ]; then
    verify_status "$STATUS_URL"
  fi
else
  [ -z "$STATUS_URL" ] || fail "--status requires --verify"
  build_archive
fi
