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
The rest of the instance restore procedure is tracked in [#17](https://github.com/dmitriy-konovalov/thingatlas/issues/17).
