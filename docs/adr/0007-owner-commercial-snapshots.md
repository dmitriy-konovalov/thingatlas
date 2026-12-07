# Apply time-limited commercial snapshots by owner

Status: Accepted for hosted SaaS

SaaS replaces one subscription per collection with one current subscription per
customer that covers the customer's own collections. The commercial service
pushes a full, versioned [commercial snapshot](../hosted-commercial-snapshot-v1.md)
for that hosted identity and instance. ThingAtlas durably records and
acknowledges the revision and evaluates it locally, separately for the customer's
owned collections and personal capabilities. Plan names, prices and billing
rules belong to the commercial service.

## Implementation

`PUT /api/service/v1/commercial-snapshots` accepts a v1 delivery with the
deployment's dedicated commercial credential. The handler checks HTTPS,
credential, instance ID and version before schema validation, then compares the
revision and stores the full record atomically. The acknowledgement reports the
recorded revision and per-scope outcome for a new delivery, an exact replay or a
stale request, and rejects a same-revision difference.

An unsupported mandatory restriction, limit or status closes only that scope and
makes the acknowledgement partial. An unknown optional feature grants nothing
and is not recorded as a grant; recognized feature names are the v1 personal
capabilities this core can actually use.

A signed-in hosted owner creates collections through `POST /api/v1/groups`.
The repository locks the owner row, rechecks a fresh enabled `ownedCollections`
scope and the occupied collection places, then inserts the collection, owner
membership and default entity types in one transaction. Ordinary access checks
the collection owner's fresh scope together with membership, role, isolation and
lifecycle. The legacy `activity` route, stored activity fields and owner
invitation preparation path are removed; self-hosted collection creation keeps
its previous autonomous behavior.

## Rationale and consequences

Collection membership, roles, isolation and lifecycle remain ThingAtlas
decisions. A guest uses the owner's collection terms through their own
membership; a personal capability cannot increase their collection privileges.
Collection places and aggregate usage limits apply per owner and are checked
atomically. Independent technical ceilings still protect the shared instance.
Expiry, pause and downgrade do not start collection closure or delete data.

The same decision is rechecked after a protected operation starts, not only when
its request is admitted. An attachment transfer rechecks the actor's membership
and the collection at least once per second while it streams and stops on loss
of ordinary access. An open event stream rechecks on every delivered frame and
closes itself. A queued export that a member started rechecks the session and
ordinary access before it publishes its artifact. The owner's basic export is
the exception: while the lifecycle permits it, it needs the owner's session and
the open export window but not ordinary access. Ending commercial rights never
signs the user out.

Local enforcement keeps the commercial service out of ordinary requests. A
bounded lease (at most 60 minutes and no later than a known cutoff) replaces the
pilot's indefinite last-known activity: if delivery stops, ordinary commercial
rights expire. Explicit grants for independent scopes allow compatible partial
application without granting rights under unknown mandatory restrictions.

This supersedes the commercial parts of [ADR 0001](0001-shared-hosted-instance-with-collection-isolation.md)
and [ADR 0002](0002-external-subscription-authority.md) for hosted SaaS. The old
`activity` route, token and stored records are legacy pilot mechanisms and have
no authority in hosted SaaS, including after a deployment rollback. There is no
migration of pilot commercial rights. Self-host remains autonomous. The
[separate lifecycle decision](0003-separate-collection-closure-from-subscription-activity.md)
and the public Corresponding Source offer continue to apply independently of
commercial rights.
