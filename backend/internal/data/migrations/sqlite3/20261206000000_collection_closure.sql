-- +goose Up
ALTER TABLE groups ADD COLUMN closure_requested_at datetime;
ALTER TABLE groups ADD COLUMN closure_notified_at datetime;
ALTER TABLE groups ADD COLUMN closure_deadline_at datetime;
ALTER TABLE groups ADD COLUMN closure_cancelled_at datetime;
ALTER TABLE groups ADD COLUMN closure_revision integer NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE groups DROP COLUMN closure_revision;
ALTER TABLE groups DROP COLUMN closure_cancelled_at;
ALTER TABLE groups DROP COLUMN closure_deadline_at;
ALTER TABLE groups DROP COLUMN closure_notified_at;
ALTER TABLE groups DROP COLUMN closure_requested_at;
