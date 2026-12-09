# Final collection and account deletion

Status: Accepted for the hosted SaaS

A closed collection ends in deletion when its thirty-day export window ends or
when its owner explicitly confirms early deletion. The owner's confirmation
closes ordinary access, owner management and ready export archives
immediately. It is a self-service decision: the background sweep finalizes the
collection within the 24-hour cleanup bound, so no operator request is needed.
A subscription update never starts, cancels or shortens this procedure.

The final ban is written to the independent lifecycle journal before the
caller receives a successful response. The working copy then records
`deletion_confirmed_at`, which closes every ordinary, owner, export, invitation
and attachment path. Cleanup removes the collection's working rows,
attachments, thumbnails, export archives and staging files. A background sweep
finalizes a collection whose window ended or whose owner confirmed early and
retries a transient failure automatically, so the 24-hour bound does not depend
on an operator request. A
retry uses the same operation UUID, so a lost response resolves to the same
operation. The collection's place and its owner-wide item and attachment usage
are released by removing its rows; other collections and their memberships are
untouched. Because the journal keeps the ban after the rows are gone, restoring
an older working copy cannot reopen the collection or its data. Infrastructure
backups are never exposed to users and expire on their separate retention
cycle; a recovery replays the current journal before restoring access, so an
older backup cannot serve a deleted collection.

Account deletion is a separate operator procedure for one hosted identity.
Starting it blocks new owned collections, preparations and preparation
confirmations for that identity, cancels unfinished preparations, and starts a
normal thirty-day closure for owned collections that are not already closing.
An existing export window is never shortened. Once every owned collection is
deleted, the operator removes the external identity in the provider and repeats
the same operation with `identityDeleted`; only then does the core end the
identity's sessions and delete the local profile and memberships. A failure
between the provider and the core is retried with the same operation UUID. The
procedure never transfers ownership or deletes another person's collection.

## Implementation

The owner closes and cancels their own collection through
`POST` and `DELETE /api/v1/groups/closure`. Only the collection owner may call
them. The owner's early confirmation is
`POST /api/v1/groups/deletion-confirmation`; it records the final ban, and the
background sweep finalizes the collection. The operator service API keeps
`PUT /api/service/v1/collections/{id}/deletion` for account deletion and
recovery, and `PUT /api/service/v1/accounts/deletion` for accounts, with an
operation UUID, the `(iss, sub)` key and an optional `identityDeleted` flag.
The collection deletion response reports the durable ban separately from
cleanup with `pending`, `retry_required` or `completed` and a retryable error;
account deletion reports `collections_pending`, `identity_pending` or
`completed`. The owner uses the collection settings page in the web client;
there is no separate admin UI, and the operator has no new UI. Self-hosted
instances keep autonomous collection deletion and never see these routes.

This implements [#16](https://github.com/dmitriy-konovalov/thingatlas/issues/16)
and the owner self-service path in
[#59](https://github.com/dmitriy-konovalov/thingatlas/issues/59), and completes
the lifecycle begun in
[ADR 0003](0003-separate-collection-closure-from-subscription-activity.md).
