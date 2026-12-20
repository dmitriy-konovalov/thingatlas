-- +goose Up
-- New exports record whether they were admitted through direct REST or the
-- trusted hosted MCP channel. Rows created before this migration stay NULL and
-- keep their previous authorization semantics.
alter table exports add column origin text;

-- +goose Down
alter table exports drop column origin;
