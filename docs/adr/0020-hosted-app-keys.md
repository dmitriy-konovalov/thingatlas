# Hosted App keys for the REST API

Status: Accepted for the hosted SaaS

For hosted MCP access, [ADR 0021](0021-hosted-mcp-app-key-channel.md) narrows
the MCP prohibition below: an App key may use the dedicated hosted MCP channel
only when the acting user has a fresh, restore-valid enabled
`personalCapabilities` scope containing `mcp`. For collection import,
[ADR 0023](0023-collection-import-and-legacy-label-origins.md) narrows the
import prohibition below: a key with `write` may use CSV import over public
REST, and an owner's key with `write` may use collection archive import over
public REST; import stays excluded from MCP. The rest of this decision is
unchanged.

Hosted SaaS needs long-lived credentials for scripts and automations that can
send only a fixed `Authorization: Bearer` header. The ordinary self-hosted
HomeBox API keys stay disabled and unchanged in hosted mode. A hosted App key
is a separate credential bound to one exact hosted identity `(iss, sub)` and
its local profile, with a fixed set of collection permissions.

## Issuance and management

An interactive hosted session manages keys through
`GET /api/v1/users/self/app-keys`, `POST /api/v1/users/self/app-keys` and
`DELETE /api/v1/users/self/app-keys/{id}`. These routes do not accept App keys.
Creation selects a name, an optional expiration (30 days by default, an
explicit future date, or explicit `noExpiration`), and at least one collection
with `read` or `write` access; `write` includes `read`. Before issuing the key
the core freshly rechecks the cabinet account status and every selected
collection's current membership and ordinary access. Any inaccessible
selection rejects the whole creation. Collections and access levels are
immutable; another set requires another key.

The raw secret is shown once at creation. Only its HMAC hash, keyed with the
core's `auth.api_key_pepper`, is stored; responses after creation, logs and
URLs never contain it. The key is accepted only in `Authorization: Bearer` over
HTTPS. An expired or revoked key is rejected before any IdP check. Browser
sign-out, logout-all and global session revocation do not revoke App keys
because keys are not bound to a `sid`; disabling the account closes working
access for all keys until a fresh positive status check.

## Account admission and subscription

Working App-key requests call the cabinet's read-only
`POST /api/service/v1/hosted-account/status` for the exact `(iss, sub)` pair.
Only `200 {"allowed":true}` is positive; a positive answer is shared between
keys of the same identity for at most 60 seconds from the start of the check,
never extended by an error or a late answer. A confirmed denial replaces the
previous allowance; timeout, malformed answers and dependency failures close
access without revoking the key. The check depends on
`cloud.hosted_account_status_url` and `cloud.hosted_account_status_token`; an
unconfigured source fails closed.

`GET /api/v1/users/self`, `GET /api/v1/users/self/commercial-usage` and
`GET /api/v1/users/self/subscription` are available to any valid key without
`X-Tenant`, even after the owner loses access to every selected collection.
The profile projection for an App key contains only the owner's ID, name and
email. Subscription reads use the billing service's read-only
`POST /api/service/v1/current-subscription` contract and verify the configured
`instanceId`; the result is the owner's current plan, effective state and
current paid period end, never the commercial rights snapshot expiry.

## Effective access

A working request needs both the key's fixed limit and the owner's current
authority in the selected collection: membership, ordinary hosted access,
commercial state, membership revocation journal and restore phase. Single
collection routes require an explicit `X-Tenant` UUID; there is no default
collection or `tenant` query switching, and resource IDs stay within the
selected collection. `GET /groups/all` lists only collections in the key's
permission set to which the owner still has ordinary access.

Only an exact method/path allowlist is accepted for `read` (inventory,
statistics, labels as images, reports, exports and attachment/file reads) and
`write` (the listed inventory mutations). Labelmaker server-side `print` is
refused. Collection import follows [ADR 0023](0023-collection-import-and-legacy-label-origins.md):
CSV import is available to any permitted key with `write`, collection archive
import only to the owner's key with `write`, and `read` keys are refused.
Key management, profile changes, password/email, subscription changes,
sessions, members, invitations, collection settings, bulk `/actions/*`,
notifiers, WebSocket and service API are not available to App keys. MCP is
available only through the separate hosted MCP channel and the fresh personal
`mcp` grant defined in [ADR 0021](0021-hosted-mcp-app-key-channel.md) and the
[hosted MCP contract](../hosted-mcp-v1.md); the same Allowlist and collection
permissions still apply there, and import remains excluded from MCP.

Background exports remember the App key ID and collection, recheck access
before building and immediately before publishing, and delete a produced
archive when access is lost. Already-started attachment and archive downloads
recheck access and stop delivery when the key, account, membership or
collection closes.

A restored working copy deletes every App key from the backup, so even an
indefinite key from before the restore cannot return. Self-hosted API keys and
browser authentication keep their existing restore rules. The repeat
personal-data consent gate applies to working App-key routes; the single
narrow exception is an interactive session revoking a known App key by ID while
consent is required.
