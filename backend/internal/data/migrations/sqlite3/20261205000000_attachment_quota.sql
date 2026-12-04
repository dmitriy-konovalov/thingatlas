-- +goose Up
-- Attachment rows created before this migration keep size_bytes = 0; their
-- blobs predate usage accounting. New uploads record their size so the
-- collection counter can be kept exact.
ALTER TABLE attachments ADD COLUMN size_bytes integer NOT NULL DEFAULT 0;
ALTER TABLE groups ADD COLUMN attachment_bytes integer NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE groups DROP COLUMN attachment_bytes;
ALTER TABLE attachments DROP COLUMN size_bytes;
