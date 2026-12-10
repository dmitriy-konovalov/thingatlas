# Limit distinct guests with an optional commercial snapshot allowance

Status: Accepted for the hosted SaaS

The commercial snapshot's owned-collections scope already carries the owner's
collection places and the aggregate `items` and `attachmentBytes` limits. It
now also carries an optional `limits.guests`: the maximum number of distinct
people who are concurrently guests in the owner's collections. The value is
computed by the commercial service from the subscription; the core enforces it
locally without calling the service, like the other limits.

## Representation

`guests` is optional in v1 rather than required. Snapshots recorded before the
limit existed must keep their meaning, and the only safe reading of their
missing field is "unlimited". A required field would reject every earlier
snapshot; a sentinel number would conflate unlimited with a real allowance.
Zero is therefore a real, finite allowance that admits no new guest, and the
field must be present to mean zero. The recorded column `guests_limit` is
nullable for the same reason.

An unknown limit name still closes the owned scope. A core that predates
`guests` would therefore treat a delivery containing it as unsupported and
close ordinary access. Deployments must upgrade every core before the producer
starts sending the field; until then the producer omits it.

## Enforcement

Accepting an ordinary member invitation of a hosted collection checks the
owner's fresh enabled scope and the current distinct-guest count. The database
check locks the owner row in the same transaction that inserts the membership,
so two acceptances into different collections of one owner cannot both commit
over the allowance. Because the durable invitation use is recorded in the
independent journal, a journaled acceptance also holds an owner-scoped
acceptance lock across the pre-check, the journal write and the local apply;
hosted mode runs one ThingAtlas process. A concurrent acceptance into another
collection therefore waits, and then receives the ordinary
`guestLimitReached` refusal before anything is journaled instead of leaving a
recorded use that cannot apply. A deterministic refusal leaves the link usable
and consumes no place.

A person is counted once across all the owner's retained collections,
including closing ones and those above the place allowance. Ownership
memberships, prepared collections and unaccepted invitations never count.
Issuing a link is free. A person already counted may join another collection
of the same owner under the ordinary access rules. Lowering the limit keeps
existing memberships, and removing the last of a guest's memberships frees a
place. Confirming a collection preparation adds the owner, not a guest.
Self-hosted collections keep autonomous membership and never consult a
commercial snapshot.

## Consequences

The limit is owner-scoped and independent of collection places and data
counters. It does not delete memberships when the subscription shrinks, and it
does not add another resource that the owner has to manage per collection. The
guest count follows actual memberships, including memberships created before a
snapshot lowered the limit, so it cannot be reconstructed from invitations.

A journaled invitation use is a committed acceptance. A repair restores that
membership even if the current allowance no longer has a free place, just as
lowering a limit keeps existing memberships; refusing it would also keep the
whole collection closed until a place freed.
