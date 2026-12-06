# Apply time-limited commercial snapshots by owner

Status: Accepted for hosted SaaS

SaaS replaces one subscription per collection with one current subscription per
customer that covers the customer's own collections. The commercial service
pushes a full, versioned [commercial snapshot](../hosted-commercial-snapshot-v1.md)
for that hosted identity and instance. ThingAtlas durably records and
acknowledges the revision and evaluates it locally, separately for the customer's
owned collections and personal capabilities. Plan names, prices and billing
rules belong to the commercial service.

## Rationale and consequences

Collection membership, roles, isolation and lifecycle remain ThingAtlas
decisions. A guest uses the owner's collection terms through their own
membership; a personal capability cannot increase their collection privileges.
Collection places and aggregate usage limits apply per owner and are checked
atomically. Independent technical ceilings still protect the shared instance.
Expiry, pause and downgrade do not start collection closure or delete data.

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
