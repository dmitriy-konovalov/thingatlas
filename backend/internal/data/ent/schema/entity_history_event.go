package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// EntityHistoryEvent records one append-only change or movement in an
// entity's history. Rows are written in the same transaction as the change
// they describe and are never updated or deleted individually; history
// disappears by cascade with its entity or collection.
type EntityHistoryEvent struct {
	ent.Schema
}

func (EntityHistoryEvent) Fields() []ent.Field {
	// The collection key and edge are declared explicitly instead of using
	// GroupMixin so every field and edge can be immutable in the append-only
	// journal.
	return []ent.Field{
		field.UUID("id", uuid.UUID{}).
			Default(uuid.New).
			Immutable(),
		field.UUID("group_id", uuid.UUID{}).
			Immutable(),
		field.UUID("entity_id", uuid.UUID{}).
			Immutable(),
		field.UUID("revision_id", uuid.UUID{}).
			Immutable(),
		field.Time("occurred_at").
			Immutable(),
		field.Enum("kind").
			Values("created", "moved", "updated", "imported", "duplicated").
			Immutable(),
		field.Enum("source").
			Values("web", "api", "mcp", "offline", "import", "system").
			Immutable(),
		// Actor user and App key identifiers are snapshots, not foreign keys:
		// past events stay readable after the actor or key is deleted.
		field.UUID("actor_user_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.String("actor_name").
			MaxLen(255).
			NotEmpty().
			Immutable(),
		field.Enum("actor_kind").
			Values("user", "system").
			Immutable(),
		field.UUID("app_key_id", uuid.UUID{}).
			Optional().
			Nillable().
			Immutable(),
		field.JSON("payload", map[string]any{}).
			Immutable(),
	}
}

func (EntityHistoryEvent) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("group_id", "entity_id", "occurred_at", "id"),
		index.Fields("group_id", "occurred_at", "id"),
	}
}

func (EntityHistoryEvent) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("group", Group.Type).
			Ref("entity_history_events").
			Field("group_id").
			Unique().
			Required().
			Immutable(),
		edge.To("entity", Entity.Type).
			Field("entity_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.Annotation{
				OnDelete: entsql.Cascade,
			}),
	}
}
