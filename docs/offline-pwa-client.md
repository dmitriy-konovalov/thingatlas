# Offline PWA client module interface

> This document describes the read-only module installed by
> #172–#175 and #177. The offline write contract from #240/#241
> ([ADR 0024](adr/0024-offline-write-queue.md) and the
> [offline writes section](offline-pwa-v1.md#offline-writes)) replaces its
> "read-only, no mutation queue" statements for write-prepared collections;
> the queue and write modules are implemented by the follow-up tasks #242–#254.
> Existing copy, file, status and backup-kit interfaces otherwise stay the
> baseline described here.

Tasks #172–#175 and #177 install the storage and foreground-sync module,
status and write blocking, local screens/search, attachment downloads/settings
and the independent backup kit for the offline collection copy and the
Workbox cache rules from [offline PWA contract v1](offline-pwa-v1.md). QR/AR
scanner integration stays in task #176.

## Files

- `frontend/lib/offline/types.ts` — snapshot contract types (including
  `collection.legacyLabelOrigins`, the #204 contract extension implemented by
  #207 and #208), scope, selection, state and outcome types.
- `frontend/lib/offline/snapshot-validation.ts` — complete-response validation
  and field whitelist (unexpected properties such as tokens are dropped).
  The contract adds `collection.legacyLabelOrigins` as the collection's
  normalized origin list; a snapshot saved by an older version without the
  field is accepted with an empty list, including copies already stored in
  IndexedDB, which are normalized when read.
- `frontend/lib/offline/outcome.ts` — typed HTTP outcome classification.
- `frontend/lib/offline/source.ts` — `OfflineSnapshotSource` and
  `OfflineFileSource` with HTTP adapters for
  `GET /api/v1/offline/collections/{collectionId}/snapshot` and
  `GET /api/v1/offline/collections/{collectionId}/files/{fileId}`.
  `TestOfflineSnapshotSource` and `TestOfflineFileSource` live in
  `frontend/test/support/offline-test-source.ts` for deterministic tests.
- `frontend/lib/offline/store.ts` — IndexedDB repository (`principals`,
  `versions`, `copies`, `files`, `staging` stores, schema version 1).
- `frontend/lib/offline/client.ts` — `OfflineSyncClient` foreground controller.
- `frontend/lib/offline/files.ts` — file selection helpers
  (`requiredOfflineFileIds`, `requiredOfflineFiles`,
  `listOfflineAttachmentTypes`), attachment lookup and typed file-response
  classification/streaming validation.
- `frontend/lib/offline/attachment-writes.ts` — pure `attachment.createFile`,
  `attachment.createLink`, `attachment.update` and `attachment.delete` draft
  builders, SHA-256 and attachment metadata helpers, primary-photo/outgoing
  dependency collection and safe cancellation checks for unsent local
  attachments. New file bytes stay in the separate `outgoingFiles` store until
  the server accepts the command; the local view reads outgoing files for
  previews, and an accepted upload is promoted into the committed `files` store
  in the same transaction that records the result.
- `frontend/lib/offline/command-outcome.ts` — typed command response
  classification, including `413 invalid_request` upload-too-large rejections,
  which stay explicit conflicts instead of retrying forever.
- `frontend/composables/use-offline-collection-files.ts` — reactive copy,
  selection and committed-file view plus local blob open/download helpers.
- `frontend/pages/offline.vue` — collection offline settings screen (save or
  remove a copy, data/file readiness, type and individual file selection,
  per-file open/download, quota/storage display).
- `frontend/components/Item/AttachmentThumbnail.vue`,
  `AttachmentsList.vue` and `ImageDialog.vue` — shared attachment UI: saved
  thumbnails/originals and still-outgoing local uploads open from IndexedDB
  without a network, a missing thumbnail shows a placeholder, and an
  unprepared file is marked and disabled.
- `frontend/components/Entity/CreateAttachments.vue` and `EditAttachments.vue`
  — item/location attachment blocks: add local files/photos and external links
  through the offline write controller, preview local files, edit metadata,
  choose the primary photo and delete attachments. Prepared copies show the
  same local-save/paused/accepted/conflict/requires-review status and explicit
  retry for paused uploads; ordinary online copies keep the REST upload flow.
- `frontend/lib/data/pwa-cache.ts` — Workbox runtime cache rules and cold-start
  precache patterns used by `nuxt.config.ts`.
- `frontend/lib/offline/guard.ts` — read-only decisions for visible state,
  write dialogs, direct edit/admin routes and API write requests.
- `frontend/lib/offline/session-cache.ts` — minimal local identity cache and
  IndexedDB active-principal fallback for cold offline startup.
- `frontend/composables/use-offline-mode.ts` — app-wide client lifecycle,
  active collection state and explicit offline sign-out.
- `frontend/components/App/OfflineStatus.vue` — visible
  «Онлайн / Офлайн / Синхронизация» indicator in the default layout.
- `frontend/lib/offline/search.ts` — local database-equivalent query planner,
  tokenizer, Unicode folding, filters, sorts and pagination over a snapshot.
- `frontend/lib/offline/collection-reader.ts` — maps one snapshot to the
  API-shaped entity cards, lists, location tree, tags, types, fields, assets
  and derived statistics.
- `frontend/composables/use-collection-reader.ts` — the single reading
  interface used by screens: confirmed online access keeps using the REST API,
  while syncing/offline saved collections read the visible snapshot. A hidden
  copy or unsaved explicit collection resolves to unavailable instead of
  falling back to another collection.

Task #171 only needs to keep the server route shape from the contract; the HTTP
adapter already targets it and has no generated API dependency. The HTTP
adapter intentionally does not use `useUserApi()`: its global `401`/`403`
interceptors redirect or invalidate the session, while the offline contract
requires typed outcomes that keep the copy and let the sync controller decide.
The exemption is recorded in
`.github/instructions/frontend.instructions.md`. To test the module against
another transport, implement `OfflineSnapshotSource` or use
`TestOfflineSnapshotSource`.

## Creating and opening

```ts
const client = createOfflineSyncClient({
  // Stable deployment/application instance identifier, not an email.
  instanceId: deploymentInstanceId,
  // Immutable user or local-profile id (UserOut.id), not an email.
  principalId: user.id,
  source: new HttpOfflineSnapshotSource(),
  // When provided, confirmed snapshots automatically download required files.
  fileSource: new HttpOfflineFileSource(),
});

await client.open();
```

`open()` activates the principal for the application instance before any
copy is read. If another principal was active in that instance, all of its
copies, committed files, staging records and versions are deleted inside the
same transaction. Keep a separate `OfflineSyncClient` per principal or call
`open()` on the new client after sign-in; old clients can no longer read or
write the purged data.

The constructor intentionally has no email/name parameter. `instanceId` and
`principalId` enter every IndexedDB key, so copies are isolated by
application instance, user/local profile and collection.

## Reading interface for tasks #173–#176

All methods are asynchronous and read IndexedDB through the active-principal
guard:

- `client.getVisibleSnapshot(collectionId)` — returns the validated
  `OfflineSnapshotV1` only when the copy exists and is visible. A temporarily
  hidden copy, a deleted copy, an inactive principal or a schema mismatch
  returns `null`.
- `client.getFile(collectionId, fileId)` — returns a committed
  `StoredOfflineFile` (`blob`, `mimeType`, `sizeBytes`, `kind`,
  `parentAttachmentId`, `snapshotVersion`, `committedAt`) only when the copy is
  visible; when no committed file exists it falls back to a still-outgoing
  upload of the visible copy with `outgoing: true`, so local new attachments
  preview offline before acceptance; otherwise `null`.
  `client.listAvailableFileIds(collectionId)` lists both kinds for attachment
  status controls. File downloads use `store.commitFileSuccess`,
  which atomically checks the active snapshot generation, blob-backed
  attachment metadata, kind/MIME type and current selection; a completed 200
  file response confirms access and restores a temporarily hidden copy of the
  same snapshot (including refreshed confirmation/update timestamps), while a
  late response after removal, sign-out, user change, snapshot replacement or
  selection change cannot commit.
- `client.getCommittedFiles(collectionId)` and
  `client.getFileSelection(collectionId)` — committed file summaries (IDs,
  sizes, kinds) and the persisted selection for the settings screen.
- `requiredOfflineFileIds(snapshot, selection)` — selected files: all
  available thumbnails plus originals selected by type or by individual ID,
  always excluding external links. `client.setFileSelection(collectionId,
  selection)` persists the selection and immediately releases committed files
  that are no longer selected (so disabling a type keeps individually selected
  originals and removes other originals of that type); it returns the removed
  file IDs and starts a fresh file sync when `fileSource` is configured.
- `client.syncFiles(collectionId)` — starts or resumes missing required file
  downloads; `client.cancelFileSync(collectionId)` aborts the active transfer
  and prevents a late response from committing. Automatic file sync runs
  after a confirmed snapshot, foreground refresh/reconnect and selection
  change when `fileSource` is provided.
- `client.subscribe(listener)` — receives `collectionId` whenever state for
  that collection changes (snapshot/file sync start/end, progress, outcome,
  remove, logout).

File downloads fetch each file separately with `no-store`, reject a MIME type
that does not match the snapshot metadata, require a complete body matching
`Content-Length`, and never accept external links. Typed `403` responses hide
or delete the copy like a snapshot check, `401`/unknown/interrupted results
keep the last copy and mark the file missing, `404 file_unavailable` stops the
attempt while keeping the copy, and IndexedDB quota exhaustion marks
`quota_exceeded` while preserving already committed files and data readiness.
Disabling a type, removing a collection, signing out, changing principal or
cancelling a transfer aborts in-flight file responses so they cannot recreate
released files. `client.handleOffline()` also aborts active file transfers and
keeps the copy readable.

Reading data is independent from file readiness: a snapshot is usable as soon
as `dataReady` is true, even if selected files are still downloading or a
partial/quota failure left some files uncommitted.

## State interface for status card and write guard (#173)

`await client.getState(collectionId)` returns `OfflineCollectionState`:

| Field | Meaning |
| --- | --- |
| `status` | Visible PWA mode: `"online"`, `"offline"` or `"syncing"` (render as «Онлайн / Офлайн / Синхронизация»). |
| `saved` | A copy record exists for this collection (also true while temporarily hidden). |
| `principalActive` | This client's principal is still the active principal in the instance. |
| `visibility` | `"visible"`, `"hidden"` or `null` for the stored copy. |
| `readAvailable` | `true` only when the copy is visible and readable; use it to allow local read routes. |
| `dataReady` | Active metadata snapshot is present (even when temporarily hidden). |
| `filesReady` | Every selected file is committed; tracked separately from `dataReady`. |
| `accessStatus` | `"confirmed"`, `"temporary_refusal"`, `"final_refusal"` or `"unverified"`. |
| `hiddenReason` | Typed temporary refusal code while hidden, otherwise `null`. |
| `syncing` | A foreground check/update is running for the collection. |
| `snapshotVersion`, `capturedAt`, `confirmedAt` | Active snapshot identity and timestamps; `confirmedAt` is the last successful local check time. |
| `requiredFileCount`, `committedFileCount` | File readiness counters. |
| `filesSyncing` | A real file transfer is running; `status` is `"syncing"` while true. |
| `downloadedBytes`, `requiredBytes` | Actual committed/partial bytes versus advisory required bytes. |
| `downloadingFileId`, `failedFileIds`, `fileSyncError` | Current file, last failed file IDs and typed file error (`quota_exceeded`, `interrupted`, `file_unavailable`, refusal or session error). |
| `lastOutcome` | Kind of the last check outcome, or `null` after cold start before any check. |
| `writePrepared` | `true` when the visible copy carries the validated complete write basis. |
| `writeCompatibility` | `"incompatible_write"` after an unsupported write snapshot, otherwise `null`. |
| `writePausedReason` | `"session_unverified"`, `"membership_changed"`, `"incompatible_server"`, `"temporary_refusal"` or `null`. |
| `queueCounts` | Pending, paused, conflict, requires-review, accepted and total outstanding counts for this visible copy. |
| `writesSyncing` | A command request is currently in flight for this collection. |

State rules implemented by the module:

- `status === "syncing"` while a foreground snapshot request/update or file
  transfer runs.
- `status === "online"` only after a real server `200` confirmation and with a
  visible copy and no running check. A browser `online` event or
  `navigator.onLine` alone never marks the app online.
- `status === "offline"` after network loss/timeout, `401 session_unverified`,
  `429`/`5xx`, malformed response, typed refusal, explicit offline event, or a
  cold start before the first foreground check.
- Temporary refusals (`personal_data_consent_required`,
  `personal_data_consent_unavailable`, `collection_suspended`) hide the copy
  (`visibility: "hidden"`, `readAvailable: false`, `dataReady: true`) and stop
  in-flight staging without deleting data/files. Lost connectivity or `401`
  does not undo the hide; only a fresh confirmed success restores it.
- Final refusal (`collection_access_lost`) deletes metadata, files, selections
  and staging for the collection immediately.
- No timestamps or timers expire a copy. Moving the clock forward does not hide
  or delete it. Clearing browser storage simply means no copy exists on the
  next `open()`.
- A read-only copy remains read-only; a visible write-prepared copy allows
  local commands and overlays in online, offline and syncing states until a
  session, membership, compatibility or refusal barrier pauses it. Foreground
  sending uses singleton `setTimeout` retries only while the PWA is open; there
  is no background sync, periodic sync, push wake-up or service-worker
  requirement.

## App wiring for status and write blocking (#173)

`useOfflineMode()` owns one foreground client for the signed-in principal and
starts its lifecycle after the authenticated layout/middleware has a user.
`instanceId` is `window.location.origin` and `principalId` is `UserOut.id`.
The minimal user identity is cached in local storage under
`homebox/offline/session` without an expiry; when that cache is missing during
a cold offline start, the active principal stored in IndexedDB
(`getActivePrincipal`) is used instead. The offline copy also has no artificial
expiry: on a cold offline start the cached identity opens it even after the
browser session cookie expired, because only an explicit sign-out clears the
cache and copies. Browser/OS storage eviction is outside the contract; the
offline screen requests persistent storage best-effort when a copy is saved. The store also exposes `listSavedCollectionIds`, and the client
mirrors it as `client.listSavedCollectionIds()` for saved-collection discovery.
These identifiers are not credentials; only `UserOut` identity fields are
cached, never tokens.

The active collection follows the selected collection preference. The app
shows `OfflineStatus.vue` only when the active collection has an offline copy,
so ordinary online behavior is unchanged when no copy is selected. The same
composable exposes the full `OfflineCollectionState` (`dataReady`,
`filesReady`, `capturedAt`, `confirmedAt`, file counters and access details) for
the #175 collection settings screen, plus `getClient()` for its storage actions
and `waitForIdle()` for lifecycle-driven tests.

Write blocking has four layers, all driven by the same state. For a readable
write-prepared copy, the layers apply only when `writePausedReason` is set;
read-only copies keep the original rule that any saved copy outside `online`
is blocked:

- The auth middleware and a layout watcher redirect direct edit/admin URLs
  (`/item/:id/edit`, `/location/:id/edit`, `/collection/*`) to their read-only
  destination and re-evaluate on client navigation and back/forward.
- `DialogProvider` refuses write dialogs opened from menus, hotkeys or screens.
- `Requests` receives a request guard from `useUserApi()` that returns a local
  `423 offline_read_only` response before `fetch` for collection mutations, so
  even a form opened before losing connectivity cannot send a write request.
  Explicit logout and local user-settings sync remain excluded as local
  operations.
- If IndexedDB cannot be opened, the client stays inactive and ordinary online
  behavior continues without an offline copy.
- The main item/location/tag/template/maintenance/table/card controls are
  disabled or hidden in read-only mode; read actions, local preferences,
  settings and explicit sign-out/cleanup remain available.

## Offline write transport and sync interface (#245)

`frontend/lib/offline/source.ts` adds `OfflineCommandSource` and
`HttpOfflineCommandSource` for the contract routes
`POST /api/v1/offline/collections/{collectionId}/commands` (canonical JSON
command envelope) and
`POST /api/v1/offline/collections/{collectionId}/attachments`
(multipart `command` plus exact `file` bytes). Both use same-origin
`credentials`, `cache: "no-store"` and no global API redirect/session
interceptors, so typed `401`/`403` outcomes remain under the sync controller.
`frontend/lib/offline/command-outcome.ts` classifies a response into an
accepted/conflict/unknown command result or a session, temporary/final
refusal, retryable failure with `Retry-After` parsing, or cancellation.

`OfflineSyncClient` accepts `commandSource`, `ownerId`, `leaseTtlMs`,
`commandTimeoutMs`, retry backoff options, `isOnline` and `autoSync`. Its write
surface is:

- `client.saveOperation(collectionId, draft, outgoingFiles)` — validates the
  active write basis and availability, atomically stores the operation,
  overlay, dependencies and outgoing files, emits a local change and triggers
  foreground sending. Local commit does not wait for the network, and a queue
  failure never falls through to REST.
- `client.checkWriteAvailability(collectionId, options)` — returns whether a
  command (and optional dependencies) can be saved under the current visible
  write basis, with a typed blocked reason (`not_saved`, `hidden`,
  `not_write_prepared`, `incompatible_server`, `unsupported_operation`,
  `session_unverified`, `membership_changed`, `dependency_blocked`, etc.).
- `client.getLocalView(collectionId)` and `client.getVisibleSnapshot(...)` —
  the confirmed snapshot with accepted results not yet represented by a
  snapshot and pending local overlays on top.
- `client.flushWrites(collectionId?)`, `client.retryOperation(collectionId,
  commandId?)`, `client.retryWrites(collectionId?)` and
  `client.notifyAuthenticated()` — foreground send attempts, manual retry
  after a recoverable failure and same-principal re-authentication.
- `client.getQueueSummary()` — total outstanding counts across visible saved
  collections; `client.subscribe` also fires on queue/overlay/result changes.

`submitCollectionWrite(client, request)` in
`frontend/lib/offline/write-interface.ts` is the shared single write path: it
queues a supported command for a write-prepared collection even while online,
falls back to the provided REST action only when no command path applies
(unsaved or read-only copy, online-only action), and never calls REST after a
queue attempt. `OFFLINE_COMMAND_TYPES` is the closed command matrix set.

`useOfflineMode()` creates the client with `HttpOfflineCommandSource`, exposes
the reactive cross-collection `queueSummary`, `flushWrites`, `retryWrites`,
`retryOperation` and, while a session barrier is active, asks the server for a
fresh snapshot confirmation on the next authenticated navigation instead of
clearing the barrier locally. Automatic sending
runs on launch, `pageshow`, visible `visibilitychange`, `online`, after a
confirmed snapshot and after a local save; dependent operations wait for their
accepted dependency and `$bind` resolution, independent operations and other
collections send concurrently, and cross-tab leases serialize ownership using
the persistent operation fence. An expired session pauses sending until the
same principal authenticates again; a membership change stops old-basis
operations for explicit review; `handleOffline()` aborts in-flight sends and
pauses them; `close()` leaves the persisted lease for another tab to take over
after expiry with the same command ID and frozen wire envelope.

`useCollectionReader()` reads a write-prepared visible copy from the client's
local view (online and offline) so cards, search and tree show local edits
before confirmation and across snapshot races; accepted results and newer
snapshots replace local values atomically without a rollback flash.

## Foreground sync and lifecycle

```ts
client.setActiveCollection(collectionId);
const stop = client.startLifecycle();
```

`startLifecycle()` registers launch/`pageshow`/`visibilitychange`/`online` and
`offline` listeners and triggers an immediate foreground check for the active
saved collection. `online` only schedules a real request; the result decides
the state. `offline` switches the visible status to offline without changing
the copy. Call `stop` (or `client.close()`) on teardown. Without a DOM (tests),
call `handleLaunch()`, `handleOnline()`, `handleVisibilityVisible()`,
`handlePageShow()` or `handleOffline()` directly and `waitForIdle()` to await
scheduled foreground checks.

Other actions:

- `client.saveCollection(collectionId)` — explicit user action enabling a
  collection; creates the copy after a confirmed snapshot.
- `client.refreshCollection(collectionId)` — foreground update/check of an
  already saved copy (including hidden ones for restoration).
- `client.removeCollection(collectionId)` — disabling offline for the
  collection deletes its copy, files and staging and blocks late responses.
- `client.logout()` — explicit sign-out clears all copies of the current
  principal even without network. Call it for the sign-out and logout-all UI
  actions; do not tie it to `401 session_unverified`, which keeps the copy.
- `client.close()` — aborts in-flight checks and closes owned IndexedDB
  connection.

When a fresh check starts for a collection, any older in-flight check in the
same client is aborted and its late response is ignored. Starting a check also
reserves a monotonic per-collection check sequence in IndexedDB; every outcome
application must still be the newest sequence. Across tabs, therefore, a late
response from an older check (success or refusal) cannot overwrite a newer
check's result, refusal, logout, removal or newer state. Success publishing
also compares the local revision/generation transactionally, so it can never
mix a partial or stale snapshot with files or state from another generation.

## Storage and atomic replacement

Each update validates and whitelists the complete response, writes the new
snapshot to `staging`, then atomically publishes it in one IndexedDB
transaction that also bumps the local revision, removes unreferenced committed
files and deletes the staging record. A failure, abort, quota error or restart
leaves the previously published copy readable; `open()` cleans staging
leftovers. `files` records are keyed by instance, principal, collection and
file ID (never URL/token). Local records carry `schemaVersion: 1` and a
per-collection revision guard.

## Independent backup kit (#177)

`frontend/lib/offline/backup-kit.ts` implements the explicit online backup-kit
downloads for the tools page. It is deliberately separate from IndexedDB and
from the offline copy:

- `loadBackupKitOriginals(collectionId, options)` reads the collection snapshot
  through the existing validated snapshot transport and returns only
  blob-backed original attachments (no thumbnails or external links).
- `downloadBackupKitCsv(collectionId, options)` calls
  `GET /api/v1/offline/collections/{collectionId}/backup-kit.csv` and saves the
  received blob as a normal browser download.
- `downloadBackupKitZip(collectionId, attachmentIds, options)` calls
  `POST /api/v1/offline/collections/{collectionId}/backup-kit.zip` with the
  explicit non-empty selection and saves the received blob.

Both download helpers only return `completed` after the whole response body has
been received and saved; a truncated or failed response returns a typed
failure or `unknown` outcome and never saves a file. The tools page keeps these
actions disabled offline or while access is blocked, shows that the result is
a snapshot at download date stored outside the PWA, and never starts a
download automatically. The module follows the same fetch exemption as the
snapshot transport so `401`/`403` outcomes stay typed and do not trigger the
global session interceptor.

## Offline files and settings (#175)

The backend route
`GET /api/v1/offline/collections/{collectionId}/files/{fileId}`
(`HandleOfflineCollectionFile`) resolves only blob-backed originals and
thumbnails of the path collection, never redirects or serves external links,
honours the hosted restore file gate, streams exact bytes with `no-store` and
the stored `Content-Type`, rechecks access during streaming and returns
`404 file_unavailable` for missing/foreign/blocked IDs.

The settings screen lives at `/offline` (linked from the profile page and the
collection selector) because `/collection/*` admin routes are redirected to a
read-only destination offline. It shows each collection's save/remove action,
separate data and file readiness, captured/confirmation dates, actual transfer
progress, browser storage usage, quota/interruption/unavailable errors, a
checkbox per attachment type from the snapshot, and an individual
download/preserve action per original file. External links are shown as links
only. The page and attachment components subscribe to the client and refresh
from IndexedDB so local settings/cleanup remain usable offline.

The existing item and location screens read entity data through the #174
collection reader and use the shared attachment components for files in both
online and local-read modes. Photos use saved thumbnails (or a placeholder
when no thumbnail exists, without downloading an original against the
setting), document actions open/download committed blobs locally, and
unprepared files are visibly marked and disabled. Ordinary online API
behaviour is unchanged when the collection is online.

## Workbox cache policy

`frontend/lib/data/pwa-cache.ts` is wired into `nuxt.config.ts`. The SPA shell
assets are explicitly precached (cold start), while `/api/v1/offline…` is
routed to `NetworkOnly` before the existing self-hosted `/api` `NetworkFirst`
rule. Snapshot/file/access responses therefore never come from the runtime
cache; the validated snapshot is stored only in IndexedDB.

### Cold offline start prerequisites

IndexedDB copies are readable only while the PWA process is alive. After the
user force-quits the installed PWA, the browser must load the SPA shell from
the service worker precache, so cold offline start requires a **secure
context**: HTTPS (or `localhost`) and a supported service worker. On a plain
`http://` origin outside `localhost` browsers do not register a service
worker; iOS then shows its own network error page («Включите Wi-Fi…») after a
force-quit even though IndexedDB already holds the copies.

`/offline` shows a «Холодный запуск без сети» readiness card driven by
`checkOfflineColdStartReadiness()` in
`frontend/lib/offline/cold-start.ts`. It reports `ready` only when the service
worker is activated and the revisioned root shell `/` is in the Workbox
precache; otherwise it explains `pending`, `shell_missing`,
`insecure_context` or `unsupported`. Keep the PWA open online until the card
says `ready`, and verify it on the device before testing a cold offline launch.
The service worker precaches the shell on first install; `navigator.onLine`,
IndexedDB or an installed manifest alone do not make a cold offline start
work.

The auth middleware and the collections loader must not block the SPA shell on
a network request during a cold start: when the browser reports offline they
open the saved copy with the cached local identity immediately without calling
`/api/v1/users/self` or `/api/v1/groups/*`, and when the browser reports online
but those requests hang they fall back to the cached identity and saved
snapshots after a short timeout (4 s). This prevents iOS from leaving a blank
page or an empty collection selector while an Airplane Mode request stays
pending.

## Local screens and database-equivalent search (#174)

`useCollectionReader()` is the shared read interface for cards, location
pages, the location tree, lists, search, tags, asset-label redirects and the
home summary. Online pages keep the ordinary API response and behavior when
the foreground check confirmed access (`Онлайн`). While a saved collection is
`Синхронизация` or `Офлайн`, the same methods read its visible snapshot from
IndexedDB; if the copy is hidden or an explicit `?collection=<uuid>` names a
collection that is not saved for this user, the layout shows the generic
offline unavailable notice and no collection data.

`frontend/lib/offline/search.ts` isolates all local query work. It mirrors the
backend database search engine rather than Meilisearch:

- query tokenization splits whitespace, keeps quoted phrases together, drops
  empty/duplicate tokens and caps at eight tokens; every token must match a
  name, description, serial/model number, manufacturer, notes, purchase source,
  tag name or custom-field text value;
- matching uses Unicode case/accent folding equivalent to SQLite `hb_fold` and
  PostgreSQL with `unaccent`. A PostgreSQL profile without `unaccent` is not
  exposed by the snapshot contract; the offline target is the folded database
  profile;
- `#<assetId>` lookup, all current filters (type/location/subtree/parent,
  tag descendants with any/all/negation, archive modes, exact custom-field
  values, photo presence from server attachment metadata (`primary` photo attachment), item/location mode
  and child filtering), all current sort fields/directions including the
  nearest-location sort with nulls last and name tie-break, and local
  pagination/total price match `repo_entity_selector.go` and the database
  search package;
- file contents are never indexed, there is no typo tolerance, and the photo
  filter uses snapshot attachment metadata (`primary` original photo), not
  whether a local binary was downloaded;
- entity `createdAt`/`updatedAt` in the snapshot keep RFC 3339 fractional
  seconds so timestamp sorting preserves server order for entities created
  within the same second.

`frontend/lib/offline/parity.test.ts` runs the same dataset and queries
through the live `/api/v1/entities` endpoint and the local reader, comparing
entities, order, pagination and total price; it passes against SQLite and
PostgreSQL (including the `unaccent` profile).

Screens changed to the reading interface: `search.vue` (filters, saved
queries applied without a page reload, empty results), `item/[id]`,
`location/[id]`, `locations.vue` tree, `assets/[id]` (`/a/{assetId}`),
`tags`/`tag/[id]`, `home` and `use-item-search.ts`. Attachment binary viewing
stays untouched for #175; local `EntityOut.attachments` carries the snapshot
metadata (and external-link URLs) through the agreed attachment interface.
The collection selector switches between visible saved collections in-app
while offline, remounting the current screen against only the newly selected
snapshot and resetting the shared stores so results never merge. The
`?collection=<uuid>` query opens a saved collection and otherwise shows the
unavailable notice while offline.

## Built-in QR scanner and AR (#176)

`frontend/lib/offline/labels.ts` is the single label parser and snapshot
resolver used by the scanner dialog, the AR composable, `/a/{assetId}`,
`/assets/{assetId}` and direct item/location views:

- `/item/<uuid>`, `/location/<uuid>` and a bare UUID resolve by the actual
  entity type in the snapshot, so a UUID opens either an item or a location.
- The legacy `/a/<assetId>` form (and `/assets/<assetId>`) searches only the
  selected collection, or the explicitly named saved collection when the URL
  carries a valid `?collection=<uuid>` query. A single match opens the
  entity, several matches show the existing multiple-items list, and no match
  in the local copy shows `offline.label_not_found_in_copy` instead of
  claiming server-side absence. It never scans another collection's matching
  number.
- An absolute `http://` or `https://` label URL is accepted when its origin is
  in the active collection's `legacyLabelOrigins` list, both online (from the
  active collection) and offline (from `collection.legacyLabelOrigins` in the
  saved snapshot). For such a legacy origin only `/item/<uuid>`,
  `/location/<uuid>`, `/a/<assetId>` and `/assets/<assetId>` are mapped to the
  current application; unknown origins and unknown paths are rejected. The
  same rules apply in the scanner dialog, AR mode and offline resolution, and
  the explicit `?collection=<uuid>` query is preserved.
- An explicit `?collection=<uuid>` is preserved through scanner, AR clicks
  and redirects. It opens only when that collection has a visible saved copy;
  otherwise the generic unavailable state is shown without falling back to
  the selected collection.
- AR resolves each detected label through the same path, shows a location's
  name and stored items from the saved snapshot, and uses the resolved route
  (including an explicit collection query) when a card is tapped. Missing
  records in the offline copy use a separate `scanner_ar.not_found_in_copy`
  message, not the online "not found" wording.

The AR worker (`frontend/workers/barcode-detector.ts`) uses the existing
`barcode-detector`/`zxing-wasm` decoder. `zxing-wasm` is a direct dependency
and `zxing_reader.wasm` is imported as a versioned local build asset; the
worker overrides ZXing's `locateFile` with that local URL so no CDN is used
at runtime. `pwaColdStartGlobPatterns` includes `wasm` alongside the worker JS
chunks, `scripts/verify-pwa-build.mjs` fails if no wasm is emitted or missing
from the generated service-worker precache, and the Playwright cold-start test
checks the precached wasm and decodes a QR through the real worker after the
network is lost while asserting there are no external requests.

Automated browser checks cover saved and absent copies, old labels, UUIDs,
ambiguous numbers, explicit collections, scanner UI and AR UI on
Chromium/Firefox/WebKit (the canvas-camera scanner case is Chromium-only). The
#204 contract extension requires scanner and AR checks to cover legacy label
origins too: accepted `http://`/`https://` origins and rejection of foreign
origins or unknown paths.
The cold-start Playwright case also checks that the worker and wasm URLs
requested on the first offline AR open are local URLs present in the
service-worker precache, that no external request is made, and that the real
bundled worker decodes a QR while the browser is offline. Synthetic camera
streams and fake AR workers are not physical-device tests.

### Real-device acceptance scenarios for #178

The acceptance matrix, measurements and open findings are in
[offline-pwa-acceptance.md](offline-pwa-acceptance.md). Run these scenarios on a
physical iPhone and a physical Android phone before closing the map; record the
device, OS, browser and result for each item. Do not replace a physical run with
the synthetic Playwright checks.

**iPhone (Safari, installed PWA):**

1. Open the site over HTTPS (or `localhost`), install the PWA from Safari
   (`Поделиться` → «На экран “Домой”»), sign in, enable the offline copy of a
   collection that contains at least one item with an item QR label, at least
   one photo thumbnail and one document attachment selected for offline use,
   and one storage location with a location QR label; wait for «Онлайн» after
   the copy is ready and confirm that `/offline` shows «Холодный запуск без
   сети» as ready.
2. Open the installed PWA from the Home Screen for the first time with camera
   permission still undecided; open «Сканер» and allow camera access. Expected:
   the live camera preview appears without an error or repeated permission
   prompt.
3. Enable Airplane Mode, close the PWA from the app switcher, and launch it
   again from the Home Screen. Expected: the shell starts offline, shows
   «Офлайн», and opens the saved collection's item, location and search
   screens; nothing is queued for upload. Open the item with saved
   attachments and verify that the photo preview and the saved document open
   or download from the local copy without network access; record both
   «Открыть» and «Скачать» results (known open defects: #187, #188).
4. In offline mode open «Сканер» and scan the printed item QR label (UUID or
   legacy `/a/...` number), and a label printed under an origin listed in the
   collection's «Прежние адреса этикеток». Expected: the matching item card
   opens from the saved copy. For an `/a/...` number shared by two items, the
   list of matches is shown; for a number absent from the saved copy, the
   message says it is missing from the offline copy rather than that it does
   not exist.
5. Scan the storage-location QR label and, when available, open the AR mode.
   Expected: the location name and its saved contents are shown; tapping the
   AR card opens the location screen. Scan a label for another saved
   collection with `?collection=<uuid>` and verify it opens that saved copy;
   try an unsaved collection id and verify the unavailable notice.
6. Repeat the first offline AR open with Web Inspector/network capture
   enabled. Expected: the worker script and `zxing_reader-*.wasm` load from
   the local origin/PWA cache; no CDN or other network request is made.

**Android (Chrome, installed PWA):**

1. Open the site over HTTPS (or `localhost`), install the PWA from Chrome
   («Установить приложение»), sign in, enable and finish the offline copy as
   above (including a selected photo and document attachment), confirm
   «Онлайн» and check that `/offline` shows the cold-start readiness as ready.
2. Clear the camera permission for the site or app, open «Сканер» and grant
   permission in the Android prompt. Expected: camera preview starts; denying
   permission shows the localized camera-permission error.
3. Turn on Airplane Mode, force-stop or close the installed PWA, then launch
   it from the app drawer. Expected: cold offline launch shows «Офлайн» and
   reads the saved collection without API requests. Open the item's saved
   photo and document offline; verify that both can be read without a network
   request.
4. Scan the item QR label, then the storage-location QR label. Expected: the
   item opens its card; the location opens its screen; AR shows the location
   name with saved contents and tapping opens the location. Verify the same
   ambiguity, missing-in-copy message, explicit saved collection and unsaved
   collection behavior as on iPhone.
5. With Chrome remote debugging or the Network panel attached after Airplane
   Mode, open AR for the first time. Expected: no network/CDN request for the
   worker script or WebAssembly decoder; decoding still produces the AR card.

## Offline write basis in the snapshot validator

`frontend/lib/offline/types.ts` and `snapshot-validation.ts` model the write
basis from [offline writes](offline-pwa-v1.md#offline-writes) alongside the
read-only snapshot. A snapshot without `write` remains valid and is normalized
as read-only: older copies without record versions, `templates` or
`maintenanceEntries` load with empty arrays and `defaultTemplateId: null`, and
`isWritePreparedSnapshot()` returns false. A snapshot with a write section is
accepted only when `write.contractVersion` is 1, `stateRevision` is a
non-negative integer, `instanceEpoch` and `membershipId` are non-empty, every
tag, entity type, entity and attachment has a non-empty `version`, and both
top-level template/maintenance arrays are present. An unsupported higher write
contract version or an incomplete write basis rejects the whole response, so
the existing visible copy and queue stay paused without enabling writes.

## Offline entity forms (#246)

The first end-to-end write path lives in three shared modules so later tasks
can extend the forms without reimplementing them:

- `frontend/lib/offline/entity-forms.ts` builds pure `entity.create`,
  `entity.update` and `entity.move` drafts, normalizes date/custom-field
  values, rebases server-confirmed scalars, tags and custom fields onto
  untouched form values, and collects pending dependency command IDs (`tag.create`,
  `entityType.create`, local parent/location creates and earlier edits that
  overlap the same scalar, tag or custom-field operation, so independent edits
  stay independent). `entity.update` sends only changed scalars with matching
  `expected` values, addressed `tags:{add,remove}` and addressed custom-field
  operations.
- `frontend/composables/use-entity-write.ts` is the form-side single write path
  over `submitCollectionWrite`/`saveOperation`. It blocks read-only copies
  before any REST fallback, tracks queued commands and exposes the distinct
  local-save, pause, server-accepted, conflict, review and error states with one
  shared phase table and status precedence. The shared `useEntityEditWrite`
  controller owns the local baseline, confirms untouched server-assigned values
  (such as `assetId`) before each update, and reuses the same dependency and
  retry logic for both editors; entity detail pages use the same local view and
  status resolution through `useEntityWriteStatus`.
- `frontend/components/Entity/WriteStatus.vue` renders those states with the
  contract labels («Сохранено на устройстве», «Пауза», «Принято сервером»,
  «Конфликт», «Требует проверки») and a localized failure reason.

`CreateModal.vue`, the item edit page and the location edit page save through
this module in a visible write-prepared copy (while online they also use the
command queue, not REST). The attachment blocks are extracted into
`components/Entity/CreateAttachments.vue` and
`components/Entity/EditAttachments.vue` with the
`entity-create-attachments-slot` / `entity-edit-attachments-slot` markers; in
prepared copies they render read-only metadata and hide online attachment
mutations, so #254 connects local attachments in those two components without
rewriting the field editors. Placement/type/type-conversion controls are
connected through `buildEntityMoveActionDraft` and save `entity.move` commands
from the editors (#253). In a prepared copy the general create modal connects
template selection and last-used template restore to
`entity.createFromTemplate`; inline tag creation still belongs to #248, and
the ordinary online form without a prepared copy keeps its existing REST path.
The old read-only and hidden copy guards still redirect direct edit URLs and
refuse local writes. Search, the locations tree and detail screens refresh
from the local view through `useOfflineRefresh`.

## Offline card, list and label actions (#253)

- `frontend/lib/offline/entity-actions.ts` builds pure `entity.move`,
  `entity.delete`, `entity.duplicate` and addressed entity update drafts from
  the local view, binds versions of earlier pending edits/creations with
  `$bind`, freezes explicit child lists when syncing locations, and plans bulk
  actions as one command per frozen selected UUID sharing a `batchId`.
- `frontend/composables/use-entity-actions.ts` is the shared queue-or-REST
  action layer for the item/location detail pages, bulk dropdown and
  `ItemChangeDetails` move/tags dialog. A visible write-prepared copy always
  queues the command (online too); only an un-prepared online collection uses
  ordinary REST. Online-only actions such as wiping inventory stay REST-only
  and are refused while the prepared copy is offline.
- `frontend/composables/use-entity-batch-results.ts` and
  `components/Entity/BatchResultPanel.vue` show the per-record partial result
  for a bulk `batchId` (applied / waiting / needs attention) and restore the
  latest batch with unresolved operations after a restart.
- `frontend/lib/offline/offline-labels.ts` resolves printable item, location
  and asset labels from confirmed local records only (accepted results overlay
  the confirmed base; pending local creations/duplicates are excluded until
  accepted), keeps the current `/a/{assetId}`, `/item/{uuid}` and
  `/location/{uuid}` address rules, renders QR/label images locally without
  `/qrcode` or `/labelmaker`, and keeps legacy label origins read-only for old
  labels. `LabelMaker.vue`, `PageQRCode.vue` and the bulk label generator use
  this module offline.
