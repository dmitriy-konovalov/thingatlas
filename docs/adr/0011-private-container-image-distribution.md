# Publish the core image as a private OCI package

Status: Accepted for external test deployments

Update 2026-12-18: The automatic publish builds `linux/amd64` only. The
hardened and rootless variant workflows are manual-dispatch only.

External test deployments need the ThingAtlas core server without cloning the
repository or building it locally. The `Docker publish` workflow therefore
publishes one multi-architecture image to the user-scoped GitHub Container
Registry package `ghcr.io/dmitriy-konovalov/thingatlas`. The package is private:
an anonymous pull must fail, and an operator pulls by digest with a credential
that has only package read access.

## Build identity

Each publish builds `linux/amd64` and `linux/arm64` by digest and merges them
into one manifest list. The image carries the full source commit in
`org.opencontainers.image.revision` and in the embedded server build, the
running `GET /api/v1/status` returns it as `build.commit`, and the workflow
publishes a signed provenance attestation for the manifest list and each
platform image. A `sha-<full commit>` tag names the exact source commit;
`main` moves with the branch, a `v*.*.*` tag also publishes the release tags
and moves `latest`, and a daily schedule publishes `nightly`. A rebuild of one
commit can produce a different digest, so deployments pin the digest rather
than a moving tag.

## Verification and access

After publishing, a separate job on a fresh runner without a repository
checkout verifies the result. It requires the anonymous pull to be denied,
pulls the digest with read-only package access, checks both platforms and the
revision label, and starts the image with the hosted configuration against
throwaway PostgreSQL, revocation-journal and SMTP services. It checks the
public status response for the build commit and the expanded
`correspondingSource` offer, verifies the attestation, and stores the digest,
commit, ref, check time and status response as a workflow artifact and in the
run summary. The workflow still runs only after a maintainer enables it in the
fork. The repository must have read access to the private package for this
check; Write access is needed when the same `GITHUB_TOKEN` publishes.

## First publish in a public repository

The source repository is public. A package created by a workflow's
`GITHUB_TOKEN` inherits the repository's public visibility, and GitHub cannot
make a public package private again. The first version is therefore created
with a classic personal access token that has `write:packages`, supplied as the
optional `GHCR_PUBLISH_TOKEN` repository secret. That creates the package
privately. The repository is then added under the package's **Manage Actions
access** with Write permission so `GITHUB_TOKEN` can publish and verify later;
the package keeps its private visibility.

## Consequences

A tester needs a classic personal access token with `read:packages` or an
account granted read access to the package. Publishing no longer depends on
Docker Hub and is not anonymous. The complete source of the exact build stays
public in the repository tree named by `correspondingSource`, and a tagged
release also publishes the Corresponding Source archive described in
[ADR 0004](0004-corresponding-source-offer.md). Deploying a particular stand
and functional acceptance of the core remain separate work.
