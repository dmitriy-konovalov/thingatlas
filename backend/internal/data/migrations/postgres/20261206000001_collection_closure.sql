-- +goose Up
ALTER TABLE groups
    ADD COLUMN closure_requested_at timestamptz,
    ADD COLUMN closure_notified_at timestamptz,
    ADD COLUMN closure_deadline_at timestamptz,
    ADD COLUMN closure_cancelled_at timestamptz,
    ADD COLUMN closure_revision bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE groups
    DROP COLUMN closure_revision,
    DROP COLUMN closure_cancelled_at,
    DROP COLUMN closure_deadline_at,
    DROP COLUMN closure_notified_at,
    DROP COLUMN closure_requested_at;
