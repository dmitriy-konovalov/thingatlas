# Offer the Corresponding Source from the hosted build

Status: Accepted for the paid pilot

Hosted mode requires `HBOX_CLOUD_CORRESPONDING_SOURCE_URL`, an HTTPS URL
template containing `{commit}`. The running build expands it with the version
and full commit injected at build time and publishes the result as
`correspondingSource` in the unauthenticated `GET /api/v1/status` response. The
web client renders the offer on the sign-in and account-recovery screens and in
the signed-in application chrome, independently of collection subscription
activity. Cloud startup rejects a build whose commit is absent or the local
placeholder `HEAD`/`local`, so the offer cannot point at an unknown revision.

Every tagged release builds `thingatlas-corresponding-source-<version>-<commit>.tar.gz`
from the same commit with the release binary and image. The archive contains
the complete repository, including the hosted integration code, dependency
locks, Dockerfile, Taskfile, and build instructions, plus a manifest and SHA-256
checksum. The verification script compares an archive with a live
`GET /api/v1/status`, requiring the manifest, the running build, and its source
offer to name the same version and commit.

## Rationale and consequences

AGPLv3 section 13 requires the network service to offer the Corresponding Source
of the deployed version, free of charge. A configurable link alone could drift
from the build, so the template must contain the commit and the process refuses
to start a hosted build without one. The release archive carries build and
installation material so a recipient can build a self-hosted instance using
only public dependencies; no ThingAtlas commercial service is involved.

Self-hosted installations are unchanged: the config is optional outside cloud
mode and the status response omits the offer. Landing pages, subscription
portals, billing, and operator tooling remain separate deployments, and this
offer does not determine their licensing status.
