package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/mixin"
	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// Group holds the schema definition for the Group entity.
type Group struct {
	ent.Schema
}

func (Group) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

// Fields of the Home.
func (Group) Fields() []ent.Field {
	return []ent.Field{
		field.String("name").
			MaxLen(255).
			NotEmpty(),
		field.String("currency").
			Default("usd"),
		// hosted marks a collection that belongs to the managed hosted
		// deployment. Self-hosted collections keep their autonomous behavior
		// and never consult commercial snapshots.
		field.Bool("hosted").Default(false).StructTag(`json:"-"`),
		// attachment_bytes is the sum of the collection's distinct attachment
		// blob sizes. The hosted deployment uses it to enforce a technical
		// storage ceiling; self-hosted collections keep accounting but no limit.
		field.Int64("attachment_bytes").Default(0).StructTag(`json:"-"`),
		// Closure is separate from commercial rights. The operator starts it
		// explicitly, the owner keeps an export window, and cancellation
		// clears the active closure before deletion begins.
		field.Time("closure_requested_at").Optional().Nillable().StructTag(`json:"-"`),
		field.Time("closure_notified_at").Optional().Nillable().StructTag(`json:"-"`),
		field.Time("closure_deadline_at").Optional().Nillable().StructTag(`json:"-"`),
		field.Time("closure_cancelled_at").Optional().Nillable().StructTag(`json:"-"`),
		field.Int64("closure_revision").Default(0).StructTag(`json:"-"`),
		// An operator can prepare a hosted collection for a known hosted
		// identity before that owner has signed in. The prepared collection
		// reserves a place but stays unavailable until the owner confirms the
		// one-time preparation invitation. The operation UUID makes an operator
		// retry idempotent.
		field.UUID("provisioning_operation_id", uuid.UUID{}).
			Optional().
			Nillable().
			Unique().
			StructTag(`json:"-"`),
		field.String("provisioning_issuer").
			MaxLen(512).
			Optional().
			StructTag(`json:"-"`),
		field.String("provisioning_subject").
			MaxLen(255).
			Optional().
			StructTag(`json:"-"`),
		field.Time("provisioning_prepared_at").
			Optional().
			Nillable().
			StructTag(`json:"-"`),
		field.Time("preparation_confirmed_at").
			Optional().
			Nillable().
			StructTag(`json:"-"`),
		// deletion_confirmed_at is the instant the collection's final ban
		// became durable, either after the export window ended or through the
		// owner's explicit early confirmation. A set value closes every
		// ordinary and owner path immediately, including ready export archives.
		field.Time("deletion_confirmed_at").
			Optional().
			Nillable().
			StructTag(`json:"-"`),
		// maintenance_reminders_enabled is the collection owner's choice to
		// receive a hosted morning email summary of scheduled maintenance.
		// It is off for every new and existing collection.
		field.Bool("maintenance_reminders_enabled").
			Default(false).
			StructTag(`json:"-"`),
		// state_revision orders collection snapshots and offline command
		// results. Database triggers bump it in the same transaction as every
		// collection content or collection-metadata change.
		field.Int64("state_revision").
			Default(0).
			NonNegative().
			StructTag(`json:"-"`),
		// legacy_label_origins lists the origin URLs of earlier label QR/AR
		// links whose scans should resolve inside this collection. The API
		// validates and normalizes entries before storage.
		field.JSON("legacy_label_origins", []string{}).
			Default([]string{}).
			Comment("Origin URLs of earlier label QR/AR links"),
		// label_show_description controls whether a single printed label shows
		// the entity description below its name. It is off by default.
		field.Bool("label_show_description").
			Default(false),
		// label_show_tags controls whether a single printed label shows the
		// entity's tag names next to the tag icon. It is off by default.
		field.Bool("label_show_tags").
			Default(false),
		// label_show_location controls whether an item or asset label shows the
		// direct parent location next to the location icon. It is on by default
		// to keep the previous label composition for existing collections.
		field.Bool("label_show_location").
			Default(true),
	}
}

// Edges of the Home.
func (Group) Edges() []ent.Edge {
	owned := func(name string, t any) ent.Edge {
		return edge.To(name, t).
			Annotations(entsql.Annotation{
				OnDelete: entsql.Cascade,
			})
	}

	return []ent.Edge{
		// M:M between users and groups; the user_groups join carries per-membership role.
		edge.From("users", User.Type).
			Ref("groups").
			Through("user_groups", UserGroup.Type),
		owned("entity_types", EntityType.Type),
		owned("entities", Entity.Type),
		owned("tags", Tag.Type),
		owned("invitation_tokens", GroupInvitationToken.Type),
		owned("notifiers", Notifier.Type),
		owned("entity_templates", EntityTemplate.Type),
		owned("exports", Export.Type),
		owned("app_key_collections", AppKeyCollection.Type),
		owned("mcp_batch_commands", MCPBatchCommand.Type),
		owned("maintenance_reminders", HostedMaintenanceReminder.Type),
		owned("offline_command_receipts", OfflineCommandReceipt.Type),
		owned("entity_history_events", EntityHistoryEvent.Type),
		// $scaffold_edge
	}
}

// GroupMixin when embedded in an ent.Schema, adds a reference to
// the Group entity.
type GroupMixin struct {
	mixin.Schema
	ref   string
	field string
}

func (g GroupMixin) Fields() []ent.Field {
	if g.field != "" {
		return []ent.Field{
			field.UUID(g.field, uuid.UUID{}),
		}
	}

	return nil
}

func (g GroupMixin) Edges() []ent.Edge {
	e := edge.From("group", Group.Type).
		Ref(g.ref).
		Unique().
		Required()

	if g.field != "" {
		e = e.Field(g.field)
	}

	return []ent.Edge{e}
}
