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

// AppKey is a hosted SaaS API key bound to one exact hosted identity
// (issuer, subject) and one verified local profile. The raw secret is shown
// once at creation; only its keyed hash is stored.
type AppKey struct {
	ent.Schema
}

func (AppKey) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
		UserMixin{
			ref:   "app_keys",
			field: "user_id",
		},
	}
}

func (AppKey) Fields() []ent.Field {
	return []ent.Field{
		field.String("issuer").
			MaxLen(512).
			NotEmpty(),
		field.String("subject").
			MaxLen(255).
			NotEmpty(),
		field.String("name").
			MaxLen(255).
			NotEmpty(),
		field.Bytes("token").
			Unique().
			Sensitive(),
		field.Time("expires_at").
			Optional().
			Nillable(),
		field.Time("revoked_at").
			Optional().
			Nillable(),
		field.String("revoked_reason").
			MaxLen(64).
			Optional().
			Nillable(),
		field.Time("last_used_at").
			Optional().
			Nillable(),
	}
}

func (AppKey) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("token"),
		index.Fields("user_id"),
		index.Fields("issuer", "subject"),
		index.Fields("revoked_at"),
	}
}

func (AppKey) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("collections", AppKeyCollection.Type).
			Annotations(entsql.Annotation{
				OnDelete: entsql.Cascade,
			}),
		edge.To("mcp_batch_commands", MCPBatchCommand.Type).
			Annotations(entsql.Annotation{
				OnDelete: entsql.Cascade,
			}),
	}
}

// AppKeyCollection is the immutable collection permission fixed at App-key
// issuance. Access is read or write; write includes read.
type AppKeyCollection struct {
	ent.Schema
}

func (AppKeyCollection) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

func (AppKeyCollection) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("app_key_id", uuid.UUID{}),
		field.UUID("group_id", uuid.UUID{}),
		field.Enum("access").
			Values("read", "write"),
	}
}

func (AppKeyCollection) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("app_key_id", "group_id").Unique(),
		index.Fields("group_id"),
	}
}

func (AppKeyCollection) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("app_key", AppKey.Type).
			Ref("collections").
			Field("app_key_id").
			Unique().
			Required(),
		edge.From("group", Group.Type).
			Ref("app_key_collections").
			Field("group_id").
			Unique().
			Required(),
	}
}
