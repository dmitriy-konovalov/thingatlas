# Prepare collections before sign-in and journal their lifecycle

Status: Accepted for the hosted SaaS

An authorized operator can reserve a hosted collection place for a known
hosted identity before that person has signed in or even has a local profile.
Preparation accepts the exact `(iss, sub)` pair and a collection name, checks
the identity's current enabled `ownedCollections` scope and a free place in the
same transaction as the insert, and creates the collection without an owner
membership. A prepared collection is therefore counted against the owner's
allowance but is not available for ordinary use. The identity's snapshot row
locks place accounting, so a concurrent self-service creation and preparation
cannot both take the last place. The operator operation UUID is unique, so an
exact retry reuses the reservation instead of creating a second one.

The preparation link is a one-use invitation with the dedicated
`owner-preparation` purpose, addressed to the prepared identity key. It is the
only link that can grant ownership. Opening the link or signing in does not
confirm the preparation: the owner must explicitly confirm it from an
authenticated session whose hosted identity matches the key. Confirmation rechecks the fresh enabled
`ownedCollections` scope but does not require another free place, because it
converts the existing reservation. A reduced place count does not invalidate
the reservation. A paused or expired scope refuses confirmation without
consuming the link, so the same link works after the right is restored.
Revoking, reissuing or letting the link expire does not cancel the
preparation; only the explicit operator cancellation does, and it frees the
place. Pausing the commercial scope and an active closure never free it.

Closure, cancellation, one-time invitation revocation, replacement and use,
and an explicit preparation cancellation are durable in the same independent
PostgreSQL journal as membership revocations.
The journal's version 2 adds a lifecycle stream with its own position sequence;
a collection is served only when both its revocation and lifecycle positions
have been applied. Closure events store the operator-confirmed notification and
the computed deadline, so a restore from an older working copy reapplies the
closure or cancellation with the original 30-calendar-day window and never
shifts it. Invitation events store invitation, recipient, membership
incarnation and role but never the raw link secret. Replaying a use recreates
the membership when its user and collection still exist and always consumes
the link; replaying a revocation or replacement keeps the old link
unacceptable. An exact retry resolves against the committed operation. If a
journal write is confirmed but the local apply fails, or the journal cannot be
read, the affected collection stays closed and the operation or acceptance is
retried before access resumes.

## Implementation

The operator service token authorizes preparation and its cancellation; the
commercial token cannot. The user session can only confirm a preparation that
matches its hosted identity. Prepared and confirmed collections remain
ordinary hosted collections after confirmation, so membership, isolation,
commercial limits, closure and export rules apply unchanged. Self-hosted
collections keep autonomous creation and the existing unaddressed member
invitation flow.

This implements [#41](https://github.com/dmitriy-konovalov/thingatlas/issues/41)
and extends the journal decision in
[ADR 0008](0008-durable-membership-revocations.md) and the closure rules in
[ADR 0003](0003-separate-collection-closure-from-subscription-activity.md).
