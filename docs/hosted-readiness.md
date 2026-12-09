# Verify the hosted pilot profile

The readiness run confirms the public core on one pilot configuration profile,
with independent test clients and the documented interfaces. It complements the
focused race and contract tests: those drive the router in-process, while this
run crosses the real HTTPS boundary, a real Keycloak, PostgreSQL, the separate
revocation journal and private file storage.

The reproducible stand is in
[`stand/hosted-readiness`](../stand/hosted-readiness/README.md). This page
records the profile, what each check covers and the result of the run.

## Profile

| Piece | Value |
| --- | --- |
| Core | Production image built from the checked-out commit, hosted mode |
| Identity | `quay.io/keycloak/keycloak:26.8.2` with the stand's realm |
| Database | PostgreSQL 17 |
| Revocation journal | A separate PostgreSQL instance and volume |
| Files | Private file volume; downloads only through the authorized path |
| HTTPS | Run-local CA in front of the core |
| Mail | Mailpit with STARTTLS and accept-any credentials |
| Scale | 20 households, 50 identities, about 10 concurrent clients, 1 000 items and 1 GiB of originals per household |
| Commercial delivery | A v1 snapshot delivered through the public service route; no payment or subscription provider |

The external subscription producer, landing page, subscription cabinet, payment
integration and operator tooling stay outside the core. The stand replaces them
with the documented HTTPS interfaces.

## Run

```bash
stand/hosted-readiness/run.sh
READINESS_PROFILE=full stand/hosted-readiness/run.sh
READINESS_RESTORE=1 READINESS_SELF_HOST=1 stand/hosted-readiness/run.sh
```

The full run is the pilot profile. The default smoke profile exists for a quick
local check. Results are written to
`stand/hosted-readiness/.runtime/readiness.md` and `.runtime/readiness.json`.
The run fails when a check fails or a measured p95 exceeds one second.

## What each check covers

- **Identity scenario.** Sign-in through Keycloak, sign-out from either client,
  global revocation and block without back-channel delivery, a commercial pause
  in an open tab, addressed invitations through the cabinet round trip, and
  cross-collection isolation. The Go suite additionally covers the exact
  five-minute session lease boundary with a controlled clock.
- **Core scenario.** First and additional collections, inventory search, an
  uploaded photo and its authorized download, exact snapshot replay, a stale
  revision, a same-revision conflict, a failed delivery followed by a fresh
  revision, a user token that cannot deliver, the retired per-collection
  `activity` route, a reduced item limit that keeps data readable, a fresh
  enabled revision that restores access within the measured minute, and closure,
  early deletion confirmation and final deletion while another collection
  survives.
- **Load.** Identities sign in through the provider. Each owner receives a
  commercial snapshot, then the run seeds items and original attachments and
  measures list, search and save p95 at the profile's concurrency. A second
  collection uploads attachments and builds an export during the measurement.
  The stand configures `HBOX_EXPORTS_RUNNING=1` and `HBOX_EXPORTS_WAITING=10`;
  the background load observes accepted exports and queue rejections, and the
  focused export-queue tests cover saturation and one unfinished export per
  collection.
- **Corresponding Source.** `GET /api/v1/status` must offer the source of the
  exact build commit. Set `READINESS_SOURCE_ARCHIVE` to verify a release
  archive with `.github/scripts/corresponding-source.sh --verify`.
- **Restore (optional).** The [instance restore rehearsal](../stand/hosted-restore/README.md)
  takes a consistent copy, changes access after the copy, restores into an
  isolated database and file volume, and checks that revoked membership,
  closed collections, deleted data and old sessions do not return.
- **Self-host (optional).** The ordinary backend and frontend suites.

## Boundaries

The core leaves the database connection pool to the SQL driver defaults. Size
PostgreSQL's `max_connections` for the real request concurrency: the pilot's
"about ten concurrent users" is not the same as ten in-flight requests, because
one screen issues several API calls at once.

The core applies a snapshot and acknowledges it only after the record is
durable. The producer's pending-confirmation display, one-minute application
target and five-minute operator alert are measured by the external tooling, not
by the core. The restore rehearsal is a local approximation; the production
backup job, its 30-day retention and an independent failure domain remain
operator work. See [`hosted-pilot.md`](hosted-pilot.md) and
[`hosted-restore.md`](hosted-restore.md) for the deployment and recovery rules.

## Result

Recorded on 2026-12-09 from commit `9d02a02e3512ab22003c4714bc3f72078afd8f60`
with the readiness stand on the same branch:

| Check | Result |
| --- | --- |
| Hosted identity scenario | passed (5 browser scenarios) |
| Pilot core scenario | passed (5 scenarios; a fresh revision restored access after 9 ms) |
| Full load profile | passed: 50 identities, 20 households, 20 000 items, 20 GiB of originals, concurrency 10 |
| Server p95 | list 99.7 ms, search 212.9 ms, save 105.6 ms (target at most 1 000 ms) |
| Background collection | 40 uploads with 0 errors; 2 exports accepted and 2 queue rejections |
| Corresponding Source offer | passed; the offer named the exact build commit |
| Restore rehearsal | passed; 0.002 h of ordinary changes lost, writes open 0.004 h after the declared failure |
| Self-host browser suite | passed (3 scenarios; 6 existing conditional skips) |
| Self-host backend suite | passed except `TestActivationListenerReturnsUnixSocket`, which is macOS-only: its temporary unix-socket path exceeds the platform limit and the Linux CI runner passes it |

These latency figures are from one host and are not a benchmark across
machines. The run fails if list, search or save p95 exceeds one second. The
load step itself, including seeding, took 161 seconds.

The first full attempt drove ten times the intended concurrency because of a
defect in the first version of the load generator, fixed before the recorded
run; it exhausted PostgreSQL's default connection limit. A later attempt met a
temporary disk limit inside the Docker VM and was rejected. Neither attempt is
part of the result, but they are why the boundaries below call out database
connection sizing and free disk space.
