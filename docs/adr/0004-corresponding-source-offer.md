# Offer the Corresponding Source from the hosted build

Status: Accepted for the paid pilot

Hosted mode requires `HBOX_CLOUD_CORRESPONDING_SOURCE_URL`, an HTTPS URL
template containing `{commit}`. The running build expands it with the version
and full commit injected at build time and publishes the result as
`correspondingSource` in the unauthenticated `GET /api/v1/status` response. The
web client renders the offer on the sign-in and account-recovery screens and on
the profile page of the signed-in application, independently of collection
subscription activity. On the profile the offer is the last block, after the
account deletion action. The profile is ordinary core navigation: it stays
reachable without a collection, while a collection is closed, and while its
commercial rights are inactive, so a hosted user who signs in directly to the
core can find the offer without visiting an external cabinet. The signed-in
footer no longer repeats the offer; the public status field remains its single
source of truth. Cloud startup rejects a build whose commit is absent or the
local placeholder `HEAD`/`local`, so the offer cannot point at an unknown
revision.

Every tagged release builds `thingatlas-corresponding-source-<version>-<commit>.tar.gz`
from the same commit with the release binary and image. The archive contains
the complete repository, including the hosted integration code, dependency
locks, Dockerfile, Taskfile, and build instructions, plus a manifest and SHA-256
checksum. The verification script compares an archive with a live
`GET /api/v1/status`, requiring the manifest, the running build, and its source
offer to name the same version and commit.

## Rationale and consequences

AGPLv3 section 13 requires the network service to offer the Corresponding Source
of the deployed version, free of charge. A signed-in hosted user may reach the
core directly through the identity provider without visiting the external
cabinet, so the core itself must keep the offer discoverable. The profile page
is ordinary core navigation and is not gated by a collection, a subscription or
a collection role; the footer duplicated the offer without adding a discovery
path for that case. A configurable link alone could drift from the build, so the
template must contain the commit and the process refuses to start a hosted build
without one. The release archive carries build and installation material so a
recipient can build a self-hosted instance using only public dependencies; no
ThingAtlas commercial service is involved.

Self-hosted installations are unchanged: the config is optional outside cloud
mode and the status response omits the offer. Landing pages, subscription
portals, billing, and operator tooling remain separate deployments, and this
offer does not determine their licensing status.
