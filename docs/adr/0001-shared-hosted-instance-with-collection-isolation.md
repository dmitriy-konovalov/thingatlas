# Run the hosted pilot on a shared instance with collection isolation

Status: Accepted for the paid pilot. For the hosted MVP authentication
decision, see [ADR 0006](0006-hosted-identity-profile.md).

ThingAtlas already supports membership and roles per collection. The closed pilot will reuse that model on one application instance with shared PostgreSQL, private shared file storage, and an internal job queue. Hosting is an explicit mode in the same codebase; self-host remains the default and requires no subscription service.

The collection is both the isolation boundary and the unit of subscription. Its owner pays, invited members do not need a personal subscription, and a user may belong to multiple collections. Each collection's membership, role, and subscription activity are evaluated independently. A subscription is neither a user-wide entitlement nor a substitute for membership. The pilot has no separate customer account or payer role in ThingAtlas.

For hosted SaaS, [ADR 0007](0007-owner-commercial-snapshots.md) replaces the
one-subscription-per-collection model while retaining collection isolation.

## Narrow managed-email exception

Hosted mode disables third-party user notifications and arbitrary notifier
URLs. The one exception is a managed morning maintenance email summary that a
collection owner may enable for that collection alone: the recipient is the
current confirmed email read from the identity provider through a separate
read-only server client, the sender is the deployment's configured core `From`
address, and the message contains only the local date, the number of scheduled
works and a token-free link to that collection. The setting is per collection
and off by default, there are no user-supplied recipients or URLs, and there is
no separate plan entitlement. It does not cross collection isolation and does
not change self-hosted notifications. See the hosted deployment contract for
the configuration and attempt/recovery rules.

## Rationale and consequences

A shared deployment avoids operating a separate instance for every customer. Attaching the subscription to a user or a new customer account would add a second grouping model where the pilot already has a suitable boundary. In return, application-level enforcement must cover every enabled path: APIs and data relationships, search, private files, exports, jobs, and live events. An access change must take effect for already connected users without affecting their other collections.

Separate databases, schemas, buckets, and database row-level security are not prerequisites for the pilot if the agreed isolation checks pass. The hosted mode keeps database search, private attachments and thumbnails, live events, collection export, and collection import under the rules of [ADR 0023](0023-collection-import-and-legacy-label-origins.md): the owner may import a collection archive into an empty collection, and any member may import a CSV inventory; hosted MCP and App-key import follow that decision too. It disables external search, user API keys, OIDC, and third-party user notifications on the server. These restrictions do not apply to self-host. The hosted deployment requires HTTPS at its external boundary and working email for invitations and account recovery.

Shared resource contention is handled with uniform protective limits rather than pricing tiers: retain the roughly 10 MB upload request limit, cap attachments at 2 GiB per collection, and allow one unfinished export per collection. Start with one running export and up to ten waiting per instance. The shared queue settings may be tuned against the [pilot specification](https://github.com/dmitriy-konovalov/thingatlas/issues/9#issuecomment-7389377101), which defines the load profile and acceptance checks.
