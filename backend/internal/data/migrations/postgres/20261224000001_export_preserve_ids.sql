-- +goose Up
-- Import jobs remember the opt-in preserveIds request flag. Existing rows and
-- server exports default to false, keeping the normal ID regeneration path.
ALTER TABLE exports ADD COLUMN preserve_ids boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE exports DROP COLUMN preserve_ids;
