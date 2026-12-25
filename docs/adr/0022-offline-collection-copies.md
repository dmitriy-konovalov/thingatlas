# Keep an explicit offline collection copy in IndexedDB

Status: Accepted
Date: 2026-12-21
Issue: [#170](https://github.com/dmitriy-konovalov/thingatlas/issues/170)
Map: [#169](https://github.com/dmitriy-konovalov/thingatlas/issues/169)

> The snapshot's `collection` object later gains `legacyLabelOrigins` in
> [ADR 0023](0023-collection-import-and-legacy-label-origins.md); the rest of
> this decision is unchanged.
>
> The read-only write prohibition in decision 4 is revised for a write-prepared
> collection by [ADR 0024](0024-offline-write-queue.md) and the
> [offline writes section](../offline-pwa-v1.md#offline-writes) of the
> contract. The rest of this decision, including access outcomes, file reads,
> the backup kit and the absence of background rights, remains in force.

## Context

The offline PWA map (#169) lets a user choose collections for offline reading on
hosted and self-hosted ThingAtlas. After one download the installed PWA must
open without a network, show cards, locations, search, QR/AR results and saved
attachments. When connectivity returns, the open PWA checks current rights and
updates the copy automatically. This is the first task of the map: the
architecture and testable contract, without product code.

Three different things are easy to confuse:

- an **offline collection copy** is data and files of one chosen collection kept
  on the device for reading;
- a **collection snapshot** is the consistent server answer about that
  collection at one moment, used to build or refresh the copy;
- an **independent backup kit** is a CSV or a ZIP with a CSV and explicitly
  selected originals downloaded by the user for use outside the PWA.

The existing collection export keeps its own contract: a queued ZIP archive of
the collection for portability, with the owner's closure export window
exception from [ADR 0007](0007-owner-commercial-snapshots.md). A backup kit is
not that archive, and an offline copy is neither of them.

The current server middleware matters for the decision. Hosted `/api/v1`
responses carry `Cache-Control: no-store`; self-hosted responses advertise
`X-ThingAtlas-Offline-Cache: allowed` for the existing NetworkFirst service
worker cache. Hosted sessions are bounded by the 300-second access lease and
an absolute 90-day lifetime in [ADR 0009](0009-hosted-session-revocation.md).
Membership revocations are journaled in [ADR 0008](0008-durable-membership-revocations.md),
final deletion is banned in the lifecycle journal in
[ADR 0012](0012-final-collection-and-account-deletion.md), and a restored copy
is fenced by [ADR 0013](0013-instance-restore-recovery-gate.md). Repeat
personal-data consent closes authenticated work with `403` codes
`personal_data_consent_required` or `personal_data_consent_unavailable` while
keeping the session in [ADR 0017](0017-hosted-personal-data-consent-gate.md).
Ordinary collection access also requires the owner's fresh commercial scope,
membership and an active, non-closing collection. Current generic `401`/`403`
answers do not tell a client whether access is temporarily suspended, finally
lost or merely unverified, so the new contract defines typed outcomes.

## Decision

1. **Use one batch read of one explicitly named collection, not an HTTP cache
   or a delta protocol.** A new read-only route returns the collection's
   consistent snapshot at one database read point: collection metadata, all
   entities needed for cards, the database search fields, locations and the
   location tree, tags, entity types and custom fields, plus attachment
   metadata. The collection ID is explicit in the route; there is no default
   collection and no `tenant` query switch. The server stores no snapshot and
   starts no job for it. Files are not embedded in the snapshot; their bytes
   are fetched separately by stable file ID from a second new route.
   `snapshotVersion` identifies the captured snapshot for the client but is not
   an authorization token, an entitlement or an expiry. The exact fields,
   routes and rules are in the [offline PWA contract v1](../offline-pwa-v1.md).

2. **Store the offline collection copy in IndexedDB.** Structured snapshot data
   and downloaded file blobs live in an explicit, application-managed,
   per-user and per-collection store. The snapshot response and file responses
   keep `Cache-Control: no-store` in hosted and self-hosted modes and never
   advertise `X-ThingAtlas-Offline-Cache`; the service worker does not cache
   them. The existing self-hosted API runtime cache is unchanged but is not the
   offline copy and is not used by it. The PWA writes a new snapshot and its
   selected files into staging storage and atomically replaces the previous
   complete copy only after the update succeeds, so an interrupted update,
   browser restart or lost network leaves the last complete copy usable. All
   available thumbnails are saved by default; originals are selected by
   attachment type and individually. Readiness of data and files is shown
   separately. Disabling a type frees its unselected files while preserving
   individually selected files; disabling offline for a collection deletes the
   copy. There is no artificial expiry for a local copy: only the user's
   actions, an explicit temporary refusal (which hides it until confirmed
   restoration), an explicit final loss of access (which deletes it), a user
   change or browser storage eviction remove or hide it. There are no
   background sync, periodic sync, push or other new background rights in this
   decision.

3. **Keep the last complete copy through network loss and unknown answers, but
   keep the boundary of offline availability explicit.** A device cannot know
   about a server-side membership revocation, deletion, consent request or
   access pause until it next reaches the server. Therefore a local copy may
   remain readable without a network even after a revocation or deletion that
   the device has not yet learned about. This is the deliberate limit of a
   user-selected local copy, not a change of server authority: every ordinary
   online API request still runs the existing session lease, consent,
   membership, journal, lifecycle, commercial, restore and collection
   isolation checks, and the local copy never authenticates or authorizes a
   server request. When the PWA opens, becomes visible or gets connectivity, it
   checks in the foreground and applies the typed outcome in the contract:
   confirmed success updates the copy; an explicit temporary refusal hides the
   copy until a later confirmed success; a confirmed final loss of access
   deletes the copy; an expired or unverified session, network failure,
   timeout, server error or malformed answer is not a refusal and does not
   change the last confirmed access state. The last explicit refusal is never
   reversed by losing connectivity. An explicit sign-out clears the user's
   copies even offline, and a change of user removes the previous user's
   copies before another user can see them.

4. **Show «Онлайн / Офлайн / Синхронизация» and make local-copy work read-only
   unless the copy is write-prepared.** *(Revised by
   [ADR 0024](0024-offline-write-queue.md) for a write-prepared collection; the
   read-only rule remains the baseline for every other copy.)*
   The contract defines the observable conditions of each state and every
   transition, including opening a write URL directly. For every copy that is
   not write-prepared, creation, editing, deletion and all other changes are
   available only online with confirmed access; offline and syncing views are
   read-only, write routes redirect or refuse to a read-only destination, and
   nothing performed offline is queued or sent as a change after reconnection.
   For a write-prepared copy, the supported local edits, durable command queue,
   preconditions, replay rules and transfer rules of ADR 0024 apply; online-only
   routes keep their online guard. QR/AR resolution, search, filters and sorts
   work over the saved snapshot: search matches the current database search
   fields and semantics, without OCR, file-content search or Meilisearch typo
   tolerance; old labels resolve in the selected collection and an explicitly
   named saved collection may be opened.

5. **Make the independent backup kit a separate online action.** It is created
   only by an explicit online request from a user with current ordinary access:
   a readable CSV, or a ZIP containing that CSV and explicitly selected
   original attachments. It never runs automatically, never in the background
   and never from the local copy. Creating it must not reuse the owner's closure
   export window exception from ADR 0007; an owner whose ordinary access is
   closed still has the existing collection export contract, but cannot create
   a backup kit. Once downloaded, the kit is outside PWA control: signing out,
   revoking access, deleting the collection or clearing browser storage cannot
   delete or hide it. Its point-in-time CSV and file layout are normative in the
   contract.

6. **Pin the contract and verify observable behavior.** The
   [offline PWA contract v1](../offline-pwa-v1.md) defines the snapshot version
   and composition, typed outcomes, hosted/self-host access matrix, client
   state transitions, URL rules, backup kit layout and the observable checks
   for data, access and backup kits. The implementation tasks of map #169 use
   that contract; the contract tests prove collection isolation, atomic
   updates, refusal handling, no-store headers and backup kit boundaries.

## Rationale and consequences

**Why batch read plus IndexedDB.** Hosted responses cannot be kept in an HTTP
cache, and the self-host service-worker cache is a per-request cache with a
24-hour lifetime, not a coherent collection copy. A service worker cannot
reliably build a consistent set of entities, locations, tags, types, custom
fields and attachment metadata from separate endpoints, cannot distinguish
temporary refusal from final loss with the current generic errors, and cannot
make staged replacement of one collection atomic. IndexedDB gives structured
queryable data, blob storage, explicit per-collection and per-user ownership,
transactions for atomic replacement and space accounting for selected files.
A single snapshot read avoids a delta protocol, server-side snapshot storage,
client write queues and incremental version bookkeeping. The cost is a full
metadata re-read on refresh; size and time are measured in #178 rather than
promised here.

**Why the copy survives until an explicit answer.** Offline revocation cannot
be observed without a connection. The alternative — deleting or hiding a copy
on expiry of a local timer or on a network error — would either make offline
reading expire artificially or destroy valid data during a server outage or an
expired session, both forbidden by the map. The chosen boundary matches a copy
the user chose to keep: it stays usable offline, while the server remains the
only authority for online access and new data. There is no remote wipe of
IndexedDB while the device is offline; a lost or unlocked device can retain
the copy until browser storage is cleared, which is a device-security limit
outside this decision.

**Differences from existing hosted decisions.**

- ADR 0007's ordinary commercial access and the owner's export-window
  exception are unchanged. Neither the snapshot nor the backup kit uses the
  export-window exception, and hosting the copy locally grants no commercial
  or capability right.
- ADR 0008's revocation journal and ADR 0012's final deletion remain
  authoritative on the server. They delete server data and refuse every
  subsequent server request; a device that has not received the refusal keeps
  its already delivered copy until it rechecks or the user signs out.
- ADR 0009's access lease and session expiry remain enforced on every online
  request. An expired session is not proof of lost membership: the copy stays
  readable offline, and the next authenticated check produces the explicit
  answer. No lease or revocation is pushed to a closed PWA.
- ADR 0013's restore gate and replay still govern server reads and file
  delivery; a restored instance's server answers decide whether a copy is
  updated, temporarily hidden or deleted.
- ADR 0017's consent gate is not weakened or cached locally. A permission or
  update request must reach the server; when consent is required the typed
  refusal hides the copy until a confirmed fresh grant, and the PWA never uses
  an old `allowed` result from local storage.
- ADR 0019's `no-store` and `Vary: Cookie` rule for hosted analytics SPA
  documents is unchanged, as is the existing hosted API `no-store` policy. The
  new routes explicitly carry `Cache-Control: no-store` in both deployment
  modes.
- ADRs 0020 and 0021 add no offline rights for App keys or MCP. The offline PWA
  uses the interactive browser session; App keys and MCP are not new offline
  credentials.
- The existing collection export and import contracts, including the queued
  archive and the import format, are untouched. The backup kit is a separate
  explicit download and is not an instance backup either.
