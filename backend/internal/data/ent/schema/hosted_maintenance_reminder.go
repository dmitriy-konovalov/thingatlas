package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// HostedMaintenanceReminder records one collection's morning email summary for
// one local calendar day. The unique (group_id, local_date) pair is the
// delivery idempotency boundary: a claimed row stays in sending until its
// outcome is known, and accepted, failed or unknown outcomes are never
// retried. Only a confirmed temporary failure before SMTP acceptance returns
// the row to retryable for another attempt on the same local day.
type HostedMaintenanceReminder struct {
	ent.Schema
}

func (HostedMaintenanceReminder) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
		GroupMixin{
			ref:   "maintenance_reminders",
			field: "group_id",
		},
	}
}

func (HostedMaintenanceReminder) Fields() []ent.Field {
	return []ent.Field{
		// local_date is the deployment-timezone calendar day in YYYY-MM-DD.
		field.String("local_date").
			MaxLen(10).
			NotEmpty(),
		field.Enum("status").
			Values("sending", "retryable", "accepted", "unknown", "failed", "skipped").
			Default("sending"),
		field.Int("attempts").
			Default(0),
		// last_code is a fixed result code, never an email address, message
		// body, SMTP reply or secret.
		field.String("last_code").
			MaxLen(64).
			Optional(),
	}
}

func (HostedMaintenanceReminder) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("group_id", "local_date").Unique(),
		index.Fields("group_id", "status"),
	}
}
