-- +goose Up
-- A restore run marks restored working data. It survives a working-database
-- restore because the operator starts it again on the restored copy; the
-- latest row is the local provenance of that copy.
CREATE TABLE restore_runs
(
    id                uuid        NOT NULL PRIMARY KEY,
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL,
    backup_id         varchar     NOT NULL,
    consistent_point  timestamptz NOT NULL,
    started_at        timestamptz NOT NULL,
    prepared_at       timestamptz,
    reconciled_at     timestamptz,
    attachment_checks json,
    accounting        json,
    blocking_reasons  json,
    queue_failed      bigint      NOT NULL DEFAULT 0
);

CREATE INDEX restorerun_started_at ON restore_runs (started_at);

-- +goose Down
DROP TABLE restore_runs;
