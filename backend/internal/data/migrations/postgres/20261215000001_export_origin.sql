-- +goose Up
-- New exports record whether they were admitted through direct REST or the
-- trusted hosted MCP channel. Rows created before this migration stay NULL and
-- keep their previous authorization semantics.
ALTER TABLE exports ADD COLUMN origin text;

-- +goose Down
ALTER TABLE exports DROP COLUMN origin;
