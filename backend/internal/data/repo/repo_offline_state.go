package repo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/offlinewritestate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

// OfflineWriteStateOut is the working-database write generation state. The
// epoch is opaque to clients; they only compare it for equality.
type OfflineWriteStateOut struct {
	InstanceEpoch       string
	ReplayOpen          bool
	RotatedAt           time.Time
	RotationOperationID *uuid.UUID
}

// OfflineStateRepository owns the instance-wide offline write epoch. Collection
// state revisions live on groups and are bumped by database triggers so every
// write channel (REST, MCP, import and the offline command path) shares one
// atomic counter.
type OfflineStateRepository struct {
	db *ent.Client
}

func NewOfflineStateRepository(db *ent.Client) *OfflineStateRepository {
	return &OfflineStateRepository{db: db}
}

func (r *OfflineStateRepository) Current(ctx context.Context) (*OfflineWriteStateOut, error) {
	row, err := r.db.OfflineWriteState.Query().
		Where(offlinewritestate.SingletonEQ(true)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return mapOfflineWriteState(row), nil
}

func mapOfflineWriteState(row *ent.OfflineWriteState) *OfflineWriteStateOut {
	return &OfflineWriteStateOut{
		InstanceEpoch:       row.InstanceEpoch,
		ReplayOpen:          row.ReplayOpen,
		RotatedAt:           row.RotatedAt,
		RotationOperationID: row.RotationOperationID,
	}
}

func ensureOfflineWriteState(ctx context.Context, client *ent.Client) (*OfflineWriteStateOut, error) {
	existing, err := client.OfflineWriteState.Query().
		Where(offlinewritestate.SingletonEQ(true)).
		Only(ctx)
	if err == nil {
		return mapOfflineWriteState(existing), nil
	}
	if !ent.IsNotFound(err) {
		return nil, err
	}
	created, err := client.OfflineWriteState.Create().
		SetSingleton(true).
		SetInstanceEpoch(revocations.NewEpoch()).
		SetReplayOpen(true).
		SetRotatedAt(time.Now().UTC()).
		Save(ctx)
	if err != nil {
		// Another startup may have inserted the singleton concurrently.
		existing, lookupErr := client.OfflineWriteState.Query().
			Where(offlinewritestate.SingletonEQ(true)).
			Only(ctx)
		if lookupErr == nil {
			return mapOfflineWriteState(existing), nil
		}
		return nil, err
	}
	return mapOfflineWriteState(created), nil
}

// SyncEpoch mirrors an externally authoritative epoch (the hosted journal)
// without changing whether writes were already open.
func (r *OfflineStateRepository) SyncEpoch(ctx context.Context, epoch string) error {
	return r.syncEpoch(ctx, epoch, nil)
}

// SyncEpochWithOperationID mirrors a hosted operator rotation and records the
// idempotency operation ID that produced it.
func (r *OfflineStateRepository) SyncEpochWithOperationID(ctx context.Context, epoch string, operationID uuid.UUID) error {
	return r.syncEpoch(ctx, epoch, &operationID)
}

func (r *OfflineStateRepository) syncEpoch(ctx context.Context, epoch string, operationID *uuid.UUID) error {
	if strings.TrimSpace(epoch) == "" {
		return errors.New("offline instance epoch must not be empty")
	}
	row, err := r.db.OfflineWriteState.Query().
		Where(offlinewritestate.SingletonEQ(true)).
		Only(ctx)
	if ent.IsNotFound(err) {
		create := r.db.OfflineWriteState.Create().
			SetSingleton(true).
			SetInstanceEpoch(epoch).
			SetReplayOpen(true).
			SetRotatedAt(time.Now().UTC())
		if operationID != nil {
			create.SetRotationOperationID(*operationID)
		}
		_, createErr := create.Save(ctx)
		return createErr
	}
	if err != nil {
		return err
	}
	if row.InstanceEpoch == epoch && operationID == nil {
		return nil
	}
	update := row.Update().
		SetInstanceEpoch(epoch).
		SetRotatedAt(time.Now().UTC())
	if operationID != nil {
		update.SetRotationOperationID(*operationID)
	} else {
		update.ClearRotationOperationID()
	}
	_, err = update.Save(ctx)
	return err
}

// RotateEpoch records a fresh self-host epoch and opens replay. The operator
// CLI writes the matching marker after this transaction commits.
func (r *OfflineStateRepository) RotateEpoch(ctx context.Context) (*OfflineWriteStateOut, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	epoch, rotatedAt, err := rotateOfflineWriteStateTx(ctx, tx.Client(), "", true)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &OfflineWriteStateOut{
		InstanceEpoch: epoch,
		ReplayOpen:    true,
		RotatedAt:     rotatedAt,
	}, nil
}

func rotateOfflineWriteStateTx(ctx context.Context, client *ent.Client, epoch string, replayOpen bool) (string, time.Time, error) {
	if strings.TrimSpace(epoch) == "" {
		epoch = revocations.NewEpoch()
	}
	rotatedAt := time.Now().UTC()
	row, err := client.OfflineWriteState.Query().
		Where(offlinewritestate.SingletonEQ(true)).
		Only(ctx)
	if ent.IsNotFound(err) {
		if _, createErr := client.OfflineWriteState.Create().
			SetSingleton(true).
			SetInstanceEpoch(epoch).
			SetReplayOpen(replayOpen).
			SetRotatedAt(rotatedAt).
			Save(ctx); createErr != nil {
			return "", time.Time{}, createErr
		}
		return epoch, rotatedAt, nil
	}
	if err != nil {
		return "", time.Time{}, err
	}
	if _, err := row.Update().
		SetInstanceEpoch(epoch).
		SetReplayOpen(replayOpen).
		SetRotatedAt(rotatedAt).
		ClearRotationOperationID().
		Save(ctx); err != nil {
		return "", time.Time{}, err
	}
	return epoch, rotatedAt, nil
}

// InstallOfflineStateSchema creates the idempotent triggers that keep
// groups.state_revision transactional for every collection-data change. The
// migrations install the same objects for deployed databases; this also keeps
// test databases created with Ent's Schema.Create consistent.
func installOfflineStateSchema(db *ent.Client) {
	ctx := context.Background()
	var statements []string
	switch db.Dialect() {
	case "sqlite3":
		statements = sqliteOfflineStateStatements
	case "postgres":
		statements = postgresOfflineStateStatements
	default:
		return
	}
	tx, err := db.Tx(ctx)
	if err != nil {
		log.Error().Str("event", oplog.EventDatabaseMigration).
			Str("error_type", oplog.ErrorType(err)).
			Str("code", "offline_state_schema").
			Msg("failed to start offline state schema transaction")
		return
	}
	defer func() { _ = tx.Rollback() }()
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			log.Error().Str("event", oplog.EventDatabaseMigration).
				Str("error_type", oplog.ErrorType(err)).
				Str("code", "offline_state_schema").
				Msg("failed to install offline state database objects")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		log.Error().Str("event", oplog.EventDatabaseMigration).
			Str("error_type", oplog.ErrorType(err)).
			Str("code", "offline_state_schema").
			Msg("failed to commit offline state schema transaction")
	}
}

var sqliteOfflineStateStatements = []string{
	`CREATE TABLE IF NOT EXISTS offline_file_tasks
	 (
	   id uuid NOT NULL PRIMARY KEY,
	   created_at datetime NOT NULL,
	   updated_at datetime NOT NULL,
	   group_id uuid NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
	   principal_id uuid NOT NULL,
	   command_id uuid NOT NULL,
	   kind text NOT NULL CHECK (kind IN ('verify_duplicate', 'cleanup_duplicate', 'cleanup_delete')),
	   paths json
	 )`,
	`CREATE UNIQUE INDEX IF NOT EXISTS offlinefiletask_group_id_principal_id_command_id_kind
	 ON offline_file_tasks (group_id, principal_id, command_id, kind)`,
	`CREATE INDEX IF NOT EXISTS offlinefiletask_group_id ON offline_file_tasks (group_id)`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_groups_update
	 AFTER UPDATE OF name, currency, legacy_label_origins ON groups
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.id;
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entities_insert
	 AFTER INSERT ON entities
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.group_entities;
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entities_update
	 AFTER UPDATE ON entities
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id IN (OLD.group_entities, NEW.group_entities);
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entities_delete
	 AFTER DELETE ON entities
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1 WHERE id = OLD.group_entities;
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_tags_insert
	 AFTER INSERT ON tags
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.group_tags;
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_tags_update
	 AFTER UPDATE ON tags
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id IN (OLD.group_tags, NEW.group_tags);
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_tags_delete
	 AFTER DELETE ON tags
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1 WHERE id = OLD.group_tags;
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entity_types_insert
	 AFTER INSERT ON entity_types
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.group_entity_types;
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entity_types_update
	 AFTER UPDATE ON entity_types
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id IN (OLD.group_entity_types, NEW.group_entity_types);
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entity_types_delete
	 AFTER DELETE ON entity_types
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1 WHERE id = OLD.group_entity_types;
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entity_templates_insert
	 AFTER INSERT ON entity_templates
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.group_entity_templates;
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entity_templates_update
	 AFTER UPDATE ON entity_templates
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id IN (OLD.group_entity_templates, NEW.group_entity_templates);
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entity_templates_delete
	 AFTER DELETE ON entity_templates
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1 WHERE id = OLD.group_entity_templates;
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entity_fields_insert
	 AFTER INSERT ON entity_fields
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id = (SELECT group_entities FROM entities WHERE id = NEW.entity_fields);
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entity_fields_update
	 AFTER UPDATE ON entity_fields
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id IN (
	     SELECT group_entities FROM entities WHERE id = OLD.entity_fields
	     UNION
	     SELECT group_entities FROM entities WHERE id = NEW.entity_fields
	   );
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_entity_fields_delete
	 AFTER DELETE ON entity_fields
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id = (SELECT group_entities FROM entities WHERE id = OLD.entity_fields);
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_maintenance_entries_insert
	 AFTER INSERT ON maintenance_entries
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id = (SELECT group_entities FROM entities WHERE id = NEW.entity_id);
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_maintenance_entries_update
	 AFTER UPDATE ON maintenance_entries
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id IN (
	     SELECT group_entities FROM entities WHERE id = OLD.entity_id
	     UNION
	     SELECT group_entities FROM entities WHERE id = NEW.entity_id
	   );
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_maintenance_entries_delete
	 AFTER DELETE ON maintenance_entries
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id = (SELECT group_entities FROM entities WHERE id = OLD.entity_id);
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_template_fields_insert
	 AFTER INSERT ON template_fields
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id = (SELECT group_entity_templates FROM entity_templates WHERE id = NEW.entity_template_fields);
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_template_fields_update
	 AFTER UPDATE ON template_fields
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id IN (
	     SELECT group_entity_templates FROM entity_templates WHERE id = OLD.entity_template_fields
	     UNION
	     SELECT group_entity_templates FROM entity_templates WHERE id = NEW.entity_template_fields
	   );
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_template_fields_delete
	 AFTER DELETE ON template_fields
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id = (SELECT group_entity_templates FROM entity_templates WHERE id = OLD.entity_template_fields);
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_attachments_insert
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
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_attachments_update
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
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_attachments_delete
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
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_tag_entities_insert
	 AFTER INSERT ON tag_entities
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id = COALESCE(
	     (SELECT group_tags FROM tags WHERE id = NEW.tag_id),
	     (SELECT group_entities FROM entities WHERE id = NEW.entity_id)
	   );
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_tag_entities_update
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
	 END`,
	`CREATE TRIGGER IF NOT EXISTS offline_state_tag_entities_delete
	 AFTER DELETE ON tag_entities
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1
	   WHERE id = COALESCE(
	     (SELECT group_tags FROM tags WHERE id = OLD.tag_id),
	     (SELECT group_entities FROM entities WHERE id = OLD.entity_id)
	   );
	 END`,
}

var postgresOfflineStateStatements = []string{
	`CREATE TABLE IF NOT EXISTS offline_file_tasks
	 (
	   id uuid NOT NULL PRIMARY KEY,
	   created_at timestamptz NOT NULL,
	   updated_at timestamptz NOT NULL,
	   group_id uuid NOT NULL CONSTRAINT offline_file_tasks_groups_offline_file_tasks
	     REFERENCES groups ON DELETE CASCADE,
	   principal_id uuid NOT NULL,
	   command_id uuid NOT NULL,
	   kind varchar NOT NULL CONSTRAINT offlinefiletask_kind_check
	     CHECK (kind IN ('verify_duplicate', 'cleanup_duplicate', 'cleanup_delete')),
	   paths json
	 )`,
	`CREATE UNIQUE INDEX IF NOT EXISTS offlinefiletask_group_id_principal_id_command_id_kind
	 ON offline_file_tasks (group_id, principal_id, command_id, kind)`,
	`CREATE INDEX IF NOT EXISTS offlinefiletask_group_id ON offline_file_tasks (group_id)`,
	`CREATE OR REPLACE FUNCTION offline_bump_group(gid uuid) RETURNS void AS $$
	 BEGIN
	   IF gid IS NOT NULL THEN
	     UPDATE groups SET state_revision = state_revision + 1 WHERE id = gid;
	   END IF;
	 END;
	 $$ LANGUAGE plpgsql`,
	`CREATE OR REPLACE FUNCTION offline_state_direct_fn() RETURNS trigger AS $$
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
	 $$ LANGUAGE plpgsql`,
	`CREATE OR REPLACE FUNCTION offline_state_entity_child_fn() RETURNS trigger AS $$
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
	 $$ LANGUAGE plpgsql`,
	`CREATE OR REPLACE FUNCTION offline_state_template_child_fn() RETURNS trigger AS $$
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
	 $$ LANGUAGE plpgsql`,
	`CREATE OR REPLACE FUNCTION offline_state_attachments_fn() RETURNS trigger AS $$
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
	 $$ LANGUAGE plpgsql`,
	`CREATE OR REPLACE FUNCTION offline_state_tag_links_fn() RETURNS trigger AS $$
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
	 $$ LANGUAGE plpgsql`,
	`CREATE OR REPLACE FUNCTION offline_state_groups_fn() RETURNS trigger AS $$
	 BEGIN
	   UPDATE groups SET state_revision = state_revision + 1 WHERE id = NEW.id;
	   RETURN NULL;
	 END;
	 $$ LANGUAGE plpgsql`,
	postgresTriggerIfMissing("offline_state_groups_update",
		`CREATE TRIGGER offline_state_groups_update AFTER UPDATE OF name, currency, legacy_label_origins ON groups
		 FOR EACH ROW EXECUTE FUNCTION offline_state_groups_fn()`),
	postgresTriggerIfMissing("offline_state_entities",
		`CREATE TRIGGER offline_state_entities AFTER INSERT OR UPDATE OR DELETE ON entities
		 FOR EACH ROW EXECUTE FUNCTION offline_state_direct_fn('entities', 'group_entities')`),
	postgresTriggerIfMissing("offline_state_tags",
		`CREATE TRIGGER offline_state_tags AFTER INSERT OR UPDATE OR DELETE ON tags
		 FOR EACH ROW EXECUTE FUNCTION offline_state_direct_fn('tags', 'group_tags')`),
	postgresTriggerIfMissing("offline_state_entity_types",
		`CREATE TRIGGER offline_state_entity_types AFTER INSERT OR UPDATE OR DELETE ON entity_types
		 FOR EACH ROW EXECUTE FUNCTION offline_state_direct_fn('entity_types', 'group_entity_types')`),
	postgresTriggerIfMissing("offline_state_entity_templates",
		`CREATE TRIGGER offline_state_entity_templates AFTER INSERT OR UPDATE OR DELETE ON entity_templates
		 FOR EACH ROW EXECUTE FUNCTION offline_state_direct_fn('entity_templates', 'group_entity_templates')`),
	postgresTriggerIfMissing("offline_state_entity_fields",
		`CREATE TRIGGER offline_state_entity_fields AFTER INSERT OR UPDATE OR DELETE ON entity_fields
		 FOR EACH ROW EXECUTE FUNCTION offline_state_entity_child_fn('entity_fields', 'entity_fields')`),
	postgresTriggerIfMissing("offline_state_maintenance_entries",
		`CREATE TRIGGER offline_state_maintenance_entries AFTER INSERT OR UPDATE OR DELETE ON maintenance_entries
		 FOR EACH ROW EXECUTE FUNCTION offline_state_entity_child_fn('maintenance_entries', 'entity_id')`),
	postgresTriggerIfMissing("offline_state_template_fields",
		`CREATE TRIGGER offline_state_template_fields AFTER INSERT OR UPDATE OR DELETE ON template_fields
		 FOR EACH ROW EXECUTE FUNCTION offline_state_template_child_fn('template_fields', 'entity_template_fields')`),
	postgresTriggerIfMissing("offline_state_attachments",
		`CREATE TRIGGER offline_state_attachments AFTER INSERT OR UPDATE OR DELETE ON attachments
		 FOR EACH ROW EXECUTE FUNCTION offline_state_attachments_fn()`),
	postgresTriggerIfMissing("offline_state_tag_entities",
		`CREATE TRIGGER offline_state_tag_entities AFTER INSERT OR UPDATE OR DELETE ON tag_entities
		 FOR EACH ROW EXECUTE FUNCTION offline_state_tag_links_fn()`),
}

func postgresTriggerIfMissing(name, createSQL string) string {
	return fmt.Sprintf(`DO $$
	 BEGIN
	   IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = '%s') THEN
	     %s;
	   END IF;
	 END $$`, name, createSQL)
}
