# ThingAtlas container image

The core ThingAtlas server is published as an OCI image in GitHub Container
Registry. Test deployments pull the image by digest; they do not clone this
repository or build it locally.

## Registry and access

| Property | Value |
| --- | --- |
| Image | `ghcr.io/dmitriy-konovalov/thingatlas` |
| Visibility | Private GitHub package |
| Platforms | `linux/amd64` |
| Manifest | One manifest list |
| Default mode | Self-hosted; hosted mode is enabled with `HBOX_CLOUD_ENABLED=true` |

The publish workflow derives the package from `github.repository`; in this
repository it is the address above. The distribution decision is recorded in
[ADR 0011](adr/0011-private-container-image-distribution.md). The package is
deliberately private. Anonymous access is not granted, so an
unauthenticated pull of the published digest must fail. A `403` from the token
endpoint alone does not show whether the image exists or is private, so check
the actual pull with an empty Docker configuration:

```bash
anonymous_config=$(mktemp -d)
DOCKER_CONFIG="$anonymous_config" \
  docker pull ghcr.io/dmitriy-konovalov/thingatlas@sha256:<digest>
# denied or unauthorized: the package is not anonymously readable
```

The package owner can confirm the visibility with a token that can read
packages:

```bash
GH_TOKEN=<owner-token> gh api \
  users/dmitriy-konovalov/packages/container/thingatlas \
  --jq '{visibility, html_url}'
# {"visibility":"private","html_url":"..."}
```

External test deployments receive a credential that can only read packages. A
classic GitHub personal access token with the single `read:packages` scope is
enough. Do not use a token with `write:packages`, `repo`, or other repository
scopes. If the tester has their own GitHub account, grant that account read
access to the package instead of sharing the owner's token: open the package
settings and add the account under **Manage access**, or grant the linked
repository read access under **Manage Actions access** for automation.

```bash
echo "$GHCR_READ_TOKEN" | docker login ghcr.io -u <github-user> --password-stdin
```

GitHub Actions in this repository can pull the same package with the workflow
`GITHUB_TOKEN` and only the `packages: read` permission after the repository is
granted access to the package under **Manage Actions access**. The publish
workflow uses exactly that permission to pull the finished image in a fresh
runner and does not need repository write access.

A first publish needs special care. Because this source repository is public,
a package created by the workflow's `GITHUB_TOKEN` inherits the repository's
public visibility. GitHub does not allow a public package to become private
again. Create the first version with a classic PAT that has `write:packages`,
then grant the repository **Manage Actions access** with **Write**. Once the
package exists privately, the workflow's `GITHUB_TOKEN` can push to it and
keeps that visibility. The workflow accepts an optional classic
`GHCR_PUBLISH_TOKEN` secret for this first publish.

## Tags and source commit

Each publish produces these tags:

- `sha-<full 40-character commit SHA>` identifies the exact source commit. Use
  this tag when a human-readable commit is more useful than a digest.
- `X.Y.Z`, `X.Y`, and `X` are created for a release tag; `latest` moves to the
  newest release tag.
- `nightly` moves with the daily scheduled build.
- `main` moves with every push to `main`. It is convenient for a development
  deployment but does not identify one immutable build.
- A rebuild of the same commit can produce a different digest because base
  images and dependencies move. Pin the digest for a reproducible deployment.

The source commit is recorded in the image labels and in the running server:

```bash
docker image inspect ghcr.io/dmitriy-konovalov/thingatlas@sha256:<digest> \
  --format '{{ index .Config.Labels "org.opencontainers.image.revision" }}'
# full commit SHA

docker run --rm -p 7745:7745 \
  -e HBOX_AUTH_API_KEY_PEPPER="$(openssl rand -base64 48)" \
  ghcr.io/dmitriy-konovalov/thingatlas@sha256:<digest> &
curl -fsS http://127.0.0.1:7745/api/v1/status | jq '.build'
# {"version":"main-0123456789ab","commit":"<full commit SHA>","buildTime":"<commit timestamp>"}
```

`buildTime` is the source commit timestamp, so rebuilding one commit keeps the
same embedded version, commit, and build time. `org.opencontainers.image.source`,
`org.opencontainers.image.version`, and `org.opencontainers.image.revision` are
also present on every image.

## License notices in the image

Every image carries the AGPLv3 notices at `/app/NOTICE` and the complete
license text at `/app/LICENSE`. ThingAtlas is a modified version of HomeBox;
see [NOTICE](../NOTICE) for the modification date, the whole-work license
statement, and the section 7 position, and [licensing.md](licensing.md) for the
compliance record.

```bash
docker create --name thingatlas-notices IMAGE@sha256:<digest>
docker cp thingatlas-notices:/app/NOTICE -
docker cp thingatlas-notices:/app/LICENSE -
docker rm thingatlas-notices
```

The publish workflows pull the published image by digest and run
`./.github/scripts/verify-license-notices.sh --image-only` against the default,
rootless, and hardened variants. The rootless and hardened workflows are
manual-dispatch only. A run fails if either file is missing or its content no
longer carries the required notice. The repository check
`./.github/scripts/verify-license-notices.sh` verifies that every Dockerfile and
GoReleaser configuration carries the notices before a build starts.

## Get the digest

Resolve a tag without pulling the image:

```bash
docker buildx imagetools inspect \
  ghcr.io/dmitriy-konovalov/thingatlas:sha-<commit> \
  --format '{{json .Manifest}}' | jq -r '.digest'
```

After a pull, the digest is in the local image metadata:

```bash
docker pull ghcr.io/dmitriy-konovalov/thingatlas:sha-<commit>
docker image inspect ghcr.io/dmitriy-konovalov/thingatlas:sha-<commit> \
  --format '{{index .RepoDigests 0}}'
# ghcr.io/dmitriy-konovalov/thingatlas@sha256:<digest>
```

Package versions are also available through the GitHub API with a
`read:packages` token:

```bash
GH_TOKEN=<read-only-token> gh api \
  users/dmitriy-konovalov/packages/container/thingatlas/versions \
  --jq '.[] | {id, created_at, metadata: .metadata.container.tags}'
```

## Pull and run in a clean environment

The image needs only Docker and registry read access. It uses SQLite and local
storage by default; the defaults are suitable for a smoke test, not for a
hosted production deployment.

```bash
export GHCR_READ_TOKEN=<read-only-token>
echo "$GHCR_READ_TOKEN" | docker login ghcr.io -u <github-user> --password-stdin

docker pull ghcr.io/dmitriy-konovalov/thingatlas@sha256:<digest>
docker run -d --name thingatlas \
  -p 7745:7745 \
  -v thingatlas-data:/data \
  -e HBOX_AUTH_API_KEY_PEPPER="$(openssl rand -base64 48)" \
  ghcr.io/dmitriy-konovalov/thingatlas@sha256:<digest>

curl -fsS http://127.0.0.1:7745/api/v1/status | jq '.build, .health'
```

Keep the pepper in a deployment secret manager instead of regenerating it on
each start, or previously issued API keys stop working. For a full hosted
deployment, use the image above with the environment in the
[hosted pilot configuration](hosted-pilot.md). Hosted mode is a configuration
of the same binary; no separate image is required. In hosted mode the server
rejects a build whose embedded commit is missing or not a full SHA, so a
published image is required rather than a local `go run`.

## Verify a published build

Every publish also runs an automated verification in a fresh runner with no
repository checkout. It logs in with read-only package access, checks that the
anonymous pull is denied, pulls the image by digest, checks that the platform
is present, starts the image with the hosted configuration against throwaway
PostgreSQL, revocation-journal and SMTP services, and checks
`GET /api/v1/status` for the build commit and the expanded `correspondingSource`
offer. The digest, commit, ref, check time and hosted status response are
uploaded as the `container-image-verification` workflow artifact for 90 days
and written to the run summary.

The standalone verification script performs the same digest, label and running
status checks with the default self-hosted configuration. It needs `docker`,
`curl`, and `jq`; pass `--repo` to also verify the signed provenance with `gh`.

```bash
curl -fsSLO https://raw.githubusercontent.com/dmitriy-konovalov/thingatlas/main/.github/scripts/verify-container-image.sh
bash verify-container-image.sh \
  --image ghcr.io/dmitriy-konovalov/thingatlas \
  --digest sha256:<digest> \
  --commit <full 40-character commit SHA> \
  --repo dmitriy-konovalov/thingatlas
```

For an image already built locally, add `--no-pull` and pass its local tag as
`--image`; the script uses that image instead of contacting a registry.

Download the automated evidence for a published run:

```bash
gh run download <run-id> \
  --repo dmitriy-konovalov/thingatlas \
  --name container-image-verification
jq . container-image-verification.json
```

Verify the provenance attestation directly:

```bash
gh attestation verify \
  oci://ghcr.io/dmitriy-konovalov/thingatlas@sha256:<digest> \
  --repo dmitriy-konovalov/thingatlas \
  --source-digest <full 40-character commit SHA>
```

The attestation is generated by the publish workflow and records the source
repository, commit, and ref. SBOM attestations are published next to the
provenance attestation. The build materials are the repository at the labelled
commit: `Dockerfile`, dependency lock files, and the build arguments
`VERSION`, `COMMIT`, and `BUILD_TIME`. A tagged release also publishes
`thingatlas-corresponding-source-<version>-<commit>.tar.gz` with a manifest and
checksum; see [the Corresponding Source ADR](adr/0004-corresponding-source-offer.md).

## Publishing

The [Docker publish workflow](../.github/workflows/docker-publish.yaml) runs on
pushes to `main`, on `v*.*.*` tags, on a daily schedule, and on manual
dispatch. It:

1. Builds a `linux/amd64` image by digest with the commit, version, and commit
   timestamp embedded.
2. Publishes the platform digest as the image manifest under the tags listed
   above.
3. Signs provenance for the platform image and the manifest list, and emits an
   SBOM.
4. Verifies the published result in a fresh runner without a repository
   checkout: the anonymous pull must be denied, the image is pulled by digest
   with read-only package access, the platform must be present, the embedded
   revision must match the source commit, and the hosted configuration must
   return a healthy `GET /api/v1/status` with the expected `correspondingSource`
   offer and provenance attestation.
5. Uploads the `image@digest` reference as the `container-image-reference`
   artifact, the verification evidence as `container-image-verification`, and
   writes both to the job summary.

The hardened and rootless publish workflows
(`docker-publish-hardened.yaml` and `docker-publish-rootless.yaml`) can only be
started with `workflow_dispatch`; they do not run automatically on pushes,
pull requests, tags, or a schedule.

Pull requests build the image without pushing it and without the verification
job.

The workflow is disabled in a fork until an admin enables it:

```bash
gh workflow enable docker-publish.yaml \
  --repo dmitriy-konovalov/thingatlas
```

After enabling it, the first `push` to `main` publishes the image. To publish
an arbitrary commit that is on a branch or tag, dispatch the workflow at that
ref:

```bash
gh workflow run docker-publish.yaml \
  --repo dmitriy-konovalov/thingatlas \
  --ref <branch-or-tag>
gh run list --repo dmitriy-konovalov/thingatlas --workflow docker-publish.yaml --limit 1
```

A manual dispatch always publishes the `sha-<full commit>` tag; the branch and
semver tags depend on the ref that triggered the run.

The first publish creates the package. Do not let the workflow create it with
`GITHUB_TOKEN`: in this public repository that makes the package public, and
GitHub cannot make it private afterwards. Set a classic PAT with
`write:packages` as the `GHCR_PUBLISH_TOKEN` repository secret before the first
run. The workflow uses it for the registry login; the package is then created
privately.

After the package exists, open its settings and add
`dmitriy-konovalov/thingatlas` under **Manage Actions access** with **Write**
permission. That lets the workflow's `GITHUB_TOKEN` verify and, if the PAT
secret is removed later, keep publishing. The verification job fails if an
anonymous pull of the published digest succeeds.

To grant an external tester access, add the test account under the package's
**Manage access** settings or issue it a classic token with only `read:packages`,
never repository write access.
