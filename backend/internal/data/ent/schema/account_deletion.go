package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// AccountDeletion records one operator-driven account deletion for a hosted
// identity. The record keeps the operation UUID, (issuer, subject) and
// progress so an exact retry after a failure between the identity provider and
// the core resumes the same procedure. A record also blocks new owned
// collections and preparations for that identity.
type AccountDeletion struct {
	ent.Schema
}

func (AccountDeletion) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

func (AccountDeletion) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("operation_id", uuid.UUID{}).Unique(),
		field.String("issuer").MaxLen(512).NotEmpty(),
		field.String("subject").MaxLen(255).NotEmpty(),
		field.Time("requested_at"),
		// status is "collections_pending" while the identity still owns a
		// collection, "identity_pending" after every owned collection is gone,
		// and "completed" after the local profile and memberships are removed.
		field.String("status").MaxLen(24).Default("collections_pending"),
		field.Time("identity_deleted_at").Optional().Nillable(),
		field.Time("local_deleted_at").Optional().Nillable(),
		field.Int("attempts").Default(0),
		field.String("last_error").MaxLen(1000).Default(""),
	}
}

func (AccountDeletion) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("issuer", "subject").Unique(),
	}
}
