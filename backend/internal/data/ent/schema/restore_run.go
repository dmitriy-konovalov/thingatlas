package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// RestoreRun records one operator-started instance restore. It is the working
// copy's local marker that the data was recovered from a consistent backup:
// every commercial snapshot received before StartedAt is ignored until the
// commercial service delivers it again, and writes stay closed until the
// operator confirms the shared reconciliation (ReconciledAt). The record is
// rewritten on each restore; the latest row is the current provenance.
type RestoreRun struct {
	ent.Schema
}

func (RestoreRun) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
	}
}

func (RestoreRun) Fields() []ent.Field {
	return []ent.Field{
		// BackupID names the consistent set the operator restored. It keeps an
		// accidental second start on the same set idempotent.
		field.String("backup_id").
			MaxLen(255).
			NotEmpty(),
		// ConsistentPoint is the instant the backup represents, as recorded by
		// the backup job. It is informational and orders the training run.
		field.Time("consistent_point"),
		field.Time("started_at"),
		// PreparedAt is set only after restored sessions were ended, the export
		// queue was reconciled and collection checks were stored. A restart
		// before this point repeats the preparation safely.
		field.Time("prepared_at").
			Optional().
			Nillable(),
		// ReconciledAt is set by the operator after the shared commercial,
		// accounting and queue reconciliation. Writes resume only from here.
		field.Time("reconciled_at").
			Optional().
			Nillable(),
		// AttachmentChecks maps a collection ID to a verification result. The
		// value is empty when every referenced original and thumbnail exists
		// with its recorded size, otherwise it names the first problem.
		field.JSON("attachment_checks", map[string]string{}).
			Optional(),
		// Accounting is the per-owner usage recomputed from restored rows in the
		// same areas the core uses for commercial limits.
		field.JSON("accounting", []map[string]any{}).
			Optional(),
		// BlockingReasons lists findings that refuse write reconciliation. A
		// finding that only affects file delivery is recorded in
		// AttachmentChecks instead and never opens that collection's files.
		field.JSON("blocking_reasons", []string{}).
			Optional(),
		// QueueFailed counts queued and running work cancelled because the
		// restored state no longer authorizes it.
		field.Int("queue_failed").
			Default(0),
	}
}

func (RestoreRun) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("started_at"),
	}
}
