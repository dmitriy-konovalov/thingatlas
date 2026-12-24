# Instance restore rehearsal

A reproducible training run for
[the instance restore procedure](../../docs/hosted-restore.md). It runs the
real core under the hosted identity stand's PostgreSQL, independent revocation
journal, private file volume and Keycloak, takes one consistent copy, makes
access changes after the copy, restores into a separate database and file
volume, and checks the result through the real HTTPS boundary.

| Piece | Source (before the copy) | Target (after the restore) |
| --- | --- | --- |
| Working database | `postgres` volume | fresh `<project>-restore-postgres` |
| Private files | `core-data` volume | fresh `<project>-restore-files` |
| Journal | `revocation-postgres`, `revocation-data` | the same current journal |
| Identity | Keycloak realm | the same provider |
| HTTPS | Caddy on `https://localhost:<port>` (`9443` by default) | the same origin |

The source and target run in one `THINGATLAS_IDENTITY_PROJECT` with unique
project-derived volumes; CI assigns a unique project, HTTPS port and gateway
port per job/run so a rehearsal can run beside another identity or restore job.
`down.sh` removes only the resources of its own project.

The source core is stopped while the copy is taken and is fenced by the
journal's writer generation before the target serves traffic. The source
database and file volume are left untouched, so the rehearsal also proves that
the restored set is a real copy rather than the live data.

## Usage

```bash
stand/hosted-restore/run.sh
# Keep the stacks for inspection:
RESTORE_KEEP=1 stand/hosted-restore/run.sh
stand/hosted-restore/down.sh
```

Prerequisites are the same as the hosted identity stand: Docker Compose,
Node 24 with the frontend dependencies installed, and Playwright Chromium. The
`!reset` volume override needs Docker Compose 2.24 or newer.

`run.sh` prints the measurements and exits non-zero when either pilot bound is
missed:

- ordinary lost changes (`failureAt - consistentPoint`) at most 24 hours;
- write access reopened at most 24 hours after the failure was declared.

Read and file-open times are recorded separately. The real run is much shorter;
the check exists so a later simulation can scale the intervals.

## What the scenario checks

1. **Consistent copy.** The core is stopped, the PostgreSQL dump and the
   private files are packed into one archive, and a SHA-256 is written next to
   it. A copy with one appended byte is rejected before extraction.
2. **Post-copy restrictions.** Collection B is closed by the operator, the
   owner gives up the export window, the operator confirms final deletion, a
   member is removed from collection A with an idempotency key, and the
   provider disables that identity.
3. **Old writer fencing.** After the target claims a higher journal writer
   generation, a core started with the previous generation is refused.
4. **Restored sessions.** Both storage states saved before the copy return
   `401`; only a new provider sign-in works.
5. **Rights.** The snapshot copied from the backup grants nothing until the
   commercial service redelivers its latest revision. Reading collection A only
   opens after that redelivery; a second owner's collection D, whose snapshot is
   not redelivered, stays closed in the same run.
6. **Deleted and revoked access.** Deleted collection B is not listed and its
   endpoint is closed. The disabled identity cannot sign in; re-enabled, it
   still does not have the removed membership or read access to A.
7. **Files.** Collection C's row survives while its object is deleted from the
   restored volume. C's records are readable, its file download returns `503`,
   and collection A's file is delivered normally.
8. **Phases.** Writes return `503` after reads and files are open. The service
   reconciliation opens them; the same request is safe to repeat.
9. **Journal and queue.** The journal replay keeps B closed/deleted and the
   membership removal; queued exports are failed before the worker resumes.

## Limits and trust

This is a local approximation, not a deployment. The target database and file
volume are separate containers and volumes on one host; a deployment needs
separate failure domains, credentials and backups. Keycloak, PostgreSQL and the
playback credentials are test-only. The scenario verifies the journal's
confirmed restrictions through the real replay; the focused Go tests cover a
failure between a journal write and its local apply, an exact retry and an
unavailable journal.

The commercial service is simulated by delivering the same v1 snapshot through
the real service endpoint.
