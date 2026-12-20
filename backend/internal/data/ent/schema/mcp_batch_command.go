package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// MCPBatchCommand records one hosted MCP batch entity update command. The row
// binds the adapter command identifier to the exact command content, the
// frozen selection and the recorded result so an exact replay returns the
// original result without repeating writes. A preview is recorded with status
// "previewed" and uses the frozen selection when the same command is applied.
type MCPBatchCommand struct {
	ent.Schema
}

func (MCPBatchCommand) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
		GroupMixin{ref: "mcp_batch_commands", field: "group_id"},
	}
}

func (MCPBatchCommand) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("app_key_id", uuid.UUID{}),
		field.UUID("command_id", uuid.UUID{}),
		field.String("request_hash").
			MaxLen(64).
			NotEmpty(),
		// status is "previewed" for a stored preview and "applied" once the
		// atomic write and result are committed. "applying" is only visible
		// inside the writer transaction that changes it to "applied".
		field.Enum("status").
			Values("previewed", "applying", "applied").
			Default("previewed"),
		field.JSON("selection_ids", []uuid.UUID{}).
			Optional(),
		field.Int("matched").
			Default(0),
		field.Int("changed").
			Default(0),
		field.Int("unchanged").
			Default(0),
		field.Bool("confirmation_required").
			Default(false),
	}
}

func (MCPBatchCommand) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("app_key_id", "group_id", "command_id").Unique(),
		index.Fields("group_id"),
		index.Fields("app_key_id"),
	}
}

func (MCPBatchCommand) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("app_key", AppKey.Type).
			Ref("mcp_batch_commands").
			Field("app_key_id").
			Unique().
			Required().
			Annotations(entsql.Annotation{
				OnDelete: entsql.Cascade,
			}),
	}
}
