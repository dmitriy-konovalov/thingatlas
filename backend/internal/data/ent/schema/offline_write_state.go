package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// OfflineWriteState is the single working-database row that carries the
// replay epoch of this server generation and whether offline writes are open
// after a restore. It is separate from collection rows so restore locking and
// command receipts can use it without touching collection content.
type OfflineWriteState struct {
	ent.Schema
}

func (OfflineWriteState) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

func (OfflineWriteState) Fields() []ent.Field {
	return []ent.Field{
		// singleton is always true; the unique index keeps exactly one epoch
		// row for the instance even under concurrent starts.
		field.Bool("singleton").
			Default(true).
			Immutable().
			StructTag(`json:"-"`),
		field.String("instance_epoch").
			NotEmpty().
			StructTag(`json:"-"`),
		field.Bool("replay_open").
			Default(true).
			StructTag(`json:"-"`),
		field.Time("rotated_at").
			Default(time.Now).
			StructTag(`json:"-"`),
		field.UUID("rotation_operation_id", uuid.UUID{}).
			Optional().
			Nillable().
			StructTag(`json:"-"`),
	}
}

func (OfflineWriteState) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("singleton").Unique(),
	}
}
