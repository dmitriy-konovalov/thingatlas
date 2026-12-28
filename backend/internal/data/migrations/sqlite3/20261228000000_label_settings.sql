-- +goose Up
-- Per-collection single-label composition switches. Existing collections
-- keep the previous label: no description, no tags and the location line.
ALTER TABLE groups ADD COLUMN label_show_description boolean NOT NULL DEFAULT false;
ALTER TABLE groups ADD COLUMN label_show_tags boolean NOT NULL DEFAULT false;
ALTER TABLE groups ADD COLUMN label_show_location boolean NOT NULL DEFAULT true;

-- Recreate the collection metadata trigger so changing only label settings
-- advances state_revision and refreshes offline copies.
-- +goose StatementBegin
DROP TRIGGER IF EXISTS offline_state_groups_update;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_groups_update
AFTER UPDATE OF name, currency, legacy_label_origins, label_show_description, label_show_tags, label_show_location ON groups
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.id;
END;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TRIGGER IF EXISTS offline_state_groups_update;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_groups_update
AFTER UPDATE OF name, currency, legacy_label_origins ON groups
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.id;
END;
-- +goose StatementEnd
ALTER TABLE groups DROP COLUMN label_show_location;
ALTER TABLE groups DROP COLUMN label_show_tags;
ALTER TABLE groups DROP COLUMN label_show_description;
