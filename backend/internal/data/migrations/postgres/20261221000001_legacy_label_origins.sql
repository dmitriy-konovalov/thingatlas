-- +goose Up
-- Earlier label QR/AR origins are configured per collection and default to an
-- empty JSON array for every existing collection.
ALTER TABLE groups ADD COLUMN legacy_label_origins jsonb NOT NULL DEFAULT '[]'::jsonb;

-- +goose Down
ALTER TABLE groups DROP COLUMN legacy_label_origins;
