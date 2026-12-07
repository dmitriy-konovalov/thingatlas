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

// HostedInvitationBinding records that one hosted session was established for
// a particular invitation. Acceptance uses the ID token claims captured here,
// so an email-addressed invitation needs a fresh verified address from the
// OIDC transaction that was started for that invitation. The binding is also
// one-time: a second acceptance cannot consume it again.
type HostedInvitationBinding struct {
	ent.Schema
}

func (HostedInvitationBinding) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

func (HostedInvitationBinding) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("session_id", uuid.UUID{}),
		field.UUID("invitation_id", uuid.UUID{}),
		field.String("email").
			MaxLen(320).
			NotEmpty(),
		field.Bool("email_verified").
			Default(false),
		field.Time("expires_at"),
		field.Time("consumed_at").
			Optional().
			Nillable(),
	}
}

func (HostedInvitationBinding) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("session_id").
			Unique(),
		index.Fields("invitation_id"),
	}
}

func (HostedInvitationBinding) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("session", HostedSession.Type).
			Field("session_id").
			Unique().
			Required().
			Annotations(entsql.Annotation{OnDelete: entsql.Cascade}),
		edge.To("invitation", GroupInvitationToken.Type).
			Field("invitation_id").
			Unique().
			Required().
			Annotations(entsql.Annotation{OnDelete: entsql.Cascade}),
	}
}
