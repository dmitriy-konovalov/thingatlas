# Pilot readiness stand

A reproducible run of the public hosted core on the pilot configuration profile:
real Keycloak, PostgreSQL, the independent revocation journal, private file
storage, Mailpit and the HTTPS boundary. It uses the hosted identity stand as the
profile and adds the checks that are not part of the identity, restore or
commercial-contract suites:

- an independent Chromium client for search, a stored photo, growth limits and
  closure/final deletion through the public HTTPS interface;
- a Go load generator that signs in independent identities through the provider,
  delivers one commercial snapshot per owner, seeds the pilot profile and
  measures list, search and save p95 while a second collection uploads
  attachments and builds an export;
- the Corresponding Source offer of the exact running build;
- an optional restore rehearsal and the ordinary self-host regression suites.

Everything is stand-only test data. Nothing talks to a real subscription
provider, payment service or production identity provider.

## Usage

```bash
stand/hosted-readiness/run.sh
READINESS_PROFILE=full stand/hosted-readiness/run.sh
READINESS_RESTORE=1 READINESS_SELF_HOST=1 stand/hosted-readiness/run.sh
READINESS_KEEP=1 stand/hosted-readiness/run.sh   # keep the stack for inspection
```

Prerequisites are the same as the hosted identity stand: Docker Compose, Go,
Node 24 with frontend dependencies, and Playwright Chromium.

`run.sh` resets the stand, starts it, runs the steps and writes:

- `.runtime/readiness.md` — human-readable result per acceptance criterion;
- `.runtime/readiness.json` — the same data as JSON;
- `.runtime/load.json` — the load profile measurements;
- `.runtime/artifacts` — diagnostics on failure.

The run exits non-zero when a required step fails or a measured p95 exceeds one
second. A default smoke run does not execute the opt-in restore and self-host
steps; the report marks them as not run and does not claim complete readiness.

## Steps

| Step | What it checks |
| --- | --- |
| `identity` | The existing hosted identity scenario: sign-out from either client, global IdP revocation and block, commercial pause in an open tab, addressed invitations and cross-collection isolation. |
| `core` | First and additional collection creation, inventory search, an uploaded photo and its authorized download, exact commercial replay/stale/conflict, a failed delivery followed by a fresh revision, a user token that cannot deliver, the retired per-collection `activity` route, a reduced item limit without data loss, a fresh enabled revision restoring access within the measured minute, and closure/deletion while another collection survives. |
| `load` | The pilot profile: identities, households, items and original attachment bytes, list/search/save p95 at concurrency, while another collection uploads and exports. |
| `queue` | The focused export-queue tests: one unfinished export per collection, waiting-queue saturation, parallel admission and worker recovery. |
| `source` | `GET /api/v1/status` offers the Corresponding Source of the exact build commit. Set `READINESS_SOURCE_ARCHIVE` to also verify a release archive. |
| `restore` | Optional: the [instance restore rehearsal](../hosted-restore/README.md), including revoked and deleted access after recovery. |
| `self-host` | Optional: the ordinary backend and frontend suites. |

## Load profiles

`smoke` is the default for a quick local check: 2 households, 5 identities, 100
items and 8 MiB of attachments per household. `full` uses the pilot profile:
20 households, 50 identities, 1 000 items and 1 GiB of original attachments per
household, around 10 concurrent clients.

The generator counts every item saved, including archived ones, and every
distinct original blob. Derived previews are not counted separately. Attachments
are uploaded as ordinary originals, one per item, so the byte total is repeated
per collection as the quota requires.

The full profile writes about 20 GiB of originals across the 20 households.
Give the Docker VM at least 30 GiB of free space (`docker system df`, then remove
unused test volumes or images if needed). The smoke profile needs only a few
hundred MiB.

## What the stand does not prove

- The external subscription producer's pending-confirmation, one-minute
  application and five-minute alert policy. The core records and applies a
  delivery before acknowledging it; those producer timings are measured by the
  operator's tooling.
- A production backup job, its retention, or a failure domain separate from the
  working host. The restore rehearsal is a local approximation; see its README.
- That the stand's local certificate, Mailpit or plaintext PostgreSQL are
  production configurations. They are documented limitations of the identity
  stand.
