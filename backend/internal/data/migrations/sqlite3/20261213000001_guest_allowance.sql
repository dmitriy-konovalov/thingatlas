-- +goose Up
-- The owner-wide limit on distinct guests is optional. NULL keeps every
-- already recorded snapshot unlimited, so existing deliveries are not
-- reinterpreted as a zero allowance. Zero is stored as a real limit.
ALTER TABLE commercial_snapshots ADD COLUMN guests_limit integer;

-- +goose Down
ALTER TABLE commercial_snapshots DROP COLUMN guests_limit;
