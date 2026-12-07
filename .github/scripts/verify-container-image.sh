#!/usr/bin/env bash
# Pull a published ThingAtlas container image by digest, start it with the
# default configuration and confirm that it reports the expected source
# commit. Run it in an environment without the repository checkout.
set -euo pipefail

image=""
digest=""
commit=""
repo=""
timeout=180
no_pull=false

usage() {
  cat <<'EOF'
Usage: verify-container-image.sh --image IMAGE --commit FULL_SHA [options]

Pull and start a published ThingAtlas image, then check that the image
labels and the public status endpoint name the expected source commit.

Required:
  --image IMAGE      Image name, for example ghcr.io/owner/thingatlas
  --commit FULL_SHA  Full 40-character commit SHA the image was built from

Options:
  --digest DIGEST    Pull by this digest (sha256:...). Recommended.
  --repo OWNER/REPO  Also verify the build provenance with `gh attestation`.
  --timeout SECONDS  Startup timeout, default 180.
  --no-pull          Use an image that is already present locally.
  --help             Show this message.

Authenticate to the registry before running when the package is private:
  echo "$GHCR_READ_TOKEN" | docker login ghcr.io -u <github-user> --password-stdin

Requires docker, curl and jq.
EOF
}

fail() {
  echo "error: $*" >&2
  exit 1
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --image) image="${2:-}"; shift 2 ;;
    --digest) digest="${2:-}"; shift 2 ;;
    --commit) commit="${2:-}"; shift 2 ;;
    --repo) repo="${2:-}"; shift 2 ;;
    --timeout) timeout="${2:-}"; shift 2 ;;
    --no-pull) no_pull=true; shift ;;
    --help|-h) usage; exit 0 ;;
    *) fail "unknown argument: $1" ;;
  esac
done

[[ -n "$image" ]] || { usage >&2; fail "--image is required"; }
[[ -n "$commit" ]] || { usage >&2; fail "--commit is required"; }
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || fail "--commit must be a full 40-character lowercase SHA"
[[ "$timeout" =~ ^[0-9]+$ ]] || fail "--timeout must be a number of seconds"

reference="$image"
if [[ -n "$digest" ]]; then
  [[ "$digest" == sha256:* ]] || digest="sha256:$digest"
  reference="$image@$digest"
fi

for tool in docker curl jq; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is required"
done

if [[ "$no_pull" == true ]]; then
  docker image inspect "$reference" >/dev/null \
    || fail "image $reference is not present locally"
  echo "Using local image $reference"
else
  echo "Pulling $reference"
  docker pull "$reference" >/dev/null
fi

pulled_reference=$(docker image inspect "$reference" \
  --format '{{if .RepoDigests}}{{index .RepoDigests 0}}{{end}}')
pulled_digest="${pulled_reference##*@}"
if [[ -n "$digest" ]]; then
  [[ -n "$pulled_reference" ]] || fail "pulled image has no registry digest"
  [[ "$pulled_digest" == "$digest" ]] || fail "pulled digest $pulled_digest does not match requested $digest"
else
  pulled_digest="${pulled_digest:-(local image, no registry digest)}"
fi

revision=$(docker image inspect "$reference" \
  --format '{{ index .Config.Labels "org.opencontainers.image.revision" }}')
version=$(docker image inspect "$reference" \
  --format '{{ index .Config.Labels "org.opencontainers.image.version" }}')
[[ "$revision" == "$commit" ]] || fail "image revision label is '$revision', expected '$commit'"

if [[ -n "$repo" ]]; then
  command -v gh >/dev/null 2>&1 || fail "gh is required to verify provenance"
  echo "Verifying build provenance"
  gh attestation verify "oci://$reference" \
    --repo "$repo" \
    --source-digest "$commit"
fi

container="thingatlas-verify-$$"
data_dir=$(mktemp -d)
cleanup() {
  docker rm -f "$container" >/dev/null 2>&1 || true
  rm -rf "$data_dir"
}
trap cleanup EXIT

echo "Starting the container"
docker run -d --name "$container" \
  -p "127.0.0.1::7745" \
  --tmpfs /data:rw,size=256m \
  -e HBOX_AUTH_API_KEY_PEPPER=thingatlas-verify-pepper-0123456789abcdef \
  "$reference" >/dev/null
status_url="http://127.0.0.1:$(docker port "$container" 7745/tcp | head -n1 | awk -F: '{print $NF}')/api/v1/status"

status_file="$data_dir/status.json"
ready=false
for _ in $(seq 1 "$timeout"); do
  if curl -fsS "$status_url" -o "$status_file" 2>/dev/null; then
    ready=true
    break
  fi
  running=$(docker inspect -f '{{.State.Running}}' "$container" 2>/dev/null || true)
  if [[ "$running" != true ]]; then
    docker logs "$container" >&2 || true
    fail "container exited before becoming ready"
  fi
  sleep 1
done
[[ "$ready" == true ]] || {
  docker logs "$container" >&2 || true
  fail "status endpoint did not become ready within ${timeout}s"
}

jq -e '.health == true' "$status_file" >/dev/null \
  || fail "status endpoint does not report a healthy instance"
jq -e --arg commit "$commit" '.build.commit == $commit' "$status_file" >/dev/null \
  || fail "status build commit is '$(jq -r '.build.commit' "$status_file")', expected '$commit'"

echo "Verified $image@$pulled_digest"
echo "  version:    $version"
echo "  commit:     $commit"
echo "  digest:     $pulled_digest"
jq -r '"  buildTime:  \(.build.buildTime)"' "$status_file"
