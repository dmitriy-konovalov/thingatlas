# Hosted MCP over the App-key channel

Status: Accepted for the hosted SaaS
Date: 2026-12-19
Issue: [#150](https://github.com/dmitriy-konovalov/thingatlas/issues/150)
Amended: 2026-12-31 by [#294](https://github.com/dmitriy-konovalov/thingatlas/issues/294) — the App-key allowlist and route matrix grow to 59 pairs with `GET /api/v1/entities/{id}/history`; the separate MCP tool remains [thingatlas-saas #360](https://github.com/dmitriy-konovalov/thingatlas-saas/issues/360). All other decisions are unchanged.

## Context

[ADR 0020](0020-hosted-app-keys.md) established long-lived hosted App keys
for scripts and automations and closed the REST allowlist to inventory and
export operations. It explicitly refused MCP for App keys. A customer still
needs to connect an MCP client to the same hosted account without receiving a
second credential, a wider collection permission or a separate commercial
grant. The MCP transport also changes the security boundary: a public MCP
client talks to a dedicated SaaS endpoint, while the core remains the only
authority for App-key admission, account status, consent, commercial rights
and collection isolation.

The commercial snapshot's `personalCapabilities` already defines `mcp` as a
v1 personal feature. [ADR 0007](0007-owner-commercial-snapshots.md) and the
[commercial snapshot contract](../hosted-commercial-snapshot-v1.md) make that
grant independent of the owner's `ownedCollections` terms and local to the
acting user. The [hosted MCP contract](../hosted-mcp-v1.md) specifies the
wire interface, the 58-route coverage matrix and the failure and streaming
rules needed to implement the core checks and the TypeScript adapter
separately.

## Decision

1. **ADR 0020's MCP prohibition is narrowed, not removed.** A working hosted
   App key may use the hosted MCP channel only when the acting user has a
   fresh, restore-valid, enabled `personalCapabilities` scope containing
   `mcp`. The same App key and its immutable collection permissions apply;
   existing keys are not reissued. Without that personal grant the key keeps
   its existing public REST operations and MCP refuses the channel. MCP does
   not add permissions to the key, elevate a guest role, or provide profile,
   session, membership, invitation, billing, lifecycle, import, bulk-action,
   notifier, WebSocket or key-management operations.
2. **The public endpoint is separate and exact.** The hosted MCP service is
   Streamable HTTP protocol version `2026-07-28` on `POST /` of a dedicated
   SaaS MCP domain, over HTTPS and without redirects. It is stateless: no
   protocol sessions, no legacy `initialize`/GET stream and no resumable SSE.
   The same `Authorization: Bearer <App key>` credential is used. File
   transfers use separate authorized HTTPS routes of that channel, not public
   links and not credentials in query strings. Self-hosted deployments and
   legacy self-hosted API keys do not gain hosted MCP.
3. **The core recognizes the MCP channel only through a trusted internal
   interface.** The public adapter terminates MCP and forwards requests to a
   private core interface authenticated by a dedicated channel credential.
   The channel credential identifies the adapter service; it never replaces
   the App key and never acts as a user, session, billing or lifecycle
   credential. The adapter overwrites or strips client-supplied channel
   headers, and a public request never makes the core mark itself as MCP.
   The core validates the channel credential and the original App key
   separately before making any MCP decision.
4. **Discovery has its own core admission check; working calls reuse REST
   handlers.** Discovery (`server/discover`, `tools/list`) goes through a
   dedicated core admission check using the channel credential, the existing
   App-key authentication, account admission, personal-data consent and the
   fresh personal `mcp` grant. Working calls pass the explicit
   `collectionId` argument as the `X-Tenant` header and then enter the
   existing REST handler after the same MCP admission. The core's existing
   exact App-key method/path allowlist, `read`/`write` check, collection
   membership, ordinary access, isolation, restore gates and commercial
   checks remain authoritative. A collection route never defaults to a
   collection and never accepts a `tenant` query switch.
5. **The stable catalog covers all 58 allowlisted pairs.** The contract
   matrix records the 58 method/path pairs from
   `backend/app/api/middleware_app_keys.go`, including
   `GET /api/v1/labelmaker/entity/{id}`, which the current OpenAPI omits.
   The tool catalog is the same for every admitted key and varies only at
   call time through core decisions. `POST /api/v1/group/exports` keeps its
   `read` requirement although it creates a job; it is closed by the restore
   write gate and every export rechecks its recorded origin before building
   and immediately before publishing. External-link attachments are created
   as metadata and are never fetched by the MCP adapter.
6. **Collection listing is a core projection, not a changed public route.**
   The `list_collections` tool returns only `collectionId`, name, the access
   granted to the key and the currently effective access (`read` or `write`)
   for collections the key permits and the owner still makes ordinarily
   usable. Collections without access are hidden. While the restore write
   gate is closed, a granted `write` stays granted but projects as effective
   `read`; when writes reopen it becomes `write` again. No accessible
   collections returns an empty successful list. A failed permission check
   returns an error, never an empty list. The public contract of
   `GET /api/v1/groups/all` is unchanged.
7. **Access loss has forward-only effects.** Revoking the key, expiring or
   disabling `mcp`, applying a snapshot that removes `mcp`, or passing the
   snapshot's exclusive `expiresAt` closes new MCP calls. A transfer already
   in progress stops at its next core access recheck (at most one second, and
   at the account-status lease deadline); an unfinished upload removes
   incomplete data, and an unfinished export is refused before building and
   immediately before publishing, with any produced archive deleted on
   refusal. Already completed writes, uploads and published exports are not
   rolled back. A commercial delivery failure grants no extension: the
   recorded snapshot remains usable only until its existing `expiresAt`, with
   no rollback to an older revision. Direct public REST, self-hosted keys
   and App-key management keep their ADR 0020 behavior.
8. **The contract is pinned and machine-checkable.** The route matrix is
   pinned to the core revision and checksums in
   `docs/contracts/hosted-mcp-v1.matrix.json`. The verifier compares it with
   the exact source allowlist and the current checkout; the existing mounted
   router allowlist test remains the independent check that every allowed
   route is mounted. Response types, special conditions, error codes,
   timeouts, limits, retry rules and examples are in
   [the hosted MCP contract](../hosted-mcp-v1.md).
9. **One additive internal batch update is allowed.** The private core
   interface also exposes `POST /api/internal/mcp/v1/entities/batch` for one
   atomic batch command over one explicit collection. It applies the shared
   partial-card PATCH rules to every selected entity: all editable card scalar,
   date and price fields, placement/parent/type changes, tag add/remove
   operations and addressed custom-field set/remove operations, with explicit
   semantics for skip, clear, cycles, child handling, validation and hosted
   item quotas across the whole selection. It is not a public REST route, is
   not added to the 58-pair App-key allowlist and does not change the public
   REST API, `/actions/*`, the `2026-07-28` MCP protocol version or existing
   tool calls. The batch endpoint requires the channel credential, the
   original App key, the acting user's personal `mcp` grant, `write` access to
   the collection, ordinary collection admission and the restore write gate.
   It validates the closed command shape, reuses the partial entity PATCH
   rules, freezes preview selections, rejects selections over the hard ceiling,
   and records an idempotent result bound to the App key, collection and exact
   command content. Any refusal or conflict rolls back the whole batch. The
   public adapter may expose this as the additive `batch_update_entities`
   tool; its schema, field matrix, limits, preview, replay and errors are
   normative in [the hosted MCP contract](../hosted-mcp-v1.md). The original
   58-pair matrix remains the verification of the base REST coverage.

## Rationale and consequences

Keeping one App key avoids a second long-lived secret and lets a script move
between REST and MCP without changing its fixed collection permissions. The
personal `mcp` feature follows the same commercial snapshot that already
covers other personal capabilities; a guest uses their own MCP grant and the
collection owner's ordinary terms, so the feature cannot bypass membership or
the owner's subscription state.

Separating discovery from a REST route is necessary because protocol
discovery has no REST handler. Putting that check in the core keeps the
adapter from deciding entitlement, and reusing the existing handlers for
working calls keeps validation, quotas, collection isolation and response
shapes in one implementation. The trusted channel credential is only a
transport boundary; an adapter bug cannot turn the service credential into a
user session or bypass the App key.

The read-but-mutating export enqueue and the restore write gate are
deliberate exceptions to naive HTTP-method reasoning: a key with `read` can
ask for an export, yet the request creates a job and is closed while writes
are closed; the collection list is a snapshot of effective access, not a
promise that a quota or operation will succeed. File routes remain separate
so large streams do not pass through JSON-RPC and can be rechecked while
bytes are flowing. Completed work is not undone because the credential is
closed later; only in-flight transfers and not-yet-published artifacts are
stopped, which matches the existing App-key export and transfer rules.

## References

- [Hosted MCP contract v1](../hosted-mcp-v1.md)
- [Hosted MCP v1 route matrix](../contracts/hosted-mcp-v1.matrix.json)
- [ADR 0020: Hosted App keys for the REST API](0020-hosted-app-keys.md)
- [ADR 0007: Apply time-limited commercial snapshots by owner](0007-owner-commercial-snapshots.md)
- [Hosted commercial snapshot contract v1](../hosted-commercial-snapshot-v1.md)
