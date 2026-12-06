# ThingAtlas

ThingAtlas helps people keep track of their belongings and share an inventory with others.

## Collections

**Collection**:
A shared inventory of belongings, with its own members and owner.
_Avoid_: Account

**User**:
A person with a ThingAtlas login who can belong to multiple collections.

**Collection membership**:
A user's relationship to one collection. A membership identifies the user as the owner or as a regular member of that collection.

**Membership incarnation**:
One occurrence of a collection membership. Removing a member and inviting them again creates a new incarnation, so a retried removal can never delete the later membership.

**Collection owner**:
The member responsible for a collection who can invite people and revoke their membership.

**Collection isolation**:
The rule that membership and access apply to one collection at a time. Permission in one collection does not give a user access to another collection's data or operations.

## Hosted pilot

**Collection subscription**:
A paid arrangement for ordinary use of one hosted collection by its members. A subscription does not grant membership.

**Payer**:
The person responsible for payment for a collection subscription. In the pilot, the payer is the collection owner.

**Subscription activity**:
Whether a hosted collection's subscription is currently active or inactive. A paused or ended subscription is inactive; inactivity does not end membership or close the collection.

**Confirmed subscription activity**:
The last subscription activity that ThingAtlas has accepted for a hosted collection. A change requested by an operator is pending until ThingAtlas confirms it.

**Collection closure**:
A confirmed process that ends ordinary use of a hosted collection, gives its owner an opportunity to export it, and ends in deletion unless cancelled before the export window expires. Subscription inactivity alone does not start closure.

**Closure notification**:
The operator-recorded time at which the collection owner is told about a closure. The export window starts from this time; a subscription renewal does not move it.

**Closure export window**:
The thirty calendar days after closure notification during which the owner may start and download collection exports. When it ends, both actions stop even for an archive that was already built. An operator may cancel the closure before the window ends.

**Collection export**:
A portable copy of one collection's inventory and attachments. It is distinct from an instance backup, which is used to recover the service and its accounts after a failure.

**Attachment storage ceiling**:
The technical limit on stored attachment bytes for one hosted collection. Reaching it stops new uploads for that collection; it does not affect reads, deletes, exports, or other collections, and it is not a plan or payment quota.

_See also_: [ADR 0005](docs/adr/0005-per-collection-attachment-ceiling.md).

**Membership revocation**:
Removing one membership incarnation from a hosted collection. It is confirmed only after the removal is durably recorded in the revocation journal and applied to the working database.

**Revocation journal**:
The independent PostgreSQL record of hosted membership revocations. It survives a restore of the working database, so startup can re-apply removals that the older working copy is missing.

**Writer generation**:
A strictly increasing number that identifies the one application process allowed to write the revocation journal. Claiming a higher generation fences the previous process.

**Corresponding Source offer**:
The free, public link from a hosted deployment to the source of the exact build it is running, including hosted integration code and build and installation material. Its availability does not depend on collection subscription activity.
