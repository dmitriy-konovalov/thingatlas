# Hosted MCP contract v1

This is the public integration contract for hosted MCP on ThingAtlas SaaS. It
is normative for the public MCP adapter and for the core checks that admit,
authorize and recheck MCP work. It does not describe self-hosted ThingAtlas:
self-hosted deployments, legacy self-hosted API keys and the public REST API
keep their existing contracts.

`v1` identifies this interface profile and the `2026-07-28` MCP protocol
revision, not a ThingAtlas release. Examples use fictional values. The
decision is recorded in [ADR 0021](adr/0021-hosted-mcp-app-key-channel.md);
the App-key rules are in [ADR 0020](adr/0020-hosted-app-keys.md), the
commercial rights in [ADR 0007](adr/0007-owner-commercial-snapshots.md) and
the [commercial snapshot contract](hosted-commercial-snapshot-v1.md).

## Endpoint and authority

- The public endpoint is `https://mcp.example.test/` on a dedicated SaaS domain.
  It serves `POST /` with MCP Streamable HTTP protocol version `2026-07-28`.
  `POST /` is never redirected with `301`, `302`, `307` or `308`. `GET /` and
  `DELETE /` return `405`; any other path returns `404`. Plaintext HTTP is not
  served.
- Every public request uses the same hosted App key as REST in
  `Authorization: Bearer <secret>`. Existing keys are not reissued. Cookies,
  `access_token` query parameters, self-hosted user API keys and interactive
  sessions do not authenticate this endpoint.
- The adapter is not the policy authority. It terminates MCP, validates the
  transport shape and forwards to the core through the trusted internal
  interface below. The core alone decides the MCP capability, App-key
  permissions, account admission, consent, collection access, quotas,
  restore gates and revocation.
- The public REST API, `GET`/`POST`/`DELETE /api/v1/users/self/app-keys`, App
  key issuance and revocation, legacy self-hosted keys, WebSocket and service
  API routes are unchanged.
- File routes are separate HTTPS routes on this MCP channel (see
  [File routes and streams](#file-routes-and-streams)). A tool result never
  contains a public, unauthenticated link or a derived token that survives
  loss of access.

## Streamable HTTP transport

The adapter supports only MCP `2026-07-28`. It has no protocol-level sessions,
no legacy `initialize` handshake, no `Mcp-Session-Id`, no GET stream, no
`Last-Event-ID`, no resumable SSE and no server-to-client requests. Closing a
request connection cancels that request. Tool calls return one
`application/json` JSON-RPC response; the adapter does not open SSE progress
streams and does not implement `subscriptions/listen`, resources, prompts or
the tasks extension.

Every `POST /` must satisfy the MCP `2026-07-28` Streamable HTTP rules:

- `Content-Type: application/json` with UTF-8 JSON. The body is one JSON-RPC
  request object, not a batch. A malformed body returns HTTP `400` with
  JSON-RPC error `-32700` or `-32600` and no `id` when one cannot be read.
  The adapter accepts no client-to-server notification; an HTTP error `400` is
  returned for a notification instead of a successful `202`.
- `Accept` lists both `application/json` and `text/event-stream` (the MCP
  client requirement); the adapter's response is `application/json`.
- `MCP-Protocol-Version: 2026-07-28` is present and equals
  `params._meta["io.modelcontextprotocol/protocolVersion"]`.
- Every request has `params._meta["io.modelcontextprotocol/protocolVersion"]`
  and `params._meta["io.modelcontextprotocol/clientCapabilities"]` (which may
  be `{}`), in addition to the normal MCP `_meta` shape. `clientInfo` is
  optional and is not trusted for policy.
- `Mcp-Method` equals the JSON-RPC `method`. For `tools/call`, `Mcp-Name`
  equals `params.name`. If `Mcp-Name` uses the MCP Base64 sentinel, validate
  after decoding. A missing, malformed or mismatched required header returns
  HTTP `400` and JSON-RPC error `-32020` (`HeaderMismatch`).
- No tool uses `x-mcp-header`; a request carrying `Mcp-Param-*` headers is
  rejected with HTTP `400` and `-32020` rather than silently trusting an
  annotation that is not in the catalog.
- An unknown protocol version returns HTTP `400` with JSON-RPC error
  `-32022` (`UnsupportedProtocolVersion`) and
  `data.supported = ["2026-07-28"]`. A request with `method: "initialize"` is
  a legacy request and is not supported; it is rejected by header/version
  validation or as an unknown method.
- An authenticated request for an unsupported RPC method returns HTTP `404`
  with JSON-RPC error `-32601` (`Method not found`). Supported methods are
  `server/discover`, `tools/list` and `tools/call`.
- If an `Origin` header is present, it must be on the deployment's explicit
  origin allowlist; the default allowlist is empty, so browser-origin requests
  are rejected with HTTP `403`. No CORS wildcard is used.
- All responses carry `Cache-Control: no-store`. The endpoint does not set
  cookies. Authentication or admission failure returns an HTTP status and a
  JSON body `{"error":{"code":"...","message":"..."}}`; on `401`, include
  `WWW-Authenticate: Bearer realm="thingatlas-mcp"` without the key or a token
  value. Message text is safe for clients and never includes a secret.

### Discovery

`server/discover` and `tools/list` require authentication and the same core
admission as working calls, including the fresh personal `mcp` capability.
Discovery has no collection parameter and does not require `X-Tenant` or any
accessible collection.

The `server/discover` result advertises:

```json
{
  "resultType": "complete",
  "supportedVersions": ["2026-07-28"],
  "capabilities": {"tools": {}},
  "instructions": "ThingAtlas hosted MCP. Use list_collections before a collection-scoped tool and pass collectionId explicitly.",
  "ttlMs": 0,
  "cacheScope": "private",
  "_meta": {
    "io.modelcontextprotocol/serverInfo": {
      "name": "thingatlas-hosted-mcp",
      "version": "1.0.0"
    }
  }
}
```

`tools/list` returns all 59 base REST-backed tools from
[Route and tool matrix](#route-and-tool-matrix), in the matrix's tool-name
order, plus the additive `batch_update_entities` tool described in
[Atomic batch entity update](#atomic-batch-entity-update-batch_update_entities),
with `ttlMs: 0`, `cacheScope: "private"` and no `nextCursor`. The route matrix
verifier continues to pin the base 59 REST pairs; the additive batch tool does
not change the MCP protocol version, the base matrix or the behavior of
existing tools. The catalog is stable for every admitted key: it does not
depend on the key's collection permissions, current collection access, guest
or owner role, restore phase or commercial owned-collections scope. Whether a
tool can act is decided by the core at call time. Tool descriptions do not
contain secrets or hints about hidden collections.

## Authentication and admission

### App key

Every MCP request and every file route request first goes through the existing
hosted App-key checks from ADR 0020:

1. HTTPS and the dedicated internal channel credential (see
   [Trusted routing](#trusted-routing-and-the-core-interface)).
2. The presented App key is looked up by its HMAC hash; unknown, revoked and
   expired keys are refused before any identity-provider check. The key must
   still bind exactly to the local profile's hosted identity `(iss, sub)`.
3. The cabinet's read-only account-status check is required with its existing
   bounded positive lease (at most 60 seconds from the start of the check).
   A confirmed denial is `403 app_key_account_denied`; an unavailable or
   malformed answer is `503 app_key_account_unavailable` and never extends
   the lease.
4. The repeat personal-data-consent gate runs with its existing lease and
   exemptions for interactive session routes only; no MCP route is exempt.
   Restricted consent is `403 personal_data_consent_required` with the
   configured `X-ThingAtlas-Consent-URL` header; an unavailable status is
   `503 personal_data_consent_unavailable`.
5. The existing App-key collection permission and ordinary collection
   admission apply to collection-scoped routes: the key must allow the
   required `read` or `write` (`write` includes `read`), the explicit tenant is
   required as described below, and the core checks membership, roles, the
   collection owner's fresh owned-collections scope, revocation journal,
   closure/deletion and restore state.

A working call to a route not in the 59-pair allowlist is forbidden exactly
as it is for REST. Collection import routes (`POST /api/v1/group/import` and
`POST /api/v1/entities/import`) remain outside this allowlist and are not
available over MCP, as decided in
[ADR 0023](adr/0023-collection-import-and-legacy-label-origins.md). The
internal MCP interface does not grant the adapter billing, lifecycle,
interactive-session, membership, invitation or key management authority, and
the channel service identity never replaces the App key.

### Personal `mcp` capability

In addition to the App-key checks, every admitted MCP request needs the acting
user's own fresh, restore-valid, enabled `personalCapabilities` scope with the
recorded feature `mcp`:

- Read the latest recorded commercial snapshot for the acting user's exact
  hosted identity key `(iss, sub)`. This is the user's profile identity, not
  the collection owner's identity for a guest.
- The recorded snapshot must be version `1`, have `personalCapabilities`
  interpreted as `enabled` (not `disabled` or `unsupported`), and its recorded
  personal features must contain the exact string `mcp`. Unknown features do
  not count. A snapshot with an unsupported mandatory restriction that closed
  the personal scope does not grant `mcp`.
- Check time locally on the core: `issuedAt <= now < expiresAt` with
  exclusive `expiresAt`. There is no grace period and no extension from a late
  response, retry, restart or stale acknowledgement. If commercial delivery
  stops, the recorded snapshot remains usable only until its existing
  `expiresAt`, then closes MCP.
- Check the restore floor: if a restore exists, the snapshot's `receivedAt`
  must not be before the latest restore's `startedAt`. A restored snapshot row
  from before the restore never grants MCP until the commercial service
  delivers the revision again. An exact same-revision replay after restore
  may refresh `receivedAt` as specified by the snapshot contract; a stale
  delivery or a changed same-revision delivery never does.
- If reading or checking the snapshot or restore floor fails, return
  `503 mcp_entitlement_unavailable` and close access; never treat a storage or
  dependency error as an empty grant. If no usable `mcp` grant exists, return
  `403 mcp_not_enabled`. Do not cache either result beyond the request.

The personal `mcp` grant is independent of `ownedCollections`. It does not
create or widen collection access. For an owner, collection operations also
need the owner's fresh owned-collections terms through the existing
collection checks. For a guest, the guest's own personal `mcp` grant is
required, and collection access is separately the collection owner's terms
plus the guest's membership and role under ordinary collection rules.

### Order and failure envelope

For discovery the core runs: channel credential, App key lookup/profile and
route-independent App-key admission, account status, consent gate, then the
personal `mcp` check. For a collection working call the core runs the same
steps plus the existing route allowlist, explicit tenant, collection
permission/ordinary access, restore and handler checks. A key without `mcp`
still works with its public REST routes; only MCP rejects it.

Transport or admission failures are HTTP responses, not tool results:

| HTTP | Stable `code` | Meaning |
| --- | --- | --- |
| 400 | `-32020` / `HeaderMismatch` | Missing or mismatched MCP protocol/method/name header, bad encoding or unrecognized `Mcp-Param-*`. |
| 400 | `-32022` / `UnsupportedProtocolVersion` | Protocol version is not `2026-07-28`; includes `data.supported`. |
| 400 | `-32700` / `-32600` | Malformed JSON or invalid JSON-RPC request. |
| 401 | `invalid_app_key` | Missing, malformed, unknown, revoked or expired App key, or insecure transport. No identity-provider call is made for a revoked or expired key. |
| 401 | `invalid_mcp_channel` | Internal-only channel credential failure; the public adapter maps this to `503 mcp_unavailable` and never exposes the channel credential. |
| 403 | `app_key_account_denied` | The cabinet gave a confirmed account denial. |
| 403 | `personal_data_consent_required` | Repeat personal-data consent is required; the consent URL header may be present. |
| 403 | `mcp_not_enabled` | No fresh, restore-valid, enabled personal `mcp` capability; includes missing/disabled/unsupported/expired/pre-restore snapshots. |
| 403 | `invalid_origin` | An `Origin` header was not on the deployment allowlist. |
| 404 | `-32601` / `Method not found` | Authenticated JSON-RPC method is not supported. |
| 405 | `method_not_allowed` | Non-POST on `/`, or unsupported method on a file route. |
| 406 | `not_acceptable` | `Accept` does not satisfy the MCP Streamable HTTP requirement. |
| 413 | `payload_too_large` | JSON-RPC request body exceeds the public MCP request limit. |
| 415 | `unsupported_media_type` | `Content-Type` is not JSON for MCP POST. |
| 429 | `rate_limited` | Optional deployment rate limit; `retryAfterSeconds` and `Retry-After` are present. |
| 503 | `app_key_unavailable` / `app_key_account_unavailable` / `personal_data_consent_unavailable` / `mcp_entitlement_unavailable` / `mcp_unavailable` | A required dependency or channel is unavailable; access stays closed and no grant is inferred. |

The personal-data consent refusal also carries the configured
`X-ThingAtlas-Consent-URL`. No refusal body includes the App key, a channel
token, an internal URL, a database error, a storage path or another user's or
hidden collection's data.

## Trusted routing and the core interface

The public MCP domain terminates at the adapter service. The adapter handles
MCP framing, JSON-RPC validation, the static tool catalog, file route
transport and conversion between JSON-RPC results and core responses. It does
not query the core database, evaluate commercial snapshots, duplicate the
App-key allowlist or decide collection access.

The core exposes a private internal interface for MCP, reachable only on the
private listener/network and never proxied from the public origin. The adapter
presents a dedicated channel token in
`X-ThingAtlas-MCP-Channel-Token: <HBOX_CLOUD_MCP_CHANNEL_TOKEN>` together with
the original `Authorization: Bearer <App key>` on every internal request.
`HBOX_CLOUD_MCP_CHANNEL_TOKEN` is configured only on the adapter and core, is
distinct from every other cloud credential (including lifecycle, commercial,
usage, subscription, account-status and consent tokens), and is never sent to
a public client or placed in a tool result. The adapter overwrites or strips
any client-supplied internal/channel headers and does not forward `Cookie`
or query tokens. A public request with arbitrary `X-ThingAtlas-*` headers is
never marked as MCP. The public proxy must return `404` for the internal
paths.

The internal interface has three endpoints:

1. `POST /api/internal/mcp/v1/discovery-check` — body is empty or identifies
   `server/discover`/`tools/list`. It authenticates the channel credential,
   App key, account admission, consent gate and fresh personal `mcp`
   capability, without a collection or tenant. `204` means the adapter may
   serve the discovery result/catalog. This is the separate discovery check;
   discovery is not a REST route and does not call a REST handler.
2. `POST /api/internal/mcp/v1/collections` — body is empty. It runs the same
   admission and returns the core-computed collection projection described
   below. It does not call or change `GET /api/v1/groups/all`.
3. The private listener also exposes the existing `/api/v1/...` methods for
   the 59 allowlisted pairs. The adapter forwards method, path, `X-Tenant`
   and body/query to the matching internal route after adding the channel
   header and original App key. The core verifies the channel credential,
   authenticates the App key, requires the personal `mcp` grant, then lets
   the existing middleware and REST handler enforce route, tenant,
   collection, restore, quota and validation rules. The handler's response is
   passed back without changing its meaning; the adapter applies the
   response mapping in this contract.

The core must mark the request context as MCP only after the internal channel
credential is verified. The channel credential alone never authenticates a
user and cannot substitute for the App key. The internal interface accepts
only App keys, never interactive session cookies, legacy self-hosted keys,
service API credentials or OAuth bearer tokens. A request carrying the
channel header on the public listener is never treated as MCP.

Internal failures are returned as HTTP errors with the same stable codes used
by the adapter. On MCP-channel internal responses the core must include a
stable `error.code` for every refusal, including conditions whose public REST
response has no code today (for example restore gates, export queue/readiness
and upload storage ceiling). This is additive on the internal interface and
must not change the public REST error envelope or its existing behavior. The
adapter maps an internal channel authentication failure to
`503 mcp_unavailable` and does not reveal the channel credential or internal
hostname to the public client.

## Collection projection and `list_collections`

`list_collections` maps to the allowlisted pair `GET /api/v1/groups/all` in the
route matrix, but its MCP result is a dedicated core projection:

```json
{
  "collections": [
    {
      "collectionId": "3d7f4d9e-5f6c-4a2b-9c8d-1e2f3a4b5c6d",
      "name": "Home",
      "grantedAccess": "write",
      "effectiveAccess": "write"
    },
    {
      "collectionId": "7a1b2c3d-4e5f-4a6b-8c9d-0e1f2a3b4c5d",
      "name": "Archive",
      "grantedAccess": "read",
      "effectiveAccess": "read"
    }
  ]
}
```

The projection algorithm is fixed:

- Start from the key's immutable collection permission set. Do not enumerate
  arbitrary user collections and then filter only by display data.
- For each permitted collection, apply the core's verified membership
  snapshot/journal, collection isolation, ordinary hosted access and
  `HostedMemberCanUseCollection` checks (the owner's fresh enabled
  owned-collections scope, owner membership, no active closure, not deleting).
  A collection that fails is omitted. Do not reveal its ID, name, role or
  reason in any other tool result.
- Include exactly `collectionId`, `name`, `grantedAccess` and
  `effectiveAccess`, sorted by `collectionId` as a canonical lowercase UUID
  string ascending. Do not include key IDs, internal roles, internal paths,
  hidden collections, trial-write results or extra fields.
- `grantedAccess` is the key's fixed `read` or `write` value.
  `effectiveAccess` is normally the same value. While the core restore write
  gate is closed (`Restore.WritesOpen() == false`), a granted `write`
  projects to `effectiveAccess: "read"`; the granted value stays `write`.
  When writes reopen, the next read returns `effectiveAccess: "write"` again
  without reissuing the key. A closed restore **files** gate does not change
  this list; it affects only the specific file route that needs verified
  files.
- If every permitted collection is inaccessible, return `200` with
  `{"collections":[]}` as a successful tool result. If a permission check
  itself fails (database, journal, snapshot read or dependency error), return
  a tool error with `503 permissions_unavailable`; never return an empty
  list instead of an error.
- The result reflects core checks at read time. It does not promise that a
  quota is available, that the collection is writable at call time, that an
  operation will succeed, or that access remains after the next core recheck.

`GET /api/v1/groups/all` remains the unchanged public REST endpoint and its
`Group[]` response is not narrowed, enriched or otherwise changed for MCP.
The MCP collection tool never exposes the raw REST result.

## Tool catalog and response mapping

The 59 base REST-backed tools are listed in the
[Route and tool matrix](#route-and-tool-matrix); the additive
`batch_update_entities` tool described below calls a dedicated internal core
endpoint and is not one of the 59 REST-backed pairs. Every tool has a strict
JSON Schema `inputSchema` following this shared convention:

- Tool arguments are an object with no unknown properties. `collectionId` is
  required for every route with `X-Tenant: yes` and forbidden for routes with
  `X-Tenant: no`. A valid `collectionId` is the explicit tenant; the adapter
  sends it as `X-Tenant` to the core and never accepts `tenant` or
  `access_token` as a query parameter.
- `path` is an object containing the route placeholders listed in
  `pathParams`. UUID placeholders must be canonical UUID strings. `{id}` on
  `GET /api/v1/assets/{id}` and `GET /api/v1/labelmaker/asset/{id}` is a
  decimal asset ID (the core accepts dashes by stripping them), not a UUID.
- `query` contains only query parameters accepted by the existing REST
  handler. `field` is required for `GET /api/v1/entities/fields/values`;
  `data` is required for `GET /api/v1/qrcode` and has the existing 4296
  character maximum. Label tools never expose or forward `print=true`.
- `body` contains the JSON request body accepted by the existing handler for
  JSON write routes. `upload_entity_attachment` instead returns an authorized
  upload descriptor for the multipart file route; it does not carry file
  bytes in JSON.

### Partial entity patch (`patch_entity`)

`patch_entity` calls the existing `PATCH /api/v1/entities/{id}` handler. Its
body is an additive, backward-compatible revision of the `v1` tool input: the
route, `write` permission, collection isolation, restore-write gate and
`EntityOut` response are unchanged. All editable card fields use one shared
validation and write path in Core, and the same rules are used by
`batch_update_entities`.

Editable fields and their semantics:

| JSON field | Type | Omitted / `null` | Explicit set or clear | Validation |
| --- | --- | --- | --- | --- |
| `name` | string | keep | non-empty string replaces | required on set, at most 255 characters; `""` is refused |
| `description` | string | keep | non-empty replaces; `""` clears | at most 1000 characters |
| `notes` | string | keep | non-empty replaces; `""` clears | at most 1000 characters |
| `manufacturer` | string | keep | non-empty replaces; `""` clears | at most 255 characters |
| `modelNumber` | string | keep | non-empty replaces; `""` clears | at most 255 characters |
| `serialNumber` | string | keep | non-empty replaces; `""` clears | at most 255 characters |
| `assetId` | string | keep | valid asset ID replaces; `""` clears to `0` | same decimal/`000-123` form as the REST API; invalid or negative value refused |
| `quantity` | number | keep | any finite number replaces, including `0` | finite and non-negative |
| `archived` | boolean | keep | `true`/`false` applies | none |
| `insured` | boolean | keep | `true`/`false` applies | none |
| `lifetimeWarranty` | boolean | keep | `true`/`false` applies | none |
| `warrantyExpires` | date string | keep | `YYYY-MM-DD` replaces; `""` clears | valid core date format; empty clears |
| `warrantyDetails` | string | keep | non-empty replaces; `""` clears | at most 1000 characters |
| `purchaseDate` | date string | keep | `YYYY-MM-DD` replaces; `""` clears | valid core date format; empty clears |
| `purchaseFrom` | string | keep | non-empty replaces; `""` clears | at most 255 characters |
| `purchasePrice` | number | keep | any finite number replaces, including `0` | finite and non-negative |
| `soldDate` | date string | keep | `YYYY-MM-DD` replaces; `""` clears | valid core date format; empty clears |
| `soldTo` | string | keep | non-empty replaces; `""` clears | at most 255 characters |
| `soldPrice` | number | keep | any finite number replaces, including `0` | finite and non-negative |
| `soldNotes` | string | keep | non-empty replaces; `""` clears | at most 1000 characters |
| `tagIds` | UUID array | keep | supplied array replaces the whole tag set; `[]` clears all tags | every tag must belong to the collection |
| `parentId` | canonical UUID | keep | moves the entity under that parent | parent must belong to the collection; cycles are refused; a location parent clears the entity's own location override |
| `locationId` | canonical UUID | keep | sets the effective storage location (parent or explicit override) | target must be a location in the collection; conflicting parent location is refused |
| `clearParent` | boolean | keep | `true` detaches the entity (removes parent and own location override) | cannot be combined with `parentId` or `locationId` |
| `clearLocation` | boolean | keep | `true` removes the explicit location override and keeps the parent | cannot be combined with `locationId` |
| `entityTypeId` | canonical UUID | keep | changes the entity type | target type must belong to the collection; hosted item-type quotas are checked in the same transaction |
| `fields` | object | keep | addressed custom-field `set` and `remove` operations | see below |

Computed fields and related records are not part of PATCH: attachments,
maintenance entries, child summaries, statistics and the read-only resolved
`location` object cannot be changed by a card patch. The full
`PUT /api/v1/entities/{id}` remains a full replacement with unchanged
behavior, including its existing `tagIds` and `fields` array semantics.

#### Placement, type and child semantics

- `parentId` is a move: it changes containment. Moving under a location clears
  the entity's own location override. Moving under an item keeps an existing
  override unless `clearLocation: true` is also supplied.
- `locationId` sets the location or override using the existing card rules: a
  location with no parent becomes the parent; a location under a parent item is
  stored as the explicit override; a different parent location is a validation
  conflict.
- `clearLocation: true` removes only the override, so the entity inherits the
  effective location from its parent chain again. `clearParent: true` removes
  the parent link and the override, leaving the entity detached.
- Changing `entityTypeId` validates the destination type, collection isolation
  and the hosted item quota. Converting locations to items checks the whole
  selection before commit; exceeding the owner limit rolls back the entire
  request. Archived records still count toward the limit.
- Child handling is explicit and never cascades rows: moving, detaching or
  changing the type of an entity leaves its children's `parentId`, type and
  location overrides unchanged. Children remain attached to the edited entity;
  inheriting children follow it through the ancestor chain, while children
  with their own override keep it.
- Parent changes are serialized per collection and checked against the current
  committed tree, so two concurrent opposite moves cannot create a cycle. A
  cycle is refused with `validation_failed` and nothing is written.

#### Addressed custom fields

`fields` is an additive object with optional `set` and `remove` arrays; omitted
`fields` leaves every custom field untouched. Other custom fields are always
preserved.

```json
{
  "name": "PATCH /api/v1/entities/{id}",
  "body": {
    "description": "Updated description",
    "quantity": 0,
    "parentId": "2c3d4e5f-6071-4823-9bac-1d2e3f4a5b6c",
    "locationId": "3d4e5f60-7182-4934-acbd-2e3f4a5b6c7d",
    "tagIds": ["4e5f6071-8293-4a45-bdce-3f4a5b6c7d8e"],
    "fields": {
      "set": [
        {"name": "Color", "type": "text", "textValue": "Blue"},
        {"id": "5f607182-93a4-4b56-cef0-4a5b6c7d8e9f", "type": "number", "numberValue": 0}
      ],
      "remove": [{"name": "Legacy field"}]
    }
  }
}
```

- Every `set` and `remove` operation addresses exactly one field by `id` or by
  `name` (both together or neither is `validation_failed`). A field `id` must
  identify an existing field on that card; an unknown or foreign field ID is
  refused.
- A `name` that matches more than one field on the card is ambiguous and is
  refused with `validation_failed`; no field is changed. A missing name in
  `set` creates a new custom field on that card when `type` is supplied (or
  inferable from the value). A missing name in `remove` is a no-op.
- `set.type` is one of the card's custom field types: `text`, `number`,
  `boolean` or `time`. It may be omitted when the target field is an existing
  uniquely addressed field or when it is unambiguously inferable from the one
  supplied value; include it when creating a new field. It must match the
  existing field type for an update and must match the supplied value. A
  mismatch is `validation_failed`.
- A `set` operation supplies exactly one value matching its type:
  `textValue` (string, at most 500 characters), `numberValue` (integer, `0`
  allowed), `booleanValue` (`false` allowed) or `timeValue` (non-zero RFC 3339
  timestamp). `textValue: ""` stores an empty text value; it does not remove
  the field.
- Supplying conflicting operations for the same field (for example set and
  remove the same identifier, duplicate operations, or two operations that
  resolve to the same existing field) is `validation_failed`.
- The same addressed shape is used inside a batch `patch.fields` object. An
  `id` is resolved on every selected card and therefore requires every
  selected card to own that field instance (for example, a single-entity
  batch); for a multi-entity selection address fields by unique `name`.

#### Validation and atomicity

- Fields omitted from the JSON body, and fields supplied as JSON `null`, keep
  their stored values. JSON `null` is never a clear instruction; use `""` for
  an optional string/date/asset ID clear, `clearParent`/`clearLocation` for
  relationship removal, and `fields.remove` for custom fields.
- Supplied booleans apply even when `false`; supplied numeric fields apply
  even when `0`; `tagIds: []` clears the tag set. `quantity: 0` remains valid.
- All supplied fields are validated with the card rules before any write. A
  validation error returns `validation_failed` (HTTP `422`) with safe field
  errors and applies none of the supplied fields. A missing or foreign entity,
  parent, type, location or tag returns `not_found` without revealing other
  collections.
- One transactional update writes only supplied scalar fields, the changed
  placement/type columns, changed tag relations and addressed custom fields.
  Other scalar fields, child rows, unaddressed tags/custom fields and
  attachments are preserved; a concurrent edit of another field is not
  overwritten by a read-modify-write of the whole card.

### Atomic batch entity update (`batch_update_entities`)

`batch_update_entities` is an additive hosted MCP tool backed by the dedicated
private core endpoint `POST /api/internal/mcp/v1/entities/batch`. It is not a
public REST route, is not added to the 59-pair App-key allowlist or
`/actions/*`, and does not change existing tools, their calls or protocol
version `2026-07-28`. The original 59-pair matrix remains the verification of
base REST coverage. One internal call validates and applies one atomic command
over one explicit collection; batch delete and background bulk processing
remain out of scope.

The strict request object has no unknown properties. This example selects
explicit IDs and combines ordinary card fields, placement, tags and custom
fields:

```json
{
  "collectionId": "3d7f4d9e-5f6c-4a2b-9c8d-1e2f3a4b5c6d",
  "commandId": "7a1b2c3d-4e5f-4a6b-8c9d-0e1f2a3b4c5d",
  "preview": false,
  "entityIds": [
    "9e8d7c6b-5a4f-4e3d-8c2b-1a0f9e8d7c6b",
    "1b2c3d4e-5f60-4712-8a9b-0c1d2e3f4a5b"
  ],
  "patch": {
    "description": "Batch description",
    "manufacturer": "Acme",
    "modelNumber": "MODEL-1",
    "serialNumber": "SERIAL-1",
    "quantity": 0,
    "archived": true,
    "insured": false,
    "lifetimeWarranty": true,
    "warrantyExpires": "2027-01-02",
    "purchaseDate": "2025-03-04",
    "purchaseFrom": "Shop",
    "purchasePrice": 10.5,
    "soldDate": "",
    "soldTo": "",
    "soldPrice": 0,
    "soldNotes": "",
    "parentId": "2c3d4e5f-6071-4823-9bac-1d2e3f4a5b6c",
    "clearLocation": false,
    "entityTypeId": "6a7b8c9d-0e1f-4a2b-8c3d-4e5f60718293",
    "tags": {
      "add": ["4e5f6071-8293-4a45-bdce-3f4a5b6c7d8e"],
      "remove": ["5f607182-93a4-4b56-cef0-4a5b6c7d8e9f"]
    },
    "fields": {
      "set": [
        {"name": "Color", "type": "text", "textValue": "Blue"},
        {"name": "Count", "type": "number", "numberValue": 0}
      ],
      "remove": [{"name": "Legacy"}]
    }
  }
}
```

The alternative selectors are mutually exclusive: omit `entityIds` and supply
`filter` in its place, for example:

```json
{
  "collectionId": "3d7f4d9e-5f6c-4a2b-9c8d-1e2f3a4b5c6d",
  "commandId": "8b2c3d4e-5f60-4712-8a9b-0c1d2e3f4a5b",
  "filter": {
    "q": "camera",
    "entityTypeIds": ["1b2c3d4e-5f60-4712-8a9b-0c1d2e3f4a5b"],
    "locationIds": ["2c3d4e5f-6071-4823-9bac-1d2e3f4a5b6c"],
    "directParentIds": ["6a7b8c9d-0e1f-4a2b-8c3d-4e5f60718293"],
    "locationSubtreeIds": ["2c3d4e5f-6071-4823-9bac-1d2e3f4a5b6c"],
    "tagIds": ["3d4e5f60-7182-4934-acbd-2e3f4a5b6c7d"],
    "matchAllTags": false,
    "negateTags": false,
    "includeArchived": false,
    "archiveMode": "active"
  },
  "patch": {
    "manufacturer": "Acme",
    "archived": true
  }
}
```

- `collectionId` and `commandId` are required canonical lowercase UUID
  strings. There is one explicit collection (`collectionId` mapped to the core
  tenant); the adapter never defaults it and never accepts `tenant` or
  `access_token` query parameters. `commandId` is the adapter's idempotency
  identifier.
- Exactly one selector is present: non-empty `entityIds` (at most 500 unique
  canonical lowercase UUIDs after deduplication) or `filter`. Both, neither or
  an empty `entityIds` array is `invalid_params`. Every entity ID must belong
  to the explicit collection; an unknown or foreign ID returns `not_found`
  without revealing foreign collection data.
- `preview` is optional and defaults to `false`.
- `patch` must contain at least one change and uses the same fields, types,
  skip/null/clear rules, validation limits and placement/type/custom-field
  rules as `patch_entity` above, with two batch-specific differences:
  - `tags` replaces the single-PATCH `tagIds` argument. It has optional `add`
    and `remove` arrays of canonical lowercase tag UUIDs: additions and
    removals preserve every other tag, the same tag in both arrays is
    `invalid_params`, and every tag must belong to the collection (otherwise
    `not_found`). Omitted `tags` means no tag change; an empty `add`/`remove`
    pair is removed during normalization.
  - `fields` uses the same addressed `set`/`remove` object as `patch_entity`.
    For multi-entity selection, address fields by unique `name`; an `id` must
    be owned by every selected card (for example, a single-entity batch).
- Every constrained field is checked across the whole selection before commit:
  custom-field ambiguity or type conflicts on any selected entity, duplicate
  `assetId` assignment to more than one selected entity, parent cycles
  involving selected entities or the current tree, and hosted item quotas for
  the total number of location-to-item conversions all roll back the entire
  batch. `fields`, `tags`, placement and scalar changes in one request are
  written together.
- `filter` is only valid as a non-empty object with at least one criterion
  from `q` (non-whitespace), `entityTypeIds`, `locationIds`,
  `directParentIds`, `locationSubtreeIds` or `tagIds`. `{}` and
  `includeArchived`/`archiveMode`-only objects are `invalid_params` and never
  select the whole collection. All filter ID lists are canonical UUIDs and
  must belong to the collection (foreign or unknown IDs return `not_found`).
  Location selectors must reference location entities in the collection;
  `directParentIds` may reference any entity in the collection.
  `matchAllTags` and `negateTags` default to `false`, require `tagIds`, and
  cannot be combined.
- The filter uses the same shared core selector predicates as `list_entities`:
  - `q` is the same free-text search as `list_entities` (`q`): all tokens,
    case- and accent-insensitive, matching names, descriptions, serial/model
    numbers, manufacturers, notes, purchase sources, tag names and custom
    field values.
  - `entityTypeIds` matches exact entity types in the collection. When it is
    omitted, the default matches item entities only and excludes locations,
    matching the default of `list_entities`.
  - `locationIds` (and legacy `parentIds` on reads) matches the effective
    location predicate: an entity whose direct parent is one of those locations
    and has no explicit location override, or an entity whose explicit location
    override is one of those IDs. It does not walk item ancestors and does not
    recursively expand nested locations.
  - `directParentIds` matches only the direct parent edge, distinct from
    effective location. An entity nested under an item matches its item parent
    here even when its effective location is elsewhere.
  - `locationSubtreeIds` expands the selected locations to all descendant
    locations in the collection and applies the effective-location predicate
    to that expanded set. This is distinct from the non-recursive `locationIds`.
  - `tagIds` matches selected tags and their descendant tags by default (any
    selected tag, OR). `matchAllTags: true` requires every selected tag, each
    also matching its descendants; `negateTags: true` excludes entities
    carrying any selected tag or descendant.
  - `archiveMode` is an explicit enum: `active` selects only non-archived
    entities, `archived` selects only archived entities, `all` selects both.
    When omitted, `includeArchived: false` (default) means `active` and
    `includeArchived: true` means `all`, preserving the previous contract.
    Combining `includeArchived: true` with `archiveMode: "active"` or
    `"archived"` is `invalid_params`; invalid modes are `invalid_params`.
    On `list_entities`, the same `archiveMode` query value and semantics are
    additive, and `locationIds`, `directParentIds` and `locationSubtreeIds`
    expose the same distinct selectors.

Selection and apply use these boundaries:

- The hard ceiling is 500 selected entities. A selection above it returns
  `batch_too_large` (HTTP 422) and is never truncated. A `q` filter uses the
  configured core search engine; if that engine caps hits below the batch
  ceiling and a selection reaches the cap, the command is refused with
  `batch_too_large` instead of applying a silently truncated subset. The
  private core batch request body is limited to 1 MiB (`payload_too_large`,
  HTTP 413).
- A filter selection above 100 matches requires confirmation through a
  preview. Applying such a filter without a prior preview for the same
  `commandId` returns `batch_confirmation_required` (HTTP 409) and writes
  nothing. Explicit `entityIds` are already a confirmed selection and need no
  preview confirmation, but still obey the 500-entity hard ceiling. The batch
  is synchronous and bounded by these limits; it has no background worker.
- `preview: true` validates the request and selection without writing entity
  rows and returns `preview: true`, `matched`, `changed` (entities that would
  change), `unchanged`, `entityIds` (the exact frozen set in canonical
  ascending order) and `confirmationRequired` when the filter match count is
  above 100. Preview metadata is stored under the command key; applying the
  command reuses the same `commandId` and exact same content. Preview and apply
  use the same selector helper and frozen selection, so their conditions never
  diverge.
- Applying a previewed command uses the frozen `entityIds` recorded by the
  preview: it does not rerun the filter and does not capture entities created
  or changed to match after the preview. If an entity in the frozen set no
  longer exists in the collection, the apply returns `not_found` and rolls
  back the whole batch.
- The write is atomic: validation, ownership checks, placement/cycle and quota
  checks, custom-field planning, all selected entity updates, tag additions or
  removals and the recorded command result commit in one transaction. Any
  refusal, missing/foreign entity, tag, parent, location, type or field,
  validation error or conflict rolls back all entity changes; no partial write
  is visible. Only supplied card columns, changed placement/type columns,
  selected tag relations and addressed custom fields are written, so unrelated
  fields, unaddressed tags/custom fields, children and concurrent edits to
  other fields are preserved.
- The success result (preview or applied) contains `commandId`, `preview`,
  `matched`, `changed` and `unchanged`; preview additionally carries the frozen
  `entityIds` and, when applicable, `confirmationRequired`. `matched` is the
  selected entity count, `changed` is the count of entities with at least one
  effective change across all supplied scalar, placement, type, tag or
  custom-field changes, and `unchanged` is the remainder.

Replay and failure rules:

- The core records the applied result durably, bound to the original App key
  ID, the collection and a hash of the exact canonical command content
  (`collectionId`, normalized selector and normalized full patch; the
  `preview` flag is an execution mode, not command content). ID lists are
  deduplicated and sorted for canonical comparison; tag and addressed field
  operations are normalized deterministically.
- Repeating a command with the same `commandId` and exact content returns the
  recorded result without repeating any entity or tag write, including after
  the response was lost following commit. Concurrent identical retries
  converge on one recorded result and one write. Reusing `commandId` with
  changed content is `command_conflict` (HTTP 409) and writes nothing.
- Current admission and access are checked on every replay as well: channel
  credential, original App key lookup/expiry/revocation, account status,
  repeat consent, personal `mcp` grant, collection `write` permission,
  ordinary collection admission and the restore write gate all run before a
  recorded result can be returned. A revoked key, read-only key or closed
  restore write gate refuses the replay.
- The batch endpoint requires `write` access to the collection; a read-only
  key returns `403 app_key_forbidden`. Authentication, collection write access
  and ordinary collection admission are checked before the restore gate, so
  an unauthorized or read-only key still gets its refusal while writes are
  closed. For a key whose collection access passes, while the core restore
  write gate is closed every batch (including a preview or replay) returns
  `503 restore_writes_closed`. The endpoint is available only through the
  verified private MCP channel; the public listener returns `404`, and the
  public REST allowlist is unchanged. Error envelopes use the stable MCP
  codes and never include secrets, storage paths or foreign collection data.
  Card validation errors use `validation_failed` (HTTP 422 with safe field
  errors); hosted quota refusal uses the existing `itemLimitReached` code.

### Success results

For a normal JSON REST result, the MCP tool result is:

```json
{
  "resultType": "complete",
  "isError": false,
  "content": [{"type": "text", "text": "{\"status\":200,\"body\":{...}}"}],
  "structuredContent": {
    "status": 200,
    "body": {}
  }
}
```

`status` is the core HTTP success status from the matrix (`200`, `201` or
`202`). For the `204` routes, `body` is `null`. Export objects returned by
`list_exports`, `get_export` or `create_export` omit internal origin/storage
fields `artifactPath`, `sessionId` and `appKeyId`; no tool result includes
storage paths, session tokens, derived attachment tokens, raw App keys or the
internal channel credential. The JSON body is otherwise the handler's
response body.

For file/stream results (response types `image/png`, `image/jpeg`, `text/csv`,
`application/zip` or `file-stream`), `tools/call` does not inline bytes. It
performs the core admission, collection permission and existence/readiness
checks through the core and returns a descriptor:

```json
{
  "resultType": "complete",
  "isError": false,
  "content": [{"type": "text", "text": "File is available over the authorized hosted MCP HTTPS route."}],
  "structuredContent": {
    "status": 200,
    "kind": "file",
    "fileUrl": "https://mcp.example.test/files/attachments/3d7f4d9e-5f6c-4a2b-9c8d-1e2f3a4b5c6d/9e8d7c6b-5a4f-4e3d-8c2b-1a0f9e8d7c6b/1b2c3d4e-5f60-4712-8a9b-0c1d2e3f4a5b",
    "method": "GET",
    "mediaType": "image/jpeg",
    "filename": "manual.txt",
    "sizeBytes": 1048576,
    "requiresAuthorization": true
  }
}
```

`filename` and `sizeBytes` are included only when the core supplies them. The
file URL is deterministic and contains existing core collection/resource IDs,
not a credential or public share token. The client must fetch it with the
same App key in `Authorization: Bearer`; the adapter and core re-run the full
admission, collection and restore-file checks on the file route.

For an external-link attachment, the tool succeeds with a link descriptor
instead of following the core's `302`:

```json
{
  "resultType": "complete",
  "isError": false,
  "content": [{"type": "text", "text": "This attachment is an external link; the MCP adapter did not fetch it."}],
  "structuredContent": {
    "status": 200,
    "kind": "external_link",
    "externalUrl": "https://documents.example.test/manual.pdf",
    "mediaType": "text/uri-list"
  }
}
```

The adapter never follows redirects for external links and never downloads
the remote document. The URL is only metadata supplied by the user's
attachment; the client must not treat it as a ThingAtlas file route.

For `upload_entity_attachment`, the tool returns an upload descriptor and the
actual upload happens through the separate multipart file route:

```json
{
  "resultType": "complete",
  "isError": false,
  "content": [{"type": "text", "text": "Upload the multipart form to uploadUrl with the same App key."}],
  "structuredContent": {
    "status": 200,
    "kind": "upload",
    "uploadUrl": "https://mcp.example.test/files/attachments/3d7f4d9e-5f6c-4a2b-9c8d-1e2f3a4b5c6d/9e8d7c6b-5a4f-4e3d-8c2b-1a0f9e8d7c6b",
    "method": "POST",
    "mediaType": "multipart/form-data",
    "maxBytes": 10485760,
    "fields": {
      "name": "manual.txt",
      "type": "manual",
      "primary": false
    },
    "requiresAuthorization": true
  }
}
```

The upload route returns the existing `201` entity JSON on success. The tool
call itself does not create an attachment or reserve quota; both tool call and
upload route recheck the permission, restore write gate and collection.

### Tool errors

An operation that fails after authentication and MCP admission is a normal
MCP result with `isError: true` so the model can correct or explain it:

```json
{
  "resultType": "complete",
  "isError": true,
  "content": [{"type": "text", "text": "itemLimitReached"}],
  "structuredContent": {
    "error": {
      "code": "itemLimitReached",
      "status": 403,
      "message": "Owner usage limit reached",
      "retryable": false,
      "retryAfterSeconds": null
    }
  }
}
```

`details` may contain only safe validation field errors (for example
`fields`); it never contains stack traces, SQL, storage paths, tokens or
another collection's data. Unknown tool names are JSON-RPC `-32602` protocol
errors, not tool results. Missing or invalid tool arguments use tool error
`invalid_params` when the JSON-RPC request itself is valid.

| Stable `code` | HTTP-like status | Condition | Retryable? |
| --- | --- | --- | --- |
| `invalid_params` / `tenant_required` / `tenant_invalid` | 400 | Missing or invalid tool argument, UUID, query or `collectionId` mapping. | Fix input first. |
| `app_key_forbidden` | 403 | Route not allowlisted, key lacks required `read`/`write`, label `print=true`, or collection not in the key's permission set/ordinary access. | No |
| `collectionUnavailable` | 403 | Collection is closed, deleting or otherwise not ordinary-usable; preserve the core's existing code where it emits one. | No |
| `itemLimitReached` / `attachmentLimitReached` / `collectionSlotLimitReached` / `guestLimitReached` | 403 | Existing commercial growth refusal. | No |
| `not_found` | 404 | Resource is not found in the selected collection. | No |
| `subscription_not_found` | 404 | No assigned current plan. | No |
| `export_in_progress` / `export_not_ready` | 409 | Collection already has an unfinished export, or archive is not completed. | After the job/readiness changes. |
| `batch_confirmation_required` | 409 | A filter batch above 100 matched entities was applied without a prior preview for the same `commandId`. | Preview first, then apply with the same `commandId`. |
| `command_conflict` | 409 | A `commandId` was already recorded with different command content. | Use a new `commandId` for changed content. |
| `batch_too_large` | 422 | Batch selection exceeds the hard ceiling of 500 entities; never truncated. | Narrow the selection or split the work. |
| `export_window_ended` / `export_expired` | 410 | Closure export window ended or retention expired. | No |
| `validation_failed` | 422 | Core validation field errors; safe `fields` may be returned. | Fix input first. |
| `export_queue_full` | 429 | Shared export waiting queue is full; use `retryAfterSeconds` (`60`) from core `Retry-After`. | Yes, after the delay. |
| `restore_writes_closed` | 503 | Core restore write gate is closed; all mutating collection routes including `POST /group/exports` and attachment upload. | After reconciliation. |
| `restore_files_unavailable` | 503 | Restored files for this collection could not be verified; attachment file route refuses delivery. | After files verify. |
| `attachmentStorageFull` | 507 | Collection technical attachment ceiling reached. | No until storage changes. |
| `external_attachment` | 409 | A direct file-route byte fetch targeted an external-link attachment; the adapter returns link metadata and never fetches it. | No |
| `permissions_unavailable` | 503 | `list_collections` could not complete a permission check; never returned as an empty list. | Yes, transient dependency. |
| `response_too_large` | 502 | Inline JSON exceeded the 1 MiB MCP response limit; paginate/narrow or use a file/CSV route. | No automatic retry; change the request. |
| `upstream_unavailable` | 503 | Adapter could not reach the core before dispatching the request. | Yes for read-only calls. |
| `upstream_timeout` | 504 | Read-only call timed out before any result was returned. | Yes with bounded backoff. |
| `write_outcome_unknown` | 504 | A mutating call timed out or disconnected after dispatch. | No automatic retry; reconcile by reading state, then explicitly retry idempotent calls if safe. |
| `write_timeout` | 504 | Core write deadline or adapter write deadline elapsed while sending a mutating response after the core may have committed. | No automatic retry; same reconciliation as `write_outcome_unknown`. |

Existing core codes (`app_key_forbidden`, `app_key_account_denied`,
`app_key_account_unavailable`, `app_key_unavailable`,
`personal_data_consent_required`, `personal_data_consent_unavailable`,
`subscription_not_found`, `subscription_unavailable`,
`itemLimitReached`, `attachmentLimitReached`,
`collectionSlotLimitReached`, `guestLimitReached`, `collectionUnavailable`)
keep their names and HTTP statuses when the core emits them. Codes marked in
this table as MCP-side conditions (`invalid_app_key`,
`restore_writes_closed`, `restore_files_unavailable`,
`export_in_progress`, `export_not_ready`, `export_window_ended`,
`export_expired`, `export_queue_full`, `attachmentStorageFull`,
`permissions_unavailable` and the adapter timeout codes) are part of the MCP
contract; the core must emit the corresponding stable code on the internal
MCP interface, or the adapter maps a legacy/code-less internal response using
the deterministic fallback below. No tool error changes the public REST
error envelope.

Internal response mapping (used when the core response has no `error.code`):

| Internal HTTP status / tool context | Adapter `code` |
| --- | --- |
| 400 | `invalid_params` |
| 401 from App-key validation | `invalid_app_key` (channel credential failure maps to `mcp_unavailable`, not `invalid_app_key`) |
| 403 without a code (except known admission codes) | `app_key_forbidden` |
| 404 | `not_found` |
| 409 on `create_export` | `export_in_progress` |
| 409 on `download_export` | `export_not_ready` |
| 410 on `create_export` | `export_window_ended` |
| 410 on `download_export` | `export_expired` (or `export_window_ended` when the core states the export window has ended) |
| 413 | `payload_too_large` |
| 422 | `validation_failed` with only safe field errors |
| 429 on `create_export` | `export_queue_full` with `retryAfterSeconds: 60` |
| 503 without a code | `mcp_unavailable` (never guessed as success or empty list) |
| 507 on `upload_entity_attachment` | `attachmentStorageFull` |

For the future core implementation, prefer emitting the exact stable code on
the MCP internal interface for every row in the tool-error table, so this
fallback is only a compatibility guard. The public adapter must never expose
an internal HTTP status/body verbatim if it contains a channel credential,
internal path or raw dependency error.

## Route and tool matrix

This matrix covers all 59 mounted method/path pairs from the pinned core
revision `ccbb9ccbed6277130840bf78153abe274d10b7a4`. `account` means a valid
admitted key with no collection permission needed; `read` and `write` are the
existing App-key levels (`write` includes `read`). `X-Tenant: yes` requires an
explicit `collectionId` and means the route uses ordinary collection access,
isolation and the restore write/files gates where applicable. The same data is
in the machine-readable [matrix JSON](contracts/hosted-mcp-v1.matrix.json),
including path parameter names, input shape, `fileRoute` and conditions.
`readButMutates` marks `POST /api/v1/group/exports`, which requires `read` but
creates state and is closed by the restore write gate.

| # | Tool | REST method and path | Access | X-Tenant | Mutates | Success / response | Special |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | `list_collections` | `GET /api/v1/groups/all` | `account` | no | no | 200 / `json` | `publicRestUnchanged`, `mcpProjection`, `emptyListWhenNoAccess`, `permissionErrorNotList` |
| 2 | `get_profile` | `GET /api/v1/users/self` | `account` | no | no | 200 / `json` | `accountWithoutCollection`, `profileProjection` |
| 3 | `get_commercial_usage` | `GET /api/v1/users/self/commercial-usage` | `account` | no | no | 200 / `json` | `accountWithoutCollection` |
| 4 | `get_subscription` | `GET /api/v1/users/self/subscription` | `account` | no | no | 200 / `json` | `accountWithoutCollection`, `subscriptionUnavailable503` |
| 5 | `get_collection` | `GET /api/v1/groups` | `read` | yes | no | 200 / `json` | `ordinaryAccess` |
| 6 | `list_entities` | `GET /api/v1/entities` | `read` | yes | no | 200 / `json` | `pagination`, `inlineResponseLimit` |
| 7 | `list_tags` | `GET /api/v1/tags` | `read` | yes | no | 200 / `json` | — |
| 8 | `list_entity_types` | `GET /api/v1/entity-types` | `read` | yes | no | 200 / `json` | — |
| 9 | `list_templates` | `GET /api/v1/templates` | `read` | yes | no | 200 / `json` | — |
| 10 | `list_maintenance` | `GET /api/v1/maintenance` | `read` | yes | no | 200 / `json` | — |
| 11 | `get_qrcode` | `GET /api/v1/qrcode` | `read` | yes | no | 200 / `image/jpeg` | `fileRoute`, `stream`, `queryDataRequired` |
| 12 | `get_collection_statistics` | `GET /api/v1/groups/statistics` | `read` | yes | no | 200 / `json` | — |
| 13 | `export_entities_csv` | `GET /api/v1/entities/export` | `read` | yes | no | 200 / `text/csv` | `fileRoute`, `stream`, `noRestoreFilesGate` |
| 14 | `list_entity_fields` | `GET /api/v1/entities/fields` | `read` | yes | no | 200 / `json` | — |
| 15 | `get_entity_tree` | `GET /api/v1/entities/tree` | `read` | yes | no | 200 / `json` | — |
| 16 | `get_bill_of_materials` | `GET /api/v1/reporting/bill-of-materials` | `read` | yes | no | 200 / `text/csv` | `fileRoute`, `stream`, `noRestoreFilesGate` |
| 17 | `list_exports` | `GET /api/v1/group/exports` | `read` | yes | no | 200 / `json` | `stripExportOriginFields` |
| 18 | `get_purchase_price_statistics` | `GET /api/v1/groups/statistics/purchase-price` | `read` | yes | no | 200 / `json` | — |
| 19 | `get_location_statistics` | `GET /api/v1/groups/statistics/locations` | `read` | yes | no | 200 / `json` | — |
| 20 | `get_tag_statistics` | `GET /api/v1/groups/statistics/tags` | `read` | yes | no | 200 / `json` | — |
| 21 | `list_entity_field_values` | `GET /api/v1/entities/fields/values` | `read` | yes | no | 200 / `json` | `requiredQueryField` |
| 22 | `get_entity` | `GET /api/v1/entities/{id}` | `read` | yes | no | 200 / `json` | `pathUUID` |
| 23 | `get_tag` | `GET /api/v1/tags/{id}` | `read` | yes | no | 200 / `json` | `pathUUID` |
| 24 | `get_template` | `GET /api/v1/templates/{id}` | `read` | yes | no | 200 / `json` | `pathUUID` |
| 25 | `get_entity_by_asset_id` | `GET /api/v1/assets/{id}` | `read` | yes | no | 200 / `json` | `assetIdPath`, `pathDecimal` |
| 26 | `get_entity_path` | `GET /api/v1/entities/{id}/path` | `read` | yes | no | 200 / `json` | `pathUUID` |
| 27 | `get_entity_history` | `GET /api/v1/entities/{id}/history` | `read` | yes | no | 200 / `json` | `pathUUID` |
| 28 | `list_entity_maintenance` | `GET /api/v1/entities/{id}/maintenance` | `read` | yes | no | 200 / `json` | `pathUUID` |
| 29 | `get_export` | `GET /api/v1/group/exports/{id}` | `read` | yes | no | 200 / `json` | `pathUUID`, `stripExportOriginFields` |
| 30 | `get_entity_label` | `GET /api/v1/labelmaker/entity/{id}` | `read` | yes | no | 200 / `image/png` | `pathUUID`, `labelImageOnly`, `noPrint`, `fileRoute`, `stream` |
| 31 | `get_location_label` | `GET /api/v1/labelmaker/location/{id}` | `read` | yes | no | 200 / `image/png` | `pathUUID`, `labelImageOnly`, `noPrint`, `fileRoute`, `stream` |
| 32 | `get_item_label` | `GET /api/v1/labelmaker/item/{id}` | `read` | yes | no | 200 / `image/png` | `pathUUID`, `labelImageOnly`, `noPrint`, `fileRoute`, `stream` |
| 33 | `get_asset_label` | `GET /api/v1/labelmaker/asset/{id}` | `read` | yes | no | 200 / `image/png` | `assetIdPath`, `pathDecimal`, `labelImageOnly`, `noPrint`, `fileRoute`, `stream` |
| 34 | `download_entity_attachment` | `GET /api/v1/entities/{id}/attachments/{attachment_id}` | `read` | yes | no | 200 / `file-stream` | `pathUUID`, `fileRoute`, `stream`, `restoreFilesGate`, `externalLinkNoFetch`, `streamRecheck1s` |
| 35 | `download_export` | `GET /api/v1/group/exports/{id}/download` | `read` | yes | no | 200 / `application/zip` | `pathUUID`, `fileRoute`, `stream`, `exportReady`, `exportRetention7d`, `exportWindow`, `streamRecheck1s` |
| 36 | `create_entity` | `POST /api/v1/entities` | `write` | yes | yes | 201 / `json` | `writeRestoreClosed`, `growthLimits` |
| 37 | `create_tag` | `POST /api/v1/tags` | `write` | yes | yes | 201 / `json` | `writeRestoreClosed` |
| 38 | `create_entity_type` | `POST /api/v1/entity-types` | `write` | yes | yes | 201 / `json` | `writeRestoreClosed` |
| 39 | `create_template` | `POST /api/v1/templates` | `write` | yes | yes | 201 / `json` | `writeRestoreClosed` |
| 40 | `create_export` | `POST /api/v1/group/exports` | `read` | yes | yes | 202 / `json` | `readButMutates`, `writeRestoreClosed`, `exportQueue`, `singleUnfinishedExport`, `recordsOrigin`, `recheckBeforeBuildAndPublish`, `exportDownloadSeparate` |
| 41 | `duplicate_entity` | `POST /api/v1/entities/{id}/duplicate` | `write` | yes | yes | 201 / `json` | `pathUUID`, `writeRestoreClosed`, `growthLimits` |
| 42 | `create_entity_maintenance` | `POST /api/v1/entities/{id}/maintenance` | `write` | yes | yes | 201 / `json` | `pathUUID`, `writeRestoreClosed` |
| 43 | `upload_entity_attachment` | `POST /api/v1/entities/{id}/attachments` | `write` | yes | yes | 201 / `json` | `pathUUID`, `fileUploadRoute`, `multipart`, `maxUpload10MiB`, `writeRestoreClosed`, `recheckBeforeSaveDiscardIncomplete`, `storageCeiling`, `growthLimits` |
| 44 | `create_entity_from_template` | `POST /api/v1/templates/{id}/create-item` | `write` | yes | yes | 201 / `json` | `pathUUID`, `writeRestoreClosed`, `growthLimits` |
| 45 | `create_external_attachment` | `POST /api/v1/entities/{id}/attachments/external` | `write` | yes | yes | 201 / `json` | `pathUUID`, `writeRestoreClosed`, `externalNoFetch`, `noSSRF` |
| 46 | `update_entity` | `PUT /api/v1/entities/{id}` | `write` | yes | yes | 200 / `json` | `pathUUID`, `writeRestoreClosed`, `idempotentPut`, `growthLimits` |
| 47 | `update_tag` | `PUT /api/v1/tags/{id}` | `write` | yes | yes | 200 / `json` | `pathUUID`, `writeRestoreClosed`, `idempotentPut` |
| 48 | `update_entity_type` | `PUT /api/v1/entity-types/{id}` | `write` | yes | yes | 200 / `json` | `pathUUID`, `writeRestoreClosed`, `idempotentPut` |
| 49 | `update_template` | `PUT /api/v1/templates/{id}` | `write` | yes | yes | 200 / `json` | `pathUUID`, `writeRestoreClosed`, `idempotentPut` |
| 50 | `update_maintenance` | `PUT /api/v1/maintenance/{id}` | `write` | yes | yes | 200 / `json` | `pathUUID`, `writeRestoreClosed`, `idempotentPut` |
| 51 | `update_entity_attachment` | `PUT /api/v1/entities/{id}/attachments/{attachment_id}` | `write` | yes | yes | 200 / `json` | `pathUUID`, `writeRestoreClosed`, `idempotentPut`, `metadataOnly`, `derivedPreviewImmutable` |
| 52 | `patch_entity` | `PATCH /api/v1/entities/{id}` | `write` | yes | yes | 200 / `json` | `pathUUID`, `writeRestoreClosed`, `growthLimits` |
| 53 | `delete_entity` | `DELETE /api/v1/entities/{id}` | `write` | yes | yes | 204 / `empty` | `pathUUID`, `writeRestoreClosed` |
| 54 | `delete_tag` | `DELETE /api/v1/tags/{id}` | `write` | yes | yes | 204 / `empty` | `pathUUID`, `writeRestoreClosed` |
| 55 | `delete_entity_type` | `DELETE /api/v1/entity-types/{id}` | `write` | yes | yes | 204 / `empty` | `pathUUID`, `writeRestoreClosed` |
| 56 | `delete_template` | `DELETE /api/v1/templates/{id}` | `write` | yes | yes | 204 / `empty` | `pathUUID`, `writeRestoreClosed` |
| 57 | `delete_maintenance` | `DELETE /api/v1/maintenance/{id}` | `write` | yes | yes | 204 / `empty` | `pathUUID`, `writeRestoreClosed` |
| 58 | `delete_export` | `DELETE /api/v1/group/exports/{id}` | `write` | yes | yes | 204 / `empty` | `pathUUID`, `writeRestoreClosed`, `idempotentDelete` |
| 59 | `delete_entity_attachment` | `DELETE /api/v1/entities/{id}/attachments/{attachment_id}` | `write` | yes | yes | 204 / `empty` | `pathUUID`, `writeRestoreClosed` |

Condition meanings not already obvious from the table:

- `ordinaryAccess`: the key must allow the collection and the acting user must
  still have ordinary access under the owner's fresh terms, membership, role,
  journal, isolation and lifecycle.
- `writeRestoreClosed`: alias of the restore-write-gate rule; every mutating
  collection route is refused while `Restore.WritesOpen() == false`, including
  `POST /group/exports` because its `read` access does not make it read-only.
- `pagination`/`inlineResponseLimit`: use the handler's `page`/`pageSize`
  query parameters; inline JSON over 1 MiB returns `response_too_large`
  rather than truncating.
- `profileProjection`: the App-key `get_profile` REST body is the ordinary
  wrapper `{"item":{"id":"...","name":"...","email":"..."}}`; the nested item
  contains only the owner `id`, `name` and `email` for an App key. The tool's
  `structuredContent.body` is that wrapped object.
- `subscriptionUnavailable503`: billing absence/unavailability keeps the
  existing `404 subscription_not_found` / `503 subscription_unavailable`
  outcomes.
- `emptyListWhenNoAccess`/`permissionErrorNotList`: no accessible collections
  is a successful empty list; a failed permission check is a tool error and
  never an empty list.
- `exportDownloadSeparate`: the download archive is fetched only through the
  `download_export` descriptor/file route, not through the enqueue response.
- `externalLinkNoFetch`: an external-link attachment returns a metadata
  descriptor without following the core `302`.
- `pathUUID`: `{id}` and/or `{attachment_id}` are canonical UUIDs.
  `assetIdPath`/`pathDecimal`: `{id}` is a decimal asset ID string.
- `labelImageOnly`/`noPrint`: only generated label image bytes; server-side
  printing via `print=true` is refused (`403 app_key_forbidden`).
- `fileRoute`/`stream`: the tool returns an authorized file descriptor; bytes
  come from the separate file route and are never inlined or public.
- `restoreFilesGate`: the core's per-collection restored-files check applies;
  unverified files return `503 restore_files_unavailable` while record reads
  stay available.
- `externalLinkNoFetch`/`externalNoFetch`/`noSSRF`: external-link metadata is
  never fetched by the adapter; `create_external_attachment` only records the
  link metadata and never dereferences `external_id`.
- `stripExportOriginFields`: omit `artifactPath`, `sessionId`, `appKeyId`.
- `exportQueue`/`singleUnfinishedExport`/`exportReady`/`exportWindow`/
  `exportRetention7d`: existing export queue, one unfinished export per
  collection, completed archive/closure window and seven-day retention
  rules; `POST /group/exports` requires `read` but creates a job, records the
  App-key origin and is refused by the restore write gate; the worker rechecks
  access before build and immediately before publication.
- `recheckBeforeSaveDiscardIncomplete`: an upload rechecks access before
  saving the attachment and removes incomplete temporary data on refusal.
- `maxUpload10MiB`/`storageCeiling`/`growthLimits`: existing upload cap,
  2 GiB per-collection technical attachment ceiling and owner commercial
  limits.
- `requiredQueryField`/`queryDataRequired`: `field` for custom field values;
  `data` (maximum 4296 characters) for QR generation.
- `metadataOnly`/`derivedPreviewImmutable`: attachment update changes metadata
  only and derived thumbnail previews remain reserved/immutable.
- `idempotentPut`: a full `PUT` with the same body is idempotent in effect, but
  the adapter does not automatically replay a timed-out write.
- `idempotentDelete`: `delete_export` returns `204` even when the export is
  already absent.
- `accountWithoutCollection`: account read routes work with no `X-Tenant` and
  even when the key has no accessible collection, as long as the App key,
  account and personal `mcp` admission pass.

## File routes and streams

The file route family is on the same dedicated MCP HTTPS domain and is
separate from `POST /`. It never redirects to the core origin, an object
storage URL or an external host. It requires the same
`Authorization: Bearer <App key>`; no cookie, query token or derived
credential is accepted. A route path contains the explicit `collectionId`;
the adapter maps it to core `X-Tenant`. There is no default collection and no
`tenant` query switch.

| File route | Core route/tool | Access | Notes |
| --- | --- | --- | --- |
| `GET /files/attachments/{collectionId}/{entityId}/{attachmentId}` | `GET /api/v1/entities/{id}/attachments/{attachment_id}` | `read` | Attachment stream; restore files gate; recheck at least once per second; external links return the `external_link` descriptor and are not followed. |
| `POST /files/attachments/{collectionId}/{entityId}` | `POST /api/v1/entities/{id}/attachments` | `write` | Multipart upload (`file`, `name`, optional `type`, `primary`); default 10 MiB raw cap / 11 MiB request cap; restore writes gate; recheck before saving and discard incomplete data on refusal. |
| `GET /files/exports/{collectionId}/{exportId}` | `GET /api/v1/group/exports/{id}/download` | `read` | Completed archive within closure window and seven-day retention; recheck at least once per second and at account-status lease deadline. |
| `GET /files/entity-export/{collectionId}` | `GET /api/v1/entities/export` | `read` | `text/csv` stream generated from collection records; no restored-file gate. |
| `GET /files/bill-of-materials/{collectionId}` | `GET /api/v1/reporting/bill-of-materials` | `read` | `text/csv` stream generated from collection records; no restored-file gate. |
| `GET /files/labels/{collectionId}/{kind}/{id}` | `GET /api/v1/labelmaker/{kind}/{id}` | `read` | `kind` is `entity`, `location`, `item` or `asset`; `image/png`; never prints. |
| `GET /files/qrcode/{collectionId}?data=...` | `GET /api/v1/qrcode` | `read` | `image/jpeg`; `data` is required and at most 4296 characters. |

The adapter streams file bytes directly from the core without buffering the
whole body and without imposing an adapter total-duration timeout. It passes
through the core `Content-Length` when present and does not gzip or rewrite
the bytes. It sends `X-Accel-Buffering: no` on streamed responses and clears
its own response write deadline for streamed bodies so a long transfer is not
cut at the default 10-second write timeout. Existing attachment and archive
download handlers already clear the core server write deadline
(`allowSlowResponse`); the MCP implementation must extend the same deadline
clearance to generated CSV, label and QR file routes so they cannot be cut by
a short write timeout. Direct REST behavior stays as it is.

Streaming boundaries are explicit:

- Before headers, normal admission and collection checks apply; failures use
  the core JSON error envelope and the stable codes above.
- Once bytes have been sent, a later revocation, expiry, membership loss,
  account closure, collection closure or lost `mcp` capability must stop the
  transfer at the next core recheck. The existing recheck interval is at most
  one second (`AttachmentAccessCheckInterval`) and also fires at the bounded
  account-status lease deadline. The connection must be closed/aborted rather
  than completed. A client that receives fewer bytes than the advertised
  `Content-Length`, a truncated chunked body or a connection error must treat
  the file as incomplete, not as a successful download. A `200` status alone
  is not proof of a complete file.
- The file route never retries a stream after bytes were delivered. Range
  requests, when supported by the core handler, are treated as a new request
  and rechecked.
- A completed HTTP response is a completed transfer; later revocation does not
  delete bytes already received. An unfinished download is not completed and
  must be retried only after access is restored.
- For external-link attachments, the core handler produces a `302` to the
  external URL; the file route or attachment tool must not follow it, fetch it
  or return a public ThingAtlas URL. The tool returns the link metadata
  descriptor described above, and the file route refuses a direct byte fetch
  with `409 external_attachment` (or returns the same descriptor without
  fetching).
- Restored-file restrictions are per collection: record reads and record-based
  CSV/label/QR generation stay available while restored files are unverified;
  attachment bytes are refused with `503 restore_files_unavailable`; writes
  (including upload, metadata update/delete and new exports) are refused with
  `503 restore_writes_closed` while writes are closed. Completed export
  downloads remain subject to the existing artifact readiness, closure window,
  retention and recheck rules.

### Temporary identifiers

`v1` introduces no server-minted temporary identifiers, one-time file
handles, capability URLs or resumable cursors. File URLs contain only the
existing collection/entity/attachment/export IDs and are not self-authorizing:
every request and every stream recheck still requires the App key and current
MCP admission. REST pagination uses the handler's existing `page`/`pageSize`
parameters, not a server cursor. Export IDs, entity IDs and attachment IDs are
the ordinary core UUIDs already returned by the allowed read tools.

If a future revision or an optional implementation uses a temporary file
reference (for example, to hand a large response to a client without exposing
a direct path), it must be an opaque random value of at least 128 bits, bound
to the App key ID, collection ID, operation and a lifetime of at most five
minutes, passed only in `structuredContent`/the URL path of the authorized
file route, never accepted as a bearer capability, never placed in a log or
query string, and validated with the same App key and fresh MCP/access checks
on every redemption. A temporary ID must not survive revocation, expiry,
restore or a collection change, and a failed creation must not expose one.
It is an additional reference, not a replacement for the App key.

## Revocation, expiry, restore and completion

The MCP channel is closed forward from the instant the core applies a change:

- App-key revoke or expiry, account denial, consent restriction, loss of `mcp`
  from a new snapshot, an unsupported mandatory restriction that closes the
  personal scope, snapshot `expiresAt` (exclusive) or a pre-restore snapshot
  closes new MCP calls: `401 invalid_app_key` for key/expiry, `403
  mcp_not_enabled` for capability/expiry/restore, or the applicable admission
  code.
- Commercial delivery failure does not shorten or extend the recorded
  snapshot. It remains usable only until its existing `expiresAt`; no grace
  period or rollback to an older revision is added. A late or replayed
  acknowledgement does not move `expiresAt`. After expiry, MCP stays closed
  until a usable snapshot arrives.
- For an in-flight file transfer or upload, the core rechecks the same access
  plus the personal `mcp` capability only for MCP-origin work. A transfer
  stops at the next check; an upload removes incomplete data and does not
  expose a partial attachment.
- For an unfinished export created by MCP, the task records its origin together
  with authorization data but never a raw secret. The worker rechecks the
  App-key, account, membership, collection, personal `mcp` and export window
  before building and again immediately before publishing. Loss deletes any
  produced archive and leaves the row failed; retry/recovery/restart does not
  weaken the check. An already published export remains a completed operation;
  later downloads or retries still require current access.
- Already completed writes, uploads, deletions and published archives are not
  rolled back when MCP closes later. The data remains subject to the user's
  ordinary collection lifecycle and retention rules.
- Direct REST calls made with the same key keep their ADR 0020 behavior,
  including when the key lacks `mcp`, when `mcp` is revoked, or when a
  snapshot closes only personal capabilities. Disabling `ownedCollections`
  still closes ordinary collection access for both REST and MCP under the
  existing commercial rules. A guest's own `mcp` grant and the owner's terms
  are checked separately; the personal grant never widens membership.

Restore has three separate gates and MCP respects all of them:

1. Restored sessions and App keys from the backup are deleted by the restore
   preparation, so a restored key returns `401 invalid_app_key`.
2. Snapshot rows received before the restore point do not grant `mcp` or
   ordinary access; the commercial service must redeliver them and an exact
   same-revision replay may refresh `receivedAt`. Until then MCP returns `403
   mcp_not_enabled` (or the collection checks refuse collection data).
3. While writes are closed, `list_collections` keeps `grantedAccess: "write"`
   and reports `effectiveAccess: "read"` for write grant; every mutating
   collection tool, including `POST /group/exports` even though it needs only
   `read`, returns `503 restore_writes_closed`. When the operator reconciles
   the restore, `effectiveAccess` returns to the granted value and writes
   resume through the normal checks. The per-collection files gate continues
   to block attachment bytes with `503 restore_files_unavailable` until that
   collection's files verify, while record reads remain available.

## Limits and timeouts

The following limits apply to the MCP channel and preserve the core's
existing limits. Deployment-configured values are shown with their defaults.

| Area | Limit / behavior |
| --- | --- |
| Public MCP JSON-RPC request body | 1 MiB (`1048576` bytes) by default; larger returns `413 payload_too_large`. This is separate from core ordinary REST body limits. |
| Inline tool result | 1 MiB serialized JSON; larger returns `response_too_large` instead of truncating. Use pagination or a file/CSV route for more. |
| Tool call timeout (JSON results) | 30 seconds adapter upstream timeout; a timeout on a read is `upstream_timeout`; a timeout on a mutation is `write_outcome_unknown`/`write_timeout`. File routes are streamed with no adapter total-duration timeout. |
| File/stream write deadline | The existing attachment and archive download handlers clear the ordinary 10-second `web.write_timeout` for long bodies (`allowSlowResponse`). The MCP channel requires the same treatment for generated CSV, label and QR file routes in the core implementation; the adapter must not shorten it. Transfer rechecks occur at most once per second and at the account-status lease deadline. |
| Attachment upload | Core ordinary upload default 10 MiB file cap; the attachment handler calls `ParseMultipartForm` with `max_file_upload` (10 MiB default) and the global request body cap is `max_file_upload + 1` MiB (11 MiB default); overflow `413`. Storage ceiling 2 GiB per hosted collection (default); ceiling overflow `507 attachmentStorageFull`. |
| Attachment/file recheck | At most one second between checks while bytes stream (`AttachmentAccessCheckInterval`), and at the account-status positive lease deadline (at most 60 seconds from check start). Timeout for one recheck is bounded at 2 seconds. |
| Account status lease | Positive answer at most 60 seconds from start of check; denied/cached rules as in the snapshot contract; no extension on errors. |
| Consent lease | Positive repeat-consent answer default 30 seconds, maximum 300 seconds (`HBOX_CLOUD_PERSONAL_DATA_CONSENT_LEASE_SECONDS`); no extension on errors. |
| Commercial snapshot | Max validity one hour; checked locally with exclusive `expiresAt`; no grace; restore floor applies. |
| Batch entity update | One explicit collection, exactly one selector (`entityIds` or `filter`); hard ceiling 500 selected entities with no silent truncation; filter selections above 100 require preview confirmation; internal request body 1 MiB; full card patch (all editable scalar/date/price fields, placement/parent/type changes, tags add/remove, addressed custom fields set/remove); atomic synchronous transaction with durable replay result bound to App key, collection and exact command content. |
| Export queue | Default one running export and ten waiting per instance; one unfinished export per collection; full queue `429 export_queue_full` with `Retry-After: 60`; build timeout 30 minutes; archive retention 7 days; closure export window 30 calendar days. |
| QR / labels | QR `data` max 4296 characters; label dimensions configured by labelmaker; label printing (`print=true`) refused. |
| Commercial growth | Existing item, attachment-byte, collection-place and guest allowances; refused mutations return their existing `*LimitReached`/`collectionUnavailable` codes. |
| Rate limit | Optional deployment protective limit returns `429 rate_limited` with `Retry-After` and `retryAfterSeconds`; it is never inferred from the App key's permissions. |

## Retry and timeout semantics

Adapters must never silently repeat a mutation or present an uncertain
mutation as successful:

- **Read-only tools (`GET`/CSV/file descriptors):** the adapter may retry only
  when it knows the request was not dispatched (connection refused/TLS failure
  before body transmission), or on a read timeout before any result; use
  bounded backoff. Do not retry after receiving a partial file stream or when
  access may have closed. Re-read state before retrying after a revocation or
  restore error.
- **Mutating tools (`POST`, `PUT`, `PATCH`, `DELETE`, upload):** no automatic
  retry after dispatch. If the core write deadline, adapter write timeout,
  connection reset or client cancellation interrupts the response after the
  core may have committed, return `write_outcome_unknown` or `write_timeout`
  with `retryable: false`; the core does not roll back a committed mutation.
  The client must reconcile with a read tool before an explicit retry.
- **`PUT` with the same full body** is idempotent in effect after a known
  committed/uncertain outcome and may be retried explicitly by the client;
  the adapter still does not auto-retry it. **`DELETE /api/v1/group/exports/{id}`**
  is idempotent (`204` if already absent); other deletes are not silently
  replayed. **`POST /group/exports`** is not auto-retried: it can return
  `409 export_in_progress` if the first request committed, so list exports or
  read the collection state first. **`POST /group/exports`** queue-full `429`
  is safe to retry after the advertised delay; it creates no job.
- **Uploads** that time out or disconnect after dispatch may have left temp
  data; the core/worker removes incomplete data and no partial attachment is
  visible. Re-upload only after checking the entity attachments and access.
- **Attachment/archive downloads** after interruption are new requests, not
  resumptions of a failed authorization; check current access before retrying.
- `Retry-After` and `retryAfterSeconds` are advisory for the caller and never
  extend a lease, snapshot expiry or App-key validity.

## Worked examples

### Discovery with the same App key

```http
POST / HTTP/1.1
Host: mcp.example.test
Authorization: Bearer hbx_app_<fictional-secret>
Content-Type: application/json
Accept: application/json, text/event-stream
MCP-Protocol-Version: 2026-07-28
Mcp-Method: server/discover

{
  "jsonrpc": "2.0",
  "id": "discover-1",
  "method": "server/discover",
  "params": {
    "_meta": {
      "io.modelcontextprotocol/protocolVersion": "2026-07-28",
      "io.modelcontextprotocol/clientCapabilities": {}
    }
  }
}
```

The adapter calls the internal discovery check with the channel token and the
same App key. If the App key, account, consent and personal `mcp` grant pass,
it returns the `server/discover` result shown above; otherwise it returns the
HTTP refusal (`401 invalid_app_key`, `403 mcp_not_enabled`,
`403 personal_data_consent_required`, etc.) and does not serve the catalog.

### Listing collections with effective access

Request `tools/call` `list_collections` with no arguments. Suppose the key was
issued with `Home` `write` and `Archive` `read`, `Other` is not on the key,
and a restore has not yet reconciled writes:

```json
{
  "resultType": "complete",
  "isError": false,
  "content": [{"type": "text", "text": "{\"collections\":[{\"collectionId\":\"3d7f4d9e-5f6c-4a2b-9c8d-1e2f3a4b5c6d\",\"name\":\"Home\",\"grantedAccess\":\"write\",\"effectiveAccess\":\"read\"},{\"collectionId\":\"7a1b2c3d-4e5f-4a6b-8c9d-0e1f2a3b4c5d\",\"name\":\"Archive\",\"grantedAccess\":\"read\",\"effectiveAccess\":\"read\"}]}"}],
  "structuredContent": {
    "collections": [
      {
        "collectionId": "3d7f4d9e-5f6c-4a2b-9c8d-1e2f3a4b5c6d",
        "name": "Home",
        "grantedAccess": "write",
        "effectiveAccess": "read"
      },
      {
        "collectionId": "7a1b2c3d-4e5f-4a6b-8c9d-0e1f2a3b4c5d",
        "name": "Archive",
        "grantedAccess": "read",
        "effectiveAccess": "read"
      }
    ]
  }
}
```

The hidden `Other` collection and its ID never appear. The same key then
calling `create_entity` with `collectionId: "3d7f..."` while the restore write
gate is closed gets a tool error `restore_writes_closed` (`503`); after the
operator reconciles, `create_entity` proceeds through the existing handler.
If the owner loses membership in both collections, the next call returns a
successful empty `{"collections":[]}`. If the membership lookup itself fails,
the result is `isError: true` with `503 permissions_unavailable`, not empty.

### Collection working call

`tools/call` `create_entity` includes `collectionId` in its arguments. The
adapter validates the schema, sends the core internal `POST /api/v1/entities`
with `X-Tenant: <collectionId>` and the same App key, and returns the core
`201` entity JSON as `structuredContent: {"status":201,"body":{...}}`. The
core's existing route allowlist, `write` check, ordinary access, restore write
gate, item limit and validation decide the outcome. `read` on a key with only
`read` returns tool error `app_key_forbidden`; a collection outside the key
does not reveal its name or existence.

### File tool and stream boundary

`tools/call` `download_entity_attachment` with `collectionId`, `path.id` and
`path.attachment_id` returns the file descriptor whose `fileUrl` is the
deterministic route on `mcp.example.test`. The client fetches:

```http
GET /files/attachments/3d7f4d9e-5f6c-4a2b-9c8d-1e2f3a4b5c6d/9e8d7c6b-5a4e-4e3d-8c2b-1a0f9e8d7c6b/1b2c3d4e-5f60-4712-8a9b-0c1d2e3f4a5b HTTP/1.1
Host: mcp.example.test
Authorization: Bearer hbx_app_<fictional-secret>
```

The route re-runs admission and streams the core handler. If the key is
revoked mid-transfer, the next core check (within one second or at the account
lease deadline) aborts the stream; the client sees fewer bytes than
`Content-Length` and treats the file as incomplete. A later `200` from a new
request is possible only if access is valid again.

### Unfinished export and revocation

`tools/call` `create_export` with `collectionId` and a key with `read` creates
a `202` export row through `POST /api/v1/group/exports` (unless restore writes
are closed → `503 restore_writes_closed`; queue full → `429 export_queue_full`
with `Retry-After: 60`). The job records the App key origin. Before building
and immediately before publishing the core rechecks App key, account,
membership, collection, personal `mcp` and export window. If access is lost
during the build, the temporary archive is deleted and the row is failed; the
already-completed files of another collection are unaffected. If an archive
was already published before revocation, it is not deleted retroactively, but
new download calls fail authorization.

## Completeness and machine verification

The route matrix is pinned to core Git revision
`ccbb9ccbed6277130840bf78153abe274d10b7a4` and the SHA-256 checksums of
`backend/app/api/middleware_app_keys.go`,
`backend/app/api/middleware_app_keys_test.go` and
`backend/app/api/routes.go` in
[docs/contracts/hosted-mcp-v1.matrix.json](contracts/hosted-mcp-v1.matrix.json).
Completeness is checked against the core allowlist source and mounted router,
not inferred from OpenAPI (which currently omits at least
`GET /api/v1/labelmaker/entity/{id}`).

Run from the repository root:

```bash
(cd backend && go test ./app/api -run TestAppKeyRouteAllowlistExactPairs)
node docs/contracts/verify-hosted-mcp-v1.mjs
```

The first command is the existing test that compares the explicit allowlist
with every route mounted on the hosted router (`chi.Walk`). The second reads
the pinned revision from Git, checks the three source checksums, parses
`appKeyRouteTable` from `middleware_app_keys.go`, normalizes wildcard
placeholders, and requires exact equality of all 59 method/path pairs plus
access level, collection-scoped/`X-Tenant`, labelmaker/print policy, path
parameter names, mutation/restore-gate consistency, selected required
special-condition flags and the rendered Markdown route table. It also fails
if the current checkout's three files have drifted from the pinned revision,
so a core route change must update the matrix and its revision in the same
change. Response shapes and condition semantics are contract metadata checked
by review and by the core allowlist/API tests and adapter contract tests; the
verifier does not claim to derive those from handlers or OpenAPI.

The core implementation's own allowlist/API tests and the adapter contract
tests must additionally cover every response mapping, condition, file route,
error code and example in this document. The additive internal
`batch_update_entities` operation is covered by core API tests rather than a
new route-matrix pair; the matrix remains the base 59-pair REST check. Any
change to the public contract requires a new `v1` revision (or a new profile
version when incompatible), not silent expansion of the catalog.
