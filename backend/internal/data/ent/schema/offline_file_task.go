package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// OfflineFileTask records one durable file side effect that belongs to an
// offline command. Copy tasks are created before duplicate files are written
// so a rolled-back or interrupted duplicate can clean its staged destinations;
// delete tasks are committed with the entity deletion so blob cleanup can be
// retried after a crash or storage failure.
type OfflineFileTask struct {
	ent.Schema
}

func (OfflineFileTask) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
		GroupMixin{ref: "offline_file_tasks", field: "group_id"},
	}
}

func (OfflineFileTask) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("principal_id", uuid.UUID{}),
		field.UUID("command_id", uuid.UUID{}),
		field.Enum("kind").
			Values("verify_duplicate", "cleanup_delete"),
		field.JSON("paths", []string{}).
			Optional(),
	}
}

func (OfflineFileTask) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("group_id", "principal_id", "command_id", "kind").Unique(),
		index.Fields("group_id"),
	}
}
