# Record hosted membership revocations outside the working database

Status: Accepted for the paid pilot

Hosted membership revocation first commits an operation to an independent
PostgreSQL journal. The client's operation UUID identifies the collection,
actor and member. The journal records the position and writer generation, and
the operation identifies the particular membership being removed. An exact
retry resolves against the original operation, so neither retry nor startup
replay can remove a membership subsequently granted by another invitation.

One application process owns a writer generation. Claiming a higher generation
fences the previous process. Startup replays the journal before serving. A
collection's current journal position must match the position applied to the
working database before the application can issue its data. The application
holds that check through HTTP responses and actual WebSocket event writes, so
an in-flight response can delay the journal commit. A failure to confirm an
append or apply closes the affected collection while other independently
verified collections remain available. A committed operation whose local apply
failed is retried on the collection's next access. Exact replay resolves against
the original membership, and if a newer membership was granted in the meantime
the retry is refused rather than reported as a successful removal. A
journal-wide failure closes all collection access.

This implements membership revocation for [#40](https://github.com/dmitriy-konovalov/thingatlas/issues/40)
and supports the recovery policy in [ADR 0003](0003-separate-collection-closure-from-subscription-activity.md).
The rest of the instance restore procedure is tracked in [#17](https://github.com/dmitriy-konovalov/thingatlas/issues/17)
and implemented by [the instance restore recovery gate](0013-instance-restore-recovery-gate.md).

## Separate database and host

The journal must use its own PostgreSQL database on an independent failure
domain, not a second database on the working server. A database on the same
host shares storage, backups and the PostgreSQL process with the working
database, so the same failure can destroy both. Startup therefore refuses a
journal URL whose host and port match the working database. DNS aliases and
separate clusters on one host remain an operator responsibility, as described
in [`docs/hosted-pilot.md`](../hosted-pilot.md).

## Collection lifecycle stream

Schema version 2 adds `collection_lifecycle` for confirmed closure and
cancellation, one-time invitation revocation or replacement, and invitation
use. It has its own position sequence, so a collection is verified only when
both its revocation position and its lifecycle position have been applied.
The lifecycle stream never stores a raw invitation secret. See
[the preparation and lifecycle decision](0011-preparation-and-lifecycle-journal.md).

## Journal schema ownership

The journal lives outside the working Goose migration set, so it owns its
schema. `membership_revocation_schema.version` is the compatibility contract:
`revocations.Claim` creates the current layout for a new journal and refuses a
version it does not understand. A layout change must add an explicit,
idempotent upgrade step before the version check and bump
`journalSchemaVersion`; an older binary then refuses the newer layout instead
of reading it incorrectly. The journal tables are append-only apart from the
single writer-generation row.

## Client retry scope

The issue requires an uncertain result to be resolved by the same operation
ID. The endpoint accepts an `Idempotency-Key` UUID because the client, not the
server, owns the retry. The web client keeps that key across uncertain failures
and reloads and clears it on a definitive answer. A retry over a later
membership returns `409`: reporting success would claim that the new grant was
removed when it was not.
