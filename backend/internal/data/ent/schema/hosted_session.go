package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// HostedSession binds one application session to the hosted identity key
// (issuer, subject) and the OpenID Provider's browser session identifier sid.
// It holds the provider credentials the server needs for bounded introspection
// and for RP-initiated logout. Token rows reference the session so a single
// revocation ends the user session, its attachment credential and its refresh.
type HostedSession struct {
	ent.Schema
}

func (HostedSession) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

func (HostedSession) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("user_id", uuid.UUID{}),
		field.String("issuer").
			MaxLen(512).
			NotEmpty(),
		field.String("subject").
			MaxLen(255).
			NotEmpty(),
		field.String("sid").
			MaxLen(255).
			NotEmpty(),
		// The provider credentials stay server-side. They are never returned
		// to the browser or written to logs.
		field.String("access_token").
			MaxLen(8192).
			Sensitive(),
		field.String("id_token").
			MaxLen(8192).
			Sensitive(),
		field.String("refresh_token").
			MaxLen(8192).
			Sensitive(),
		field.Time("access_expires_at"),
		// lease_until is the latest instant at which the last authoritative
		// introspection result still permits access. It never extends past
		// access_expires_at or 300 seconds after lease_checked_at.
		field.Time("lease_until"),
		field.Time("lease_checked_at"),
		field.Time("revoked_at").
			Optional().
			Nillable(),
		field.String("revoked_reason").
			MaxLen(64).
			Optional().
			Nillable(),
	}
}

func (HostedSession) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("issuer", "subject"),
		index.Fields("issuer", "sid"),
		index.Fields("revoked_at"),
	}
}

func (HostedSession) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("user", User.Type).
			Ref("hosted_sessions").
			Field("user_id").
			Unique().
			Required(),
	}
}

// HostedLogoutReceipt records a validated back-channel logout token so
// duplicate delivery of the same jti has no further effect.
type HostedLogoutReceipt struct {
	ent.Schema
}

func (HostedLogoutReceipt) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

func (HostedLogoutReceipt) Fields() []ent.Field {
	return []ent.Field{
		field.String("issuer").
			MaxLen(512).
			NotEmpty(),
		field.String("jti").
			MaxLen(255).
			NotEmpty(),
	}
}

func (HostedLogoutReceipt) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("issuer", "jti").
			Unique(),
	}
}
