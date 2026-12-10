# Hosted commercial snapshot contract v1

The commercial service calculates and delivers a complete statement of rights
for one customer on one ThingAtlas instance. ThingAtlas records it and enforces
it locally. The service owns the subscription and computes its effects;
ThingAtlas owns collections, membership, roles, usage accounting and the data
lifecycle. The core does not need a plan name, prices, payment dates or reasons
for a change. Ordinary access does not call the commercial service, and
self-hosted ThingAtlas does not depend on this integration.

This document specifies the hosted SaaS contract for implementers and
simulators. The delivery route is implemented at
`PUT /api/service/v1/commercial-snapshots`; the deployment configuration and
ordinary access behavior are described in [the hosted service deployment](hosted-pilot.md).

## Delivery

Send `PUT /api/service/v1/commercial-snapshots` over HTTPS with
`Content-Type: application/json` and `Authorization: Bearer <instance credential>`.
The credential authorizes commercial delivery only for the target instance.
It cannot close or delete collections or act as a user. User, IdP, operator UI
and lifecycle service credentials cannot deliver snapshots.
The receiver checks the credential and target instance before looking up or
recording any snapshot. In hosted SaaS, no other stored state can grant
commercial rights; only the latest recorded snapshot does.

Each accepted new revision replaces both scopes for the
`(instanceId, customerKey)` pair.
`instanceId` is a stable deployment-assigned UUID in lowercase canonical text.
Keep it across restarts and restores of the same logical instance; use a
different UUID for an independent instance.

`customerKey` is the [Hosted identity key](hosted-identity-v1.md#hosted-identity-key)
from the identity contract.
Its JSON value contains exactly two strings: `iss`, the HTTPS issuer URI with
no query or fragment, and `sub`, the nonempty, immutable subject within that
issuer. The producer obtains them from a trusted source via an authenticated
server-to-server exchange, not from a browser parameter.
Compare both strings exactly, case-sensitively, without normalizing the issuer.
JSON member order is irrelevant. The audience, email, local profile UUID,
collection UUID, subscription ID and instance ID are not part of this key.
ThingAtlas maps the key to its local profile UUID when that profile exists.
A delivery can be recorded before first sign-in; it does not create a profile,
collection or membership.

`version` identifies the wire contract, independently of any application
release or subscription. `revision` is a positive integer, strictly increasing
for the pair across refreshes, subscription replacement and supported version
changes. Gaps are allowed. Never restart revisions on renewal or cancellation.
Revision and quota integers are bounded by `9007199254740991` for exact exchange
with JSON clients. Send one UTF-8 JSON object with unique member names and
I-JSON values, including within extensions. Compare same-revision content
using [RFC 8785](https://www.rfc-editor.org/rfc/rfc8785) canonical JSON: whitespace
and object member order are immaterial; array order is significant.

## Validity and expiry

The producer sets `issuedAt` when it calculates the snapshot, and `expiresAt`
to the exclusive end of its validity. Both are UTC RFC 3339 timestamps with
whole seconds, no leap-second notation and a `Z` suffix. Require
`issuedAt < expiresAt`, `expiresAt - issuedAt <= 3600 seconds`, and `issuedAt`
no later than the receiving core's clock. Synchronize both clocks; the
contract has no time allowance that could extend rights. If a granted right
has a known end, the producer sets `expiresAt`
no later than the earliest such end and refreshes any continuing rights in a
new revision. A scheduled cutoff is conveyed as `expiresAt`; the core does
not infer it from payment data.

Without a committed, fresh snapshot, ordinary access is closed. The interval
ends at `expiresAt`, including during a delivery outage. A recognized, valid
higher revision that arrives after its expiry is still recorded to supersede
the previous revision, but grants nothing. Expiry is checked locally and never
rolls back to an earlier snapshot. Delivery, retry, restart, and a stale
acknowledgement do not move `expiresAt`.

The ordinary target is application within one minute. The producer refreshes
continuing rights at least every five minutes, retains pending deliveries and
alerts the operator if confirmation is missing after five minutes. After a
failure send the latest intended revision; if its contents need changing,
including the timestamps, issue a higher revision. The cabinet distinguishes
commercial state, computed revision, confirmed revision, partial application
and expiry. An acknowledgement by itself does not imply rights are still fresh.

## Scopes and compatibility

Both `ownedCollections` and `personalCapabilities` are required. Each has a
`status`, a list of optional `features`, and an object of `requiredRestrictions`
keyed by restriction name. `ownedCollections` also carries `collectionSlots`
and `limits` (`items`, `attachmentBytes` and the optional `guests`). `enabled`
and `disabled` are the v1 statuses; `disabled` grants nothing in that scope.
Limits and slots are non-negative integers; zero grants no growth of that
counter. Send empty feature lists and use zero limits and slots when
intentionally closing the owned scope. A full deny snapshot explicitly disables
both scopes.

`guests` is optional because it was added to v1 after the first snapshots were
recorded. When absent, the snapshot does not limit the owner's guest
membership; that is how every earlier snapshot is interpreted. When present it
is a non-negative integer within the safe range, and zero permits no new
guest. Do not drop the field to mean zero. A v1 receiver that predates `guests`
treats it as an unknown limit name and closes the owned scope, so upgrade every
receiver before the producer starts sending it. Sending the field to an older
receiver is a deployment error, not a signal to apply a zero limit.

- Unknown feature names grant nothing. Optional data belongs in `metadata` and
  may be supplied on the snapshot or either scope. Receivers may ignore it; it
  cannot affect access.
- An unknown mandatory restriction, limit name or status gives that scope the
  `unsupported` result and closes it. This takes precedence over `disabled`;
  the acknowledgement is `partiallyApplied` in either case. The recognized
  scope beside it is applied. In v1 there are no recognized keys in
  `requiredRestrictions`; an empty object declares there are no extra mandatory
  restrictions. Never encode a restriction in `features` or `metadata`.
- `mcp` is a personal feature for use of that channel where the deployment
  provides it. The v1 owned scope defines no add-on features: its `enabled`
  status grants ordinary collection use, subject to the checks below. A feature
  cannot enable a server-disabled operation.
- An unsupported or unparseable version, structurally invalid document or
  invalid validity interval is rejected in full, without replacing either scope
  or advancing the revision. Only the extension points above are open to v1
  additions; fields that change the required structure need a new version.

## Acknowledgement and retry

After checking HTTPS and the credential, parse the JSON object and validate
`instanceId` before checking that the credential covers that instance. Read
`version` as a positive JSON integer within the safe integer range. If it is
missing or invalid, return `invalidSnapshot`; if it
is well-formed but unsupported, return `unsupportedVersion` before attempting
version-specific schema validation. Only a supported version is validated
against its schema and validity rules, then compared against the recorded
revision.

Compare the revision and update the pair atomically. Store the revision, expiry,
canonical content (or its digest), and
the outcome of each scope together. Readers must not combine scopes from
different revisions. Send a `200 OK` acknowledgement only after the record is
durable and the recorded rights are in effect, or serving paths that cannot
observe the change have been closed. A failed or uncertain write must not be
acknowledged as successful.

| Request | Response | Effect |
| --- | --- | --- |
| First or higher revision | `200`, `delivery: "recorded"` | Replace the full snapshot. |
| Same revision and content | `200`, `delivery: "replay"` | Return the recorded result, without rewriting or re-evaluating that revision. |
| Lower revision | `200`, `delivery: "stale"` | Return the currently recorded revision and result; this does not confirm the submitted revision. |
| Same revision, different content | `409`, `revisionConflict` | Leave the record unchanged. |
| Unsupported version | `422`, `unsupportedVersion` | Leave the record unchanged, regardless of revision. |
| Malformed JSON, missing/invalid required field or invalid interval | `400`, `invalidSnapshot` | Leave the record unchanged. |
| Missing or invalid service credential | `401`, `invalidCredential` | Do not disclose or change the record. |
| Non-HTTPS delivery or instance outside the credential's scope | `403`, `forbidden` | Do not disclose or change the record. |
| Temporary failure, including unconfirmed commit | `503`, `unavailable` | Outcome may be uncertain; retry the latest intended snapshot. |

Responses use `Content-Type: application/json`; error bodies contain only
`code`. A success echoes the pair and carries the `version`, `revision` and
`expiresAt` of the **recorded** snapshot. Its
`version` is therefore not necessarily the request's version: a receiver
that also supports a future snapshot version can report it in a stale
response. A v1-only receiver always reports `1`.

The `application` is `applied` or `partiallyApplied`; the latter means at least one
scope was closed because it was unsupported (including when both were closed).
The `scopes` object has entries for `ownedCollections` and `personalCapabilities`,
each `enabled`, `disabled` or `unsupported`. They report the
recorded interpretation, which is still subject to expiry and local enforcement.
An intentional disablement is understood and does not itself cause partial
application. Ignoring an unknown optional feature does not cause partial
application either. To confirm a computed change, match the pair, version and
revision on a `recorded` or `replay` response and retain the application result;
do not treat a stale or partial response as evidence that the requested rights
were fully granted.

If the response is lost after commit, retrying returns the recorded result.
Reconcile the snapshot and revision with the producer before reopening ordinary
access after restoring an older database; an old revision must not restore
withdrawn rights.

## Authorization and usage

For ordinary access to a collection, intersect its owner's fresh enabled scope
with the actor's valid identity, current membership, role, collection isolation
and lifecycle state. A guest needs no subscription of their own. Using a
personal feature requires the actor's fresh enabled personal scope with that
feature listed. If the feature acts on a collection, it still requires the
ordinary collection and role checks. Blocking the owner's personal identity
does not itself close their collections or invalidate other members' sessions.

`collectionSlots` is `N`, the owner's allowance for collection places. A
signed-in owner explicitly creates their own collection, and ThingAtlas
checks the owner's fresh enabled scope and reserves a place atomically.
Operator preparation for an identified owner uses the same check and reserves
one place before separate owner confirmation. Confirmation does not count the
place again. Paused, closing and over-limit collections still occupy their
places. Only deletion or cancellation of an unfinished preparation frees a
place; merely expiring its invitation does not. Reducing `N` keeps existing
collections on the new terms and blocks creation and preparation until the
number occupied is below `N`.

Each commercial limit applies to the combined usage of **all** the owner's
retained collections, including closing collections and those above `N`:

- `items`: each saved non-location item record counts once, including archived
  records, regardless of the quantity in the item.
- `attachmentBytes`: count original attachment bytes once per distinct blob
  in a collection. The same blob in two collections counts twice. Derived
  previews are excluded from the commercial counter.
- `guests`: count each distinct person who is a member of any of the owner's
  collections once, even when they belong to several of them. The owner's own
  ownership membership, unaccepted invitations and collections being prepared
  do not count. A pending invitation never consumes a place, and a refused
  acceptance does not consume the invitation or a place.

Apply the current limits to all writes, including by invited members. Check
and reserve growth atomically across the owner's collections. If a downgrade
puts an owner at or above a limit, block increases that would exceed that
limit; unchanged or reduced usage is allowed when otherwise authorized.
Downgrades do not delete data or select collections to turn off. This is
independent of technical ceilings: the default hosted ceiling is 2 GiB of
attachments per collection including previews, upload requests remain bounded
(about 10 MB), and exports keep their [queue limits](adr/0004-database-backed-export-queue.md).
A commercial snapshot cannot raise those ceilings.

A new distinct person may accept an ordinary member invitation of a hosted
collection, or register through a hosted invitation link, only while the
owner's fresh enabled scope permits and fewer guests are counted than the
allowance. At zero, at the limit or above it the attempt is refused, and the
refusal leaves the link usable. A person already counted may join another of
the owner's collections under the ordinary access rules without consuming
another place, and concurrent acceptances into different collections of one
owner cannot exceed the allowance. Lowering or removing the limit keeps
existing memberships and only blocks a new distinct guest. Removing the last
membership of a guest among the owner's collections frees a place. Confirming
a collection preparation adds the owner's ownership membership, which is not
counted. Self-hosted collections never consult this limit.

Check the local decision on requests and file delivery, during open streams
and event delivery, and before a background operation produces a side effect
or publishes a result. An attachment transfer already under way rechecks the
collection at least once per second and stops when ordinary access closes; it
does not finish delivering the remaining bytes. A background export started by
a member also stops before publishing its artifact. For example, revoking a
member affects their access to that collection even while the owner's snapshot
remains fresh.

A missing, expired or disabled scope does not sign the user out or start
collection closure. When the lifecycle permits, a current owner keeps basic
export and can revoke invitations and memberships; new invitations and
acceptance need ordinary access. The owner's basic export and revocation
exceptions do not extend to members. The service represents a pause by disabling the
affected scope, and only an explicit resumption changes that decision; payment
renewal alone does not. The core neither infers a grace period nor lifts an
explicit closure or restores a revoked membership on renewal. See
[the closure decision](adr/0003-separate-collection-closure-from-subscription-activity.md)
and [the attachment ceiling](adr/0005-per-collection-attachment-ceiling.md).

## Schema and examples

The [JSON Schema (Draft 2020-12)](contracts/commercial-snapshot-v1.schema.json)
defines `#/$defs/snapshot` for the request, `#/$defs/acknowledgement` for the
`200` response, and `#/$defs/error` for an error response. Enable validation
of the schema's `format` constraints. A syntax validator does not replace the
clock, revision, identity binding or authorization checks.

The [example exchanges](contracts/commercial-snapshot-v1.examples.json) use
the fictional key from [the identity contract](hosted-identity-v1.md#hosted-identity-key).
Their `receivedAt` is the
simulated core clock; only `request` and `response.body` are HTTP bodies. Send
them in order to an empty instance authorized for the example `instanceId`.
The quota values are illustrative inputs, not plan defaults. Revision 42
demonstrates the optional `guests` limit beside an unknown optional personal
feature. Revision 43
demonstrates an unknown mandatory owned-collection limit: the owned scope is
closed even though its status is `enabled`, and the personal scope is still
understood.

A simulator can start each of these checks with revision 43 recorded:

| Input | Expected result |
| --- | --- |
| Resend 43, including after a lost response | `200`, `replay`, same revision, expiry and partial result. |
| Resend 42 | `200`, `stale`, with revision 43 and its expiry and partial result. |
| Change the body of 43 without changing its revision | `409`, `{"code":"revisionConflict"}`. |
| Send revision 44 with `ownedCollections.status: "disabled"` but retain its unknown limit | `200`, `recorded`, `partiallyApplied`: the owned scope remains `unsupported`. |
| Send revision 44 with `version: 2` to a v1-only receiver | `422`, `{"code":"unsupportedVersion"}`; 43 remains recorded. |
| Advance the core clock to revision 43's `expiresAt` without another delivery | No commercial rights in either scope. Retrying 43 does not reopen them. |
