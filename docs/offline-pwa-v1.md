# Offline PWA contract v1

This is the normative contract for the offline collection copy, its snapshot
and file reads, the client access states, the offline write queue and the
independent backup kit. It implements maps
[#169](https://github.com/dmitriy-konovalov/thingatlas/issues/169) and
[#240](https://github.com/dmitriy-konovalov/thingatlas/issues/240) and the
decisions in [ADR 0022](adr/0022-offline-collection-copies.md) and
[ADR 0024](adr/0024-offline-write-queue.md). The first part is also the
read-only baseline for collections that are not write-prepared; the
[offline writes](#offline-writes) part applies only to a write-prepared
collection and revises the read-only rule of ADR 0022 for it. Examples use
fictional values.

It does not change the ordinary online REST API, hosted MCP, App keys, the
existing collection export/import contract or the stored data model, except
for the `collection.legacyLabelOrigins` field added by
[ADR 0023](adr/0023-collection-import-and-legacy-label-origins.md), the
bounded snapshot `history` and `historyWindow` fields added by
[ADR 0025](adr/0025-entity-history-journal.md), and the internal write
receipts, epochs and versions described in
[offline writes](#offline-writes). Where this document says "must", an
implementation that does not satisfy it is not conforming.

## Terms

- **Offline collection copy**: the snapshot metadata and downloaded files of
  one chosen collection stored in IndexedDB for one user's use on one browser
  profile without a network. A copy is **write-prepared** only after the client
  has validated and published a fresh snapshot with the write basis defined in
  [offline writes](#offline-writes); every other copy is read-only. This
  contract also refers to the same thing as the local copy.
- **Collection snapshot**: the consistent server answer about one collection
  at one read point, returned by the snapshot route. A snapshot is not stored
  on the server and has no server-side lifetime. A write-prepared snapshot
  also carries the write basis, record versions, templates and maintenance
  entries defined below.
- **Snapshot version**: the opaque `snapshotVersion` string in a snapshot
  response. It identifies that capture to the client only. It is never an
  authorization token, an entitlement, a delta base, an expiry or a record
  version.
- **Offline write queue**: the durable IndexedDB set of [offline
  commands](#command-queue-and-local-effect), their dependencies, local
  effects, outgoing files and server results for one application instance,
  principal and collection.
- **Offline command**: one persisted domain change with a stable `commandId`,
  immutable content, atomic preconditions and one server transaction. Its
  receipt and replay rules are defined in
  [command format and results](#command-format-and-results).
- **Record version**: the opaque server-issued `version` on a record in a
  write-prepared snapshot or command result. It changes whenever any field or
  relation that commands check for that record changes. Clients compare record
  versions for equality only and never derive them from `snapshotVersion`, a
  device clock or a local edit. See [record versions and write
  basis](#write-prepared-snapshot-and-record-versions).
- **Replay epoch**: the opaque `instanceEpoch` of a server generation that can
  safely replay command receipts. A supported instance restore or operator
  rotation replaces it, closing replay for all older commands. See
  [safe replay window and epochs](#safe-replay-window-and-epochs).
- **Legacy label address**: an address origin used on labels or QR/AR markers
  before a collection moved to its current site, listed by the collection
  owner under «Прежние адреса этикеток» (`legacyLabelOrigins`). The snapshot
  carries the collection's list so old labels keep resolving without a
  network.
- **Independent backup kit**: a CSV, or a ZIP with a CSV and explicitly
  selected original attachments, downloaded by an explicit online request.
  It is separate from the offline copy and from the existing collection
  export.

## Routes, authentication and cache policy

The new routes are under `/api/v1/offline`:

| Method | Route | Purpose |
| --- | --- | --- |
| `GET` | `/api/v1/offline/collections/{collectionId}/snapshot` | Complete metadata snapshot of one explicitly named collection |
| `GET` | `/api/v1/offline/collections/{collectionId}/files/{fileId}` | Bytes of one original attachment or derived thumbnail listed in the collection's snapshot metadata |
| `GET` | `/api/v1/offline/collections/{collectionId}/backup-kit.csv` | Independent backup kit: readable CSV only |
| `POST` | `/api/v1/offline/collections/{collectionId}/backup-kit.zip` | Independent backup kit: CSV plus explicitly selected originals |

The collection UUID is always in the path. A route never falls back to the
user's default collection and never accepts a `tenant` query switch. The
collection is checked against the actor's current membership and current
ordinary access; resource IDs and file IDs are checked against that exact
collection.

The routes are for the interactive browser session of the PWA, on hosted and
self-hosted deployments. Hosted App keys, self-hosted API keys, MCP and
attachment-token query credentials do not authenticate these routes. A hosted
request still requires a live hosted session and its access check; a
self-hosted request still requires the normal session token. No new credential,
token lifetime or offline credential is created.

Every response of these routes, including errors, carries
`Cache-Control: no-store`. Hosted responses keep the existing global
`no-store`; self-hosted responses must not add `X-ThingAtlas-Offline-Cache:
allowed` to these routes. The service worker must not cache these routes. The
PWA stores the snapshot deliberately in IndexedDB after validating the
response; that is not HTTP caching. The existing self-hosted service-worker
API cache and the hosted `no-store` policy for other routes stay unchanged.

## Snapshot read

### Version and consistency

`GET /api/v1/offline/collections/{collectionId}/snapshot` reads the collection
at one database read point (one transaction/snapshot as supported by SQLite
and PostgreSQL). Entities, locations, tags, entity types, custom fields and
attachment metadata in one response must describe the same collection state.
Concurrent writes either happened before the read point and are fully present,
or after it and are absent; a response must not mix them.

The response has `contractVersion: 1`, a non-empty opaque
`snapshotVersion` unique to that response (never shared between collections),
`collectionId` equal to the path UUID, and `capturedAt` in RFC 3339 UTC. The
server generates a fresh snapshot version per successful response; clients
must not compare it lexicographically or treat it as proof of access. No
server row, queued job or delta state is created by a snapshot read. Repeating
the request is a normal read and is safe even if the previous response was
lost.

A server that supports [offline writes](#offline-writes) also returns the
optional `write` object and record `version` fields described in
[write-prepared snapshot and record versions](#write-prepared-snapshot-and-record-versions).
A snapshot saved before that extension, or returned by a server without write
support, omits them and is a valid read-only snapshot only. An old client
ignores the extra fields; a new client must not enable writes from a snapshot
without a valid `write` object.

### Composition

The response is the minimal data needed for cards, the database-equivalent
search, filters and sorts, location tree, QR/AR resolution and attachment
metadata:

```json
{
  "contractVersion": 1,
  "snapshotVersion": "snap_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
  "collectionId": "11111111-1111-4111-8111-111111111111",
  "capturedAt": "2026-12-21T12:00:00Z",
  "write": {
    "contractVersion": 1,
    "stateRevision": 42,
    "instanceEpoch": "epoch_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
    "membershipId": "mem_01JQ8Z6N2R7Q2K8R5T1V3X9B2C"
  },
  "collection": {
    "id": "11111111-1111-4111-8111-111111111111",
    "name": "Home",
    "currency": "RUB",
    "legacyLabelOrigins": ["https://homebox.example.com"],
    "labelSettings": {
      "showDescription": false,
      "showTags": false,
      "showLocation": true
    }
  },
  "tags": [
    {
      "id": "22222222-2222-4222-8222-222222222222",
      "version": "ver_01JQ8Z7A1B2C3D4E5F6G7H8J9K",
      "parentId": "00000000-0000-0000-0000-000000000000",
      "name": "Tools",
      "description": "",
      "color": "",
      "icon": ""
    }
  ],
  "entityTypes": [
    {
      "id": "33333333-3333-4333-8333-333333333333",
      "version": "ver_01JQ8Z7A2B2C3D4E5F6G7H8J9K",
      "name": "Location",
      "description": "",
      "isLocation": true,
      "icon": "",
      "defaultTemplateId": null
    }
  ],
  "entities": [
    {
      "id": "44444444-4444-4444-8444-444444444444",
      "version": "ver_01JQ8Z7A3B2C3D4E5F6G7H8J9K",
      "assetId": "000-001",
      "name": "Cordless drill",
      "description": "18 V",
      "notes": "",
      "quantity": 1,
      "insured": false,
      "archived": false,
      "createdAt": "2026-01-01T10:00:00Z",
      "updatedAt": "2026-02-01T10:00:00Z",
      "parentId": null,
      "locationId": null,
      "entityTypeId": "33333333-3333-4333-8333-333333333333",
      "tagIds": ["22222222-2222-4222-8222-222222222222"],
      "serialNumber": "",
      "modelNumber": "",
      "manufacturer": "",
      "purchaseDate": null,
      "purchaseFrom": "",
      "purchasePrice": 0,
      "soldDate": null,
      "soldTo": "",
      "soldPrice": 0,
      "soldNotes": "",
      "lifetimeWarranty": false,
      "warrantyExpires": null,
      "warrantyDetails": "",
      "fields": [
        {
          "id": "55555555-5555-4555-8555-555555555555",
          "type": "text",
          "name": "Voltage",
          "textValue": "18 V",
          "numberValue": 0,
          "booleanValue": false,
          "timeValue": null
        }
      ],
      "attachments": [
        {
          "id": "66666666-6666-4666-8666-666666666666",
          "version": "ver_01JQ8Z7A4B2C3D4E5F6G7H8J9K",
          "kind": "original",
          "type": "photo",
          "primary": true,
          "title": "drill.jpg",
          "mimeType": "image/jpeg",
          "sizeBytes": 123456,
          "externalLink": false,
          "url": null,
          "thumbnailId": "77777777-7777-4777-8777-777777777777"
        },
        {
          "id": "77777777-7777-4777-8777-777777777777",
          "version": "ver_01JQ8Z7A5B2C3D4E5F6G7H8J9K",
          "kind": "thumbnail",
          "parentAttachmentId": "66666666-6666-4666-8666-666666666666",
          "type": "thumbnail",
          "primary": false,
          "title": "",
          "mimeType": "image/jpeg",
          "sizeBytes": 8192,
          "externalLink": false,
          "url": null
        }
      ]
    }
  ],
  "historyWindow": {
    "months": 12,
    "maxPerEntity": 100,
    "maxTotal": 20000,
    "truncated": false
  },
  "history": [
    {
      "entityId": "44444444-4444-4444-8444-444444444444",
      "id": "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e04",
      "revisionId": "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6f04",
      "occurredAt": "2026-12-21T11:00:00Z",
      "kind": "updated",
      "source": "web",
      "actor": {
        "id": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
        "name": "Alice",
        "kind": "user"
      },
      "payload": {
        "changes": [
          {
            "key": "description",
            "old": null,
            "new": "18 V"
          }
        ]
      }
    }
  ]
}
```

A write-prepared snapshot also has the top-level `templates` and
`maintenanceEntries` arrays defined in
[write-prepared snapshot and record versions](#write-prepared-snapshot-and-record-versions);
they are omitted from this excerpt only to keep the collection metadata
readable. `version` and `write` are omitted by servers without write support.

The list includes every entity of the collection, both items and locations, in
the same public field semantics as the current entity output where relevant,
but flattened for a consistent local store: `parentId` and `locationId` are
IDs or `null`, `entityTypeId` is an ID or `null`, `tagIds` are IDs, custom
fields are inline values, and attachments are inline metadata without storage
paths. Derived values such as child counts, resolved location paths and total
price are computed by the client from these records. The snapshot excludes
members, invitations, roles, ownership, ordinary collection settings
(the snapshot carries only `labelSettings` for offline label composition), notifiers,
statistics endpoints, billing/commercial data, sessions, keys, logs and all
server credentials. It must never contain another collection's rows, names,
counts or identifiers.

`entityTypes` carries the public type fields (`id`, `name`, `description`,
`isLocation`, `icon`) needed to show and filter items and locations, plus
`version` and `defaultTemplateId` in a write-prepared snapshot. `tags` carries
the public tag summary fields needed for filtering, sorting and display plus
`version` in a write-prepared snapshot. `collection` carries only `id`, `name`, `currency`,
`legacyLabelOrigins` and `labelSettings`. `legacyLabelOrigins` is the
collection's normalized list of previous label address origins (same values as
the collection API field, empty array when unset); clients treat an absent
field in a snapshot saved by an older version as an empty list.
`labelSettings` is the collection's single-label composition
(`showDescription`, `showTags`, `showLocation`, defaults `false`, `false`,
`true`) used by local label rendering; clients treat an absent object in an
older snapshot as those defaults. Attachment `path` and internal blob keys
are never returned. For an external link
(`externalLink: true`, `mimeType: "link/url"`), `url` is the safe external HTTP
address shown to the user; it is metadata only and is never downloaded as a
file. `sizeBytes` is the recorded blob size when known and `0` when unknown;
clients record the actual downloaded byte count.

Search works over the snapshot with the current database engine's semantics:
tokenized free text over names, descriptions, serial/model numbers,
manufacturers, notes, purchase source, tag names and custom-field text values;
case-insensitive and accent-insensitive matching where the database has it;
`#<assetId>` lookup; all current filters (tags with any/all and negation,
location/parent/direct-parent/subtree filters, entity types, archive mode,
custom fields, photo presence, item/location mode, child filtering,
`includeArchived`) and current sort fields/directions. Pagination is local.
There is no OCR and no search inside file contents. Self-hosted Meilisearch
typo/fuzzy behaviour is not required offline; the database search result set is
the offline target. QR/AR resolution uses the snapshot's `assetId`, entity IDs
and parent/child links. Old labels with `/a/{assetId}` or `/assets/{assetId}`
resolve in the selected collection. Labels under any origin listed in the
active collection's `legacyLabelOrigins` are accepted only for the paths
`/item/{uuid}`, `/location/{uuid}`, `/a/{assetId}` and `/assets/{assetId}`
and resolve in that collection; unknown origins and other paths are rejected.
An explicitly named saved collection in the URL (`?collection=<collectionId>`,
the existing internal-link convention) may be opened only when that collection
is saved on the device; when it is explicit, its own `legacyLabelOrigins` are
used. The built-in browser scanner is the offline camera; the native phone
camera is not part of the offline acceptance.

### Offline history window

The snapshot carries the collection's bounded entity history in two additive
top-level fields: `history` and `historyWindow`. Both are read in the same
collection read point as the rest of the snapshot. `historyWindow` is:

```json
{
  "months": 12,
  "maxPerEntity": 100,
  "maxTotal": 20000,
  "truncated": false
}
```

`history` contains events for every entity of the collection, including
storage locations. Each event has the REST history event fields defined by
[`docs/contracts/entity-history-v1.schema.json`](contracts/entity-history-v1.schema.json)
(`id`, `revisionId`, `occurredAt`, `kind`, `source`, `actor`, `payload`) plus
`entityId`, which identifies the entity in the collection-wide array. Event
payloads and actor fields are the snapshots recorded in the journal; names of
locations, parents, tags and the author stay readable after the referenced
records are renamed or deleted, without reading those records again. Events
are ordered by `occurredAt DESC, id DESC`.

The window contains only events with `occurredAt >= capturedAt - 12 calendar
months`. For each entity only the newest 100 events in that window are kept,
and across the collection only the newest 20,000 events after the per-entity
limit are kept. `truncated` is `true` when any event of the collection was left
out because it was older than the window, because an entity had more than 100
events in the window, or because the collection had more than 20,000 events
after the per-entity limit; it is `false` otherwise. Events of another
collection never affect the list or `truncated`. Unconfirmed local changes in
the offline write queue are never included; an offline change appears only
after the server accepts it, with the server-recorded time and source `app`.

The fields are optional for compatibility. A new server includes both fields,
with `history: []` when the collection has no events in the window. A snapshot
saved before this extension or returned by an older server omits them; a new
client must accept a snapshot without `history` as empty history and without
`historyWindow` as the default window with `truncated: false`. A client
normalizes the retired history source `offline` in an older snapshot to `app`.
The additive
fields do not change `contractVersion: 1` or `write.contractVersion`; older
clients ignore unknown fields, and the [offline writes](#offline-writes)
contract is unchanged.

## File reads

A snapshot attachment entry is metadata. Files are fetched separately with
`GET /api/v1/offline/collections/{collectionId}/files/{fileId}`, where
`fileId` is an `id` of an original or thumbnail entry in that collection's
snapshot metadata. Only blob-backed entries are downloadable; an external link
entry has `externalLink: true` and is never fetched or redirected by this
route. A thumbnail has `kind: "thumbnail"` and `parentAttachmentId` pointing
at its original; it is a derived preview, not an original file for backup kits.
`sizeBytes` is advisory if `0`; a response must be a complete 200 body with
the response's `Content-Type` matching the metadata, or an error below. The
server rechecks the collection and file ownership before streaming and stops
delivery if access closes while streaming, like existing attachment delivery.
The route never serves a file outside the collection named in the path.

The client saves all available thumbnails by default. Original files are
selected by attachment type and individually. Data readiness and file
readiness are tracked separately. Disabling a type removes its downloaded
files that are not individually selected, while keeping individually selected
files; disabling offline for the collection deletes the whole copy. External
link attachments remain metadata only.

## Outcomes, visibility and completion rules

All errors use the ordinary JSON error envelope `{"error": "...", "code": "..."}`.
The client classifies every response into exactly one outcome. A successful
response from the snapshot or file route is a fresh authoritative
confirmation of access for that collection; no response is ever taken from the
old local copy or an old permission cache.

### Typed outcomes

| HTTP/body | `code` | Class | Meaning | Client effect |
| --- | --- | --- | --- | --- |
| `200` valid snapshot JSON | — | confirmed success | Current session has ordinary read access and this is the collection state at the read point | Update metadata snapshot; mark access confirmed; copy is visible |
| `200` complete file bytes | — | confirmed success | Current session has access and this file is delivery | Commit that file; mark access confirmed; copy is visible if it was hidden |
| `401` | `session_unverified` | unknown / not a refusal | Session is expired, missing, revoked on the server or its status cannot be proved; this does not prove loss of collection membership | Keep copy and its last visibility; do not delete or hide; require fresh sign-in for another check |
| `403` | `personal_data_consent_required` | temporary explicit refusal | Repeat personal-data consent is required | Hide copy (keep its data and files); stop updates; restore only after a confirmed success |
| `403` | `personal_data_consent_unavailable` | temporary explicit refusal | Consent status cannot be obtained; hosted work stays closed | Hide copy until a confirmed success; failed checks are never cached as allowed |
| `403` | `collection_suspended` | temporary explicit refusal | Membership remains, but ordinary access is temporarily closed by an active hosted closure or paused/expired/missing commercial ordinary access | Hide copy (keep data and files); restore only after a confirmed success |
| `403` | `collection_access_lost` | final explicit refusal | Membership is absent/revoked, the collection is deleted/inaccessible, or the explicit collection ID is unknown/another collection's | Delete all local metadata, files and staging for that collection immediately and cancel updates |
| `404` | `file_unavailable` | file-level conflict | A listed file ID is no longer downloadable in that collection (removed, not blob-backed, blocked by the restore file gate, or not in this collection) | Abort this update attempt; keep the last complete copy and current visibility; request a fresh snapshot next online check |
| `400`/`422` | `invalid_request` | not a refusal | Malformed request or unsupported contract shape, or a backup kit selection that is empty, foreign, external, derived or removed | Do not change copy or visibility; reject the whole request and produce no file; report a client error |
| `503`/other `5xx` | `snapshot_unavailable` or unlisted | unknown / not a refusal | Server, dependency or storage temporarily unavailable | Do not change copy or visibility; retry later |
| `429` | rate limit | unknown / not a refusal | Request throttled; `Retry-After` may be present | Do not change copy or visibility; retry later |
| Any unlisted status, unparsable body, truncated body, wrong `contractVersion`, missing required fields or non-matching collection/file JSON | — | unknown / not a refusal | Ambiguous result | Keep the last complete copy and last visibility; never apply a partial response |

`collection_access_lost` must be indistinguishable across a revoked
membership, a deleted collection, an unknown collection UUID and a collection
of another user: same status, same generic message and no collection name,
count, membership or existence details. The server may distinguish the reasons
in internal logs. Temporary and final codes must not include foreign
collection data.

Unknown outcomes (network loss, timeout, `5xx`, `429`, expired/unverified
session, malformed answer) never change the copy or its visibility. A
previously confirmed success stays visible offline; a previous temporary
refusal stays hidden even if the connection is lost; a final deletion stays
deleted. The last explicit refusal is never cancelled by connectivity loss.
Network absence or an expired session alone is never an access refusal.

### Completion, replacement and re-download

1. The client uses the last complete local copy while a snapshot request or
   update runs. It never overlays a partial response on it.
2. On a confirmed snapshot success, the full metadata response is validated
   and written into staging storage. Only then is it atomically published as
   the active metadata snapshot for that collection and user. If the transfer
   fails, is cancelled, is truncated or is interrupted by restart, the
   previous active metadata snapshot remains usable.
3. Files are downloaded separately. Each file is written into staging and
   committed to the copy only after a complete successful response whose file
   ID belongs to the active snapshot. A failed or interrupted file stays
   missing and visible as not downloaded; it never corrupts a previously
   committed file or metadata. Committed files for IDs still referenced by the
   new snapshot remain; files no longer referenced by the new snapshot are
   removed after the metadata swap. Staging leftovers are removed on restart.
4. Data readiness means active metadata is present; file readiness means the
   selected files (default thumbnails and chosen originals) are committed.
   These are shown separately. A snapshot update does not delete a previously
   committed copy because file downloads are still pending.
5. A temporary explicit refusal hides the whole copy and aborts in-flight
   staging; it does not delete the last complete data/files. A later confirmed
   success makes the copy visible again; an unknown outcome in between does
   not.
6. A final explicit refusal deletes metadata, blobs, selections and staging
   for that collection immediately. No later offline view may show it.
7. Every snapshot read is a full read; there is no delta, conditional update
   base or server-side ack. Repeating a failed or completed request is safe
   and produces a fresh snapshot version. File downloads may be retried
   individually for missing/failed listed IDs. The server stores no
   completion state and the client sends no completion write.

## Client states, write availability and URL rules

The PWA displays one of **«Онлайн» / «Офлайн» / «Синхронизация»** for the
selected saved collection, derived from observable conditions:

- **Онлайн**: the browser can reach the server, the current principal has a
  live session and the last completed server check confirmed ordinary read
  access to the collection, and no check/update is running. An online
  collection that is not saved for offline keeps the existing online
  behaviour. An online collection that is saved and write-prepared uses the
  offline command path for supported edits (see
  [offline writes](#offline-writes)); REST remains available for every other
  client and for online-only operations.
- **Синхронизация**: the PWA is online and a foreground access check, snapshot
  read or file update for the collection is running (on open, visibility,
  reconnect, route navigation into a saved collection, or an explicit refresh).
  Reads come from the last complete local copy. A write-prepared, visible
  copy may continue to accept local edits while a snapshot update runs;
  record-version preconditions detect a conflict with the incoming state when
  the command is sent. A copy that is not write-prepared remains read-only
  until the check ends.
- **Офлайн**: no server is reachable, the session/result is unknown, or the
  browser has no usable online access check. Reads use the visible local copy
  if one exists; otherwise an offline notice is shown. On reconnect/open/
  visibility the PWA moves to Синхронизация for its foreground check;
  temporary/final outcomes follow the table above. A visible write-prepared
  copy accepts local commands; a copy that is not write-prepared remains
  read-only and queues nothing.

For a **write-prepared** copy whose visibility is `visible`, supported local
edits are available in Онлайн, Офлайн and Синхронизация: saving stores an
operation in the durable queue and shows its local effect with a local-save
marker. Sending starts only in the foreground when the server confirmed the
current write basis; it does not require the user to stop working. Queue and
status behaviour is defined in
[command queue and local effect](#command-queue-and-local-effect). A hidden
copy (temporary refusal), an expired/unverified session, or a collection that
has not been prepared for writes does not expose editable forms for new local
work; temporary refusal hides an existing local effect with the copy, while
session expiry pauses sending and keeps the local effect visible.

There is no periodic background sync, background fetch, push wake-up or
closed-app check in this contract. "Automatic update after reconnection" and
"automatic command sending" mean an open or next-opened PWA acts in the
foreground when it can.

**Read-only baseline.** Unless a copy is write-prepared, local-copy work is
read-only at every entry point, including direct URLs: read routes such as
`/items`, `/locations`, `/tags`, `/search`, `/item/{id}`, `/location/{id}`,
`/tag/{id}`, `/a/{assetId}`, `/assets/{assetId}` and `/scanner-ar` resolve from
the saved snapshot. Write or administrative routes such as `/item/{id}/edit`,
`/location/{id}/edit`, create/new/import routes and
`/collection/index/{settings,members,invites,notifiers,tools,entity-types}`
must not render editable forms in Офлайн or Синхронизация; they redirect or
replace to the nearest read route (for example `/item/{id}` or `/location/{id}`)
or show the read-only/offline notice, including on back/forward navigation.
Direct API writes attempted offline from a non-write-prepared collection are
refused client-side and, if they reach the server, are still refused by the
ordinary server authentication/access checks; no write is replayed later.

**Write-prepared baseline.** In a visible write-prepared copy, direct links to
the supported forms (`/item/{id}/edit`, `/location/{id}/edit`,
`/item/{id}/index/maintenance`, `/location/{id}/index/edit`,
`/templates`, `/template/{id}`, `/tags`, `/tag/{id}`, and the supported
create/duplicate/attachment controls) open local forms and save commands
rather than sending a REST write with an incomplete record. Online-only
administrative routes (`/collection/index/{settings,members,invites,notifiers,tools}`,
import, wipe inventory, exports/backup kit, App keys/MCP and notification
settings) keep their online-only guards and never become editable offline.
Direct API writes from a prepared collection are routed through the command
path when the action is in the [operation matrix](#closed-operation-matrix),
so one click cannot produce both a REST request and a command.

URL collection selection uses an explicit valid `?collection=<uuid>` when
present (the existing internal-link helper) and otherwise the currently
selected collection. Offline an explicitly named collection opens only if a
copy for it is saved for the current user; an unsaved or foreign collection
shows a generic unavailable state without falling back to another collection's
data. External-link attachments remain metadata only and are available as a
link, not as an offline file. Explicit sign-out/logout-all remains available
offline: if the current user has unsent operations, the confirmation required
by ADR 0024 names their count before deleting all copies, queue entries and
outgoing files; already sent or accepted commands keep their server effect.
Before any different principal's UI is shown, the previous principal's copies,
queue and files are deleted. Disabling offline for a collection with unsent
operations shows the same confirmation and deletes that collection's copy and
queue locally; removing a type releases its unselected files while keeping
individually selected files needed by the copy or queue.

## Hosted and self-host access matrix

The table is normative for the snapshot and file routes. Backup kit uses the
same ordinary-access requirement with the stronger rule in its section.

| Condition | Hosted | Self-host | Local copy effect |
| --- | --- | --- | --- |
| Valid session + current ordinary access | `200` confirmed success | `200` confirmed success | Update/confirm; visible after success |
| Expired, revoked or unverifiable session | `401 session_unverified` | `401 session_unverified` | Not a refusal: keep copy and visibility; sign in again for a fresh check |
| Network unreachable, timeout, `5xx`, `429`, malformed/truncated response | Unknown | Unknown | Not a refusal: keep copy and visibility; no partial update |
| Repeat personal-data consent required or status unavailable | `403 personal_data_consent_required` / `personal_data_consent_unavailable` | Not applicable (no hosted identity gate) | Temporary refusal: hide until confirmed success; every permission/update request reaches the server and never uses old cached permission |
| Commercial pause, expired/missing owner scope or active closure | `403 collection_suspended` | Not applicable; ordinary self-host reads are not commercially gated and self-host has no hosted closure | Temporary refusal: hide until confirmed success |
| Confirmed membership revocation | `403 collection_access_lost` | `403 collection_access_lost` | Final refusal: delete copy, files, queue and outgoing files |
| Collection deletion confirmed / deleted group / unknown UUID / another collection | `403 collection_access_lost` (same generic answer) | `403 collection_access_lost` (same generic answer) | Final refusal: delete copy, files, queue and outgoing files; no foreign data leak |
| Explicit sign-out or logout-all, even offline | Local user action plus server logout when reachable | Local user action plus server logout when reachable | Show unsubmitted count confirmation; on confirm delete all copies and queue of the current user immediately without waiting for network; accepted server effects are not undone |
| Different user signs in / identity changes | New session | New login/session | Purge previous principal's copies, queue and files before showing the new user's UI |
| Local disable offline for a collection | Local only | Local only | Show unsubmitted count confirmation; on confirm delete that collection's copy and queue; server data and other copies unchanged |

`collection_suspended` is used only when the server can authoritatively
identify a temporary closed state while membership remains. Before a restore
has prepared and verified reads for the collection, or when the
database/storage is unavailable, the server answers `503 snapshot_unavailable`
or an unlisted `5xx` (unknown) instead; the client keeps its last state. Once
record reads are open, a restore file gate closes only file delivery and the
file route answers `file_unavailable`.
Revocation journals and collection lifecycle records remain the server
authority: after a restore replay, the next online check gets the explicit
final answer. The local copy itself never authorizes any server request and
never changes the ordinary server access checks.

## Independent backup kit

The backup kit is an explicit online download, independent of whether the
collection is saved for offline use. It is never automatic, never runs from
the local copy, never starts while Офлайн or Синхронизация, and never continues
in a background job after the response is closed.

**Authority and rights.** Creating either form requires a live interactive
session and current ordinary access to the collection: hosted membership plus
the fresh owner commercial scope, active non-closing lifecycle and open
restore/read gate; self-hosted membership with the existing local read access.
The owner closure export-window exception that permits
`POST /api/v1/group/exports` and archive downloads for a closing collection
does not apply to backup kits. An owner whose collection is closing, paused or
deleted cannot create a backup kit through the exception; the existing
collection export route keeps its contract and can still be used where that
contract allows it. Self-hosted API keys/App keys/MCP do not gain this route
through this contract; the PWA uses the browser session. A refused request
creates no file, no server artifact and no offline copy change.

**CSV only** — `GET /api/v1/offline/collections/{collectionId}/backup-kit.csv`
returns a `text/csv` attachment download in the readable collection CSV format
already used by the existing entity CSV export (same columns, rows and
escaping semantics), as of the request time. It includes only that
collection's inventory rows and locations, no members, settings, credentials
or other collections. It is a snapshot at download date.

**ZIP with selected originals** —
`POST /api/v1/offline/collections/{collectionId}/backup-kit.zip` accepts JSON
`{"attachmentIds": ["<fileId>", ...]}` with an explicit non-empty selection of
original attachment IDs from that collection; the CSV-only form is used for no
selection. Each ID must be an
original blob-backed attachment of this collection; thumbnails/derived files
and external links cannot be selected. The whole selection is validated before
the response body is produced; an empty, malformed, removed, external, derived
or foreign ID rejects the whole request with `422 invalid_request` and no
collection leak. The ZIP streams directly to the requester with
`Content-Type: application/zip` and contains:

- `inventory.csv` — the same CSV as the CSV-only form at that request time;
- `attachments/<attachmentId>/<safe-title>` — the exact original bytes for
  each selected attachment, with the title sanitized to a safe path component
  (no `..`, separators or control characters) and no thumbnails/derived files;
- `manifest.json` — `contractVersion: 1`, `collectionId`, `capturedAt`,
  `csvFile: "inventory.csv"`, and for each selected file `attachmentId`,
  `entityId`, `title`, `mimeType`, its actual byte size and its ZIP path.

No server-side backup archive row or job is created. The response may be
interrupted by loss of access or connection; a truncated or failed download is
not a valid backup kit and must not be presented as complete. The PWA shows
the result only after the browser's download completes/finishes receiving the
response.

**After download.** A backup kit is a normal browser download. Once it leaves
the response, the PWA cannot delete, hide, update or revoke it; sign-out,
membership revocation, collection deletion, clearing IndexedDB or clearing
browser storage does not remove the downloaded file. It is a snapshot on the
download date and may be opened without the PWA and without a network. The
user is responsible for storing it; nothing in the offline copy or access
matrix applies to it.

## Offline writes

This part implements [ADR 0024](adr/0024-offline-write-queue.md). It applies
only to a **write-prepared collection copy** for the active principal. A
write-prepared copy is created or refreshed only by downloading, validating and
publishing a fresh snapshot that carries `write.contractVersion: 1` and the
current write basis. A snapshot saved before this extension, a migrated
read-only copy, or a snapshot from a server without compatible write support
never enables writes. Enabling writing for a collection therefore always
requires a fresh write-prepared snapshot; no queued command is created from an
old snapshot. The ordinary online REST API, hosted MCP, App keys and
collection import/export remain unchanged.

### Write-prepared snapshot and record versions

The write-prepared snapshot adds the following fields to the snapshot response.
`write` is present only when the server currently permits offline writes for
this actor, collection, restore state and replay epoch. If the server has no
write support, is in an unrecoverable/closed replay epoch, has writes closed
by the restore gate, or cannot prove the actor's membership epoch, it omits
`write` and returns a valid read-only snapshot. A client receiving an
unsupported `write.contractVersion` (greater than 1) keeps its previous copy
and queue paused as an incompatible server and does not enable writes.

The `write` object is:

```json
{
  "contractVersion": 1,
  "stateRevision": 42,
  "instanceEpoch": "epoch_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
  "membershipId": "mem_01JQ8Z6N2R7Q2K8R5T1V3X9B2C"
}
```

- `contractVersion` is exactly `1` for this write contract.
- `stateRevision` is a non-negative server integer for the collection. Every
  transaction that changes collection data (REST, hosted MCP, import, command
  or online edit) increments it, and a snapshot reads it inside the same read
  point as the data. Command results return the post-commit value. It orders
  snapshots and confirmed results; it is not a record version and is not a
  global precondition (independent writes must still merge).
- `instanceEpoch` is the non-empty opaque replay epoch of the server generation
  described in [safe replay window and epochs](#safe-replay-window-and-epochs).
- `membershipId` is the non-empty opaque current membership incarnation of the
  actor in this collection. A membership row with a legacy null/empty stored
  incarnation maps to a stable non-empty legacy token (for example `legacy`),
  so legacy active memberships keep working; a later removal and reinvitation
  produces a different value. The client compares equality only and never
  derives this value. A missing/empty `membershipId` on a write section makes
  the section invalid and disables writes for that copy.

The write-prepared snapshot also adds:

- a `version` string to every `tags[]`, `entityTypes[]`, `entities[]` and
  attachment metadata entry (both originals and thumbnails). `entityTypes[]`
  also carries `defaultTemplateId` (ID or `null`, normalized from an absent
  field in older snapshots);
- a top-level `templates` array of editable template records:
  `{id, version, name, description, notes, defaultQuantity, defaultInsured,
  defaultName, defaultDescription, defaultManufacturer, defaultModelNumber,
  defaultLifetimeWarranty, defaultWarrantyDetails, defaultLocationId,
  defaultTagIds, includeWarrantyFields, includePurchaseFields,
  includeSoldFields, fields}` where each field is
  `{id, type, name, textValue, numberValue, booleanValue, timeValue}`
  (`timeValue` is an RFC 3339 UTC string or `null`);
- a top-level `maintenanceEntries` array:
  `{id, version, entityId, completedDate, scheduledDate, name, description,
  cost}` with dates as `YYYY-MM-DD` or `null` and `cost` as the decimal string
  used by the existing maintenance API.

The write fields are optional for a valid read-only snapshot. A client must
require all of them (plus `write`) for write preparation. The shared fixture
[`docs/contracts/offline-write-v1.examples.json`](contracts/offline-write-v1.examples.json)
contains a minimal complete write-prepared snapshot.

#### Record version coverage

Every record version is an opaque server-issued string. The server changes it
whenever any covered field or relation changes, regardless of which channel
made the change (REST, MCP, import or another command), and never changes it
when only unrelated data changes. Clients compare versions only for equality;
nothing in this contract computes a version from `snapshotVersion`, a device
clock, `updatedAt` or local state.

| Record | Data covered by `version` |
| --- | --- |
| `entity` (item or location) | All card scalar fields exposed in the snapshot (`assetId`, `name`, `description`, `notes`, `quantity`, `insured`, `archived`, `serialNumber`, `modelNumber`, `manufacturer`, purchase/sold/warranty fields, `syncChildEntityLocations`), raw `parentId`, raw `locationId` override, `entityTypeId`, the sorted tag ID set, all custom field records (`id`, `type`, `name`, normalized values), all attachment metadata records (`id`, `kind`, `type`, `primary`, `title`, `mimeType`, `sizeBytes`, `externalLink`, `url`, `thumbnailId`), all maintenance entry records, and the set of direct child entity IDs |
| `tag` | `name`, `description`, `color`, `icon`, `parentId`, and the set of direct child tag IDs |
| `entityType` | `name`, `description`, `isLocation`, `icon`, `defaultTemplateId`; use of the type by entities is additionally checked atomically by type update/delete rules |
| `template` | Template metadata, defaults, `defaultLocationId`, `defaultTagIds`, and all template field records (`id`, `type`, `name`, normalized values) |
| `maintenance entry` | `entityId`, `completedDate`, `scheduledDate`, `name`, `description`, `cost` |
| attachment entry | Its parent `entityId`, `kind`, `type`, `primary`, `title`, `mimeType`, `sizeBytes`, `externalLink`, `url`/blob-backed state, and `thumbnailId` |

A record version is not a lease or credential. A stale version never blocks a
read. Commands use it only when the whole covered aggregate must match the
base the user saw; field edits and addressed operations compare the particular
values or existence described in the [operation matrix](#closed-operation-matrix).

### Command queue and local effect

The client stores the queue in IndexedDB in explicit application-managed
stores owned by `(instanceId, principalId, collectionId)`. A queue entry
(operation record) contains at least:

```json
{
  "operationVersion": 1,
  "commandId": "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e7f",
  "batchId": null,
  "scope": {
    "instanceId": "https://atlas.example.com",
    "principalId": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    "collectionId": "11111111-1111-4111-8111-111111111111"
  },
  "membershipId": "mem_01JQ8Z6N2R7Q2K8R5T1V3X9B2C",
  "instanceEpoch": "epoch_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
  "type": "entity.update",
  "intent": {
    "entityId": "44444444-4444-4444-8444-444444444444",
    "scalars": {
      "set": { "name": "Cordless drill 18 V" },
      "expected": { "name": "Cordless drill" }
    }
  },
  "dependsOn": [],
  "resolvedWire": null,
  "localEffect": {
    "kind": "entity.update",
    "entityId": "44444444-4444-4444-8444-444444444444",
    "set": { "name": "Cordless drill 18 V" }
  },
  "outgoingFileIds": [],
  "status": "pending",
  "inflight": null,
  "lastError": null,
  "result": null
}
```

`intent` is the immutable user intent captured at save time. `dependsOn` is a
list of earlier operation command IDs in the same scope. A dependency can be
ordering-only (the client only waits until it is accepted) or can bind a value
needed by the later command. A local `intent` uses one exact placeholder object
to bind a value from an accepted dependency result:

```json
{
  "operationVersion": 1,
  "commandId": "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90",
  "batchId": null,
  "scope": {
    "instanceId": "https://atlas.example.com",
    "principalId": "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    "collectionId": "11111111-1111-4111-8111-111111111111"
  },
  "membershipId": "mem_01JQ8Z6N2R7Q2K8R5T1V3X9B2C",
  "instanceEpoch": "epoch_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
  "type": "entity.delete",
  "intent": {
    "entityId": "12121212-1212-4121-8121-121212121212",
    "expectedVersion": {
      "$bind": {
        "commandId": "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e82",
        "records": "entities",
        "recordId": "12121212-1212-4121-8121-121212121212",
        "field": "version"
      }
    }
  },
  "dependsOn": ["0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e82"],
  "resolvedWire": null,
  "localEffect": {
    "kind": "entity.delete",
    "entityId": "12121212-1212-4121-8121-121212121212"
  },
  "outgoingFileIds": [],
  "status": "pending",
  "inflight": null,
  "lastError": null,
  "result": null
}
```

When the dependency command `0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e82` returns
an accepted `records.entities` entry for the same `recordId` with
`version: "ver_01JQ8Z8A1B2C3D4E5F6G7H8J9K"`, the client replaces the whole
placeholder object with that concrete string, validates that no `$bind`
remains, and freezes this complete wire envelope (the server never sees
`dependsOn` or `$bind`):

```json
{
  "contractVersion": 1,
  "commandId": "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90",
  "collectionId": "11111111-1111-4111-8111-111111111111",
  "instanceEpoch": "epoch_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
  "membershipId": "mem_01JQ8Z6N2R7Q2K8R5T1V3X9B2C",
  "type": "entity.delete",
  "payload": {
    "entityId": "12121212-1212-4121-8121-121212121212",
    "expectedVersion": "ver_01JQ8Z8A1B2C3D4E5F6G7H8J9K"
  },
  "preconditions": {
    "entityExists": true
  }
}
```

A `$bind` object has exactly those four keys. It is resolved only from an
`applied`/`unchanged` dependency result after checking the dependency's
`membershipId`/`instanceEpoch` still match; the resolved value must exist and
not be `null`. Resolved wire envelopes contain no `$bind`, `dependsOn` or
local overlay fields and are stored as canonical JSON before the first send;
after that point retries use byte-identical canonical content. Dependencies
whose command is not accepted keep dependants `paused` with a visible blocked
dependency and never send them; if a dependency result lacks the bound
record/field, the dependant enters `conflict` locally with reason
`dependency_unresolved` and is not sent. A dependency in `conflict`/
`requires_review` is resolved only by the user before dependants can resume or
be discarded. A dependency removed by final access loss or sign-out never
resumes. `localEffect` is the overlay patch descriptor for the confirmed
snapshot; `outgoingFileIds` reference blobs in the separate outgoing-file
store. No device timestamp is used for expiry, ordering of preconditions or
deletion. The shared fixture contains the matching non-empty
`dependencyResolution` example.

**Saving a local change is atomic.** One IndexedDB read-write transaction
writes the operation record, its local overlay reference, any new local record
metadata and any outgoing file metadata (and stores the new blob if queued for
upload). If the transaction fails, is interrupted or exceeds browser storage
quota, the UI reports failure and shows no successful local change; the
previous confirmed copy and earlier accepted operations remain intact. A new
record uses the client-generated UUID from the moment it is saved and is
immediately reachable by `/item/{id}` or `/location/{id}` and in local
search/tree. The server assigns an automatic asset ID, so a local new record
shows that the inventory number is pending server assignment until a confirmed
result contains the final `assetId`. A local file shown before upload is marked
as stored on the device, not as accepted by the server.

**Queue states and UI distinction.** Every operation has one durable state;
the status bar shows the total remaining count across all saved collections
(`pending + paused + conflict + requires_review`) and `/offline` shows
per-collection active transmissions, paused and problem details. `accepted`
results already incorporated into confirmed state are not outstanding. Active
sending is transient lease/in-flight activity of a `pending` operation, not a
separate durable queue state. The states are
normatively distinct:

| Queue state | Russian UI label | Meaning and transition |
| --- | --- | --- |
| `pending` | «Сохранено на устройстве» | The local transaction committed and the local effect is visible. Ready to send when eligibility and dependencies allow; not yet acknowledged by the server. While a tab holds the cross-tab send lease/fence and a request is in flight, the durable state remains `pending` with `inflight` lease metadata; a lost response returns to retry with the same `commandId` and content, and another tab takes over only after the lease expires and retries the same ID |
| `paused` | «Пауза» | Automatic sending is stopped without a server decision: offline, `401 session_unverified`, temporary refusal/hidden copy, `429`/`5xx`/network/timeout, `503 write_paused`, or waiting for a dependency. The operation, overlay and needed files stay. It resumes automatically when the condition clears and the same principal/membership/epoch still applies |
| `accepted` | «Принято сервером» | A confirmed `applied` or `unchanged` result is stored. The local marker is removed only under the rule in [command format and results](#command-format-and-results) and without rolling the UI back to older snapshot values |
| `conflict` | «Конфликт» | A definitive server refusal with no effect for this request (`409` conflict/rejected): stale field/record, missing object or destination, rule violation, duplicate record ID or invalid command. The operation and local effect stay until the user compares, fixes and resends as a new command or discards the local operation |
| `requires_review` | «Требует проверки» | The outcome cannot be resolved by automatic retry: `outcome_unknown` after the replay window or epoch closure, `command_id_conflict`, or `membership_changed`. The operation, overlay and local files stay until the user decides; the client never automatically resends or deletes it |

Cross-tab ownership uses a persistent lease/fence per operation/collection so
two tabs never apply the same operation concurrently; the lease can expire,
but the command ID, intent and frozen wire body never change. A tab that loses
the lease must not overwrite a newer result. A conflict or requires-review
operation blocks its dependants (`paused` with dependency reason or problem
display) but does not block independent operations or other collections.

**Snapshot updates and local state.** A foreground snapshot update may publish
a newer confirmed base while operations are queued. It keeps every queued
operation, confirmed result not yet represented by the base and every
outgoing/downloaded file still needed by them. A snapshot with
`stateRevision` lower than a confirmed command result's `stateRevision` must
not replace that confirmed result's records or cause a visible rollback. A
snapshot without valid write metadata updates read data as read-only, keeps
the queue paused and preserves local effects until a compatible write snapshot
returns. Interrupted staging never replaces the last complete copy. There is no
age expiry for operations or local effects.

### Command format and results

The offline command routes are under `/api/v1/offline`:

| Method | Route | Purpose |
| --- | --- | --- |
| `POST` | `/api/v1/offline/collections/{collectionId}/commands` | Submit one JSON command envelope |
| `POST` | `/api/v1/offline/collections/{collectionId}/attachments` | Submit one `attachment.createFile` command as `multipart/form-data`: a `command` part containing the JSON envelope and a `file` part containing the exact bytes |

Both routes use the explicit path collection and the same interactive browser
session rules as the snapshot routes: no `tenant` query switch, no App keys,
MCP-channel credentials, self-host API keys or query attachment credentials,
and `Cache-Control: no-store` with no `X-ThingAtlas-Offline-Cache` header in
both deployments, including errors. The service worker never caches them.
The routes check the ordinary session and collection access before reading a
command receipt or touching any record. There is no batch endpoint: a bulk
action is a group of per-record commands sharing `batchId`.

A JSON command envelope has this shape; all fields except `batchId` are
required and no client timestamp is part of the contract:

```json
{
  "contractVersion": 1,
  "commandId": "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e7f",
  "batchId": null,
  "collectionId": "11111111-1111-4111-8111-111111111111",
  "instanceEpoch": "epoch_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
  "membershipId": "mem_01JQ8Z6N2R7Q2K8R5T1V3X9B2C",
  "type": "entity.update",
  "payload": {
    "entityId": "44444444-4444-4444-8444-444444444444",
    "scalars": {
      "set": { "name": "Cordless drill 18 V" },
      "expected": { "name": "Cordless drill" }
    }
  },
  "preconditions": {
    "entityExists": true
  }
}
```

- `commandId` is a client-generated UUID chosen once when the user saves the
  change. The server scope key is `(collectionId, actor principal, commandId)`;
  a different principal, collection or instance never reads another's receipt.
- `contractVersion` is `1`. Unknown types or a different contract version are
  rejected without effect. `collectionId` must equal the path UUID.
- `instanceEpoch` and `membershipId` must equal the current server values from
  a write-prepared snapshot. See [access, session, membership and
  sign-out](#access-session-membership-and-sign-out).
- `batchId` is an optional UUID shared by independent per-record commands of
  one bulk action; the server echoes it in every result and applies each
  command independently. It is not itself an idempotency key.
- `type` and `payload` are defined by the [closed operation
  matrix](#closed-operation-matrix). New records and new custom fields use
  client-generated UUIDs in `payload`; auto-numbered asset IDs are always
  chosen by the server.
- `preconditions` contains additional existence/version expectations described
  by the matrix. Field expectations are carried with the addressed operation
  (`expected` objects) so that an independent online change to another field
  is not rejected.
- The server hashes the canonical JSON of the complete envelope (UTF-8, sorted
  object keys, compact serialization, arrays in given order) with SHA-256 and
  stores it with the receipt. Retries must be byte-equivalent canonical
  content. Same `commandId` with different content returns
  `command_id_conflict`; it never overwrites a receipt.
- An `attachment.createFile` command has the same envelope with
  `"type": "attachment.createFile"` and its metadata (`attachmentId`,
  `entityId`, `attachmentType`, `title`, `primary`, `mimeType`, `sizeBytes`,
  `sha256`) in `payload`; the `file` multipart part is the exact content.
  `title` is sanitized by the server as in existing uploads, `attachmentType`
  cannot be `thumbnail`, and `sha256` is lowercase hex of the exact file bytes.

A result uses one envelope for every command type:

```json
{
  "contractVersion": 1,
  "commandId": "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e7f",
  "batchId": null,
  "status": "applied",
  "stateRevision": 43,
  "instanceEpoch": "epoch_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
  "membershipId": "mem_01JQ8Z6N2R7Q2K8R5T1V3X9B2C",
  "acceptedAt": "2026-12-21T12:05:10Z",
  "replayWindowEndsAt": "2027-01-20T12:05:10Z",
  "records": {
    "entities": [],
    "tags": [],
    "entityTypes": [],
    "templates": [],
    "maintenanceEntries": []
  },
  "removed": {
    "entities": [],
    "tags": [],
    "entityTypes": [],
    "templates": [],
    "maintenanceEntries": [],
    "attachments": []
  }
}
```

- `status` is one of `applied`, `unchanged`, `conflict`, `rejected`,
  `outcome_unknown` or `membership_changed`. `applied` and `unchanged` are the
  only accepted outcomes. `unchanged` means the desired state already holds
  after checking current data; it has no new effect and still carries complete
  current `records` for the matched target.
- On `applied`, `records` contains the complete authoritative snapshot-shaped
  records for every directly or indirectly changed record (including updated
  parent entity records when an attachment or maintenance change bumps their
  aggregate version), each with its new `version`; `removed` lists every
  deleted record ID (plus removed attachment IDs). `stateRevision` is the
  post-commit value. `acceptedAt` and `replayWindowEndsAt` are server times for
  display only; the client never deletes or stops retrying by comparing them
  with the device clock.
- On `conflict` or `rejected`, no business change of this request was applied.
  `code` and `reason` explain the refusal; `conflicts[]` contains
  `{recordType, recordId, field, expected, current, currentVersion}` for each
  stale/missing compared datum, and `current` (present when an existing record
  is needed for comparison) contains the authoritative current records in the
  same `records` shape. Conflict responses are not cached as accepted and do
  not include a successful receipt for the modified request.
- On `outcome_unknown`, no effect is applied by this request and the server
  returns `code` `replay_window_closed`, `epoch_closed` or `receipt_closed`.
  On `membership_changed`, no effect is applied. Neither outcome proves the
  earlier attempt did not commit; the client treats them as
  `requires_review`.
- Repeating a command with the same ID and content while its receipt is
  replayable returns the **same recorded result body**, including the original
  `stateRevision`, `records` and `removed`, without applying a second effect.

**Removing the local-effect marker without UI rollback.** The client may
remove the local effect marker for an operation only when all of these hold:

1. the result has `status: "applied"` or `"unchanged"` for the exact
   `commandId`, current `membershipId` and `instanceEpoch`;
2. `records`/`removed` cover every record changed by that operation (and its
   related changed records) with complete authoritative values and new
   `version`s, and `stateRevision` is the post-commit value;
3. the client stores the result, its accepted status and those records in one
   IndexedDB transaction, replacing the optimistic local values for that
   operation atomically with the authoritative values (including server-assigned
   `assetId`, IDs and derived values);
4. any newer local operation still pending on the same record is re-applied on
   top, so confirming an older command never deletes a newer local edit.

If the current confirmed snapshot has `stateRevision` lower than the accepted
result's `stateRevision`, the accepted result remains a confirmed overlay so a
late snapshot cannot flash old values; once a published snapshot has
`stateRevision >= result.stateRevision`, the snapshot already includes the
effect and the confirmed overlay may be dropped. A `conflict`, `rejected`,
`outcome_unknown` or `membership_changed` result never removes the local
effect or marker. Thus a server-confirmed result, not a phone clock or a
`snapshotVersion`, is the authority that clears the marker, and the user never
sees the UI roll back to a pre-command value in the meantime.

### Atomic preconditions and conflict resolution

A server handles one command in one database transaction (on SQLite and
PostgreSQL alike). Inside that transaction it:

1. locks/serializes placement-graph changes where needed so cycles, parent
   changes, tag depth and type/location rules cannot race (using the same
   invariant locks as existing graph writes);
2. reads current rows for every target, parent/location/type/tag/template
   dependency and compared field;
3. validates all preconditions and domain rules against that current state —
   including every online REST, MCP, import or other command transaction that
   committed before it;
4. applies the addressed change and writes the receipt/tombstone plus the
   incremented collection `stateRevision` in that same transaction, or rolls
   back everything and returns `conflict`/`rejected` with no effect;
5. returns complete authoritative `records`/`removed` for the committed state.

There is no check-then-write gap outside the transaction. A check and a write
cannot be split by a concurrent REST or MCP update. Comparisons are exact on
the canonical JSON values of the base: strings, finite numbers, booleans,
`null` IDs, `YYYY-MM-DD` dates, `null` timestamps, decimal strings for cost and
normalized lower-case RFC 3339 UTC timestamps for snapshot fields. Expected
values and expected versions come only from the latest visible confirmed
snapshot or confirmed command results. An address that resolves to the same
current desired value is `unchanged`; a different current value is
`precondition_conflict` with the current value. Missing targets/dependencies
are conflicts (`record_missing`, `dependency_missing`) rather than silent
no-ops except for addressed set operations (tag add/remove, field remove)
where the exact absent/present case is defined as `unchanged` in the matrix.
Every command response that changes state returns the authoritative current
record with its new version so subsequent dependent commands can be resolved.

### Closed operation matrix

Every collection-content change in #240's scope has exactly one command type
below; every other action is online-only in the second table. Entry points
name the existing REST route and the principal UI entry point that maps to the
command in a write-prepared collection. Payload keys use the snapshot field
names; `set`/`expected` are partial field maps, `expectedVersion` is compared
for equality only, and `fields`/`tags` are addressed operations. Hosted and
self-host columns state where the command is available; hosted additionally
applies ordinary session/consent/lifecycle/restore checks and the owner-wide
allowances, while self-host has no hosted consent/commercial/closure gates
and uses its normal membership and configured technical limits. In all rows,
`collection_access_lost`, temporary refusals, session expiry, restore
`write_paused`, `429`, `5xx` and incompatible contract outcomes follow the
common table in [access, session, membership and sign-out](#access-session-membership-and-sign-out).

#### Entity commands

| Command | Entry points | Data and local/server effect | Atomic preconditions and compared data | Conflict resolution | Hosted | Self-host |
| --- | --- | --- | --- | --- | --- | --- |
| `entity.create` | `POST /api/v1/entities`; item/location create forms (`CreateModal`), create from location/item screens | Creates one entity with client `entityId`; card scalar fields supplied (omitted optional fields take the same defaults as REST create), `entityTypeId`, `parentId`, `locationId` override, `tagIds`, custom `fields`; server assigns `assetId` when automatic numbering; returns full entity with version and new `stateRevision` | `entityId` absent (unless exact receipt replay); `entityTypeId` exists in collection and obeys location/item create rules; `parentId` (if non-null) exists and is a valid parent (location rule for locations, location/item rules for items); `locationId` override valid location; every tag/field reference exists (locally created dependencies accepted first); supplied local assetId is ignored or validated as a manual number according to REST rules; hosted item allowance checked for items | `record_id_conflict` if ID exists without same receipt; `record_missing`/`dependency_missing` for parent/location/type/tag; `rule_violation`/limit code otherwise. No partial create. User fixes destination/dependency or discards | Yes (consent/commercial/restore gates and item allowance) | Yes |
| `entity.update` | `PUT`/`PATCH /api/v1/entities/{id}`; item/location edit form, quick quantity/archive edits, bulk field edit | Writes addressed `scalars` (`set` with matching `expected`), `fields.set/remove` (addressed by custom field ID/name; new fields carry client field ID), `tags.add/remove` (set operations, never a whole tag-list replacement). Does not change placement/type (those use `entity.move`). Result returns full merged entity with new version | Target entity exists; each scalar in `set` equals its base value in `expected`; each existing custom field ID/name/value/type equals its base expectation (new field name/ID must be free of online conflicts); `tags.add` tag must exist, `tags.remove` is idempotent/unchanged if already absent, add already present/remove missing is unchanged; validation same as REST card patch; concurrent independent fields untouched merge | `precondition_conflict` for changed field/custom field with current value/version; `record_missing` if entity deleted online; add missing tag `dependency_missing`; validation `rejected`/`invalid_request`; no partial command. User may accept server value, adjust local field and resend new command with current base, or discard | Yes | Yes |
| `entity.move` | `PATCH /api/v1/entities/{id}` placement/type/`syncChildEntityLocations`; edit form location/parent/type selectors, table/location bulk move | Changes raw `parentId`, explicit `locationId` override, `entityTypeId` and/or `syncChildEntityLocations`; may clear overrides of explicitly listed children; validates hierarchy, type conversion and child rules; returns changed entity and affected children with new versions | Target exists; `expected` must match current raw `parentId`, `locationId` override, `entityTypeId` and `syncChildEntityLocations` when supplied (all placement inputs are compared together so competing moves conflict); destination parent/location/type exists in collection and obeys location/item/cycle rules under graph lock; if sync clears children, command carries explicit `children` list `[ {id, version} ]`, every listed child still exists with matching version and parent, and children added later are not touched; type/limit rules checked atomically | `precondition_conflict`/`dependency_missing` with current records; cycle or invalid parent/type is `rule_violation`; child version/change conflict lists affected child; no partial move. User chooses current destination or fixes local command | Yes (hosted type-conversion item allowance and structural rules) | Yes |
| `entity.delete` | `DELETE /api/v1/entities/{id}`; item/location delete buttons and table bulk delete | Deletes the entity and applies existing REST cascade rules for its custom fields, maintenance entries, attachments/thumbnails/blobs and child links; returns removed IDs and updated affected children/records with new versions; local effect hides/deletes the record immediately | Target exists and `expectedVersion` equals its full aggregate version; server rechecks delete rules under transaction; deleted-online target returns `record_missing` unless this is an exact receipt replay | `record_missing` or `precondition_conflict`/`rule_violation` with current records; local deletion remains in `conflict` until user accepts server (record already gone), retries with refreshed base, or discards. Never silently removes another record | Yes | Yes |
| `entity.duplicate` | `POST /api/v1/entities/{id}/duplicate`; item card duplicate and table/bulk duplicate | Creates new entity with client `newEntityId`, server-assigned assetId, `copyPrefix`, and the options `copyCustomFields`, `copyAttachments`, `copyMaintenance`; server copies source files/metadata/maintenance atomically, creates new IDs for copied rows; retries never duplicate rows or files | Source exists and `expectedVersion` equals full source aggregate version; `newEntityId` absent (unless same exact receipt); destination/parent option values unchanged or inherited from source; `copyPrefix` valid; copied attachments/maintenance match source aggregate version; hosted item allowance checked for copied item; file copy/quotas/cleanup completed or safely resumable with no partial visible duplicate | `record_id_conflict` if new ID exists; `record_missing`/`precondition_conflict` if source changed/deleted; limit or file storage failure returns conflict/rejected with no partial duplicate. Local duplicate remains conflict/requires review, not silently retried as new ID | Yes (hosted item allowance and attachment ceiling/allowance for copies) | Yes (configured technical ceiling if any) |

#### Tags, entity types and templates

| Command | Entry points | Data and local/server effect | Atomic preconditions and compared data | Conflict resolution | Hosted | Self-host |
| --- | --- | --- | --- | --- | --- | --- |
| `tag.create` | `POST /api/v1/tags`; tag create modal/selector inline create | Creates tag with client `tagId`, `name`, `description`, `color`, `icon`, optional `parentId`; returns full tag/version | `tagId` absent; `parentId` if non-null exists in collection; parent depth + new tag <= 5; same validation as REST tag create; dependency already accepted; a missing or foreign parent returns the same `dependency_missing` conflict so another collection's IDs are never probed | `record_id_conflict`, `dependency_missing` (missing/foreign parent), `rule_violation` (depth), `invalid_request`; user fixes/discards | Yes | Yes |
| `tag.update` | `PUT /api/v1/tags/{id}`; tag page edit | Updates supplied tag fields including `parentId`; addressed `set`/`expected`; returns tag and affected hierarchy if any with versions | Tag exists; each supplied field equals its expected base; new parent exists; cycle and max-depth rules checked atomically; concurrent independent field edits merge | `precondition_conflict`/`rule_violation`/`dependency_missing` with current value and tag; user compares/fixes/discards | Yes | Yes |
| `tag.delete` | `DELETE /api/v1/tags/{id}`; tag page delete, bulk actions | Deletes tag, removes its associations from entities (cascade per REST) and detaches child tags to root per REST; result lists removed tag and all changed entity/child tag records with new versions | Tag exists and `expectedVersion` matches; server applies delete rules transactionally; target missing/changed returns conflict | `record_missing`/`precondition_conflict`; user accepts server state or fixes/discards; no silent overwrite of changed tag | Yes | Yes |
| `entityType.create` | `POST /api/v1/entity-types`; collection entity-types settings create | Creates type with client `entityTypeId`, `name`, `isLocation`, `icon`, optional `defaultTemplateId`; returns type/version | `entityTypeId` absent; `defaultTemplateId` if set exists in collection; validation same as REST | `record_id_conflict`/`dependency_missing`/`invalid_request`; fix/discard | Yes | Yes |
| `entityType.update` | `PUT /api/v1/entity-types/{id}`; collection entity-types settings edit | Updates addressed fields `name`, `isLocation`, `icon`, `defaultTemplateId`; returns type/version | Type exists; supplied fields equal expected base; new default template exists; existing REST rules for converting a type still used by entities checked against current DB under transaction | `precondition_conflict`/`rule_violation`/`dependency_missing` with current type/usage info; fix/discard | Yes | Yes |
| `entityType.delete` | `DELETE /api/v1/entity-types/{id}`; entity-types settings delete | Deletes type; returns removed type/version (no entity deletion) | Type exists, `expectedVersion` matches; server refuses if any entity uses the type (and applies REST default-template rules) as `code: "type_in_use"`; no cascade of entities | `record_missing`/`precondition_conflict`/`type_in_use` with current records; user changes uses or discards | Yes | Yes |
| `template.create` | `POST /api/v1/templates`; templates page create modal and template duplicate action | Creates template with client `templateId`, all template metadata/defaults, `fields[]` with client field IDs, `defaultLocationId`, `defaultTagIds`; returns template/version | `templateId` absent; every field ID unique/absent; default location is an existing location; default tags exist; field types/values validate like REST; template fields are part of new template record | `record_id_conflict`/`dependency_missing`/`invalid_request`; fix/discard | Yes | Yes |
| `template.update` | `PUT /api/v1/templates/{id}`; template page edit | Replaces/updates supplied template metadata, defaults, fields, location/tags; returns template/version | Template exists, `expectedVersion` matches full template aggregate (chosen template basis); default location/tags exist; field validation; any concurrent edit of template yields conflict with current template | `precondition_conflict`/`rule_violation`/`dependency_missing` with full current template; user explicitly chooses current template, merges manually, or discards | Yes | Yes |
| `template.delete` | `DELETE /api/v1/templates/{id}`; template card delete action | Deletes template and its fields; clears entity-type default references per REST; returns removed template and updated referencing entity types with versions | Template exists and `expectedVersion` matches; server applies REST reference cleanup transactionally | `record_missing`/`precondition_conflict`; fix/discard | Yes | Yes |
| `entity.createFromTemplate` | `POST /api/v1/templates/{id}/create-item`; item/location create from template flow | Creates entity with client `entityId` from template values and user overrides; payload includes `templateBasis` (exact template fields/defaults/location/tags/version the user took at creation time) and final overrides; server records/applies those values, assigns assetId, returns full entity/version | `entityId` absent; `templateId` exists and current template version equals `templateBasis.version` and server template values match basis; parent/location/type/tags exist; overrides validate; hosted item allowance for item; template values are not silently reread after another edit | `precondition_conflict` with current template and `template_changed` when template was edited online; missing parent/tag/type `dependency_missing`; limit/validation `rejected`; user compares template, chooses/overrides explicitly and resends new command, or discards. No second entity on retry | Yes (item allowance) | Yes |

#### Maintenance and attachments

| Command | Entry points | Data and local/server effect | Atomic preconditions and compared data | Conflict resolution | Hosted | Self-host |
| --- | --- | --- | --- | --- | --- | --- |
| `maintenance.create` | `POST /api/v1/entities/{id}/maintenance`; item maintenance dialog, maintenance create for selected items | Creates maintenance entry with client `maintenanceId`, client scalar fields (`completedDate`, `scheduledDate`, `name`, `description`, `cost`); returns maintenance record and updated parent entity with new versions | Entity exists in collection; at least one of `completedDate`/`scheduledDate` set and REST validation; local dependency accepted; entry ID absent; reminders server-side recomputed after commit | `record_missing`/`record_id_conflict`/`invalid_request`; user fixes dates/fields or discards | Yes | Yes |
| `maintenance.update` | `PUT /api/v1/maintenance/{id}`; maintenance edit/mark completed/delete controls | Updates addressed `set`/`expected` maintenance fields (marking complete changes dates) or replaces whole payload with `expectedVersion`; returns record and updated parent entity | Entry exists; each supplied field equals expected base (or whole `expectedVersion` matches); entity still exists; REST date/name/cost rules; concurrent independent fields merge when addressed | `precondition_conflict`/`record_missing` with current record; fix/discard; confirmed result updates local view without rollback | Yes | Yes |
| `maintenance.delete` | `DELETE /api/v1/maintenance/{id}`; maintenance list/delete action | Deletes one maintenance entry and returns removed ID plus updated parent entity with new version | Entry exists and `expectedVersion` matches; belongs to collection/entity | `record_missing`/`precondition_conflict`; fix/discard | Yes | Yes |
| `attachment.createFile` | `POST /api/v1/entities/{id}/attachments`; item/location attachment upload/photo uploader | Stores a new blob-backed attachment with client `attachmentId`; saves blob and metadata atomically after verified upload; returns updated parent entity with attachment metadata/version; no thumbnail row is published before server derives it | Entity exists; `attachmentId` absent (unless exact receipt replay); `sizeBytes` and `sha256` match exact uploaded bytes; MIME/type allowed, type not thumbnail, title sanitized; `primary` only valid for photo and if `primary:true` current primary photo ID equals `expectedPrimaryPhotoId`; access/session/membership/epoch and restore file/write gates rechecked before commit; collection technical ceiling and hosted attachment allowance checked with quota accounting; complete body required | Missing entity `record_missing`; primary race `precondition_conflict`; quota/ceiling `limit_exceeded`/`attachment_storage_full`; validation `rejected`; interrupted upload leaves no row/visible file and local operation stays queued/paused; same command retry returns same result | Yes (hosted attachment ceiling and owner allowance, consent/restore gates) | Yes (configured technical ceiling if any) |
| `attachment.createLink` | `POST /api/v1/entities/{id}/attachments/external`; item/location add external link control | Creates external-link metadata with client `attachmentId`, `sourceType`, `externalId`, `title`, `attachmentType`; external link is metadata only, never downloaded/fetched as bytes; returns updated parent entity | Entity exists; `attachmentId` absent; source type recognized by existing rules and link is safe HTTP(S) URL where required; title/type validation; access/session/epoch checks; no byte transfer | `record_missing`/`record_id_conflict`/`invalid_request`; fix/discard | Yes | Yes |
| `attachment.update` | `PUT /api/v1/entities/{id}/attachments/{attachmentId}`; attachment metadata edit, set primary photo | Updates addressed metadata `title`, `type`, `primary` with matching `expected`; setting a primary photo atomically clears other photos for the entity; returns attachment entries/parent entity with new versions | Target attachment belongs to entity/collection and exists; each changed metadata field equals expected; type cannot be thumbnail; if setting `primary:true` current primary photo ID equals `expectedPrimaryPhotoId`; parent entity exists; rotation/metadata rules same as REST | `precondition_conflict` for changed metadata or primary photo race with current attachment/entity; `record_missing`; fix/discard; no partial primary switch | Yes | Yes |
| `attachment.delete` | `DELETE /api/v1/entities/{id}/attachments/{attachmentId}`; attachment/photo delete action | Deletes attachment metadata and blob/thumbnail edge per REST shared-blob rules; returns removed attachment/thumbnail IDs and updated parent entity with new version | Attachment exists for entity/collection and `expectedVersion` matches; parent exists; server applies REST attachment deletion rules atomically | `record_missing`/`precondition_conflict`; fix/discard | Yes | Yes |

#### Bulk actions and batches

Bulk edit, move, tag add/remove, quick field edit, maintenance create, delete
and duplicate over an explicitly selected set are not a new server command
type. The client freezes the selected record IDs and their current base
records at action time and creates one command per selected record (the same
types above) with a shared `batchId`, its own `commandId` and independent
dependencies. Each record gets its own result: applied items accept and clear
their markers, conflicting/deleted/changed items stay in `conflict` or
`requires_review` for that record only, and unaffected items continue. Records
added to a collection or selection after the freeze are never included.
Online-only bulk collection wipe remains excluded.

#### Online-only operations (closed list)

These actions remain online-only in both deployments; they never become local
commands and direct offline attempts are refused:

| Operation | Online entry points | Reason |
| --- | --- | --- |
| Invitations, membership removal, roles, ownership, approval/preparation confirmation | `/api/v1/groups/invitations*`, `/groups/members*`, collection members/invites pages | Access, revocation journals and membership incarnation are server/online authority |
| Collection create/update, name/currency/settings, `legacyLabelOrigins`, closure/cancellation/deletion, account deletion | `/api/v1/groups*`, `/groups/closure`, `/groups/deletion-confirmation`, service deletion API, settings pages | Collection-level/admin and journaled authority; not collection content offline |
| Collection import/export, archive download/list/delete, entity CSV import/export, independent backup kit | `/api/v1/group/exports*`, `/group/import`, `/entities/import`, `/entities/export`, `/offline/.../backup-kit.*` | Import/export/backup kit are explicit online authority operations; no offline queue |
| Wipe inventory and collection tool actions (`ensure-asset-ids`, `zero-item-time-fields`, `ensure-import-refs`, `set-primary-photos`, `create-missing-thumbnails`) | `/api/v1/actions/*`, collection tools page | Administrative/bulk server maintenance; wipe inventory explicitly excluded; server-derived thumbnails are background work |
| Notifiers and maintenance notification/reminder settings | `/api/v1/notifiers*`, hosted `/groups/notifications`, collection notifiers settings | Explicit map decision: notification settings remain online |
| User profile/password/session/settings, API keys, hosted App keys, MCP enablement/channels, consent/withdrawal | `/api/v1/users/*`, `/users/self/app-keys*`, profile page, MCP routes | Identity and credentials are not collection data and cannot be queued offline |
| Printing QR/AR labels | local label renderer for confirmed items/locations; online labelmaker | No command: offline labels only for confirmed records from the snapshot; a newly locally created record becomes printable only after its create is accepted and confirmed in the snapshot, and legacy label origins stay read-only |

### Access, session, membership and sign-out

The command routes apply the same access/outcome rules as the snapshot routes
before looking at an operation receipt or writing data. A command additionally
requires a current write basis (`write` object) and matching `instanceEpoch` /
`membershipId`. The server check order is: request shape/size → interactive
session → explicit collection access (final/temporary) → current collection
write/restore gate → epoch/membership → receipt (replay/closed) → atomic
preconditions and business transaction. This order prevents a receipt or
reference from leaking another collection's data.

| HTTP/body condition | `code` / status | Client effect on copy, queue and local effect |
| --- | --- | --- |
| `200` accepted result | `status: "applied"` or `"unchanged"` | Store acceptance and authoritative records atomically; remove marker under the no-rollback rule when confirmed; nothing else changes |
| `409` precondition/rule/missing/validation conflict | `status: "conflict"` or `"rejected"`, `code` in matrix (`precondition_conflict`, `record_missing`, `dependency_missing`, `rule_violation`, `invalid_request`, `record_id_conflict`, limit codes) | No effect for this request. Operation enters `conflict` (local effect remains marked) until user accepts server state, edits/resends as a new command against current base, or discards. Independent operations and collections continue |
| `409` same ID different content | `status: "conflict"`, `code: "command_id_conflict"` | No effect for this request; operation enters `requires_review` because another accepted body may exist for that ID; user verifies/discards, never silently overwrites |
| `409` receipt/tombstone/window/epoch closed | `status: "outcome_unknown"`, `code: "replay_window_closed" │ "epoch_closed" │ "receipt_closed"` | No effect by this request; operation, local effect and files enter `requires_review` and stay on device until user decision. Never automatically resend as new |
| `409` membership changed | `status: "membership_changed"`, `code: "membership_changed"` | Server proved the old membership incarnation no longer applies: stop the old queue without auto-sending, keep operations for explicit transfer/review per rules below. No effect by this request |
| `401` | `session_unverified` | Not a refusal: keep copy, visibility, local effects and queue; pause sending (`paused`) and require fresh sign-in of the same principal. No deletion; same user/same membership resumes same command IDs |
| `403` temporary | `personal_data_consent_required`, `personal_data_consent_unavailable`, `collection_suspended` | Temporary refusal: hide copy together with its queue/local effects; pause sending and staging. Preserve operations/files; restore only after fresh confirmed success under the same epoch/membership |
| `403` final | `collection_access_lost` | Final refusal: delete metadata, files, staging, queue, receipts of local effects, local operations and outgoing files immediately; no later offline view shows them |
| `503` | `write_paused` (restore writes closed / epoch temporarily not open) or `snapshot_unavailable` | Unknown/not a refusal: keep copy and visibility, pause sending, keep operation; retry later with same ID. Snapshot may temporarily omit `write`; local queue stays |
| `429` / `5xx` / network / timeout / truncated / malformed | unlisted or retryable | Pause and retry same command ID/content with backoff (honouring `Retry-After` when present); keep local effect and files. If server later returns a definitive/unknown outcome apply that row. Nothing is deleted solely for age |
| Different user signs in / identity changes | New session | Before showing new user's UI, purge previous principal's copies, queue, overlays and files; no cross-principal read/replay; accepted server effects of previous user remain |
| Explicit sign-out/logout-all or local disable offline | Local action plus server logout when reachable | Show count of unsubmitted operations and ask confirmation; cancel keeps everything; confirm deletes that scope's copy, queue, local effects and outgoing files immediately without waiting for network. In-flight/already accepted requests may still commit on the server; accepted server actions are not promised to be undone. Late responses are ignored after purge |

**Named outcome scenarios (normative):**

- **Lost response.** After commit, the server loses the response or the phone
  loses connectivity. The client cannot tell whether it applied; it retries
  the exact same `commandId` and canonical content. While the receipt is
  replayable the server returns the recorded result and no second effect. If
  the app closes, the operation stays in IndexedDB as `pending` (with an `inflight` lease) or `paused`;
  another tab takes over after lease expiry and retries the same ID.
- **Object deleted online.** An offline edit, move, attachment, maintenance or
  delete targeting a record deleted by another channel gets `record_missing`
  conflict with no effect. The deleted object's local overlay remains in
  `conflict` until the user accepts the server absence (removing the local
  effect), fixes if a different target exists, or discards. A create with a
  record UUID already used online gets `record_id_conflict`; it never
  overwrites or creates a second object.
- **Destination deleted or changed online.** Creating/moving into a deleted
  location, tag, type or template returns `dependency_missing` with the
  referenced ID and current state; moving a location when a cycle or a
  competing move is detected returns `precondition_conflict`/`rule_violation`.
  No partial create/move and no silent fallback to another location. The
  local effect stays conflict; dependent operations are shown as waiting and
  user fixes or discards.
- **Simultaneous edits.** Commands editing different fields merge even when
  REST/MCP/import changed other fields concurrently: the server compares only
  the supplied `expected` values and returns the full merged record with a new
  version. Commands editing the same field return `precondition_conflict`
  with current value/version; the second edit is never overwritten. Addressed
  tag additions/removals preserve other tags added online; addressed custom
  fields preserve untouched fields. Placement/type changes compare placement
  inputs and child versions atomically under the graph lock.
- **Reauthorization after session expiry.** `401 session_unverified` pauses
  and keeps the queue for the same principal; after the same user signs in
  again, a fresh write-prepared snapshot with the same `membershipId` and
  `instanceEpoch` allows the same command IDs to resume, and the server
  receipt replays any committed command. No new user or expired-session rule
  deletes operations.
- **User change.** Another user signing in purges the previous principal's
  copies, queue and files before any UI for the new user; old command IDs are
  never sent under the new session/scope. Accepted server actions from the old
  user remain server data subject to normal access, not something the new
  user's client replays or cancels.
- **Removal and reinvitation (new membership incarnation).** If the device
  learned a final refusal, the old copy and queue were deleted and there is
  nothing to transfer. If the queue still exists because the device was
  offline/never observed the removal, a fresh snapshot after the same user is
  invited again has a different `membershipId` (and possibly new epoch): the
  old queue is stopped and is never sent automatically. The UI offers
  explicit transfer only from the still-existing queue after a fresh
  snapshot, only for creations of the user's own new records/values/files and
  edits to existing records that currently exist and are editable under the
  new membership; every transferred operation gets a new `commandId` and
  rebuilt preconditions. Deletes, moves and bulk actions are not transferable;
  an old creation with unknown outcome is shown for reconciliation before
  transfer so a duplicate is not created silently. If no queue exists, no
  transfer prompt lists operations.
- **Explicit sign-out or disabling offline during an in-progress send.** The
  confirmation shows the number of unsubmitted operations and warns that a
  request already sent may still complete. Cancelling preserves everything;
  confirming deletes local copy/queue/files and closes the old tab's work.
  The server does not recall an accepted command and this contract does not
  promise to undo server effects or dangling local-only files.
- **Temporary refusal versus unknown.** Consent/suspended responses hide the
  hidden copy and its queue; a subsequent network loss or `401` does not
  unhide it. Only a fresh confirmed success under the same membership/epoch
  makes it visible and resumes the queue; a different membership stops it.

### Safe replay window and epochs

The server stores a command receipt **in the same working-database transaction
as the business change and `stateRevision` increment** (including staging
promotion markers for file commands). The receipt key is
`(collectionId, principalId, commandId)` and stores canonical content SHA-256,
`instanceEpoch`, `membershipId`, `acceptedAt`, `replayWindowEndsAt`, resulting
`stateRevision`, the full result body and a status (`applied`, `unchanged` or
`closed`). Because the receipt and effect commit together, within one safe
epoch there is never a committed effect without a receipt or a receipt without
its effect.

**Safe replay window.** The server returns the recorded result for a retry
with the same ID and canonical content only while the receipt is replayable.
The default window is **30 calendar days from server acceptance**
(`replayWindowEndsAt = acceptedAt + 30 days`); deployments may configure a
shorter window for a deployment/test, and the value is reported in results.
After the window, the server marks/turns the receipt into a closed tombstone
and answers `outcome_unknown` with `code: "replay_window_closed"`; it
never executes that command ID as new. A tombstone remains until its epoch is
closed so a late retry can never be mistaken for a new command. The client
does not use the phone clock or a local timer to stop retrying or delete the
operation; the server's answer is authoritative. If the response was never
received, the client keeps retrying the same ID within its normal foreground
retry policy and the operation stays on the device; when the server eventually
answers closed/unknown, the operation enters «Требует проверки» and remains
until the user decides. A user decision may compare a fresh snapshot and
either accept the server state (removing only the local effect), discard the
local operation, or explicitly submit a new command with a new `commandId`
under the fresh snapshot; for a create the same record UUID may be retained
so a replayed creation is refused as `record_id_conflict` rather than
duplicated. An old `commandId` is never automatically reused after an unknown
outcome.

**Closing the window after a rollback.**

- **Hosted.** The supported rollback is the instance restore procedure of
  [ADR 0013](adr/0013-instance-restore-recovery-gate.md). Starting the restored
  copy with its explicit backup identity rotates `instanceEpoch` in the
  independent revocation/lifecycle journal before writes open; the journal is
  not restored from the working backup. The new epoch is reported by fresh
  snapshots. Every command carrying an older epoch (including one never sent
  before the restore or whose working receipt was rolled back) returns
  `outcome_unknown` (`epoch_closed`) and is never executed under the old ID.
  Hosted operators also have the idempotent service action
  `POST /api/service/v1/offline/epoch/rotate` (service authentication,
  body `{"operationId":"<uuid>"}`), which durably records a fresh random epoch
  in the independent journal and returns `{"instanceEpoch":"<opaque>",
  "rotatedAt":"<RFC 3339>"}`; repeating the same operation ID returns the same
  epoch, and old receipts/tombstones become closed. This server action closes
  replay after any supported data rollback outside the restore path; it never
  undoes accepted business effects. Before writes reopen, the restore gate
  returns `503 write_paused`/`write` omitted from snapshots, so clients pause
  rather than deleting operations.
- **Self-host.** Self-host has no built-in restore signal. The server keeps
  the current replay epoch in the working database **and** an operator-managed
  marker file configured by `HBOX_OFFLINE_EPOCH_FILE` (a path the operator
  keeps outside the database backup set and protects with normal server file
  permissions). The marker contains `epoch=<opaque>` and `replay=open|closed`.
  Offline commands are accepted and snapshots include `write` only when all
  three conditions hold: (1) the marker exists and says `replay=open`;
  (2) the epoch stored in the working database equals the marker epoch;
  (3) a command's `instanceEpoch` equals that value. If any condition fails,
  snapshots are read-only (no `write`) and command requests return
  `outcome_unknown`/`epoch_closed`; no old command is executed as new. After
  restoring a working database or any data rollback, the operator must:
  1. stop/quiesce the server so no writer is active;
  2. restore the database/files;
  3. run the documented operator-only epoch rotation action (for example the
     server's `offline-epoch rotate` command, which writes a fresh random
     epoch, sets the marker to `replay=open`, updates the database epoch and
     closes all old receipts/tombstones in one transaction; it must not be
     available to ordinary collection users);
  4. start the server and verify that a fresh snapshot's
     `write.instanceEpoch` is a new value and that `write` is present before
     reconnecting users.
  If the operator restores only the database and skips rotation, the marker/database
  epoch mismatch fails closed. If a restore includes both the database and a
  copy of the marker with the same old epoch (a full-volume restore), the
  server cannot detect that rollback; this contract does not promise to
  detect arbitrary or full-volume restores. The operator procedure is the
  required condition for admitting old command IDs after any restore; the
  server does not claim to detect a restore that preserves all markers.

### Files, duplication and local storage

**Outgoing files are separate from commands and confirmed downloads.** A new
blob for `attachment.createFile` (or a copied local outgoing file) is stored
in IndexedDB in the `outgoingFiles` store keyed by scope and attachment/command
IDs, separate from command JSON and from the confirmed `files` store. It is
kept until the server definitively accepts it and the result is committed, or
the user discards the operation, or access is finally lost/deleted. A snapshot
update never deletes an outgoing file or downloaded file needed by a queued
operation, its local effect or a confirmed result not yet in the base. A
definitive final refusal deletes outgoing files with the copy; a local
operation conflict/quota failure does not silently delete the blob.

**File upload protocol.** `attachment.createFile` uses the multipart route
above with client `attachmentId` and declared `sizeBytes`/`sha256`. A body or
file part exceeding the deployment's configured upload size limit is refused
with HTTP `413` and code `invalid_request` before any attachment row or
canonical blob exists; staging is cleaned. The multipart `command` part must
precede the `file` part so access and write gates are checked before any file
bytes are accepted; a different part order returns `400` `invalid_request`.
The server must:

1. authenticate the interactive session and check explicit collection access,
   restore write gate, file gate, epoch/membership and body limit before
   accepting data;
2. look up the receipt first: an exact replay returns the recorded result
   without writing a second row/blob/quota charge; same ID with different
   content returns `command_id_conflict`;
3. stream the body into staging storage keyed to the upload, never exposing
   it as an attachment; reject wrong length/hash/MIME, interrupted bodies or
   access loss and clean staging; an interrupted upload leaves no visible row;
4. in one database transaction recheck access/membership/epoch, parent entity
   existence, `attachmentId` absence, primary-photo expectation, technical
   ceiling and hosted attachment allowance/quota, insert the attachment row and
   receipt with incremented `stateRevision`, and reserve bytes; promote/mark
   the staged blob and finish cleanup safely on retry; a failure rolls back the
   row/charge and never publishes an incomplete file;
5. return complete authoritative attachment/entity records with new versions.
   A retry after lost response returns the same result; a crash between storage
   and database commits is reconciled idempotently so no second row, second
   charge or partial file appears. Retrying the whole file within the replay
   window is allowed and produces one effect.

**Local duplication of a record with files not on the device.** Duplicating
offline (`entity.duplicate`) shows the new entity under its client UUID with
copied attachment metadata marked as **not downloaded** (placeholder
preview/filename/type, no open/download blob, `fileReady=false`); the device
does not need the source bytes. The duplicate command copies only
server-confirmed source attachments/maintenance present at the source
`expectedVersion`; local outgoing attachments not yet accepted are not
silently copied (a user who wants them copied waits for acceptance/refreshes).
The server copies the actual source files/rows atomically on commit even when
the device lacks the bytes, returns new attachment IDs/versions, and the
client replaces the provisional local entries atomically without rollback.
The copied files remain not-downloaded placeholders until the user explicitly
selects/downloads them or they are opened online and fetched by the normal
file route; source downloaded blobs are not automatically duplicated locally.
An external link duplicates as metadata only. File quota/ceiling failure leaves
the local duplicate in conflict/requires review without half-copied files.

**Local storage shortage.** If IndexedDB quota or a transaction failure prevents
saving an operation/overlay/outgoing blob, the save fails atomically: the UI
reports failure and does not show the change as saved, and the previous copy,
queue and files stay intact. The user can free space and retry; the client
never silently drops an operation or needed file. If server attachment
storage/allowance/ceiling is exhausted, the server returns a conflict/limit
failure with no row/blob/charge and the local operation/file remains until the
user discards or frees space; already committed data is unchanged.

### Migration, incompatible servers and boundary cases

- **Old read-only copy migration.** The existing IndexedDB schema and data
  (`principals`, `versions`, `copies`, `files`, `staging`, selections,
  preferences and read-only snapshots) are upgraded atomically with explicit
  schema versioning to add queue/overlay/confirmed-result/outgoing-file/lease
  stores without dropping old snapshots, files, labels, file selections or
  preferences. If the upgrade transaction fails or storage is full, the old
  read-only store remains usable and no queue is enabled. Migrated copies
  never synthesize commands or write markers; they remain read-only until a
  fresh write-prepared snapshot is downloaded and validated under this
  contract. Old snapshots keep `legacyLabelOrigins` behavior and old
  `snapshotVersion` values only as display identifiers; no old snapshot or
  old client is allowed to write from missing write metadata.
- **Incompatible server.** A server that returns no `write` object yields
  read-only snapshots and read-only copies (existing queue, if any, stays
  paused with its local effects/files). A server returning a
  `write.contractVersion` greater than 1 or malformed write metadata is
  treated as incompatible for writes: keep the existing visible copy and all
  queue entries/files, do not enable/advance writes and do not delete data;
  surface a compatibility notice and resume only when a compatible snapshot
  arrives. An unsupported command type/version returns `rejected`/
  `invalid_request`/`unsupported_contract` with no effect; it is not retried
  blindly. A persisted operation whose contract version is unsupported stays
  on device for the user to export/copy or discard after compatibility returns.
- **Already-started send during sign-out or disable offline.** The count in the
  confirmation covers unsubmitted operations; an in-flight request may still
  complete and be accepted by the server. The client stops processing/ignoring
  late results for the purged principal/collection, and does not promise to
  recall or undo server-accepted actions. A later snapshot for that principal
  shows accepted server state; the server never rolls it back because the
  client signed out. If the user cancels the confirmation, the operation and
  in-flight request continue normally.
- **Server outage during snapshot update or upload.** Staging leftovers are
  removed on restart/retry; the previous complete copy, queue and local files
  remain usable; no partial metadata or file is published. A snapshot update
  never deletes an operation, confirmed result or file still needed by the
  queue.
- **No automatic expiry or background work.** Operations have no age-based
  expiry; the device clock cannot expire them. There is no background sync,
  periodic sync, push wake-up or closed-app sending; foreground open/resume/
  reconnect/tab coordination sends eligible operations as in ADR 0022/0024.

### Common examples

The canonical small fixtures for both server and client tests are in
[`docs/contracts/offline-write-v1.examples.json`](contracts/offline-write-v1.examples.json).
The following excerpts illustrate the five required distinctions and the
named edge outcomes; the fixture file contains the complete command/result
objects.

**Local save, pause, accepted, conflict and «Требует проверки».** Saving the
following update offline stores it in `pending` («Сохранено на устройстве»)
with the local card showing `Cordless drill 18 V`; when offline/`401`, it
becomes `paused` («Пауза») and keeps the same `commandId` and local effect.
After connectivity and a confirmed session, the server returns `applied` with
`stateRevision` 43 and the full updated entity; the client stores it and
clears the marker without flashing `Cordless drill` back. A competing online
edit returns `conflict` with the current field value, and a closed replay
window or epoch returns `outcome_unknown` -> `requires_review`; both keep the
local effect marked until the user acts.

```json
{
  "contractVersion": 1,
  "commandId": "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e7f",
  "collectionId": "11111111-1111-4111-8111-111111111111",
  "instanceEpoch": "epoch_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
  "membershipId": "mem_01JQ8Z6N2R7Q2K8R5T1V3X9B2C",
  "type": "entity.update",
  "payload": {
    "entityId": "44444444-4444-4444-8444-444444444444",
    "scalars": {
      "set": { "name": "Cordless drill 18 V" },
      "expected": { "name": "Cordless drill" }
    }
  },
  "preconditions": { "entityExists": true }
}
```

Conflict response from a fresh command in another tab with the same stale base
(no effect; user compares expected/current and decides):

```json
{
  "contractVersion": 1,
  "commandId": "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e80",
  "status": "conflict",
  "code": "precondition_conflict",
  "reason": "field_mismatch",
  "stateRevision": 43,
  "conflicts": [
    {
      "recordType": "entity",
      "recordId": "44444444-4444-4444-8444-444444444444",
      "field": "name",
      "expected": "Cordless drill",
      "current": "Cordless drill 18 V",
      "currentVersion": "ver_01JQ8Z8B1B2C3D4E5F6G7H8J9K"
    }
  ],
  "current": {
    "entities": [
      {
        "id": "44444444-4444-4444-8444-444444444444",
        "version": "ver_01JQ8Z8B1B2C3D4E5F6G7H8J9K",
        "assetId": "000-002",
        "name": "Cordless drill 18 V",
        "description": "18 V",
        "notes": "Battery is in the case",
        "quantity": 1,
        "insured": false,
        "archived": false,
        "createdAt": "2026-01-01T10:00:00Z",
        "updatedAt": "2026-12-21T12:02:00Z",
        "parentId": "88888888-8888-4888-8888-888888888888",
        "locationId": null,
        "entityTypeId": "33333333-3333-4333-8333-333333333333",
        "tagIds": ["22222222-2222-4222-8222-222222222222"],
        "serialNumber": "",
        "modelNumber": "",
        "manufacturer": "",
        "purchaseDate": null,
        "purchaseFrom": "",
        "purchasePrice": 0,
        "soldDate": null,
        "soldTo": "",
        "soldPrice": 0,
        "soldNotes": "",
        "lifetimeWarranty": false,
        "warrantyExpires": null,
        "warrantyDetails": "",
        "fields": [
          {
            "id": "55555555-5555-4555-8555-555555555555",
            "type": "text",
            "name": "Voltage",
            "textValue": "18 V",
            "numberValue": 0,
            "booleanValue": false,
            "timeValue": null
          }
        ],
        "attachments": [
          {
            "id": "66666666-6666-4666-8666-666666666666",
            "version": "ver_01JQ8Z7A4B2C3D4E5F6G7H8J9K",
            "kind": "original",
            "type": "photo",
            "primary": true,
            "title": "drill.jpg",
            "mimeType": "image/jpeg",
            "sizeBytes": 123456,
            "externalLink": false,
            "url": null,
            "thumbnailId": "77777777-7777-4777-8777-777777777777"
          },
          {
            "id": "77777777-7777-4777-8777-777777777777",
            "version": "ver_01JQ8Z7A5B2C3D4E5F6G7H8J9K",
            "kind": "thumbnail",
            "parentAttachmentId": "66666666-6666-4666-8666-666666666666",
            "type": "thumbnail",
            "primary": false,
            "title": "",
            "mimeType": "image/jpeg",
            "sizeBytes": 8192,
            "externalLink": false,
            "url": null
          }
        ]
      }
    ],
    "tags": [],
    "entityTypes": [],
    "templates": [],
    "maintenanceEntries": []
  }
}
```

**Independent edits merge; same-field edit conflicts.** Editing `notes` while
another channel edits `name` succeeds and returns the merged entity; editing
`name` with an old expected value returns the conflict above. Tag
add/remove commands carry `{"tags":{"add":["<id>"],"remove":[]}}` and preserve
other tags; custom field operations are addressed by field ID/name and
`expected`; `entity.move` compares placement inputs and listed child
versions. `entity.duplicate` on a source whose photo was never downloaded
creates the server-side copy, while locally showing the copied photo as a
not-downloaded placeholder until result IDs are confirmed.

**Lost response replay and different content with the same ID.** Retrying the
command above after a lost response returns the exact recorded body with
`status: "applied"` and `stateRevision: 43` without creating a second effect.
Reusing the ID with `name` changed from `18 V` to `20 V` returns
`command_id_conflict` and no effect.

**Missing destination and deleted object.** A move/create targeting a deleted
location returns `conflict` with `reason: "dependency_missing"`, the missing
ID and current records; a delete of an entity already deleted online returns
`conflict` with `reason: "record_missing"` unless the exact receipt is replayed.
The local effect stays conflict and no partial change is applied.

**Restore/epoch closure.** After a hosted restore starts or a self-host
operator rotates the epoch, the old command with the old `instanceEpoch`
returns `status: "outcome_unknown"`, `code: "epoch_closed"`; the client marks
it «Требует проверки» and never sends it as new. A fresh write-prepared
snapshot carries the new `instanceEpoch`; the user may explicitly transfer or
recreate allowed work with a new `commandId`.

**File upload retry.** Two identical multipart `attachment.createFile`
requests with the same `commandId`/SHA-256 return one accepted attachment row
and one quota charge; a body truncated before completion returns no attachment
and leaves the local outgoing file for retry; a client-initiated logout during
an upload may let the server finish accepting it, and the accepted result is
not undone by the logout.

## Observable checks

The following checks are the testable contract for the implementation tasks
of #169.

### Data and snapshot checks

1. A snapshot of collection A contains exactly A's collection, entities,
   locations, tags, types, custom fields and attachment metadata; it never
   contains B's IDs, names, counts, paths or blobs. A request for B with A's
   session gets the same `collection_access_lost` as an unknown UUID.
2. The response has `contractVersion: 1`, matching `collectionId`, non-empty
   per-collection `snapshotVersion`, `capturedAt`, and the documented fields;
   `collection.legacyLabelOrigins` is the collection's normalized list or an
   empty array, and a snapshot saved by an older version without that field
   loads as an empty list. `history` is an empty array when no events fit and
   `historyWindow` reports the documented bounds and `truncated`; a snapshot
   saved without `history` loads as empty history and without `historyWindow`
   as the default window with `truncated: false`, while `contractVersion` and
   `write.contractVersion` stay `1`. A snapshot without
   `write`/versions/`templates`/`maintenanceEntries` loads as read-only; a
   write-prepared snapshot has `write.contractVersion: 1`, non-empty
   `instanceEpoch`/`membershipId`, `stateRevision`, record versions, templates
   and maintenance entries. It has no internal blob paths, credentials,
   members, invitations, other settings or commercial/session data.
3. Concurrent snapshot and write tests show one read point: an entity/update
   is either fully present or fully absent in the response; SQLite and
   PostgreSQL behave the same.
4. Offline search/filter/sort tests cover free-text token AND matching over
   names/descriptions/serial/model/manufacturer/notes/purchase source/tag
   names/custom-field text, `#assetId`, case/Cyrillic handling, all documented
   filters, archive modes and sort directions. No file-content/OCR search is
   performed and Meilisearch typo matching is not required.
5. QR/AR old labels `/a/{assetId}` and `/assets/{assetId}` resolve in the
   selected saved collection; a label under an origin in
   `collection.legacyLabelOrigins` resolves `/item/{uuid}`, `/location/{uuid}`,
   `/a/{assetId}` and `/assets/{assetId}` while an unknown origin or other path
   is rejected. An explicit `?collection=<uuid>` resolves only a saved
   collection and uses its own legacy origins; an unsaved/foreign collection
   shows unavailable without reading another copy. The built-in scanner path
   works with no network.
6. File route returns exact original and thumbnail bytes for listed IDs of
   the path collection, rejects cross-collection IDs, never redirects or
   fetches external links, and returns `file_unavailable` for a missing/blocked
   listed file. Thumbnails are saved by default; per-type and per-item original
   selection and space release obey the rules above.
7. An interrupted metadata or file update, browser restart or offline event
   keeps the last complete metadata snapshot and committed blobs usable;
   staging leftovers are removed; no partial file is ever shown as committed.
   No artificial expiry exists: moving the device clock past any session TTL,
   30-day closure or 90-day session deadline does not delete or hide the copy;
   no background sync registration or server-side snapshot/job is created.

### Access, state and policy checks

8. Fresh `200` is confirmed success and restores visibility after a temporary
   refusal. `personal_data_consent_required`/`personal_data_consent_unavailable`
   and `collection_suspended` hide (not delete) the copy; after an unknown
   result or connectivity loss it stays hidden until a fresh success. A
   confirmed final `collection_access_lost` deletes metadata, blobs and staging
   immediately.
9. Expired/unverified session (`401 session_unverified`), network loss,
   timeout, `429`, `5xx`, truncated/invalid JSON and contract-version mismatch
   never delete or hide the copy and never change its last confirmed
   visibility. An old permission cache is never used to answer a consent or
   access check; the next online request reaches the server.
10. Hosted temporary blocks (repeat consent, commercial pause/expiry, active
    closure) hide until confirmed restoration; restore not yet prepared is
    unknown/`503` and a restore file gate is `file_unavailable`; hosted
    confirmed membership revocation and collection/account deletion delete;
    self-host membership removal/deletion delete when confirmed; expired
    self-host sessions are not refusals. The hosted/self-host matrix is tested
    separately.
11. Local storage never grants server access: after revocation, deletion or
    session expiry, direct server requests still fail under the existing
    middleware; snapshot/file/backup-kit/command/attachment-command routes
    return `Cache-Control: no-store` on hosted and self-host, never emit
    `X-ThingAtlas-Offline-Cache`, and are absent from service-worker caches.
    Existing hosted `no-store` and existing self-host service-worker behaviour
    remain otherwise unchanged.
12. Explicit offline sign-out clears all of the current user's IndexedDB
    copies, files, queue entries, overlays and outgoing files without network
    (show the unsubmitted count confirmation when anything is unsubmitted); a
    different user/identity cannot see them and the previous user's data is
    purged on change. Disabling offline for a collection deletes its copy and
    queue (with confirmation for unsent operations); disabling a type frees
    only unselected files and keeps individually selected files and files
    needed by the queue.
13. Read-only baseline: status conditions for «Онлайн», «Офлайн» and
    «Синхронизация» match the table; for a non-write-prepared copy direct
    navigation to every write/admin URL in offline or syncing mode does not
    render an editable form and redirects/refuses to read-only; no offline
    mutation is queued or sent after reconnect; URL `?collection` switches
    only to a saved collection; back/forward navigation re-evaluates the
    guard. For a visible write-prepared copy supported forms open locally and
    save commands, while online-only admin routes still refuse offline.

### Backup kit checks

14. Backup kit routes require an explicit online request with a live session
    and current ordinary access; offline, anonymous, expired-session,
    consent-blocked, paused, closing and deleted-collection requests produce
    no download and no server artifact. The owner export-window exception is
    not accepted for backup kit creation; the existing collection export route
    still follows its own contract.
15. CSV is readable and matches the existing entity CSV format for the
    collection at the request time. ZIP contains exactly `inventory.csv`,
    `manifest.json` and only the explicitly selected blob-backed originals at
    the documented paths; thumbnails, derived files and external links are
    never included. Empty, foreign, invalid, derived or removed IDs reject the
    whole request with `422 invalid_request` without leaking another
    collection; a truncated/failed download is not accepted as a kit.
16. After download, clearing IndexedDB/browser storage, signing out, revoking
    membership or deleting the collection does not delete or hide the
    downloaded kit; the PWA has no mechanism to manage it afterwards. Its
    CSV/ZIP content reflects the download date and opens without the PWA or
    network.

### Offline write checks

17. A collection is write-enabled only after a fresh snapshot with
    `write.contractVersion: 1`, non-empty `instanceEpoch`/`membershipId`,
    `stateRevision`, record versions, templates and maintenance entries is
    validated and published. Old read-only snapshots, migrated copies,
    snapshots without `write`, unsupported higher write contract versions and
    snapshots from an incompatible server remain read-only (or pause queue
    without deleting it); no command is synthesized from old data. Local save
    is atomic in IndexedDB: quota/transaction failure reports failure and shows
    no successful local change; old copy/files/queue remain.
18. The closed operation matrix covers every supported command type with
    REST and UI entry points; online-only operations (invitations/access,
    import/export/backup kit, wipe inventory, tool actions, notification
    settings, identity/credentials, collection settings) never become local
    commands and direct offline attempts are refused. QR/AR printing works
    offline for confirmed records; a newly created local record becomes
    printable only after acceptance is confirmed. Command routes stay
    interactive-session-only, explicit-collection-only, `no-store`, absent
    from service-worker caches and unavailable to App keys/MCP/API keys in
    both deployments.
19. `snapshotVersion` and the device clock are never used as record versions
    or preconditions. Record versions are opaque, equality-compared, cover the
    documented fields/relations, change when any online channel (REST, hosted
    MCP, import or another command) modifies covered data, and are returned in
    every accepted result. `stateRevision` increments transactionally with
    collection changes and orders snapshots/results.
20. Every command runs atomically on SQLite and PostgreSQL: preconditions are
    checked against current rows inside the write transaction, including
    concurrently committed REST/MCP/import/other-command changes; no
    check-then-write race applies a stale field, graph cycle, missing
    destination or stale child list. A failed precondition applies no partial
    change for that command. Bulk actions are per-explicit-record commands
    with shared `batchId` and separate results; late-added records are not
    affected.
21. Independent scalar, custom-field and tag operations merge. Two commands
    editing `name`/`notes` and addressed tag/custom-field changes preserve each
    other; the same field changed concurrently returns `conflict` with current
    value/version and never overwrites. Addressed tag add/remove never replaces
    the whole list. Placement/type/cycle/child-version and type/template rules
    conflict explicitly.
22. Commands have stable client `commandId`, `collectionId`, epoch,
    membership, canonical content hash and immutable canonical retry body. Same
    ID/content retry after lost response returns the exact recorded result with
    one server effect (including creates/duplicates/uploads/delete side
    effects); same ID/different content returns `command_id_conflict`.
    Concurrent/restarted clients and tabs converge on one effect; leases never
    change the command ID/content. Each command result returns complete
    authoritative changed/removed records and new versions; `applied`/
    `unchanged` is the only acceptance that atomically replaces local effect
    without UI rollback; conflict/unknown never removes the local marker. A
    late snapshot with lower `stateRevision` cannot roll back confirmed values;
    a snapshot with equal/higher `stateRevision` lets the confirmed overlay be
    dropped.
23. Local states/UI labels distinguish «Сохранено на устройстве», «Пауза»,
    «Принято сервером», «Конфликт» and «Требует проверки»; the status line
    shows total remaining across collections and `/offline` shows sending and
    problems per collection; counts are durable across restart and exclude
    accepted confirmed results. Operations have no age expiry.
24. Lost response, deleted object, deleted/moved destination, simultaneous
    edit, reauthorization, user change and removal/reinvitation each match the
    named outcome scenarios: lost response replays once; missing object or
    dependency returns conflict with no partial apply; `401` pauses and keeps
    queue for same user; different user purges old data before UI; a new
    membership stops the old queue and never auto-sends it; explicit transfer
    only uses still-existing queue with new command IDs and only allowed
    creates/values/files or edits to currently existing records, excluding
    deletes/moves/bulk and reconciling unknown old creations; transfer prompt
    is absent after the queue was deleted.
25. Temporary refusals hide copy together with queue/local effects; an unknown
    outcome or connectivity loss keeps them hidden until fresh success.
    Confirmed final `collection_access_lost` deletes metadata, blobs, staging,
    queue, local effects and outgoing files immediately. `503 write_paused`
    (restore writes closed) and `401`/`429`/`5xx`/network/truncated responses
    pause with retry and never delete or hide the copy.
26. Explicit sign-out/logout-all or disabling offline shows the count of
    unsubmitted operations and asks confirmation; cancel preserves everything;
    confirm deletes only the selected user/collection copy/queue/files/data
    without waiting for network. An in-flight request may still be accepted by
    the server; accepted actions are not recalled or undone and late responses
    are ignored after purge.
27. Safe replay window: receipts and tombstones are committed atomically with
    business effects in the working database/epoch; default 30-day window is
    server time; within it exact retry returns recorded result; after it the
    server returns `outcome_unknown`/`replay_window_closed` and never executes
    the ID as new; tombstones survive late retries until epoch closure. The
    client never deletes or stops retrying based on device clock; an unknown
    outcome leaves the operation «Требует проверки» until an explicit user
    decision (accept server state, discard, or new command with new ID under
    fresh snapshot; create UUID reuse is refused as `record_id_conflict` rather
    than duplicated).
28. Hosted restore rotates `instanceEpoch` in the independent journal before
    writes open; old-epoch commands return `outcome_unknown` even when working
    receipts were rolled back, and writes are `503 write_paused`/read-only
    during recovery. `POST /api/service/v1/offline/epoch/rotate` with service
    auth is idempotent by operation ID, durably records a fresh epoch, closes
    old receipts/tombstones and returns it; it does not undo business effects.
29. Self-host observes the explicit replay-admission condition: marker file
    (`HBOX_OFFLINE_EPOCH_FILE`) exists with `replay=open`, database epoch equals
    marker epoch and command epoch equals both; otherwise snapshots omit write
    and commands return `outcome_unknown`/`epoch_closed`. A database-only
    restore without marker rotation fails closed; the documented operator
    rotate procedure updates marker+DB atomically, closes old receipts and
    produces a new snapshot epoch. A full-volume restore preserving the same
    marker is explicitly not detected or promised.
30. `attachment.createFile` is one idempotent multipart command with client
    attachment ID, declared size/SHA-256; staging is never visible; incomplete,
    wrong-hash, wrong-MIME, interrupted, unauthorized or over-ceiling/allowance
    uploads leave no attachment row, partial file or second quota charge, and
    staging is cleaned. Retry after lost response returns the same row/result.
    Access/session/epoch/parent/primary-photo/restore-file-gate checks rechecked
    before commit; quota/ceiling failures leave local operation/file for
    resolution. External links remain metadata only and are never fetched as
    bytes.
31. Local duplication of a record whose files are not downloaded shows copied
    attachment metadata as not-downloaded placeholders (filename/type/placeholder
    preview, no offline open blob), copies server-side files atomically on
    commit even though the device lacks bytes, and replaces provisional local
    entries with confirmed IDs/versions without rollback. Local outgoing
    attachments not yet accepted are not silently copied; source downloaded
    blobs are not automatically duplicated; copied files become downloadable
    separately. Duplicate retries never duplicate rows/files/charges.
32. Snapshot updates preserve pending operations, confirmed results not in the
    base, outgoing files and files needed by the queue; interrupted staging
    never replaces the last complete copy. Old IndexedDB read-only schema/data
    migrates atomically preserving snapshots/files/selections/preferences;
    migration failure leaves the read-only copy usable and writes disabled;
    migrated copies require a fresh write-prepared snapshot. Incompatible
    server/write version keeps copy+queue paused/readable, does not enable
    writes or delete data, and resumes only with a compatible snapshot.
33. Shared fixture `docs/contracts/offline-write-v1.examples.json` parses
    against the contract and is used by both server and client tests for
    command envelopes, accepted/conflict/outcome_unknown results, replay,
    independent edits, missing dependencies, membership change and file
    upload/duplicate cases. Both sides reject the documented wrong-content,
    stale-field and unsupported-version cases without effect.
