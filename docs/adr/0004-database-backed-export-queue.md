# Keep the collection export queue in the database

Status: Accepted for the paid pilot

Collection exports run as background work with observable status. The hosted pilot uses the in-memory pubsub transport, which loses messages when the process restarts, so a queued export cannot rely on the message alone. The `exports` table is the queue: a request inserts a pending row, and the instance's export worker claims the oldest pending row, moves it to running, and records progress and the terminal result on that row. Pubsub remains in use only for imports.

A worker refreshes the running row while it builds. A recovery sweep fails rows that have gone stale, so an interrupted export becomes a visible failed row the owner can retry instead of waiting forever. The same sweep fails queued rows when no worker is running, which covers a deployment that never starts the worker.

A partial unique index enforces at most one pending or running export per collection. The instance starts with one worker and ten waiting jobs, both configurable. Waiting is a protective limit, not a promise that every accepted request runs; a full queue returns a retryable response.

## Rationale and consequences

Keeping the queue in PostgreSQL/SQLite removes dependence on the delivery guarantees of the configured pubsub transport and makes restart behavior part of the same transaction as the job record. The cost is that the worker polls the database and that the queue limits are enforced by application code across instances; the per-collection uniqueness rule is additionally enforced by the database. The pilot runs one application instance, so the waiting limit is effectively instance-wide. A multi-instance deployment may briefly overshoot the shared waiting count by one request per instance, while the per-collection rule still holds.

Recovery assumes that a running row without a recent heartbeat is abandoned. A live worker refreshes its row often enough that another instance's restart does not fail it.

See [the shared-instance decision](0001-shared-hosted-instance-with-collection-isolation.md) and the [pilot specification](https://github.com/dmitriy-konovalov/thingatlas/issues/9#issuecomment-7389377101).
