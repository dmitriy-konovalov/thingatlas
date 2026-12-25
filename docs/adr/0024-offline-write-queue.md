# Queue domain commands for offline collection edits

Status: Accepted
Date: 2026-12-25
Issue: [#241](https://github.com/dmitriy-konovalov/thingatlas/issues/241)
Map: [#240](https://github.com/dmitriy-konovalov/thingatlas/issues/240)

This decision revises the read-only rule of
[ADR 0022](0022-offline-collection-copies.md) for a collection prepared for
offline writes. The rest of ADR 0022 remains in force: the snapshot and file
routes, typed access outcomes, local copy lifecycle, backup kit and absence of
background rights keep their decisions and contract. The normative protocol
is the [offline PWA contract v1](../offline-pwa-v1.md#offline-writes).

## Context

The existing offline PWA map (#169, ADR 0022) deliberately kept a local copy
read-only: an expired lease, temporary refusal, revocation or mobile connectivity
could make an offline mutation unsafe to apply later. The offline write map
(#240) requires users to create, edit, move, duplicate, delete and attach
records without a network and immediately see their changes. It also requires
the server and client teams to work in parallel from one contract, while every
ordinary online REST request, hosted MCP call and import continues to write
the same collection.

The risks are not solved by queueing HTTP requests. A replayed `POST` can create
a second record or a second file charge; two queues and an online edit can
overwrite each other; a data rollback can remove the receipt of a committed
command, making a retry look new; and a new membership incarnation must not be
used to deliver changes created under the previous membership. The client also
needs to distinguish "saved on this device" from "accepted by the server"
without rolling the UI back or showing a deleted or conflicting value as
applied.

## Decision

1. **Keep a durable domain-command queue in IndexedDB, separate from the
   confirmed snapshot and from file blobs.** A write-prepared copy overlays
   pending operations and confirmed command results on the last complete
   server snapshot. A copy becomes write-prepared only after validating and
   publishing a fresh snapshot with `write.contractVersion: 1`, the current
   `instanceEpoch`, membership incarnation and state revision. Old snapshots,
   migrated copies, snapshots from an older server and copies whose write
   metadata is unsupported remain readable but cannot write. Local records use
   client-generated UUIDs; the server assigns auto-numbered asset IDs. Saving
   an operation, its local effect and any new local file metadata is one
   IndexedDB transaction, so quota or transaction failure reports no success.

2. **Send domain commands to one offline command route; leave REST, MCP and
   import unchanged.** Supported edits in a write-prepared collection use a
   persisted command with a stable `commandId`, immutable content and atomic
   preconditions. A command names field changes and addressed tag/custom-field
   operations instead of resending a whole stale record. The server checks
   current record values/versions under the same database transaction that
   applies the change, so writes from REST, hosted MCP, imports, other tabs and
   online devices are all visible to the check. Independent fields merge; a
   changed field, missing record/dependency, cycle or rule violation returns a
   conflict with current authoritative values and no partial write for that
   command. Bulk actions are explicit per-record commands grouped by a batch
   ID, so each selected record has its own result and selection never grows
   after the user froze it. `snapshotVersion` and the device clock are never
   record versions.

3. **Commit one business change and one command receipt atomically, and keep
   the safe replay window explicit.** The receiving server records the command
   ID, canonical content hash, result and post-commit state revision in the
   same transaction as the business change. Repeating the same ID and content
   returns the recorded result without a second effect; reusing an ID for
   different content is refused. Receipts are replayable for a bounded
   server-side window (default 30 days from acceptance). After that window the
   server keeps a closed tombstone and returns `command_outcome_unknown`
   instead of executing the command as new. A command that has not received a
   confirmed result stays on the device until the user resolves it; the client
   never deletes an operation because of its age or its phone clock.

4. **Close old replay generations after a rollback.** The server tags write
   bases, snapshots and command receipts with an `instanceEpoch`. A hosted
   instance restore rotates that epoch in the independent journal before
   writes open, so commands from before the restore return
   `command_outcome_unknown` even when the restored working database has no
   receipt for them. Hosted operators also get an idempotent service action to
   rotate the epoch after any supported data rollback. Self-host accepts
   commands only when the working database epoch matches an open marker file
   outside the database backup scope; after restoring data the operator runs
   the documented rotate procedure before enabling offline writes. An
   arbitrary full-volume rollback cannot be detected by any server, and this
   decision does not claim to detect it.

5. **Treat file bytes as a separate idempotent transfer bound to a command.**
   Command metadata and local blobs are stored separately. Adding a blob-backed
   attachment is one idempotent multipart command with the client-generated
   attachment ID, declared size and SHA-256; the server receives into staging,
   verifies the complete body, rechecks access and limits, and only then
   commits the visible row and blob together. An interrupted upload never
   publishes a partial attachment; a retry does not create a second row, file
   or quota charge. Duplicating a record copies server-side files even when the
   device never downloaded their bytes; locally such copied files appear as
   visible not-downloaded placeholders until their metadata/IDs are confirmed
   and files are fetched or opened.

6. **Keep access outcomes, session and membership barriers, and user choices
   authoritative.** Expired or unverified sessions pause the queue and keep it
   for the same user; temporary refusals hide the copy together with the queue
   and preserve both; a confirmed final loss of access deletes both; an explicit
   sign-out or disabling offline asks the user to confirm deletion of the
   unsubmitted count. A command already sent or accepted is not undone by
   local deletion or write revocation. A new membership incarnation stops the
   old queue rather than sending it: the user may explicitly transfer only
   allowed still-existing operations onto a fresh snapshot under the new
   membership, with new command IDs; deletes, moves, bulk actions and uncertain
   old creations are not silently transferred. There is no automatic age
   expiry and no background sync beyond the foreground sending of the open
   PWA already permitted by ADR 0022.

7. **Record the contract as shared, executable examples.** The contract
   defines the closed operation matrix, snapshot/record versions, command and
   result formats, dependencies, access and file transfer rules, failure
   scenarios and observable checks. The shared fixture
   [`docs/contracts/offline-write-v1.examples.json`](../contracts/offline-write-v1.examples.json)
   is the common small example set for server and client tests; both sides
   implement against it and the contract's versions of the same concepts.
   QR/AR label printing remains available offline only for confirmed records;
   invitations, access management, imports, full-inventory wipe, exports/backup
   kits and notification settings stay online.

## Rationale and consequences

**Why domain commands rather than queued REST.** REST endpoints and their
success codes describe an online request, not a durable intent with stable
record IDs, addressed field preconditions, dependencies, per-record bulk
results and replay receipts. Wrapping REST in the service worker cannot atomically
check preconditions with the write, cannot return typed conflicts, and would
leave MCP and imports outside the conflict check. Domain commands reuse the
same repository/service validation rules but enter through one transactional
path for offline-originated work.

**Cost.** The working database gains command receipt/tombstone rows, collection
state revisions and record-version computation; the client gains IndexedDB
queue, overlay and migration modules. Snapshots are larger because they carry
versions, write bases, templates and maintenance entries. A full metadata
snapshot remains the sync mechanism; this decision does not add deltas.

**Boundaries that remain.** The server is still the only authority for access
and ordinary writes. A device cannot learn about revocation, deletion,
consent or a restore while disconnected; the existing ADR 0022 visibility and
typed-outcome rules still govern what it may display. The replay window and
epoch barrier prove only what the deployment's receipt store and restore
procedure can prove; operators who restore data outside that procedure must
rotate the epoch explicitly or accept that old commands may be reported as
unknown. Deleting a queued command or clearing browser storage cannot undo a
server effect that was already committed.

**Related decisions.** ADR 0008's revocation journal and ADR 0012's lifecycle
journal remain the authority for membership incidences and deletion; this
decision adds the epoch/rotation rule to the restore recovery gate in ADR 0013.
ADR 0009, ADR 0017, ADR 0007, ADR 0005 and ADR 0020/0021 rules still apply to
every command transaction and every file upload. ADR 0023's
`collection.legacyLabelOrigins` remains in the snapshot; it is not writable by
offline commands.
