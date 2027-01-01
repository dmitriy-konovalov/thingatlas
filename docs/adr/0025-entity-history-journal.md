# Record entity history in an append-only delta journal

Status: Accepted
Date: 2026-12-31
Issue: [#292](https://github.com/dmitriy-konovalov/thingatlas/issues/292)
Map: [#291](https://github.com/dmitriy-konovalov/thingatlas/issues/291)
Amended: 2026-12-31 by [#294](https://github.com/dmitriy-konovalov/thingatlas/issues/294) — the core REST route `GET /api/v1/entities/{id}/history` is allowlisted for App keys and the internal MCP channel and recorded in the hosted MCP v1 route matrix under the future tool name `get_entity_history`; the SaaS MCP tool itself remains [thingatlas-saas #360](https://github.com/dmitriy-konovalov/thingatlas-saas/issues/360). The payload contract is fixed in [entity-history-v1.schema.json](../contracts/entity-history-v1.schema.json) with [examples](../contracts/entity-history-v1.examples.json).

Amended: 2027-01-01 by [#298](https://github.com/dmitriy-konovalov/thingatlas/issues/298) — effective placement is compared as the effective storage location together with the ancestor container path. Moving a storage location or parent changes that path for inheriting descendants even when their direct parent and nearest location IDs stay the same; the implicit move records `implicit: true`, the causing entity snapshot and the causing event ID when the direct action wrote an event.

Amended: 2027-01-01 by [#320](https://github.com/dmitriy-konovalov/thingatlas/issues/320) — the history source for changes made in the application is `app` instead of the retired `offline`. It covers PWA edits whether made online or accepted from the offline write queue; `web`, `api`, `mcp`, `import` and `system` remain unchanged. Existing journal rows are migrated to `app`, and older archives and offline snapshots carrying `offline` are normalized to `app` on import and read. Rolling back the migrations converts `app` back to `offline`, so events recorded after the upgrade take the retired source on a downgrade. In the Russian interface the source is labelled «Приложение».

## Context

Map [#291](https://github.com/dmitriy-konovalov/thingatlas/issues/291) adds
entity history to ThingAtlas: a collection member opens an item or storage
location and sees its movements, including implicit ones, and changes to user
fields, tags, custom fields, attachments and maintenance, with author, history
source and time. History is complete online, available in a bounded window in
an offline collection copy, and included in collection export and import. The
REST API serves history to every collection member and to a read-only App key;
a separate MCP tool is tracked in
[thingatlas-saas #360](https://github.com/dmitriy-konovalov/thingatlas-saas/issues/360).

Entities are items and storage locations, and locations form a parent tree. An
entity's actual placement is its effective storage location and its parent
container; changing either is visible to users as a move. Changes can affect
descendants too: moving a location or parent, resetting location overrides and
changing an entity's type between location and item can change the effective
placement of descendants without those descendants being edited directly.

Changes arrive through many paths: the web interface, REST API clients, hosted
MCP, the offline write queue, collection and CSV import, and internal or
background operations. [ADR 0022](0022-offline-collection-copies.md) keeps an
explicit offline collection copy in IndexedDB, and
[ADR 0024](0024-offline-write-queue.md) queues offline domain commands with
server-side receipts and replay rules. History must be defined before the
storage, repository, write-capture, offline, UI and export/import tasks start,
so every path records the same domain facts and the offline copy has one
bounded contract.

## Decision

1. **Keep history for every entity and make it read-only for all collection
   members.** Every entity, including storage locations, has entity history.
   Any member of the collection may read it under the ordinary collection
   access and isolation rules, regardless of role; no member can edit or delete
   an event. A read-only App key may read history through the REST API under
   the same collection permission and isolation rules as reading the entity
   itself. There is no history write endpoint.

2. **Store an append-only journal of deltas written in the same transaction as
   the change.** A history event records the delta of one change: what changed
   from what to what, or where an entity moved from and to. Names of referenced
   records (locations, parents, tags, custom fields, attachments and
   maintenance entries), the author and the history source are stored as
   snapshots in each event, so later renaming or deleting a referenced record
   does not rewrite or break past events. The history source is one of `web`,
   `api`, `mcp`, `app`, `import` or `system`; `app` covers changes made in the
   application, including online PWA edits that pass through the offline write
   queue. Events are inserted through the
   repository in the same database transaction as the business change; a
   rolled-back change leaves no event. Events are never updated or deleted
   individually. Creation, changes and movements are recorded; a change that
   leaves the entity unchanged writes nothing.

3. **Group the events of one action into a change revision.** Events produced
   by the same action share a revision and a time, so a field change, a move
   and any implicit moves caused by that action read as one action. One action
   can produce an update event and a move event; implicit moves of descendants
   belong to the same revision and time as the causing action.

4. **Define a move by effective placement and record implicit moves of
   descendants.** A move is a change of an entity's actual storage location,
   its ancestor container path, or parent container; effective placement is the
   pair of the effective storage location and the ancestor container path.
   Changing only a location override
   that leaves both the actual storage location and parent unchanged is not a
   move. Moving a storage location or parent, resetting location overrides of
   descendants and changing an entity's type between storage location and item
   can change the effective placement of descendants; every affected descendant
   gets its own implicit move event in the same revision as the causing action.
   Descendants whose effective placement does not change get no event, and
   renaming a location or changing its properties without changing placement
   creates no implicit moves.

5. **Do not backfill existing records, record deletion or keep history after
   deletion.** No baseline is created for records that exist before this
   feature is deployed; their history begins with later changes or remains
   empty. Deleting an entity does not create a history event. Deleting an
   entity or its collection removes the corresponding history events by
   cascade; history has no separate retention after its entity or collection is
   deleted.

6. **Bound offline history with an age and event-count window.** An offline
   collection copy includes only events from the last 12 months, at most 100
   events per entity and at most 20,000 events per collection. Unconfirmed local
   changes in the offline write queue are never shown in history. An offline
   change appears in history only after the server accepts it, with the
   server-recorded time and never the device clock. The online history is not
   bounded by this window.

7. **Include history in collection export and import, with no collection-wide
   feed in the first version.** Collection archive export includes entity
   history and import restores it with the entities. History is read for one
   entity at a time; the first version has no collection-wide history feed.

8. **Expose one read-only REST endpoint and keep MCP as a separate task.** A
   read-only REST endpoint returns one entity's history to collection members
   and read-only App keys under the collection access and isolation rules
   above. A dedicated MCP history tool is not part of this decision and is
   tracked separately in
   [thingatlas-saas #360](https://github.com/dmitriy-konovalov/thingatlas-saas/issues/360).

## Alternatives considered

**Snapshots instead of deltas.** Storing a full entity snapshot in every event
would make rendering easy, but it would duplicate all fields and related
records on each change, grow storage far faster than the actual changes, and
make "what changed" depend on diffing adjacent snapshots. Deltas record only
actual changes, stay compact and state old and new values directly. Storing
names of referenced records as snapshots gives readable history after those
records are renamed or deleted without copying the whole entity.

**HTTP audit instead of repository writes.** Recording history in HTTP
middleware or an audit hook is simple for REST requests, but it misses changes
made through hosted MCP, offline command handling, imports, background work and
internal cascades, and it cannot share the business transaction: a failed or
rolled-back change could leave an event, while a successful internal change
could be missed. Writing in the repository transaction makes history atomic
with every change regardless of channel. The cost is that every mutation path
must carry the author and history source and use the shared repository
helpers.

**Full history instead of a limited offline window.** Copying complete history
into every offline snapshot would make snapshots and IndexedDB grow without
bound for long-lived collections and could exceed storage and refresh budgets;
omitting history offline would leave the offline History tab unusable. A
12-month, 100-events-per-entity and 20,000-events-per-collection window gives
useful recent context with a predictable size while online history remains
complete. Excluding unconfirmed local changes keeps pending or rejected offline
edits out of confirmed history, and server time avoids trusting device clocks.

## Rationale and consequences

History is a first-class part of repository writes rather than a separate audit
log, so every channel that changes an entity contributes the same facts in the
same transaction, and rollback cannot leave phantom events. Delta events keep
the journal compact and directly readable, while snapshots of referenced names
and the author preserve meaning after later renames or deletions.

The consequences are deliberate:

- History grows with changes to entities. Deleting an entity or collection
  removes its history by cascade, and exporting a collection archive carries
  the history rows with it.
- Existing entities have no history from before this feature is deployed; the
  History tab starts from later changes or from the entity's creation after
  deployment.
- Every new or changed mutation path must record history through the shared
  repository path with the acting author and history source; a path that
  bypasses it leaves gaps. Read-only operations and changes that leave an
  entity unchanged write nothing.
- Offline history is useful but incomplete by design: it is limited by age and
  count and shows only server-confirmed changes with server time. Online
  history remains the complete record.
- Read access follows collection membership and App key collection permission,
  and collection isolation applies to every history read. There is no
  collection-wide feed and no MCP history tool in this version.

**Related decisions.** [ADR 0022](0022-offline-collection-copies.md) remains in
force for the offline collection copy, snapshot routes and typed access
outcomes; this decision adds a bounded history window to that copy.
[ADR 0024](0024-offline-write-queue.md) remains in force for offline commands,
receipts and replay: unconfirmed commands are not history, and an accepted
command produces history once with its server-recorded time.
[ADR 0020](0020-hosted-app-keys.md)'s App-key rules remain authoritative for
read-only App-key access over REST, and
[ADR 0021](0021-hosted-mcp-app-key-channel.md)'s hosted MCP channel remains
separate from the MCP task in `thingatlas-saas`.

## References

- Map [#291](https://github.com/dmitriy-konovalov/thingatlas/issues/291)
- Issue [#292](https://github.com/dmitriy-konovalov/thingatlas/issues/292)
- Issue [#320](https://github.com/dmitriy-konovalov/thingatlas/issues/320)
- [GLOSSARY.md](../../GLOSSARY.md)
- [Entity history contract v1 schema](../contracts/entity-history-v1.schema.json)
- [Entity history contract v1 examples](../contracts/entity-history-v1.examples.json)
- [ADR 0022: Keep an explicit offline collection copy in IndexedDB](0022-offline-collection-copies.md)
- [ADR 0024: Queue domain commands for offline collection edits](0024-offline-write-queue.md)
- [ADR 0020: Hosted App keys for the REST API](0020-hosted-app-keys.md)
- [ADR 0021: Hosted MCP over the App-key channel](0021-hosted-mcp-app-key-channel.md)
- [thingatlas-saas #360](https://github.com/dmitriy-konovalov/thingatlas-saas/issues/360)
