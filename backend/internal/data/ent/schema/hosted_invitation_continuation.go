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

// HostedInvitationContinuation carries the opaque handle ThingAtlas sends to
// the hosted cabinet during registration. The handle is short-lived, one-time
// and bound to the initiating browser by a separate cookie. It identifies the
// original invitation without exposing its credential.
type HostedInvitationContinuation struct {
	ent.Schema
}

func (HostedInvitationContinuation) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

func (HostedInvitationContinuation) Fields() []ent.Field {
	return []ent.Field{
		field.Bytes("handle").
			Unique(),
		field.UUID("invitation_id", uuid.UUID{}),
		field.Time("expires_at"),
		field.Time("used_at").
			Optional().
			Nillable(),
	}
}

func (HostedInvitationContinuation) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("invitation_id"),
	}
}

func (HostedInvitationContinuation) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("invitation", GroupInvitationToken.Type).
			Field("invitation_id").
			Unique().
			Required().
			Annotations(entsql.Annotation{OnDelete: entsql.Cascade}),
	}
}
