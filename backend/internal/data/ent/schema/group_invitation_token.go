package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// GroupInvitationToken holds the schema definition for the GroupInvitationToken entity.
type GroupInvitationToken struct {
	ent.Schema
}

func (GroupInvitationToken) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

// Fields of the GroupInvitationToken.
func (GroupInvitationToken) Fields() []ent.Field {
	return []ent.Field{
		field.Bytes("token").
			Unique(),
		field.Time("expires_at").
			Default(func() time.Time { return time.Now().Add(time.Hour * 24 * 7) }),
		field.Int("uses").
			Default(0),
		// Addressed invitations bind the offer to one recipient. The hosted
		// identity key is authoritative when known; an email address is used
		// only as the fallback and must be confirmed by a fresh ID token at
		// acceptance. Legacy and self-hosted invitations leave both empty.
		field.String("recipient_issuer").
			MaxLen(512).
			Optional().
			StructTag(`json:"recipientIssuer,omitempty"`),
		field.String("recipient_subject").
			MaxLen(255).
			Optional().
			StructTag(`json:"recipientSubject,omitempty"`),
		field.String("recipient_email").
			MaxLen(320).
			Optional().
			StructTag(`json:"recipientEmail,omitempty"`),
		field.String("role").
			MaxLen(32).
			Default("user"),
		// purpose distinguishes an ordinary member invitation from the
		// one-time owner preparation link. Only the preparation link can grant
		// ownership, and only for the prepared hosted identity key.
		field.String("purpose").
			MaxLen(32).
			Default("member"),
		// revoked_at keeps a reissued or deliberately revoked link from ever
		// matching again while preserving the row for diagnostics.
		field.Time("revoked_at").
			Optional().
			Nillable().
			StructTag(`json:"revokedAt,omitempty"`),
	}
}

// Edges of the GroupInvitationToken.
func (GroupInvitationToken) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("group", Group.Type).
			Ref("invitation_tokens").
			Unique(),
	}
}
