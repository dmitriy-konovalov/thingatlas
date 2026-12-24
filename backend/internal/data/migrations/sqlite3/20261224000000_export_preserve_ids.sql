-- +goose Up
-- Import jobs remember the opt-in preserveIds request flag. Existing rows and
-- server exports default to false, keeping the normal ID regeneration path.
alter table exports add column preserve_ids boolean not null default false;

-- +goose Down
alter table exports drop column preserve_ids;
