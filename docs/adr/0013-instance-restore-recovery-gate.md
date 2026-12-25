# Gate a restored instance until access is verified

Status: Accepted for the hosted SaaS

A working-copy restore is an explicit operator action, not something the core
can infer from the data. The operator restores the coordinated PostgreSQL dump
and private files, starts the core with the backup identity and consistent
point, and points it at the current independent journal with a higher writer
generation. The first start records that provenance in the working copy and
prepares the recovery gate before the server accepts traffic.

> [ADR 0024](0024-offline-write-queue.md) extends this gate for offline writes:
> a restore rotates the independent-journal replay epoch before writes open so
> commands from the restored-away generation are not replayed. The gate and
> procedure otherwise remain unchanged.

## What the restored copy must not trust

- **Sessions and derived credentials.** The restored copy contains sessions and
  attachment tokens that may have been revoked after the backup. The first
  start deletes every hosted session, every token row, every hosted App key and
  the delivered back-channel logout receipts. A restored cookie or App key
  returns `401`; the user signs in again and the provider answers the new
  session's introspection. Self-hosted API keys keep their own restore rules.
- **Commercial rights.** A snapshot row copied from the backup proves what the
  producer said at the backup point, not what it says now. A snapshot is usable
  only when its `received_at` is not before the restore's `started_at`. An exact
  replay of the latest revision refreshes `received_at`, so the commercial
  service reconciles by retrying its latest intended snapshot. A stale delivery
  never confirms rights.
- **Queued work.** Export jobs started against the lost copy may belong to a
  deleted collection or a revoked session, or may have a half-written artifact.
  Preparation fails every pending and running export. Background export work
  stays paused until reconciliation, and a retry is a new explicit request.
- **Files.** The archive checksum protects storage and transfer, not a file that
  was already missing or corrupt when the copy was made. Preparation verifies
  every original and thumbnail row in each collection: the key must belong to
  that collection, the object must exist, and a recorded size must match. A
  failed collection keeps record reads but refuses file delivery. A later file
  access rechecks that collection, so restoring the object heals delivery
  without a restart.

## Phases

Reads and writes open at different times:

1. **Read.** After preparation, the ordinary verified-collection checks apply.
   An owner whose current snapshot has not been redelivered stays closed, as
   does a collection the journal cannot verify. Reads do not start exports or
   other background work.
2. **Files.** File delivery opens per collection only after its objects were
   verified. A mismatch closes files for that collection and does not block
   record reads of the same or another collection.
3. **Write.** The operator confirms the shared accounting and queue
   reconciliation with `POST /api/service/v1/restore/reconcile`, naming the
   restored backup. The call recomputes owned places, items and attachment
   bytes in the same queries the commercial limits use and fails any remaining
   unfinished export. Because that accounting is derived live, the blocking
   findings are structural: a hosted collection without exactly one owner
   membership, or a queue row that cannot be brought to a terminal state.
   Each is returned as a reason. Data-producing background work stays paused;
   journal application and confirmed-deletion cleanup continue because they
   enforce existing restrictions. An exact retry is safe.

`GET /api/service/v1/restore` reports the phase, per-collection file gate,
recomputed accounting and blocking reasons. The journal remains unchanged by
the gate: its replay still fences the old writer and reapplies closures,
deletions, membership revocations and invitation use before the gate is
prepared.

## Stream order on replay

The revocation and lifecycle streams have independent positions, so a replay
applies them in a fixed order: lifecycle first, revocation last. An invitation
acceptance replay can restore the membership it created, including on a copy
taken before the acceptance finished; the later revocation then removes that
exact membership incarnation. Applying the revocation first would let the
acceptance replay recreate a membership that was removed after the backup.
Ownership is never removable by the revocation stream, and a newer membership
incarnation is never deleted by an older revocation.

## Consequences

A restore always requires the explicit backup identity, even for a training
run. Starting the restored copy without it is an operator error that the core
cannot detect; the backup instructions require it. The gate adds one small
table, one startup pass over collection files, and a write middleware; it does
not add a backup service, a manifest contract or per-file checksums, which stay
outside the first iteration. The recovery run is sufficient for
[#17](https://github.com/dmitriy-konovalov/thingatlas/issues/17); the production
backup job, retention and target-infrastructure run remain infrastructure work.
