package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// CommercialSnapshot is the last recorded commercial statement for one hosted
// identity on this instance. The contract requires the full snapshot to be
// stored atomically with its per-scope outcome; readers never combine scopes
// from different revisions.
type CommercialSnapshot struct {
	ent.Schema
}

func (CommercialSnapshot) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

func (CommercialSnapshot) Fields() []ent.Field {
	return []ent.Field{
		field.String("instance_id").
			NotEmpty(),
		field.String("issuer").
			NotEmpty(),
		field.String("subject").
			NotEmpty(),
		field.Int64("version").
			Positive(),
		field.Int64("revision").
			Positive(),
		field.Time("issued_at"),
		field.Time("expires_at"),
		field.Time("received_at"),
		// canonical_content is the RFC 8785 form used to compare a replay at
		// the same revision. It is never returned to a client.
		field.String("canonical_content").
			Sensitive().
			NotEmpty(),
		field.String("owned_status").
			NotEmpty(),
		field.String("personal_status").
			NotEmpty(),
		field.JSON("personal_features", []string{}).
			Optional(),
		field.Int64("collection_slots").
			NonNegative(),
		field.Int64("items_limit").
			NonNegative(),
		field.Int64("attachment_bytes_limit").
			NonNegative(),
		// guests_limit is optional: NULL means the snapshot does not limit the
		// owner's distinct guest membership. Zero is a real limit, so absence
		// cannot be encoded as a sentinel number.
		field.Int64("guests_limit").
			NonNegative().
			Optional().
			Nillable(),
	}
}

func (CommercialSnapshot) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("instance_id", "issuer", "subject").Unique(),
		// Lookups match the hosted identity key; one database serves one
		// logical instance, so the pair is the ordinary read path.
		index.Fields("issuer", "subject"),
	}
}
