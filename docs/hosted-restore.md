# Restore a hosted instance

This procedure recovers a hosted instance from a consistent backup without
returning access that was withdrawn after the backup point. It complements the
[membership revocation journal](hosted-pilot.md#membership-revocation-journal):
the journal stays current while the working database and private files come
from the backup.

The core supplies the recovery gate. The backup job, its storage, and a target
infrastructure run remain operator responsibilities. The first iteration adds no
backup journal, archive manifest contract or per-file checksums to the core.

## Consistent copy

A collection ZIP is a portability export, not an instance backup. Make a
coordinated copy of the working PostgreSQL database and the private file store:

1. Stop or isolate every process that changes the working database or files,
   and wait for running work to finish. For the pilot stand, `docker compose
   stop core` is enough; a deployment uses its normal quiesce procedure.
2. Dump the working PostgreSQL database into the archive.
3. Copy the private file store (the attachment volume or bucket) into the same
   archive.
4. Record the instance ID and the consistent point, the instant the copy
   represents, inside or next to the archive. The core's `cloud.instance_id`
   must stay the same across the backup and the restore.
5. Write the archive to protected storage and store its SHA-256 next to it. The
   set is ready only after both the archive and the checksum are durable.
6. Keep daily sets for 30 days on a separate retention cycle. Backups are never
   exposed to users and never extend access.

Verify the SHA-256 before extracting. A mismatch means the set is not usable:
discard it and choose another set. The checksum protects the archive in storage
and transfer; it cannot detect a file that was already missing or corrupt at the
copy point, which is why the core verifies files again after the restore.

The journal is not restored from the backup. Point the restored core at the
current journal database, with its own independent storage, credentials and
backups.

## Start the restored copy in isolation

Bring the restored database and files up in a separate environment first. Stop
or fence the old writer, then start the core with:

```dotenv
HBOX_CLOUD_RESTORE_BACKUP_ID=<the backup set identifier, at most 255 printable bytes>
HBOX_CLOUD_RESTORE_CONSISTENT_POINT=<RFC 3339 instant of the consistent point>
HBOX_CLOUD_REVOCATION_WRITER_GENERATION=<strictly higher than the last claimed generation>
```

Both restore fields are required together; a partial pair stops startup. The
core applies the journal tail, claims the higher writer generation (which fences
the old process), and prepares the recovery gate before it listens:

- every restored hosted session, token, attachment credential, hosted App key
  and logout receipt is deleted, so a restored cookie or App key returns `401`
  and the user signs in again; self-hosted API keys keep their own restore
  rules;
- every pending or running export is failed, and the export worker stays paused;
- each collection's originals and thumbnails are checked for existence, size and
  collection ownership;
- owned places, item counts and attachment bytes are recomputed in the same
  queries the commercial limits use.

Starting the same backup again is idempotent. Starting a different backup while
an unfinished restore is still unreconciled is refused; finish the open restore
first. A later restore with a new backup ID is allowed after the previous one is
reconciled.

If the journal cannot be reached, startup fails and the instance serves nothing.
A collection the journal cannot verify is closed; other verified collections
remain readable. A committed journal operation whose local apply failed is
retried on the next access, as on an ordinary restart.

## Reconcile current rights

Ordinary access stays closed for an owner until the commercial service delivers
the current snapshot again. An exact replay of the latest revision is enough:
it refreshes the received time, which is compared with the restore start. A
stale delivery or an older archived revision never restores rights.

```bash
curl --fail-with-body \
  -H "Authorization: Bearer $HBOX_CLOUD_SERVICE_TOKEN" \
  https://inventory.example.com/api/service/v1/restore
```

The response reports the phase and each collection's file gate:

```json
{
  "backupId": "daily-2026-12-09T02:00:00Z",
  "consistentPoint": "2026-12-09T02:00:00Z",
  "startedAt": "2026-12-09T04:10:12Z",
  "preparedAt": "2026-12-09T04:10:14Z",
  "reconciledAt": null,
  "phase": "read",
  "queueFailed": 2,
  "collections": [
    {"collectionId": "…", "files": "verified"},
    {"collectionId": "…", "files": "blocked", "reason": "stored file … is missing"}
  ],
  "accounting": [
    {"ownerId": "…", "collectionPlaces": 2, "items": 1742, "attachmentBytes": 918273645}
  ],
  "blockingReasons": []
}
```

During `read`, records of verified collections are readable and writes return
`503`. A collection with `files: "blocked"` serves its records but refuses
attachment and thumbnail downloads with `503`; putting the object back and
retrying the download rechecks that collection and opens it. Collection export
archives follow the ordinary export and access rules instead: a verified
collection's existing archive is still governed by its closure window, and a
deleted or unverified-collection archive stays unreachable. A collection whose
owner is still awaiting snapshot redelivery stays closed through the ordinary
commercial check.

## Open writes

After checking that the commercial service delivered the current snapshot for
every owner and the accounting totals match the operator's records, confirm the
shared reconciliation:

```bash
curl --fail-with-body \
  -X POST \
  -H "Authorization: Bearer $HBOX_CLOUD_SERVICE_TOKEN" \
  -H "Content-Type: application/json" \
  --data '{"backupId":"daily-2026-12-09T02:00:00Z"}' \
  https://inventory.example.com/api/service/v1/restore/reconcile
```

The `backupId` names the set being opened; a request without it is refused so
writes cannot open by accident. The call recomputes the accounting and queue
state before opening writes. It returns `409` with `reconciliationBlocked` and a
list of reasons when:

- a hosted collection does not have exactly one owner membership;
- an export row could not be brought to a terminal state;
- the recomputation itself fails.

Owned places, item counts and attachment bytes are derived from the restored
rows with the same queries ordinary writes use, so there is no separate stored
counter to diverge from them. The blocking findings are the ones that make that
derived accounting or task handling unsafe: a hosted collection without exactly
one owner, or queue work that could not be brought to a terminal state.

Fix the cause and repeat the same request. It is safe to retry; a second
successful call returns the recorded state without moving the reconciled time.
Export processing and derived-file generation resume on the next worker poll.
Only then do writes and data-producing background jobs resume; reads and file
delivery were already open. Journal application and confirmed-deletion cleanup
still run while writes are closed, because they enforce existing restrictions
rather than produce new results.

## What must not come back

The restore is complete only when all of these hold:

- a session or attachment token created before the backup returns `401`;
- an identity disabled in the provider cannot sign in, and its old session is
  rejected;
- a membership removed after the backup is still absent;
- a collection closed, deleted or forbidden after the backup is still closed or
  deleted, with its original closure window rather than a new one;
- an unverified collection is closed, and verified collections keep working
  independently;
- a wrong archive checksum is rejected before extraction.

## Verification

`cd backend && go test ./app/api -run TestCloudRestore -count=1` checks, through
the real router, that restored sessions and attachment credentials return
`401`, a snapshot copied from the backup grants nothing until the commercial
service redelivers it, reads open before writes, a blocked file keeps its
collection's records readable until the object is put back, a broken owner
membership blocks reconciliation, and queued exports are failed before the
worker resumes.

`cd backend && go test ./internal/sys/config -run 'TestValidateCloudRestore|TestCloudRestorePoint' -count=1`
checks the explicit backup identity configuration.

The journal replay, old-writer fencing, interrupted local apply, exact retry and
journal-unavailable behavior are covered by the hosted revocation and lifecycle
tests described in [`hosted-pilot.md`](hosted-pilot.md#verification); run them
with `TEST_POSTGRES_URL` set to a disposable PostgreSQL instance.

## Training run

The reproducible stand is in [`stand/hosted-restore`](../stand/hosted-restore/README.md).
It uses the hosted identity stand's PostgreSQL, independent journal, private
file volume and Keycloak, takes a consistent copy, makes post-backup changes,
restores into a separate database and volume, and checks each phase through the
real HTTPS boundary. It prints the timings and fails when the pilot bounds are
missed:

- ordinary lost changes: at most 24 hours between the consistent point and the
  simulated failure;
- service return: write access open at most 24 hours after the failure was
  declared;
- read and file-open times recorded separately.

The production backup job and a rehearsal on the target infrastructure remain
operator work before the pilot.
