# AGPLv3 notices for ThingAtlas

ThingAtlas is a modified version of HomeBox. This page records how the
ThingAtlas core meets the notice and whole-work licensing requirements of
AGPLv3 section 5, where the notices are published, and which artifacts carry
them. The [NOTICE](../NOTICE) file is the authoritative notice; the complete
license text is in [LICENSE](../LICENSE).

## Modified work and date

ThingAtlas is a derivative of [HomeBox](https://github.com/sysadminsmedia/homebox).
The first ThingAtlas-specific commit is
`d2fa312196cd9a4723f87c53bc3903ea6f775a14`, dated 2026-12-02. That commit is the
first child of the last upstream HomeBox commit imported into this repository,
so the date is recoverable from ordinary Git history:

```bash
git show -s --format='%H %cs %s' d2fa312196cd9a4723f87c53bc3903ea6f775a14
# d2fa312196cd9a4723f87c53bc3903ea6f775a14 2026-12-02 docs: configure repository agent skills
git rev-list --parents -n1 d2fa312196cd9a4723f87c53bc3903ea6f775a14
# d2fa3121... 1fd28822...
```

The notice keeps the original HomeBox attribution and license text. It states
that ThingAtlas, including the optional hosted integration code in this
repository, is released under AGPLv3 as a whole.

## Section 7 additional terms

No additional terms under AGPLv3 section 7 currently apply to the ThingAtlas
core. A repository search finds no per-file additional terms, no non-permissive
terms stated in a notice, and no separate section 7 document. Third-party
materials keep their own licenses; those are not additional terms applied by
ThingAtlas to the core.

If additional section 7 terms are adopted later, they must be added to
[NOTICE](../NOTICE) and this page must be updated. The container and archive
checks below fail if the notice no longer states the section 7 position.

## Where the notices are published

| Artifact | Contents | Check |
| --- | --- | --- |
| Source tree | `LICENSE`, `NOTICE`, and [this page](licensing.md) at the repository root | `.github/scripts/verify-license-notices.sh` |
| Corresponding Source archive | The complete repository at the release commit, including `LICENSE` and `NOTICE` | `.github/scripts/corresponding-source.sh --verify ARCHIVE` |
| GoReleaser binary archives | `LICENSE` and `NOTICE` next to the platform binary | The release workflow checks every `.tar.gz` and `.zip` before upload |
| Core container images | `/app/LICENSE` and `/app/NOTICE` | The image verification job checks a published image |
| Frontend bundle | Not a separate distribution of the core; covered by the repository and archive notices | The source archive contains the frontend source and lockfile |

The source archive is built with `git archive` from the same commit as the
release, so it always contains the notices that are in that commit.
`CORRESPONDING_SOURCE.md` and `SOURCE_MANIFEST.json` inside the archive point to
`LICENSE` and `NOTICE`.

## Verification

Run the repository checks locally:

```bash
./.github/scripts/verify-license-notices.sh
```

Build and verify a Corresponding Source archive from a commit:

```bash
./.github/scripts/corresponding-source.sh --commit HEAD --output dist
```

Check an archive with the same checker:

```bash
./.github/scripts/verify-license-notices.sh --archive ARCHIVE
```

Check a published image without a repository checkout:

```bash
./.github/scripts/verify-license-notices.sh --image-only --image IMAGE@sha256:DIGEST
```

Manual extraction from an image is described in
[container image verification](container-image.md#license-notices-in-the-image).

The publish workflows pull the published image by digest and run the same
`--image-only` check for the default, rootless, and hardened variants. Archives
built before the notices were added fail the archive check; that is intentional
because those builds do not meet section 5.

## Boundary with external services

Landing pages, subscription portals, billing, operator tooling, and other
external systems are separate deployments. Their separate repositories and
deployments do not by themselves determine whether they are separate works or
how they are licensed. The notices cover the ThingAtlas core in this
repository. The boundary analysis is recorded in issue #4, issue #6, and
[ADR 0004](adr/0004-corresponding-source-offer.md); the source offer itself is
implemented separately.
