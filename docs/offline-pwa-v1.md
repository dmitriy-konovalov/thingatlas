# Offline PWA contract v1

This is the normative contract for the offline collection copy, its snapshot
and file reads, the client access states and the independent backup kit. It
implements the map [#169](https://github.com/dmitriy-konovalov/thingatlas/issues/169)
and the decision in [ADR 0022](adr/0022-offline-collection-copies.md). Examples
use fictional values.

It does not change the ordinary online REST API, hosted MCP, App keys, the
existing collection export/import contract or the stored data model, except
for the `collection.legacyLabelOrigins` field added by
[ADR 0023](adr/0023-collection-import-and-legacy-label-origins.md). Where
this document says "must", an implementation that does not satisfy it is not
conforming.

## Terms

- **Offline collection copy**: the snapshot metadata and downloaded files of
  one chosen collection stored in IndexedDB for one user's read-only use on one
  browser profile without a network. This contract also refers to the same
  thing as the local copy.
- **Collection snapshot**: the consistent server answer about one collection
  at one read point, returned by the snapshot route. A snapshot is not stored
  on the server and has no server-side lifetime.
- **Snapshot version**: the opaque `snapshotVersion` string in a snapshot
  response. It identifies that capture to the client only. It is not a bearer
  token, an entitlement, a delta base or an expiry.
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
  "collection": {
    "id": "11111111-1111-4111-8111-111111111111",
    "name": "Home",
    "currency": "RUB",
    "legacyLabelOrigins": ["https://homebox.example.com"]
  },
  "tags": [
    {
      "id": "22222222-2222-4222-8222-222222222222",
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
      "name": "Location",
      "description": "",
      "isLocation": true,
      "icon": ""
    }
  ],
  "entities": [
    {
      "id": "44444444-4444-4444-8444-444444444444",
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
  ]
}
```

The list includes every entity of the collection, both items and locations, in
the same public field semantics as the current entity output where relevant,
but flattened for a consistent local store: `parentId` and `locationId` are
IDs or `null`, `entityTypeId` is an ID or `null`, `tagIds` are IDs, custom
fields are inline values, and attachments are inline metadata without storage
paths. Derived values such as child counts, resolved location paths and total
price are computed by the client from these records. The snapshot excludes
members, invitations, roles, ownership, collection settings, notifiers,
statistics endpoints, billing/commercial data, sessions, keys, logs and all
server credentials. It must never contain another collection's rows, names,
counts or identifiers.

`entityTypes` carries the public type fields (`id`, `name`, `description`,
`isLocation`, `icon`) needed to show and filter items and locations. `tags`
carries the public tag summary fields needed for filtering, sorting and
display. `collection` carries only `id`, `name`, `currency` and
`legacyLabelOrigins`. `legacyLabelOrigins` is the collection's normalized list
of previous label address origins (same values as the collection API field,
empty array when unset); clients treat an absent field in a snapshot saved by
an older version as an empty list. Attachment `path` and internal blob keys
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

## Client states, write prohibition and URL rules

The PWA displays one of **«Онлайн» / «Офлайн» / «Синхронизация»** for the
selected saved collection, derived from observable conditions:

- **Онлайн**: the browser can reach the server, the current principal has a
  live session and the last completed server check confirmed ordinary read
  access to the collection, and no check/update is running. Writes may be
  offered only in this state and go through the ordinary online API, where all
  server checks still apply. An online collection that is not saved for
  offline keeps the existing online behaviour.
- **Синхронизация**: the PWA is online and a foreground access check, snapshot
  read or file update for the collection is running (on open, visibility,
  reconnect, route navigation into a saved collection, or an explicit refresh).
  Reads come from the last complete local copy; creation/edit/delete controls
  and write routes remain disabled until the check/update ends and the state
  becomes Онлайн. This avoids editing a stale local card.
- **Офлайн**: no server is reachable, the session/result is unknown, or the
  browser has no usable online access check. Reads use the visible local copy
  if one exists; otherwise an offline notice is shown. Writes are disabled
  everywhere; nothing done offline is stored in a mutation queue or sent to
  the server when connectivity returns. On reconnect/open/visibility the PWA
  moves to Синхронизация for its foreground check; temporary/final outcomes
  follow the table above.

There is no periodic background sync, background fetch, push wake-up or
closed-app check in this contract. "Automatic update after reconnection" means
an open or next-opened PWA checks in the foreground when it can.

Local-copy work is read-only at every entry point, including direct URLs:
read routes such as `/items`, `/locations`, `/tags`, `/search`,
`/item/{id}`, `/location/{id}`, `/tag/{id}`, `/a/{assetId}`,
`/assets/{assetId}` and `/scanner-ar` resolve from the saved snapshot. Write
or administrative routes such as `/item/{id}/edit`, `/location/{id}/edit`,
create/new/import routes and `/collection/index/{settings,members,invites,notifiers,tools,entity-types}`
must not render editable forms in Офлайн or Синхронизация; they redirect or
replace to the nearest read route (for example `/item/{id}` or `/location/{id}`)
or show the read-only/offline notice, including on back/forward navigation.
Direct API writes attempted offline are refused client-side and, if they reach
the server, are still refused by the ordinary server authentication/access
checks; no write is replayed later.

URL collection selection uses an explicit valid `?collection=<uuid>` when
present (the existing internal-link helper) and otherwise the currently
selected collection. Offline an explicitly named collection opens only if a
copy for it is saved for the current user; an unsaved or foreign collection
shows a generic unavailable state without falling back to another collection's
data. External-link attachments are not available as offline files. Explicit
sign-out/logout-all remains available offline and clears all copies of the
current user even if the server cannot be reached. Before any different
principal's UI is shown, the previous principal's copies are deleted.
Disabling offline for a collection deletes that collection's copy locally;
removing a type releases its unselected files while keeping individually
selected files.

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
| Confirmed membership revocation | `403 collection_access_lost` | `403 collection_access_lost` | Final refusal: delete copy and files |
| Collection deletion confirmed / deleted group / unknown UUID / another collection | `403 collection_access_lost` (same generic answer) | `403 collection_access_lost` (same generic answer) | Final refusal: delete copy and files; no foreign data leak |
| Explicit sign-out or logout-all, even offline | Local user action plus server logout when reachable | Local user action plus server logout when reachable | Delete all copies of the current user immediately without waiting for network |
| Different user signs in / identity changes | New session | New login/session | Purge previous principal's copies before showing the new user's UI |
| Local disable offline for a collection | Local only | Local only | Delete that collection's copy; server data and other copies unchanged |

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
   loads as an empty list. It has no internal blob paths, credentials,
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
    middleware; snapshot/file/backup-kit routes return `Cache-Control: no-store`
    on hosted and self-host, never emit `X-ThingAtlas-Offline-Cache`, and are
    absent from service-worker caches. Existing hosted `no-store` and existing
    self-host service-worker behaviour remain otherwise unchanged.
12. Explicit offline sign-out clears all of the current user's IndexedDB
    copies and files without network; a different user/identity cannot see
    them and the previous user's copies are purged on change. Disabling offline
    for a collection deletes its copy; disabling a type frees only unselected
    files and keeps individually selected ones.
13. Status conditions for «Онлайн», «Офлайн» and «Синхронизация» match the
    table; direct navigation to every write/admin URL in offline or syncing
    mode does not render an editable form and redirects/refuses to read-only;
    no offline mutation is queued or sent after reconnect; URL `?collection`
    switches only to a saved collection; back/forward navigation re-evaluates
    the guard.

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
