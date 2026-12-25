-- +goose Up
-- Collection state revision orders offline snapshots and command results and
-- is bumped by triggers in the same transaction as every collection-content
-- or collection-metadata change, including REST, MCP, import and commands.
ALTER TABLE groups ADD COLUMN state_revision bigint NOT NULL DEFAULT 0;

-- The instance-wide replay epoch and restore-open flag live in the working
-- database as well as the independent hosted journal / self-host marker.
CREATE TABLE offline_write_states
(
    id                     uuid     NOT NULL PRIMARY KEY,
    created_at             datetime NOT NULL,
    updated_at             datetime NOT NULL,
    singleton              boolean  NOT NULL DEFAULT true,
    instance_epoch         text     NOT NULL,
    replay_open            boolean  NOT NULL DEFAULT true,
    rotated_at             datetime NOT NULL,
    rotation_operation_id  uuid
);

CREATE UNIQUE INDEX offlinewritestate_singleton ON offline_write_states (singleton);

INSERT INTO offline_write_states (
    id, created_at, updated_at, singleton, instance_epoch, replay_open, rotated_at
) VALUES (
    lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-' || substr('89ab', abs(random()) % 4 + 1, 1) || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))),
    CURRENT_TIMESTAMP,
    CURRENT_TIMESTAMP,
    true,
    'epoch_' || upper(hex(randomblob(16))),
    true,
    CURRENT_TIMESTAMP
);

-- +goose StatementBegin
CREATE TRIGGER offline_state_groups_update
AFTER UPDATE OF name, currency, legacy_label_origins ON groups
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER offline_state_entities_insert
AFTER INSERT ON entities
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.group_entities;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entities_update
AFTER UPDATE ON entities
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (OLD.group_entities, NEW.group_entities);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entities_delete
AFTER DELETE ON entities
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = OLD.group_entities;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER offline_state_tags_insert
AFTER INSERT ON tags
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.group_tags;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_tags_update
AFTER UPDATE ON tags
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (OLD.group_tags, NEW.group_tags);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_tags_delete
AFTER DELETE ON tags
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = OLD.group_tags;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_types_insert
AFTER INSERT ON entity_types
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.group_entity_types;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_types_update
AFTER UPDATE ON entity_types
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (OLD.group_entity_types, NEW.group_entity_types);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_types_delete
AFTER DELETE ON entity_types
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = OLD.group_entity_types;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_templates_insert
AFTER INSERT ON entity_templates
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.group_entity_templates;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_templates_update
AFTER UPDATE ON entity_templates
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (OLD.group_entity_templates, NEW.group_entity_templates);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_templates_delete
AFTER DELETE ON entity_templates
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = OLD.group_entity_templates;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_fields_insert
AFTER INSERT ON entity_fields
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id = (SELECT group_entities FROM entities WHERE id = NEW.entity_fields);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_fields_update
AFTER UPDATE ON entity_fields
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (
        SELECT group_entities FROM entities WHERE id = OLD.entity_fields
        UNION
        SELECT group_entities FROM entities WHERE id = NEW.entity_fields
    );
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_fields_delete
AFTER DELETE ON entity_fields
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id = (SELECT group_entities FROM entities WHERE id = OLD.entity_fields);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER offline_state_maintenance_entries_insert
AFTER INSERT ON maintenance_entries
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id = (SELECT group_entities FROM entities WHERE id = NEW.entity_id);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_maintenance_entries_update
AFTER UPDATE ON maintenance_entries
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (
        SELECT group_entities FROM entities WHERE id = OLD.entity_id
        UNION
        SELECT group_entities FROM entities WHERE id = NEW.entity_id
    );
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_maintenance_entries_delete
AFTER DELETE ON maintenance_entries
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id = (SELECT group_entities FROM entities WHERE id = OLD.entity_id);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER offline_state_template_fields_insert
AFTER INSERT ON template_fields
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id = (SELECT group_entity_templates FROM entity_templates WHERE id = NEW.entity_template_fields);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_template_fields_update
AFTER UPDATE ON template_fields
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (
        SELECT group_entity_templates FROM entity_templates WHERE id = OLD.entity_template_fields
        UNION
        SELECT group_entity_templates FROM entity_templates WHERE id = NEW.entity_template_fields
    );
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_template_fields_delete
AFTER DELETE ON template_fields
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id = (SELECT group_entity_templates FROM entity_templates WHERE id = OLD.entity_template_fields);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER offline_state_attachments_insert
AFTER INSERT ON attachments
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (
        SELECT group_entities FROM entities WHERE id = NEW.entity_attachments
        UNION
        SELECT e.group_entities FROM attachments a
            JOIN entities e ON e.id = a.entity_attachments
            WHERE a.attachment_thumbnail = NEW.id
    );
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_attachments_update
AFTER UPDATE ON attachments
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (
        SELECT group_entities FROM entities WHERE id = COALESCE(OLD.entity_attachments, NEW.entity_attachments)
        UNION
        SELECT e.group_entities FROM attachments a
            JOIN entities e ON e.id = a.entity_attachments
            WHERE a.attachment_thumbnail IN (OLD.id, NEW.id)
    );
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_attachments_delete
AFTER DELETE ON attachments
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (
        SELECT group_entities FROM entities WHERE id = OLD.entity_attachments
        UNION
        SELECT e.group_entities FROM attachments a
            JOIN entities e ON e.id = a.entity_attachments
            WHERE a.attachment_thumbnail = OLD.id
    );
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER offline_state_tag_entities_insert
AFTER INSERT ON tag_entities
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id = COALESCE(
        (SELECT group_tags FROM tags WHERE id = NEW.tag_id),
        (SELECT group_entities FROM entities WHERE id = NEW.entity_id)
    );
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_tag_entities_update
AFTER UPDATE ON tag_entities
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id IN (
        SELECT COALESCE(
            (SELECT group_tags FROM tags WHERE id = OLD.tag_id),
            (SELECT group_entities FROM entities WHERE id = OLD.entity_id)
        )
        UNION
        SELECT COALESCE(
            (SELECT group_tags FROM tags WHERE id = NEW.tag_id),
            (SELECT group_entities FROM entities WHERE id = NEW.entity_id)
        )
    );
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_tag_entities_delete
AFTER DELETE ON tag_entities
BEGIN
    UPDATE groups SET state_revision = state_revision + 1
    WHERE id = COALESCE(
        (SELECT group_tags FROM tags WHERE id = OLD.tag_id),
        (SELECT group_entities FROM entities WHERE id = OLD.entity_id)
    );
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER IF EXISTS offline_state_tag_entities_delete;
DROP TRIGGER IF EXISTS offline_state_tag_entities_update;
DROP TRIGGER IF EXISTS offline_state_tag_entities_insert;
DROP TRIGGER IF EXISTS offline_state_attachments_delete;
DROP TRIGGER IF EXISTS offline_state_attachments_update;
DROP TRIGGER IF EXISTS offline_state_attachments_insert;
DROP TRIGGER IF EXISTS offline_state_template_fields_delete;
DROP TRIGGER IF EXISTS offline_state_template_fields_update;
DROP TRIGGER IF EXISTS offline_state_template_fields_insert;
DROP TRIGGER IF EXISTS offline_state_maintenance_entries_delete;
DROP TRIGGER IF EXISTS offline_state_maintenance_entries_update;
DROP TRIGGER IF EXISTS offline_state_maintenance_entries_insert;
DROP TRIGGER IF EXISTS offline_state_entity_fields_delete;
DROP TRIGGER IF EXISTS offline_state_entity_fields_update;
DROP TRIGGER IF EXISTS offline_state_entity_fields_insert;
DROP TRIGGER IF EXISTS offline_state_entity_templates_delete;
DROP TRIGGER IF EXISTS offline_state_entity_templates_update;
DROP TRIGGER IF EXISTS offline_state_entity_templates_insert;
DROP TRIGGER IF EXISTS offline_state_entity_types_delete;
DROP TRIGGER IF EXISTS offline_state_entity_types_update;
DROP TRIGGER IF EXISTS offline_state_entity_types_insert;
DROP TRIGGER IF EXISTS offline_state_tags_delete;
DROP TRIGGER IF EXISTS offline_state_tags_update;
DROP TRIGGER IF EXISTS offline_state_tags_insert;
DROP TRIGGER IF EXISTS offline_state_entities_delete;
DROP TRIGGER IF EXISTS offline_state_entities_update;
DROP TRIGGER IF EXISTS offline_state_entities_insert;
DROP TRIGGER IF EXISTS offline_state_groups_update;
DROP INDEX IF EXISTS offlinewritestate_singleton;
DROP TABLE IF EXISTS offline_write_states;
ALTER TABLE groups DROP COLUMN state_revision;
