package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/schema/mixins"
)

// Export holds the schema definition for the Export entity. An Export row
// tracks a collection-archive job: its lifecycle status and, on completion,
// the blob storage key for the produced zip artifact.
type Export struct {
	ent.Schema
}

func (Export) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixins.BaseMixin{},
		GroupMixin{
			ref:   "exports",
			field: "group_id",
		},
	}
}

func (Export) Fields() []ent.Field {
	return []ent.Field{
		// kind distinguishes server-produced export artifacts from
		// user-uploaded import zips. The whole row lifecycle (status,
		// progress, error) applies identically to both flavors — only the
		// terminal action differs ("download" vs "restore"). Keeping them
		// in one table avoids duplicating the entire job-tracking schema.
		field.Enum("kind").
			Values("export", "import").
			Default("export"),
		field.Enum("status").
			Values("pending", "running", "completed", "failed").
			Default("pending"),
		field.Int("progress").
			Default(0),
		// artifact_path is the blob key this row points at: for kind=export
		// it's the server-produced zip; for kind=import it's the upload
		// staged at "{gid}/imports/{uuid}.zip" before the worker restores
		// it.
		field.String("artifact_path").
			Optional(),
		field.Int64("size_bytes").
			Default(0),
		// preserve_ids records the opt-in preserveIds request flag for import
		// jobs. Exports ignore it and all rows default to false.
		field.Bool("preserve_ids").
			Default(false),
		field.String("error").
			MaxLen(1000).
			Optional(),
		// session_id binds a hosted export to the application session that
		// requested it. The worker checks that session before committing or
		// publishing a protected result; self-hosted exports leave it null.
		field.UUID("session_id", uuid.UUID{}).
			Optional().
			Nillable(),
		// app_key_id records the hosted App key that requested the export.
		// The secret is never stored; the worker rechecks the key and its
		// collection permission before publishing the archive.
		field.UUID("app_key_id", uuid.UUID{}).
			Optional().
			Nillable(),
		// origin records the admission channel of a new export: "rest" for
		// direct REST and "mcp" for the trusted hosted MCP channel. Rows from
		// before this field existed stay null and keep the previous semantics;
		// MCP-origin rows also recheck the personal mcp capability.
		field.Enum("origin").
			Values("rest", "mcp").
			Optional().
			Nillable(),
	}
}

func (Export) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("group_id"),
		index.Fields("group_id", "status"),
		index.Fields("session_id"),
		index.Fields("app_key_id"),
		// A collection may have at most one unfinished export. The partial
		// predicate keeps completed and failed rows out, so users can start a
		// new export after the previous one finishes or fails. Imports are a
		// separate kind and never block an export.
		index.Fields("group_id").
			Unique().
			StorageKey("exports_one_unfinished_per_group").
			Annotations(entsql.IndexWhere("kind = 'export' AND status IN ('pending', 'running')")),
	}
}
