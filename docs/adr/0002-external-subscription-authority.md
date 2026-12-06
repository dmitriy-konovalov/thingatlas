# Keep subscription administration outside ThingAtlas

Status: Accepted for the paid pilot

For SaaS, [ADR 0007](0007-owner-commercial-snapshots.md) supersedes the
per-collection, non-expiring activity interface. The external commercial
authority and local enforcement boundary remains.

The commercial site, subscription portal, payments, and operator tooling live in separate repositories and deployments from ThingAtlas. The external tooling owns billing and decides whether a collection's subscription is active. ThingAtlas owns users, collections, membership, and enforcement; it does not interpret payment dates, amounts, or reasons for a change.

The boundary is an authenticated, documented HTTPS service interface. The external tooling can prepare a collection idempotently, with the prospective owner confirming a one-time invitation in ThingAtlas, and push subscription activity by collection UUID with a monotonically increasing revision. ThingAtlas acknowledges the update only after persisting it. Exact retries are safe, stale revisions do not change state, and conflicting updates at the same revision are rejected. Service credentials are distinct from user credentials and scoped to those operations on the target instance.

An operator provisions the first and every additional collection separately; ordinary use requires both owner confirmation and confirmed active subscription activity. Setting a collection inactive leaves sign-in and existing memberships in place. It blocks ordinary use and the creation or acceptance of invitations, but the owner can still revoke invitations or membership and export while the data is available. Reactivating a collection that is not closing restores access according to current membership; it does not reinstate revoked memberships or extend invitation expiry.

## Rationale and consequences

Pushing state and keeping it locally removes the external tooling from the request path. The pilot deliberately keeps the last confirmed activity without a time limit instead of expiring it after missed updates. Until activity is first confirmed, ordinary access is closed. A delivery outage can delay deactivation of a previously active collection, so the external tooling keeps changes pending until acknowledged, retries the latest intended state, and alerts the operator after five minutes without acknowledgement. The normal target is to apply a change within one minute.

The interface and its enforcement code are part of ThingAtlas. The hosted release must prominently offer all remote users free access to the Corresponding Source of the exact deployed version, including the integration code and required build and installation materials. Separate deployment alone does not determine the licensing status of external code. The interface is tested with a simulator; live billing is not needed for technical acceptance.

See [the integration decision](https://github.com/dmitriy-konovalov/thingatlas/issues/6#issuecomment-7356293096) and [the AGPLv3 research](https://github.com/dmitriy-konovalov/thingatlas/issues/4#issuecomment-7354744714). The offer and its release check are recorded in [ADR 0004](0004-corresponding-source-offer.md).
