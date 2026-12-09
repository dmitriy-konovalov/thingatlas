package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// CollectionDeletion keeps the operator-visible progress of a collection's
// final deletion after the collection row and its data are gone. The
// independent lifecycle journal is the authority for the ban; this row makes
// the cleanup result and its safe retry visible to the operator.
type CollectionDeletion struct {
	ent.Schema
}

func (CollectionDeletion) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

func (CollectionDeletion) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("operation_id", uuid.UUID{}).Unique(),
		field.UUID("collection_id", uuid.UUID{}).Unique(),
		// reason is "window-ended" or "owner-confirmed".
		field.String("reason").MaxLen(32).NotEmpty(),
		field.Time("requested_at"),
		field.Time("confirmed_at"),
		// status is "pending" while cleanup can still be retried and
		// "completed" after every working row, blob and archive is gone.
		field.String("status").MaxLen(16).Default("pending"),
		field.Int("attempts").Default(0),
		field.String("last_error").MaxLen(1000).Default(""),
		field.Time("completed_at").Optional().Nillable(),
	}
}

func (CollectionDeletion) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("status"),
	}
}
