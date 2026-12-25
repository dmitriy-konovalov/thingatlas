package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// OfflineCommandReceipt records one accepted offline domain command. The row
// binds the client command identifier to the canonical content hash, the replay
// epoch and membership incarnation, and the complete recorded result body. It
// is written in the same transaction as the business change and becomes a
// closed tombstone after the replay window so a late retry can never execute
// as a new command.
type OfflineCommandReceipt struct {
	ent.Schema
}

func (OfflineCommandReceipt) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
		GroupMixin{ref: "offline_command_receipts", field: "group_id"},
	}
}

func (OfflineCommandReceipt) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("principal_id", uuid.UUID{}),
		field.UUID("command_id", uuid.UUID{}),
		field.String("content_hash").
			MaxLen(64).
			NotEmpty(),
		field.String("command_type").
			MaxLen(128).
			NotEmpty(),
		field.String("instance_epoch").
			NotEmpty(),
		field.String("membership_id").
			NotEmpty(),
		field.Enum("status").
			Values("applied", "unchanged", "closed").
			Default("applied"),
		field.Time("accepted_at"),
		field.Time("replay_window_ends_at"),
		field.Int64("state_revision").
			Default(0),
		field.Text("result_body"),
	}
}

func (OfflineCommandReceipt) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("group_id", "principal_id", "command_id").Unique(),
		index.Fields("group_id"),
	}
}
