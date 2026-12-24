# Open collection import in hosted and preserve legacy label addresses

Status: Accepted
Date: 2026-12-24
Issue: [#219](https://github.com/dmitriy-konovalov/thingatlas/issues/219)
Map: [#204](https://github.com/dmitriy-konovalov/thingatlas/issues/204)

## Context

[ADR 0001](0001-shared-hosted-instance-with-collection-isolation.md) disabled
user-facing bulk import in hosted mode as one of the shared-instance
restrictions, and [ADR 0005](0005-per-collection-attachment-ceiling.md) relied
on that prohibition to leave imported attachment rows outside hosted
accounting. Owners migrating a collection from upstream HomeBox need both the
collection archive and CSV inventory routes to work in hosted mode.

A full collection migration also needs more than moving rows. Previously
printed labels and QR/AR codes encode the source site's origin and routes such
as `/item/<uuid>`, `/location/<uuid>`, `/a/<assetId>` and
`/assets/<assetId>`. On a new origin those labels no longer open the imported
records unless the original identifiers and the previous site addresses are
preserved. Large archives exceed ordinary upload limits and HTTP timeouts, and
hosted App keys ([ADR 0020](0020-hosted-app-keys.md)) had import refused while
hosted MCP ([ADR 0021](0021-hosted-mcp-app-key-channel.md)) must keep import
excluded.

## Decision

1. **Open ZIP and CSV import in hosted mode with collection roles.** In hosted
   mode `POST /api/v1/group/import` imports a collection archive only for the
   collection owner into a collection with no user-created data; the seeded
   default locations, tags and entity types are replaced by the archive. `POST
   /api/v1/entities/import` imports a CSV inventory for every collection
   member, as in upstream. Self-hosted behavior is unchanged. Demo
   restrictions, the restore write gate and collection isolation still apply.
   The hosted background import consumer is registered so accepted archive
   imports run, and the worker rechecks current authorization before applying
   the job.

2. **App keys use public REST import; MCP does not.** A hosted App key with
   `write` may use CSV import when the acting user may import into the
   collection. Archive import through an App key requires the collection
   owner's key with `write`. A `read` key, a key outside the collection or a
   non-owner key attempting archive import is refused. The import job records
   its provenance: the App key ID, request origin and session ID when present.
   The worker rechecks that the key is active, the account is admitted, and
   the collection access and ownership still allow the job before running it.
   MCP import remains excluded: the hosted MCP channel and its 58-pair route
   matrix in [ADR 0021](0021-hosted-mcp-app-key-channel.md) do not gain import
   routes, and the internal MCP adapter refuses them. This narrows ADR 0020's
   import prohibition only for public REST App-key calls.

3. **Preserving every original ID is opt-in and rolls back on collisions.**
   Collection archive import accepts `preserveIds` as a query parameter,
   default `false`. With `preserveIds=true`, every primary key in every table
   of the archive is kept, including entities, locations, tags, types,
   templates, fields, maintenance entries, attachments and their links. Group,
   user and attachment storage path columns are still remapped to the
   destination collection and user. A collision between any preserved primary
   key and an existing row in any collection is an error: the whole import
   transaction is rolled back, the destination collection stays empty, no
   existing row is overwritten, and the staged upload is deleted. With
   `preserveIds=false`, all identifiers are generated anew as before. CSV
   import always deduplicates by import ref and does not use `preserveIds`.
   Template `default_tag_ids` are remapped in normal mode and validated against
   the tags in the archive in both modes; an unknown or foreign tag reference
   also rolls back the whole import.

4. **Import may overflow limits, then recalculates attachment accounting.**
   Collection archive import is not rejected because the result exceeds the
   owner's item or attachment allowance or the collection's attachment storage
   ceiling. After attachment blobs are restored, the import measures each
   restored blob and records `attachments.size_bytes`, including thumbnails;
   archives without that field, such as HomeBox `v0.27.1`, receive actual
   sizes. It recalculates `groups.attachment_bytes` with the existing
   distinct-blob accounting; a missing blob leaves its size at zero without
   failing the import. A failure while recording sizes or counters rolls back
   the imported rows and removes the staged upload. After the import, ordinary
   creation and upload checks still apply: an over-limit collection blocks
   growth while reads, deletes, exports and other existing data remain
   available.

5. **`legacyLabelOrigins` is a collection property.** A collection has an
   owner-editable list of legacy label address origins exposed as
   `legacyLabelOrigins` in the API and «Прежние адреса этикеток» in the
   interface, updated through the existing owner-only collection update. Each
   entry is an `http://` or `https://` origin with a host and optional port;
   `http` is supported for local HomeBox installations. A bare host is
   normalized to `https://<host>`. Paths, query, fragment, userinfo and other
   schemes are rejected, and duplicates are removed. The list applies to the
   active collection and is included in its offline snapshot as
   `collection.legacyLabelOrigins` for every QR/AR and scanner path; old saved
   offline snapshots without the field read as an empty list. A label under a
   listed origin maps only `/item/<uuid>`, `/location/<uuid>`, `/a/<assetId>`
   and `/assets/<assetId>` to the current collection; unknown origins and
   other paths are rejected. The field is not added to the ZIP collection
   export. The exact snapshot field is defined in
   [the offline PWA contract v1](../offline-pwa-v1.md).

6. **Large archives have a separate limit and stream to the worker.**
   `HBOX_WEB_MAX_IMPORT_SIZE` (configuration key `max_import_size`) defaults
   to `2048` MiB for collection archive uploads and returns `413` above that
   limit. Ordinary uploads and CSV keep the `max_file_upload` limit
   (`HBOX_WEB_MAX_UPLOAD_SIZE`, default `10` MiB), and `max_parse_memory`
   (default `64` MiB) remains the multipart memory threshold where parsing
   uses it. Archive uploads stream into staging storage without a second full
   copy in the request path; absolute read and write deadlines are lifted for
   import requests; the web interface shows upload progress and distinguishes
   `413` over the size limit, `409` for a non-empty collection and network
   failure. ZIP expansion protection remains: per-entry and cumulative
   uncompressed size may not exceed 100 times the uploaded size. Operators
   must align reverse-proxy body limits, disable request buffering
   (`proxy_request_buffering off`) and allow long upload timeouts; the import
   worker needs temporary disk space for the largest staged archive with
   headroom in addition to persistent storage for the imported collection.
   The hosted deployment overlay uses the matching `CORE_MAX_IMPORT_SIZE`
   with the same `2048` MiB default.

## Rationale and consequences

Hosted mode can now accept the migration path owners actually have: a HomeBox
collection archive from upstream `v0.27.1` or a ThingAtlas export, or a CSV
inventory for members. Keeping the default ID regeneration unchanged avoids
surprising collisions for ordinary re-imports, while the explicit opt-in
preserves pre-existing labels, links and API references; rejecting collisions
before committing protects every collection from overwrites and leaves no
half-imported state. The worker's provenance recheck keeps revoked or expired
App keys and lost collection access from running a queued job.

Recalculating `attachments.size_bytes` and `groups.attachment_bytes` makes the
hosted accounting truthful after import, and allowing an overflow mirrors the
existing downgrade rule: existing data stays readable and deletable, while
further growth needs the normal limits. The prior hosted prohibition in
ADR 0001 and the import accounting statement in ADR 0005 are superseded for
collection import by this decision; the attachment ceiling itself is
unchanged. ADR 0020's import prohibition is narrowed for App keys over public
REST, while ADR 0021's MCP prohibition and 58-pair allowlist remain intact.

Legacy label addresses are a collection-owned migration aid, not a change
to authentication or authorization: the current session and collection still
authorize every resolution, and only listed origins and known record paths
are accepted. Including the list in the offline snapshot lets QR/AR and saved
collections keep resolving old labels without a network; excluding it from the
ZIP export keeps a migrated archive from silently claiming another site's
addresses. The larger upload limit and streaming keep large archives reliable
without weakening the ordinary upload and CSV caps; operators must mirror the
limits at the proxy and provide worker temp space.

## References

- Map [#204](https://github.com/dmitriy-konovalov/thingatlas/issues/204)
- Issue [#219](https://github.com/dmitriy-konovalov/thingatlas/issues/219)
- [ADR 0001: Run the hosted pilot on a shared instance with collection isolation](0001-shared-hosted-instance-with-collection-isolation.md)
- [ADR 0005: Bound attachment storage per hosted collection](0005-per-collection-attachment-ceiling.md)
- [ADR 0020: Hosted App keys for the REST API](0020-hosted-app-keys.md)
- [ADR 0021: Hosted MCP over the App-key channel](0021-hosted-mcp-app-key-channel.md)
- [ADR 0022: Keep an explicit offline collection copy in IndexedDB](0022-offline-collection-copies.md)
- [Offline PWA contract v1](../offline-pwa-v1.md)
- [Hosted MCP contract v1](../hosted-mcp-v1.md)
- [User guide: Importing a collection](../src/content/docs/en/user-guide/import.mdx)
- [Configuration](../src/content/docs/en/quick-start/configure/index.mdx)
- [Proxying](../src/content/docs/en/quick-start/configure/proxy.mdx)
