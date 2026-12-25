-- +goose Up
-- Collection state revision orders offline snapshots and command results and
-- is bumped by triggers in the same transaction as every collection-content
-- or collection-metadata change, including REST, MCP, import and commands.
ALTER TABLE groups ADD COLUMN state_revision bigint NOT NULL DEFAULT 0;

-- The instance-wide replay epoch and restore-open flag live in the working
-- database as well as the independent hosted journal / self-host marker.
CREATE TABLE offline_write_states
(
    id                    uuid        NOT NULL PRIMARY KEY,
    created_at            timestamptz NOT NULL,
    updated_at            timestamptz NOT NULL,
    singleton             boolean     NOT NULL DEFAULT true,
    instance_epoch        varchar     NOT NULL,
    replay_open           boolean     NOT NULL DEFAULT true,
    rotated_at            timestamptz NOT NULL,
    rotation_operation_id uuid
);

CREATE UNIQUE INDEX offlinewritestate_singleton ON offline_write_states (singleton);

INSERT INTO offline_write_states (
    id, created_at, updated_at, singleton, instance_epoch, replay_open, rotated_at
) VALUES (
    gen_random_uuid(),
    now(),
    now(),
    true,
    'epoch_' || upper(replace(gen_random_uuid()::text, '-', '')),
    true,
    now()
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION offline_bump_group(gid uuid) RETURNS void AS $$
BEGIN
    IF gid IS NOT NULL THEN
        UPDATE groups SET state_revision = state_revision + 1 WHERE id = gid;
    END IF;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION offline_state_direct_fn() RETURNS trigger AS $$
DECLARE
    old_gid uuid;
    new_gid uuid;
    table_name text := TG_ARGV[0];
    gid_column text := TG_ARGV[1];
BEGIN
    IF TG_OP <> 'INSERT' THEN
        EXECUTE format('SELECT %I FROM %I WHERE id = $1', gid_column, table_name) INTO old_gid USING OLD.id;
        PERFORM offline_bump_group(old_gid);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        EXECUTE format('SELECT %I FROM %I WHERE id = $1', gid_column, table_name) INTO new_gid USING NEW.id;
        IF TG_OP = 'INSERT' OR new_gid IS DISTINCT FROM old_gid THEN
            PERFORM offline_bump_group(new_gid);
        END IF;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION offline_state_entity_child_fn() RETURNS trigger AS $$
DECLARE
    old_gid uuid;
    new_gid uuid;
    table_name text := TG_ARGV[0];
    fk_column text := TG_ARGV[1];
BEGIN
    IF TG_OP <> 'INSERT' THEN
        EXECUTE format('SELECT e.group_entities FROM %I t JOIN entities e ON e.id = t.%I WHERE t.id = $1', table_name, fk_column)
            INTO old_gid USING OLD.id;
        PERFORM offline_bump_group(old_gid);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        EXECUTE format('SELECT e.group_entities FROM %I t JOIN entities e ON e.id = t.%I WHERE t.id = $1', table_name, fk_column)
            INTO new_gid USING NEW.id;
        IF TG_OP = 'INSERT' OR new_gid IS DISTINCT FROM old_gid THEN
            PERFORM offline_bump_group(new_gid);
        END IF;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION offline_state_template_child_fn() RETURNS trigger AS $$
DECLARE
    old_gid uuid;
    new_gid uuid;
    table_name text := TG_ARGV[0];
    fk_column text := TG_ARGV[1];
BEGIN
    IF TG_OP <> 'INSERT' THEN
        EXECUTE format('SELECT et.group_entity_templates FROM %I t JOIN entity_templates et ON et.id = t.%I WHERE t.id = $1', table_name, fk_column)
            INTO old_gid USING OLD.id;
        PERFORM offline_bump_group(old_gid);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        EXECUTE format('SELECT et.group_entity_templates FROM %I t JOIN entity_templates et ON et.id = t.%I WHERE t.id = $1', table_name, fk_column)
            INTO new_gid USING NEW.id;
        IF TG_OP = 'INSERT' OR new_gid IS DISTINCT FROM old_gid THEN
            PERFORM offline_bump_group(new_gid);
        END IF;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION offline_state_attachments_fn() RETURNS trigger AS $$
DECLARE
    old_gid uuid;
    new_gid uuid;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        SELECT e.group_entities INTO old_gid
            FROM attachments a JOIN entities e ON e.id = a.entity_attachments
            WHERE a.id = OLD.id;
        IF old_gid IS NULL THEN
            SELECT e.group_entities INTO old_gid
                FROM attachments pa JOIN entities e ON e.id = pa.entity_attachments
                WHERE pa.attachment_thumbnail = OLD.id
                LIMIT 1;
        END IF;
        PERFORM offline_bump_group(old_gid);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        SELECT e.group_entities INTO new_gid
            FROM attachments a JOIN entities e ON e.id = a.entity_attachments
            WHERE a.id = NEW.id;
        IF new_gid IS NULL THEN
            SELECT e.group_entities INTO new_gid
                FROM attachments pa JOIN entities e ON e.id = pa.entity_attachments
                WHERE pa.attachment_thumbnail = NEW.id
                LIMIT 1;
        END IF;
        IF TG_OP = 'INSERT' OR new_gid IS DISTINCT FROM old_gid THEN
            PERFORM offline_bump_group(new_gid);
        END IF;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION offline_state_tag_links_fn() RETURNS trigger AS $$
DECLARE
    old_gid uuid;
    new_gid uuid;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        SELECT COALESCE(
            (SELECT group_tags FROM tags WHERE id = OLD.tag_id),
            (SELECT group_entities FROM entities WHERE id = OLD.entity_id)
        ) INTO old_gid;
        PERFORM offline_bump_group(old_gid);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        SELECT COALESCE(
            (SELECT group_tags FROM tags WHERE id = NEW.tag_id),
            (SELECT group_entities FROM entities WHERE id = NEW.entity_id)
        ) INTO new_gid;
        IF TG_OP = 'INSERT' OR new_gid IS DISTINCT FROM old_gid THEN
            PERFORM offline_bump_group(new_gid);
        END IF;
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION offline_state_groups_fn() RETURNS trigger AS $$
BEGIN
    UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.id;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER offline_state_groups_update AFTER UPDATE OF name, currency, legacy_label_origins ON groups
    FOR EACH ROW EXECUTE FUNCTION offline_state_groups_fn();
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entities AFTER INSERT OR UPDATE OR DELETE ON entities
    FOR EACH ROW EXECUTE FUNCTION offline_state_direct_fn('entities', 'group_entities');
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_tags AFTER INSERT OR UPDATE OR DELETE ON tags
    FOR EACH ROW EXECUTE FUNCTION offline_state_direct_fn('tags', 'group_tags');
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_types AFTER INSERT OR UPDATE OR DELETE ON entity_types
    FOR EACH ROW EXECUTE FUNCTION offline_state_direct_fn('entity_types', 'group_entity_types');
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_templates AFTER INSERT OR UPDATE OR DELETE ON entity_templates
    FOR EACH ROW EXECUTE FUNCTION offline_state_direct_fn('entity_templates', 'group_entity_templates');
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_entity_fields AFTER INSERT OR UPDATE OR DELETE ON entity_fields
    FOR EACH ROW EXECUTE FUNCTION offline_state_entity_child_fn('entity_fields', 'entity_fields');
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_maintenance_entries AFTER INSERT OR UPDATE OR DELETE ON maintenance_entries
    FOR EACH ROW EXECUTE FUNCTION offline_state_entity_child_fn('maintenance_entries', 'entity_id');
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_template_fields AFTER INSERT OR UPDATE OR DELETE ON template_fields
    FOR EACH ROW EXECUTE FUNCTION offline_state_template_child_fn('template_fields', 'entity_template_fields');
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_attachments AFTER INSERT OR UPDATE OR DELETE ON attachments
    FOR EACH ROW EXECUTE FUNCTION offline_state_attachments_fn();
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER offline_state_tag_entities AFTER INSERT OR UPDATE OR DELETE ON tag_entities
    FOR EACH ROW EXECUTE FUNCTION offline_state_tag_links_fn();
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER IF EXISTS offline_state_tag_entities ON tag_entities;
DROP TRIGGER IF EXISTS offline_state_attachments ON attachments;
DROP TRIGGER IF EXISTS offline_state_template_fields ON template_fields;
DROP TRIGGER IF EXISTS offline_state_maintenance_entries ON maintenance_entries;
DROP TRIGGER IF EXISTS offline_state_entity_fields ON entity_fields;
DROP TRIGGER IF EXISTS offline_state_entity_templates ON entity_templates;
DROP TRIGGER IF EXISTS offline_state_entity_types ON entity_types;
DROP TRIGGER IF EXISTS offline_state_tags ON tags;
DROP TRIGGER IF EXISTS offline_state_entities ON entities;
DROP TRIGGER IF EXISTS offline_state_groups_update ON groups;
DROP FUNCTION IF EXISTS offline_state_groups_fn();
DROP FUNCTION IF EXISTS offline_state_tag_links_fn();
DROP FUNCTION IF EXISTS offline_state_attachments_fn();
DROP FUNCTION IF EXISTS offline_state_template_child_fn();
DROP FUNCTION IF EXISTS offline_state_entity_child_fn();
DROP FUNCTION IF EXISTS offline_state_direct_fn();
DROP FUNCTION IF EXISTS offline_bump_group(uuid);
DROP INDEX IF EXISTS offlinewritestate_singleton;
DROP TABLE IF EXISTS offline_write_states;
ALTER TABLE groups DROP COLUMN state_revision;
