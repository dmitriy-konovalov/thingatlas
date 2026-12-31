package services

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/otel"
	"gocloud.dev/blob"
	"gocloud.dev/gcerrors"
	"gocloud.dev/pubsub"

	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/notifier"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/pkgs/utils"
)

// ExportSchemaVersion is the on-disk version of the export zip layout.
// Bump this when manifest/file shapes change in incompatible ways and import
// can no longer round-trip an older export.
const ExportSchemaVersion = 1

const (
	// CollectionExportRetention is how long after an export was requested its
	// archive may be downloaded. Cleanup also uses it, and the download
	// handler enforces it even between cleanup sweeps.
	CollectionExportRetention = 7 * 24 * time.Hour
	// exportBuildTimeout bounds one build so a stuck database or blob call
	// cannot leave an export running forever.
	exportBuildTimeout = 30 * time.Minute
	// A worker touches its running row while it builds, which lets the
	// recovery sweep distinguish a live job on another instance from one left
	// behind by a stopped process.
	exportHeartbeatInterval = 30 * time.Second
	exportRunningStaleAfter = 5 * time.Minute
	exportPendingStaleAfter = 2 * time.Minute
	exportRecoveryInterval  = time.Minute
)

// entitiesTable is the on-disk name of the entities table. Hoisted out of
// the exportTables literal so the same string isn't repeated across every
// FK/scope reference that points back at it.
const entitiesTable = "entities"

// dialectPostgres names the PostgreSQL SQL dialect used across export/import.
const dialectPostgres = "postgres"

// Pubsub topic name used by the import worker. Exports are queued in the
// database instead, so they survive a restart even with the in-memory pubsub
// transport used by the hosted pilot.
const TopicCollectionImport = "collection_import"

var (
	// ErrExportInProgress is returned when the collection already has a
	// pending or running export.
	ErrExportInProgress = errors.New("an export is already pending or running for this collection")
	// ErrExportQueueFull is returned when the shared waiting queue is full.
	// The request may be retried after existing jobs finish.
	ErrExportQueueFull = errors.New("export queue is full; retry later")
	// ErrExportWindowEnded is returned when a confirmed collection closure has
	// passed its export deadline.
	ErrExportWindowEnded = errors.New("collection export window has ended")
)

// ManifestFile is the name of the manifest entry inside the zip artifact.
const manifestFile = "manifest.json"

// attachmentsDir is the prefix inside the zip for attachment blobs.
const attachmentsDir = "attachments/"

// tableSpec describes how to extract one table's rows scoped to a group, and
// how to handle foreign keys on import.
//
// New fields/columns flow through automatically: export uses SELECT * and
// import builds INSERT from the JSON keys. Adding a new TABLE still requires
// editing this list and (probably) the dependency graph; same for adding a
// new FK column to an existing table that points at another exported table.
//
// Every foreign-key column on an exported table MUST be listed in exactly one
// of groupCols, userCols, fkCols or deferCols. The import introspects the
// destination schema's FK columns and refuses any row carrying a FK column
// that is not covered by the spec, so forgetting to add a new FK here fails
// the import loudly instead of letting an attacker-controlled zip write a raw
// UUID into it. See replayImportRows.
type tableSpec struct {
	// name is the SQL table name.
	name string
	// scope is a SQL WHERE fragment with one ? placeholder for the group ID.
	// Use "" to fetch every row in the table.
	scope string
	// pkCol is the primary-key column name. "" for junction tables that have
	// no single-column PK (e.g. tag_entities).
	pkCol string
	// groupCols are columns whose values are remapped to the destination
	// group_id on import (the various "group_xxx" FK columns).
	groupCols []string
	// userCols are columns whose values are remapped to the importing user
	// (notifiers being the only example).
	userCols []string
	// fkCols are immediate foreign keys: { column → target table }. The
	// import looks each value up in the id map populated by earlier table
	// inserts and substitutes the new id.
	fkCols map[string]string
	// deferCols are foreign keys whose target row may not exist yet at the
	// time this row is inserted (self-references and forward-circular refs).
	// They are nulled on insert and patched in a second pass.
	deferCols map[string]string
	// jsonFKCols are JSON-array columns containing foreign keys: { column →
	// target table }. The column is held back from the INSERT and rewritten
	// after the target table's id map is complete; every element must name a
	// row from that table in the same archive.
	jsonFKCols map[string]string
}

// exportTables defines the export/import schema. Order matters: imports run
// in this order, so each table's non-deferred FK targets must already be
// present.
//
// By default every PK is remapped on import: if the user re-imports a backup
// into the same server (or a server that already received this export once),
// reusing PKs causes UNIQUE-constraint violations. The opt-in preserveIDs
// mode keeps valid source UUIDs instead so archive IDs and relationships
// survive.
//
// Self-referential FKs (entities.entity_children,
// entities.entity_location_entities, tags.tag_children,
// attachments.attachment_thumbnail) and forward-circular FKs
// (entity_types.entity_type_default_template,
// entity_templates.entity_template_location) live in deferCols so the first
// INSERT pass can succeed; the second pass patches them with remapped IDs.
//
// entity_templates.default_tag_ids is a JSON array of tag UUIDs. It is
// rewritten after tags are inserted so each reference resolves through the
// import id map and cannot point outside the archive.
var exportTables = []tableSpec{
	{
		name:      "entity_types",
		scope:     "group_entity_types = ?",
		pkCol:     "id",
		groupCols: []string{"group_entity_types"},
		deferCols: map[string]string{"entity_type_default_template": "entity_templates"},
	},
	{
		name:       "entity_templates",
		scope:      "group_entity_templates = ?",
		pkCol:      "id",
		groupCols:  []string{"group_entity_templates"},
		deferCols:  map[string]string{"entity_template_location": entitiesTable},
		jsonFKCols: map[string]string{"default_tag_ids": "tags"},
	},
	{
		name:   "template_fields",
		scope:  "entity_template_fields IN (SELECT id FROM entity_templates WHERE group_entity_templates = ?)",
		pkCol:  "id",
		fkCols: map[string]string{"entity_template_fields": "entity_templates"},
	},
	{
		name:      "tags",
		scope:     "group_tags = ?",
		pkCol:     "id",
		groupCols: []string{"group_tags"},
		deferCols: map[string]string{"tag_children": "tags"},
	},
	{
		name:      entitiesTable,
		scope:     "group_entities = ?",
		pkCol:     "id",
		groupCols: []string{"group_entities"},
		fkCols:    map[string]string{"entity_type_entities": "entity_types"},
		deferCols: map[string]string{
			"entity_children":          entitiesTable,
			"entity_location_entities": entitiesTable,
		},
	},
	{
		// History belongs to the entity and collection and is exported right
		// after entities so entity_id can be remapped through the id map.
		// actor_user_id and app_key_id are author snapshots without foreign
		// keys, so they are carried verbatim rather than remapped; actor_name
		// and the payload snapshots are preserved as stored.
		name:      "entity_history_events",
		scope:     "group_id = ?",
		pkCol:     "id",
		groupCols: []string{"group_id"},
		fkCols:    map[string]string{"entity_id": entitiesTable},
	},
	{
		name:   "entity_fields",
		scope:  "entity_fields IN (SELECT id FROM entities WHERE group_entities = ?)",
		pkCol:  "id",
		fkCols: map[string]string{"entity_fields": entitiesTable},
	},
	{
		name:   "maintenance_entries",
		scope:  "entity_id IN (SELECT id FROM entities WHERE group_entities = ?)",
		pkCol:  "id",
		fkCols: map[string]string{"entity_id": entitiesTable},
	},
	{
		// Two-part scope: the regular attachments owned by an entity in this
		// group, PLUS the thumbnail rows those attachments point at (which
		// have entity_attachments=NULL and are linked only via
		// attachment_thumbnail on the parent). Each ? is the same gid;
		// dumpTable/wipeGroup expand based on placeholder count.
		name: "attachments",
		scope: "entity_attachments IN (SELECT id FROM entities WHERE group_entities = ?)" +
			" OR id IN (SELECT attachment_thumbnail FROM attachments" +
			" WHERE attachment_thumbnail IS NOT NULL" +
			" AND entity_attachments IN (SELECT id FROM entities WHERE group_entities = ?))",
		pkCol:     "id",
		fkCols:    map[string]string{"entity_attachments": entitiesTable},
		deferCols: map[string]string{"attachment_thumbnail": "attachments"},
	},
	{
		name:   "tag_entities",
		scope:  "tag_id IN (SELECT id FROM tags WHERE group_tags = ?)",
		fkCols: map[string]string{"tag_id": "tags", "entity_id": entitiesTable},
	},
	{
		name:      "notifiers",
		scope:     "group_id = ?",
		pkCol:     "id",
		groupCols: []string{"group_id"},
		userCols:  []string{"user_id"},
	},
}

// Manifest is the contents of manifest.json inside the export zip.
type Manifest struct {
	SchemaVersion  int            `json:"schemaVersion"`
	ExportedAt     time.Time      `json:"exportedAt"`
	GroupID        uuid.UUID      `json:"groupId"`
	HomeboxVersion string         `json:"homeboxVersion,omitempty"`
	Counts         map[string]int `json:"counts"`
}

// ExportService orchestrates the export and import jobs. It is wired into
// AllServices and invoked by the pubsub workers in app/api/recurring.go.
//
// Every public method takes the requesting tenant's group id and refuses to
// operate on data that does not belong to that group.
type ExportService struct {
	hostedSessions *HostedSessionService
	appKeys        *AppKeyService
	restore        *RestoreService
	db             *ent.Client
	repos          *repo.AllRepos
	bus            *eventbus.EventBus
	storage        config.Storage
	pubSubConn     string
	dialect        string // "sqlite3" or "postgres"

	// topics caches the publisher topic per topic name so it is opened once
	// and reused for the lifetime of the process. Publishers must never call
	// Shutdown on these: the default mem:// driver returns a shared singleton
	// per URL, so shutting it down after one send permanently breaks every
	// later publish until restart (#1592).
	topicsMu sync.Mutex
	topics   map[string]*pubsub.Topic

	// queue holds how many exports this instance builds at once and how many
	// export rows may wait in the database.
	queue config.ExportQueueConfig
	// wake signals an idle worker that a new job was queued.
	wake chan struct{}
	// admissionMu serializes the queue-limit checks and row creation within
	// this process. The database's partial unique index is the cross-process
	// guard for the one-unfinished-export rule.
	admissionMu sync.Mutex
}

// ExportWindowOpen reports whether the collection may create or download an
// export now. The repository owns the date comparison; this method keeps the
// service and HTTP handler on one business rule.
func (s *ExportService) ExportWindowOpen(ctx context.Context, gid uuid.UUID) (bool, error) {
	return s.repos.Groups.ExportWindowOpen(ctx, gid, time.Now())
}

// exportAdmissionFromContext derives the admission provenance recorded on an
// export or import job row. The origin records the observed channel even for
// MCP import so the worker's origin recheck refuses it if a caller reaches the
// service outside the HTTP policy boundary.
func exportAdmissionFromContext(ctx context.Context) (sessionID, appKeyID *uuid.UUID, origin repo.ExportOrigin) {
	if id := UseHostedSessionCtx(ctx); id != uuid.Nil {
		sessionID = &id
	}
	if key := UseAppKeyCtx(ctx); key != nil && key.ID != uuid.Nil {
		id := key.ID
		appKeyID = &id
	}
	origin = repo.ExportOriginREST
	if IsMCPChannel(ctx) {
		origin = repo.ExportOriginMCP
	}
	return sessionID, appKeyID, origin
}

// Enqueue admits and creates a pending Export row for gid. A collection may
// have only one pending or running export, and the instance accepts at most
// the configured number of waiting jobs. The worker builds the zip later.
func (s *ExportService) Enqueue(ctx context.Context, gid uuid.UUID) (repo.ExportOut, error) {
	ctx, span := otel.Tracer("services").Start(ctx, "ExportService.Enqueue")
	defer span.End()

	if !s.writesAllowed() {
		return repo.ExportOut{}, ErrRestoreWritesClosed
	}

	// Serialize the check-and-create sequence in this process so parallel
	// requests for one collection cannot both pass the admission check. The
	// partial unique index is the final guard across processes. The waiting
	// limit is counted across the shared database, so an instance cannot
	// exceed its own limit under parallel load; several instances could
	// briefly overshoot the shared count by one request each.
	s.admissionMu.Lock()
	defer s.admissionMu.Unlock()

	open, err := s.ExportWindowOpen(ctx, gid)
	if err != nil {
		return repo.ExportOut{}, err
	}
	if !open {
		return repo.ExportOut{}, ErrExportWindowEnded
	}

	unfinished, err := s.repos.Exports.CountUnfinishedByGroup(ctx, gid)
	if err != nil {
		return repo.ExportOut{}, err
	}
	if unfinished > 0 {
		return repo.ExportOut{}, ErrExportInProgress
	}

	pending, err := s.repos.Exports.CountPending(ctx)
	if err != nil {
		return repo.ExportOut{}, err
	}
	if pending >= s.queue.Waiting {
		return repo.ExportOut{}, ErrExportQueueFull
	}

	sessionID, appKeyID, origin := exportAdmissionFromContext(ctx)
	out, err := s.repos.Exports.CreateForOrigin(ctx, gid, sessionID, appKeyID, origin)
	if err != nil {
		// A concurrent request from another process may have won the race
		// between the count above and this insert. Re-check to distinguish
		// that expected conflict from a real storage failure.
		if ent.IsConstraintError(err) {
			if n, countErr := s.repos.Exports.CountUnfinishedByGroup(ctx, gid); countErr == nil && n > 0 {
				return repo.ExportOut{}, ErrExportInProgress
			}
		}
		return out, err
	}

	s.wakeWorker()
	s.publishMutation(gid)
	return out, nil
}

// EnqueueImport creates a tracked import row pointing at the zip already
// staged at uploadKey and publishes a job for the worker to pick up. The
// returned row carries the ID the frontend can poll for progress.
// uploadKey must live under "{gid}/imports/" — the worker re-validates
// this before reading. preserveIDs records the opt-in request to retain the
// archive's original identifiers during replay.
func (s *ExportService) EnqueueImport(ctx context.Context, gid uuid.UUID, userID uuid.UUID, uploadKey string, sizeBytes int64, preserveIDs bool) (repo.ExportOut, error) {
	ctx, span := otel.Tracer("services").Start(ctx, "ExportService.EnqueueImport")
	defer span.End()

	sessionID, appKeyID, origin := exportAdmissionFromContext(ctx)
	row, err := s.repos.Exports.CreateImportForOrigin(ctx, gid, uploadKey, sizeBytes, preserveIDs, sessionID, appKeyID, origin)
	if err != nil {
		return row, err
	}

	if err := s.publishImportJob(ctx, gid, userID, row.ID); err != nil {
		// Mark the row failed so the user sees what happened instead of a
		// permanently-pending entry. Best-effort: if the SetFailed also
		// fails we still return the publish error to the caller.
		_ = s.repos.Exports.SetFailed(ctx, gid, row.ID, "failed to enqueue: "+err.Error())
		return row, err
	}
	return row, nil
}

// IsGroupReadyForImport returns true when gid contains no user-created data
// across any table that wipeGroup will delete. Default locations, tags, and
// the lazily-created "Item"/"Location" entity_types from registration are
// tolerated — the import wipes them before restoring. Any extra rows beyond
// those seed baselines, or any presence in tables that aren't seeded
// (entity_templates, notifiers), blocks the import so a one-click restore
// can't silently destroy work.
//
// The seed-baseline counts are coarse: a user who deletes some default tags
// and then adds the same number of custom tags would pass with a false
// negative. Acceptable trade-off versus adding a per-row "is_seed" flag.
//
// Tables not checked explicitly are covered transitively: template_fields
// require templates; entity_fields/attachments/maintenance_entries/tag_entities
// require entities or tags.
func (s *ExportService) IsGroupReadyForImport(ctx context.Context, gid uuid.UUID) (bool, error) {
	items, err := s.db.Entity.Query().Where(
		entity.HasGroupWith(group.ID(gid)),
		entity.HasEntityTypeWith(entitytype.IsLocation(false)),
	).Count(ctx)
	if err != nil {
		return false, err
	}
	if items > 0 {
		return false, nil
	}

	locations, err := s.db.Entity.Query().Where(
		entity.HasGroupWith(group.ID(gid)),
		entity.HasEntityTypeWith(entitytype.IsLocation(true)),
	).Count(ctx)
	if err != nil {
		return false, err
	}
	if locations > len(defaultLocations()) {
		return false, nil
	}

	tags, err := s.db.Tag.Query().Where(tag.HasGroupWith(group.ID(gid))).Count(ctx)
	if err != nil {
		return false, err
	}
	if tags > len(defaultTags()) {
		return false, nil
	}

	// Entity types are lazily created with names "Item" and "Location" the
	// first time GetDefault is called for each. Anything beyond those two
	// implies a user-customized type.
	const defaultEntityTypeCount = 2
	entityTypes, err := s.db.EntityType.Query().Where(entitytype.HasGroupWith(group.ID(gid))).Count(ctx)
	if err != nil {
		return false, err
	}
	if entityTypes > defaultEntityTypeCount {
		return false, nil
	}

	templates, err := s.db.EntityTemplate.Query().Where(entitytemplate.HasGroupWith(group.ID(gid))).Count(ctx)
	if err != nil {
		return false, err
	}
	if templates > 0 {
		return false, nil
	}

	notifiers, err := s.db.Notifier.Query().Where(notifier.HasGroupWith(group.ID(gid))).Count(ctx)
	if err != nil {
		return false, err
	}
	if notifiers > 0 {
		return false, nil
	}

	return true, nil
}

// writesAllowed reports whether queued background work may run. A restore
// keeps it paused until the shared reconciliation is confirmed, so a job for a
// deleted collection or a revoked session cannot produce a result.
func (s *ExportService) writesAllowed() bool {
	return s.restore == nil || s.restore.WritesOpen()
}

// RunWorker runs the database-backed export queue until ctx is canceled. On
// startup it fails exports abandoned by a stopped process, then pending rows
// are claimed oldest-first. Keeping the queue in the database means jobs
// survive a restart even when pubsub is in-memory.
func (s *ExportService) RunWorker(ctx context.Context) error {
	if s.writesAllowed() {
		if n, err := s.recoverInterrupted(ctx); err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("export worker: failed to recover interrupted exports")
		} else if n > 0 {
			log.Warn().Str("event", oplog.EventBackgroundExport).Int("count", n).Msg("export worker: marked interrupted exports as failed")
		}
	} else {
		log.Warn().Str("event", oplog.EventBackgroundExport).Msg("export worker: instance restore is not reconciled; queue stays paused")
	}

	workers := s.queue.Running
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.recoveryLoop(ctx)
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.workerLoop(ctx)
		}()
	}

	<-ctx.Done()
	wg.Wait()
	return ctx.Err()
}

// recoveryLoop keeps failing exports whose worker stopped touching them.
// Running this periodically means a job abandoned by a crashed process still
// reaches a visible terminal state even if no restart follows.
func (s *ExportService) recoveryLoop(ctx context.Context) {
	ticker := time.NewTicker(exportRecoveryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.writesAllowed() {
				continue
			}
			if n, err := s.recoverInterrupted(ctx); err != nil {
				log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("export worker: failed to recover interrupted exports")
			} else if n > 0 {
				log.Warn().Str("event", oplog.EventBackgroundExport).Int("count", n).Msg("export worker: marked interrupted exports as failed")
			}
			if n, err := s.recoverStalePending(ctx); err != nil {
				log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("export worker: failed to recover stale queued exports")
			} else if n > 0 {
				log.Warn().Str("event", oplog.EventBackgroundExport).Int("count", n).Msg("export worker: marked stale queued exports as failed")
			}
		}
	}
}

// recoverInterrupted gives exports abandoned by a stopped worker a visible
// terminal state and removes any archive it may have written before stopping.
// A live worker refreshes updated_at while it builds, so a recent running row
// on another instance is left alone.
func (s *ExportService) recoverInterrupted(ctx context.Context) (int, error) {
	rows, err := s.repos.Exports.FailInterruptedRowsBefore(ctx,
		time.Now().Add(-exportRunningStaleAfter),
		"export interrupted by server restart; retry")
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		s.deleteArtifact(ctx, exportArtifactPath(row.GroupID, row.ID))
	}
	s.publishMutations(exportGroupIDs(rows))
	return len(rows), nil
}

// recoverStalePending fails queued exports when nothing is running, which
// means the queue has no healthy worker. Without this, a deployment that
// never starts the worker would leave exports pending forever.
func (s *ExportService) recoverStalePending(ctx context.Context) (int, error) {
	running, err := s.repos.Exports.CountRunning(ctx)
	if err != nil {
		return 0, err
	}
	if running > 0 {
		return 0, nil
	}
	rows, err := s.repos.Exports.FailPendingRowsBefore(ctx,
		time.Now().Add(-exportPendingStaleAfter),
		"export worker unavailable; retry")
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		s.deleteArtifact(ctx, exportArtifactPath(row.GroupID, row.ID))
	}
	s.publishMutations(exportGroupIDs(rows))
	return len(rows), nil
}

// exportArtifactPath is the deterministic blob key a worker writes for an
// export row before CompleteRunning publishes it.
func exportArtifactPath(gid, exportID uuid.UUID) string {
	return fmt.Sprintf("%s/exports/%s.zip", gid.String(), exportID.String())
}

func exportGroupIDs(rows []repo.ExportOut) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{}, len(rows))
	groups := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		if _, ok := seen[row.GroupID]; ok {
			continue
		}
		seen[row.GroupID] = struct{}{}
		groups = append(groups, row.GroupID)
	}
	return groups
}

func (s *ExportService) publishMutations(groups []uuid.UUID) {
	for _, gid := range groups {
		s.publishMutation(gid)
	}
}

func (s *ExportService) workerLoop(ctx context.Context) {
	const pollInterval = 2 * time.Second
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		s.processPending(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

// processPending drains every currently pending export in FIFO order. Each
// row is claimed atomically, so several worker goroutines can call this
// concurrently without running the same job twice.
func (s *ExportService) processPending(ctx context.Context) {
	if !s.writesAllowed() {
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		job, ok, err := s.repos.Exports.NextPending(ctx)
		if err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("export worker: failed to load next pending export")
			return
		}
		if !ok {
			return
		}
		claimed, err := s.repos.Exports.ClaimAnyPending(ctx, job.ID)
		if err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Stringer("export_id", job.ID).Msg("export worker: failed to claim export")
			return
		}
		if !claimed {
			continue
		}
		s.publishMutation(job.GroupID)
		s.runClaimedExport(ctx, job.GroupID, job.ID)
	}
}

// runClaimedExport builds and stores the artifact for a row already moved to
// running. A panic or timeout is reported as a failed job so one bad export
// cannot take down the worker or leave a row running forever.
func (s *ExportService) runClaimedExport(ctx context.Context, gid, exportID uuid.UUID) {
	ctx, span := otel.Tracer("services").Start(ctx, "ExportService.RunClaimedExport")
	defer span.End()

	// Status updates must survive cancellation: a timed-out or shutting-down
	// export still has to leave a terminal row behind.
	statusCtx := context.WithoutCancel(ctx)

	// Stop the heartbeat before writing the terminal status: once the row is
	// completed or failed, TouchRunning has nothing left to refresh.
	stopHeartbeat := s.startHeartbeat(ctx, gid, exportID)
	defer stopHeartbeat()

	defer func() {
		if r := recover(); r != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("panic_type", oplog.TypeName(r)).Stringer("export_id", exportID).Msg("export worker: panic")
			_, _ = s.repos.Exports.FailRunning(statusCtx, gid, exportID,
				fmt.Sprintf("export worker panic: %v", r))
			s.publishMutation(gid)
		}
	}()

	// Check the recorded hosted origin before doing any build work. A failed
	// lookup fails closed because the origin cannot be verified. The same
	// check runs again immediately before the artifact is published.
	if accessErr := s.recordedExportOriginAccessError(statusCtx, gid, exportID); accessErr != nil {
		log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(accessErr)).Stringer("export_id", exportID).Msg("export job: origin no longer authorized")
		_, _ = s.repos.Exports.FailRunning(statusCtx, gid, exportID, accessErr.Error())
		s.publishMutation(gid)
		return
	}

	buildCtx, cancel := context.WithTimeout(ctx, exportBuildTimeout)
	defer cancel()

	artifactPath, sizeBytes, err := s.buildArtifact(buildCtx, exportID, gid)
	if err != nil {
		// A shutdown is not a job failure. Leave the row running so the
		// recovery sweep reports it as interrupted after the process stops.
		if ctx.Err() != nil {
			log.Warn().Str("event", oplog.EventBackgroundExport).Stringer("export_id", exportID).Msg("export job: interrupted by shutdown")
			return
		}
		message := err.Error()
		if errors.Is(buildCtx.Err(), context.DeadlineExceeded) {
			message = "export timed out; retry"
		}
		log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Stringer("export_id", exportID).Msg("export job: failed")
		_, _ = s.repos.Exports.FailRunning(statusCtx, gid, exportID, message)
		s.publishMutation(gid)
		return
	}

	// A hosted session or App key that has ended, or whose collection access
	// has closed, must not commit the artifact or publish its result. The
	// check runs after the build so a revocation during a long build is still
	// observed, and the guard is authoritative rather than a cached lease.
	if accessErr := s.recordedExportOriginAccessError(statusCtx, gid, exportID); accessErr != nil {
		s.deleteArtifact(statusCtx, artifactPath)
		_, _ = s.repos.Exports.FailRunning(statusCtx, gid, exportID, accessErr.Error())
		s.publishMutation(gid)
		return
	}

	completed, err := s.repos.Exports.CompleteRunning(statusCtx, gid, exportID, artifactPath, sizeBytes)
	if err != nil {
		log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("export job: failed to mark completed")
	} else if !completed {
		// A stale-recovery sweep won the race and already failed the row.
		// Remove the orphaned artifact rather than leaving it unreferenced.
		log.Warn().Str("event", oplog.EventBackgroundExport).Stringer("export_id", exportID).Msg("export job: recovered as stale before completion; deleting artifact")
		s.deleteArtifact(statusCtx, artifactPath)
	}
	s.publishMutation(gid)
}

// recordedExportOriginAccessError loads the export row and rechecks its
// recorded origin. Failure to load the row is an authorization failure, never
// a reason to skip the check.
func (s *ExportService) recordedExportOriginAccessError(ctx context.Context, gid, exportID uuid.UUID) error {
	row, err := s.repos.Exports.Get(ctx, gid, exportID)
	if err != nil {
		return fmt.Errorf("export origin could not be verified: %w", err)
	}
	return s.exportOriginAccessError(ctx, gid, row)
}

// verifyHostedSession rechecks a recorded hosted session before background
// work relies on it. A failed lookup fails closed because the session cannot
// be verified.
func (s *ExportService) verifyHostedSession(ctx context.Context, sessionID uuid.UUID) (repo.HostedSessionOut, error) {
	if s.hostedSessions == nil {
		return repo.HostedSessionOut{}, fmt.Errorf("session status could not be verified: %w", ErrHostedSessionUnverified)
	}
	if err := s.hostedSessions.Authorize(ctx, sessionID); err != nil {
		return repo.HostedSessionOut{}, fmt.Errorf("session no longer authorized: %w", err)
	}
	session, err := s.repos.HostedSessions.Get(ctx, sessionID)
	if err != nil {
		return repo.HostedSessionOut{}, fmt.Errorf("session status could not be verified: %w", err)
	}
	return session, nil
}

// exportOriginAccessError rechecks the rights a queued hosted export needs
// before it is built and again before its artifact is published. A session
// must still be authorized; a member also needs ordinary collection access at
// that moment while the owner's basic export keeps its documented exception.
// An App key must still be active with its collection permission and current
// account/membership admission, and the collection export window must be open.
// MCP-origin rows also need the acting user's fresh personal mcp capability.
func (s *ExportService) exportOriginAccessError(ctx context.Context, gid uuid.UUID, row repo.ExportOut) error {
	if !s.writesAllowed() {
		return fmt.Errorf("collection writes are closed until restore reconciliation: %w", ErrRestoreWritesClosed)
	}
	origin := row.Origin
	switch origin {
	case "", repo.ExportOriginREST:
		// Legacy rows (created before origin was recorded) and direct REST keep
		// their previous authorization semantics.
	case repo.ExportOriginMCP:
		if row.AppKeyID == nil || *row.AppKeyID == uuid.Nil {
			return fmt.Errorf("MCP export origin has no app key: %w", ErrAppKeyForbidden)
		}
	default:
		return fmt.Errorf("export origin %q is not recognized", origin)
	}

	sessionID, appKeyID := row.SessionID, row.AppKeyID
	if sessionID != nil && *sessionID != uuid.Nil {
		session, err := s.verifyHostedSession(ctx, *sessionID)
		if err != nil {
			return err
		}
		allowed, err := s.repos.Groups.HostedOwnerOrUsable(ctx, session.UserID, gid)
		if err != nil {
			return fmt.Errorf("collection access could not be verified: %w", err)
		}
		if !allowed {
			return fmt.Errorf("collection is no longer available for ordinary use: %w", repo.ErrCollectionUnavailable)
		}
	}
	if appKeyID != nil && *appKeyID != uuid.Nil {
		if s.appKeys == nil {
			return fmt.Errorf("app key status could not be verified: %w", ErrAppKeyUnavailable)
		}
		key, err := s.appKeys.AuthorizeActive(ctx, *appKeyID, &gid, repo.AppKeyAccessRead, true)
		if err != nil {
			return fmt.Errorf("app key is no longer authorized: %w", err)
		}
		if origin.IsMCP() {
			if err := s.appKeys.CheckMCP(ctx, key.Issuer, key.Subject); err != nil {
				return fmt.Errorf("MCP capability is no longer authorized: %w", err)
			}
		}
	}
	if (sessionID != nil && *sessionID != uuid.Nil) || (appKeyID != nil && *appKeyID != uuid.Nil) {
		open, err := s.repos.Groups.ExportWindowOpen(ctx, gid, time.Now())
		if err != nil {
			return fmt.Errorf("collection export window could not be verified: %w", err)
		}
		if !open {
			return fmt.Errorf("collection export window has ended: %w", ErrExportWindowEnded)
		}
	}
	return nil
}

// deleteArtifact removes a produced export zip that no row will reference.
func (s *ExportService) deleteArtifact(ctx context.Context, artifactPath string) {
	bucket, err := blob.OpenBucket(ctx, s.repos.Attachments.GetConnString())
	if err != nil {
		log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("export cleanup: failed to open bucket")
		return
	}
	defer func() { _ = bucket.Close() }()
	if err := bucket.Delete(ctx, s.repos.Attachments.GetFullPath(artifactPath)); err != nil &&
		gcerrors.Code(err) != gcerrors.NotFound {
		log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("export cleanup: failed to delete orphaned artifact")
	}
}

// startHeartbeat refreshes the running row until the returned stop function is
// called. It keeps a long build from being mistaken for abandoned work.
func (s *ExportService) startHeartbeat(ctx context.Context, gid, exportID uuid.UUID) func() {
	heartbeatCtx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(exportHeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatCtx.Done():
				return
			case <-ticker.C:
				if err := s.repos.Exports.TouchRunning(heartbeatCtx, gid, exportID); err != nil && !ent.IsNotFound(err) {
					log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Stringer("export_id", exportID).Msg("export worker: heartbeat failed")
				}
			}
		}
	}()
	return cancel
}

// wakeWorker nudges an idle worker without blocking. A full buffer already
// guarantees that some worker will look at the queue.
func (s *ExportService) wakeWorker() {
	if s.wake == nil {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// buildArtifact does the actual zip generation: dump every group-scoped
// table to JSON, copy attachment blobs, write manifest, upload to blob
// storage. Returns the blob key and total size.
func (s *ExportService) buildArtifact(ctx context.Context, exportID, gid uuid.UUID) (string, int64, error) {
	tmp, err := os.CreateTemp("", fmt.Sprintf("homebox-export-%s-*.zip", exportID))
	if err != nil {
		return "", 0, fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	zw := zip.NewWriter(tmp)

	counts := make(map[string]int)
	dbSql := s.db.Sql()
	for i, spec := range exportTables {
		rows, err := dumpTable(ctx, dbSql, s.dialect, spec, gid)
		if err != nil {
			_ = zw.Close()
			return "", 0, fmt.Errorf("dump %s: %w", spec.name, err)
		}
		counts[spec.name] = len(rows)

		w, err := zw.Create(spec.name + ".json")
		if err != nil {
			_ = zw.Close()
			return "", 0, fmt.Errorf("zip create %s.json: %w", spec.name, err)
		}
		enc := json.NewEncoder(w)
		if err := enc.Encode(rows); err != nil {
			_ = zw.Close()
			return "", 0, fmt.Errorf("zip encode %s.json: %w", spec.name, err)
		}

		// Coarse-grained progress: 0..80% spans the table dumps, 80..95% the
		// attachment copies, 95..100% the upload.
		pct := int(float64(i+1) / float64(len(exportTables)) * 80)
		_ = s.repos.Exports.SetProgress(ctx, gid, exportID, pct)
	}

	// Copy attachment blobs into the zip.
	if err := s.copyAttachmentBlobs(ctx, zw, gid); err != nil {
		_ = zw.Close()
		return "", 0, fmt.Errorf("copy attachments: %w", err)
	}
	_ = s.repos.Exports.SetProgress(ctx, gid, exportID, 95)

	// Manifest last so we know the counts.
	mf := Manifest{
		SchemaVersion: ExportSchemaVersion,
		ExportedAt:    time.Now().UTC(),
		GroupID:       gid,
		Counts:        counts,
	}
	mw, err := zw.Create(manifestFile)
	if err != nil {
		_ = zw.Close()
		return "", 0, fmt.Errorf("zip create manifest: %w", err)
	}
	if err := json.NewEncoder(mw).Encode(mf); err != nil {
		_ = zw.Close()
		return "", 0, fmt.Errorf("zip encode manifest: %w", err)
	}

	if err := zw.Close(); err != nil {
		return "", 0, fmt.Errorf("zip close: %w", err)
	}

	// Upload to blob storage.
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return "", 0, fmt.Errorf("seek temp: %w", err)
	}
	stat, err := tmp.Stat()
	if err != nil {
		return "", 0, fmt.Errorf("stat temp: %w", err)
	}
	size := stat.Size()

	artifactPath := exportArtifactPath(gid, exportID)
	bucket, err := blob.OpenBucket(ctx, s.repos.Attachments.GetConnString())
	if err != nil {
		return "", 0, fmt.Errorf("open bucket: %w", err)
	}
	defer func() { _ = bucket.Close() }()

	bw, err := bucket.NewWriter(ctx, s.repos.Attachments.GetFullPath(artifactPath), &blob.WriterOptions{
		ContentType: "application/zip",
	})
	if err != nil {
		return "", 0, fmt.Errorf("blob writer: %w", err)
	}
	if _, err := io.Copy(bw, tmp); err != nil {
		_ = bw.Close()
		return "", 0, fmt.Errorf("blob copy: %w", err)
	}
	if err := bw.Close(); err != nil {
		return "", 0, fmt.Errorf("blob close: %w", err)
	}

	return artifactPath, size, nil
}

// copyAttachmentBlobs streams every attachment blob in the group — including
// thumbnail rows — into the zip under attachments/{attachment_id}. Lookup on
// the import side uses the file's stem (the attachment UUID) via the id map.
//
// Reuses the attachments tableSpec scope so the row dump and the blob copy
// can never disagree about which attachments belong to the group.
func (s *ExportService) copyAttachmentBlobs(ctx context.Context, zw *zip.Writer, gid uuid.UUID) error {
	var spec tableSpec
	for _, t := range exportTables {
		if t.name == "attachments" {
			spec = t
			break
		}
	}

	q := "SELECT id, path FROM attachments WHERE " + rebindPlaceholders(spec.scope, s.dialect)
	args := make([]any, 0, strings.Count(spec.scope, "?"))
	for i := 0; i < cap(args); i++ {
		args = append(args, gid.String())
	}
	rows, err := s.db.Sql().QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	type attRef struct{ id, path string }
	var refs []attRef
	for rows.Next() {
		var id, path string
		if err := rows.Scan(&id, &path); err != nil {
			return err
		}
		if path == "" {
			continue
		}
		refs = append(refs, attRef{id: id, path: path})
	}
	if err := rows.Err(); err != nil {
		return err
	}

	bucket, err := blob.OpenBucket(ctx, s.repos.Attachments.GetConnString())
	if err != nil {
		return err
	}
	defer func() { _ = bucket.Close() }()

	for _, ref := range refs {
		r, err := bucket.NewReader(ctx, s.repos.Attachments.GetFullPath(ref.path), nil)
		if err != nil {
			// Don't fail the whole export for one missing blob; just skip it.
			// On import the attachment row will exist but the blob won't —
			// same end state as a thumbnail-generation failure today.
			log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("export: attachment blob missing, skipping")
			continue
		}
		w, err := zw.Create(attachmentsDir + ref.id)
		if err != nil {
			_ = r.Close()
			return err
		}
		if _, err := io.Copy(w, r); err != nil {
			_ = r.Close()
			return err
		}
		_ = r.Close()
	}
	return nil
}

// openTopic returns the long-lived publisher topic for name, opening and
// caching it on first use. The topic is reused across publishes and stays
// open for the process lifetime — see the topics field doc for why a
// per-publish Shutdown must not be reintroduced here.
func (s *ExportService) openTopic(ctx context.Context, name string) (*pubsub.Topic, error) {
	s.topicsMu.Lock()
	defer s.topicsMu.Unlock()
	if topic, ok := s.topics[name]; ok {
		return topic, nil
	}
	conn, err := utils.GenerateSubPubConn(s.pubSubConn, name)
	if err != nil {
		return nil, err
	}
	topic, err := pubsub.OpenTopic(ctx, conn)
	if err != nil {
		return nil, err
	}
	if s.topics == nil {
		s.topics = make(map[string]*pubsub.Topic)
	}
	s.topics[name] = topic
	return topic, nil
}

// Shutdown flushes and closes every cached publisher topic. It is called
// once from the app's graceful-shutdown path; publishes after Shutdown
// would reopen topics, so it must only run at service teardown.
func (s *ExportService) Shutdown(ctx context.Context) error {
	s.topicsMu.Lock()
	defer s.topicsMu.Unlock()
	var errs []error
	for name, topic := range s.topics {
		if err := topic.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("shutdown topic %q: %w", name, err))
		}
	}
	s.topics = nil
	return errors.Join(errs...)
}

// publishImportJob sends a message on the import topic. The worker loads
// the tracked import row by importID, reads the staged upload from blob
// storage at the row's artifact_path, unzips, restores into the group
// identified by gid, then deletes the staged upload.
func (s *ExportService) publishImportJob(ctx context.Context, gid, userID, importID uuid.UUID) error {
	topic, err := s.openTopic(ctx, TopicCollectionImport)
	if err != nil {
		return err
	}
	return topic.Send(ctx, &pubsub.Message{
		Body: []byte("collection_import:" + gid.String()),
		Metadata: map[string]string{
			"group_id":  gid.String(),
			"user_id":   userID.String(),
			"import_id": importID.String(),
		},
	})
}

func (s *ExportService) publishMutation(gid uuid.UUID) {
	if s.bus != nil {
		s.bus.Publish(eventbus.EventExportMutation, eventbus.GroupMutationEvent{GID: gid})
	}
}

// dumpTable runs SELECT * for spec.scope and returns each row as a JSON-
// friendly map. UUIDs and JSON-blob columns come back from sqlite as []byte;
// we coerce to string here so json.Marshal does the right thing.
//
// Scope clauses may contain multiple ? placeholders (e.g. for an OR-of-
// subqueries). Each placeholder is filled with the same gid — none of the
// existing scopes need to vary by placeholder.
func dumpTable(ctx context.Context, db *sql.DB, dialect string, spec tableSpec, gid uuid.UUID) ([]map[string]any, error) {
	q := "SELECT * FROM " + spec.name
	var args []any
	if spec.scope != "" {
		q += " WHERE " + rebindPlaceholders(spec.scope, dialect)
		for i := 0; i < strings.Count(spec.scope, "?"); i++ {
			args = append(args, gid.String())
		}
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	out := make([]map[string]any, 0)
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, col := range cols {
			row[col] = normalizeScan(vals[i])
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// normalizeScan converts driver-returned values into JSON-marshallable
// shapes. The two big ones: []byte (UUIDs and JSON blobs in sqlite) becomes
// string, and time.Time stays as time.Time so json.Marshal renders RFC3339.
func normalizeScan(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	default:
		return v
	}
}

// rebindPlaceholders rewrites "?" to "$1", "$2", … for postgres. SQLite uses
// "?" natively. Assumes scope clauses use a single placeholder per occurrence.
func rebindPlaceholders(s, dialect string) string {
	if dialect != dialectPostgres {
		return s
	}
	var b strings.Builder
	n := 0
	for _, ch := range s {
		if ch == '?' {
			n++
			fmt.Fprintf(&b, "$%d", n)
			continue
		}
		b.WriteRune(ch)
	}
	return b.String()
}

// =============================================================================
// Import path
// =============================================================================

// RunImport is invoked by the pubsub subscriber when an import job message
// is received. It loads the tracked import row, validates the staged
// upload, asserts the destination group is empty, and replays every row.
// Status/progress on the row drives the polling UI on the frontend.
func (s *ExportService) RunImport(ctx context.Context, gid, userID, importID uuid.UUID) {
	ctx, span := otel.Tracer("services").Start(ctx, "ExportService.RunImport")
	defer span.End()

	row, err := s.repos.Exports.Get(ctx, gid, importID)
	if err != nil {
		log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Stringer("import_id", importID).Stringer("gid", gid).Msg("import job: row not found or wrong group")
		return
	}
	if row.Kind != "import" {
		log.Error().Str("event", oplog.EventBackgroundExport).Stringer("import_id", importID).Str("kind", row.Kind).Msg("import job: row is not an import, refusing")
		return
	}
	if row.Status != "pending" {
		log.Warn().Str("event", oplog.EventBackgroundExport).Stringer("import_id", importID).Str("status", row.Status).Msg("import job: not pending, skipping")
		return
	}
	uploadKey := row.ArtifactPath

	// Hard scope check: refuse anything that doesn't live under the caller's
	// group prefix. Defence in depth — the handler already enforced this.
	prefix := gid.String() + "/imports/"
	if !strings.HasPrefix(uploadKey, prefix) {
		log.Error().Str("event", oplog.EventBackgroundExport).Stringer("gid", gid).Str("code", "upload_key_outside_prefix").Msg("import job: upload key outside group prefix, refusing")
		_ = s.repos.Exports.SetFailed(ctx, gid, importID, "upload outside group prefix")
		s.publishImportFinished(gid)
		return
	}

	// Recheck the recorded origin and collection before doing any work. A job
	// admitted before a restore, closure, role change or session revocation
	// must not apply its archive.
	if accessErr := s.importOriginAccessError(ctx, gid, userID, row); accessErr != nil {
		log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(accessErr)).Stringer("import_id", importID).Msg("import job: origin no longer authorized")
		_ = s.repos.Exports.SetFailed(ctx, gid, importID, accessErr.Error())
		if err := s.deleteUpload(ctx, uploadKey); err != nil {
			log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("import job: failed to clean refused staging upload")
		}
		s.publishImportFinished(gid)
		return
	}

	if err := s.repos.Exports.SetRunning(ctx, gid, importID); err != nil {
		log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Stringer("import_id", importID).Msg("import job: failed to mark running")
		return
	}
	s.publishImportFinished(gid)

	if err := s.runImport(ctx, gid, userID, importID, uploadKey, row.PreserveIDs); err != nil {
		log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Stringer("gid", gid).Msg("import job: failed")
		_ = s.repos.Exports.SetFailed(ctx, gid, importID, err.Error())
	} else {
		// On success the upload zip has been fully restored; keep the row
		// size_bytes (set when the upload was staged) and just flip status.
		if err := s.repos.Exports.SetCompleted(ctx, gid, importID, uploadKey, row.SizeBytes); err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Stringer("import_id", importID).Msg("import job: failed to mark completed")
		}
	}

	// Cleanup the staging blob whether the import succeeded or not — keeping
	// it around just lets a second delivery race against the populated DB.
	if err := s.deleteUpload(ctx, uploadKey); err != nil {
		log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("import job: failed to clean staging upload")
	}

	s.publishImportFinished(gid)
}

// importOriginAccessError rechecks the rights a queued hosted import needs
// before the worker applies it. The restore write gate closes all writes; MCP
// import stays refused; an App key must still be active with write access and
// current account admission; a hosted session must still be authorized and its
// actor must still own the collection, which must still be open for ordinary
// use. A hosted row without a recorded session or App key still requires the
// job actor to own a usable collection.
func (s *ExportService) importOriginAccessError(ctx context.Context, gid, userID uuid.UUID, row repo.ExportOut) error {
	if !s.writesAllowed() {
		return fmt.Errorf("collection writes are closed until restore reconciliation: %w", ErrRestoreWritesClosed)
	}
	switch row.Origin {
	case "", repo.ExportOriginREST:
	case repo.ExportOriginMCP:
		return fmt.Errorf("MCP import is not enabled: %w", ErrAppKeyForbidden)
	default:
		return fmt.Errorf("import origin %q is not recognized", row.Origin)
	}

	actorID := userID
	sessionID := row.SessionID
	if sessionID != nil && *sessionID != uuid.Nil {
		session, err := s.verifyHostedSession(ctx, *sessionID)
		if err != nil {
			return err
		}
		if userID != uuid.Nil && session.UserID != userID {
			return fmt.Errorf("import actor does not match the recorded session: %w", ErrHostedSessionRevoked)
		}
		actorID = session.UserID
	}
	if row.AppKeyID != nil && *row.AppKeyID != uuid.Nil {
		if s.appKeys == nil {
			return fmt.Errorf("app key status could not be verified: %w", ErrAppKeyUnavailable)
		}
		// The background recheck must refresh account admission, not rely on
		// any cached positive answer from the request that queued the job.
		recheckAccount := true
		key, err := s.appKeys.AuthorizeActive(ctx, *row.AppKeyID, &gid, repo.AppKeyAccessWrite, recheckAccount)
		if err != nil {
			return fmt.Errorf("app key is no longer authorized: %w", err)
		}
		if actorID != uuid.Nil && actorID != key.UserID {
			return fmt.Errorf("import actor does not match the recorded app key: %w", ErrAppKeyForbidden)
		}
		actorID = key.UserID
	}
	collection, err := s.repos.Groups.GroupByID(ctx, gid)
	if err != nil {
		return fmt.Errorf("collection could not be verified: %w", err)
	}
	if !collection.Hosted {
		return nil
	}
	if actorID == uuid.Nil {
		return fmt.Errorf("import actor could not be verified: %w", ErrHostedSessionUnverified)
	}
	owner, err := s.repos.Groups.IsOwnerOf(ctx, actorID, gid)
	if err != nil {
		return fmt.Errorf("collection ownership could not be verified: %w", err)
	}
	if !owner {
		return fmt.Errorf("only group owners can import")
	}
	usable, err := s.repos.Groups.HostedCollectionUsable(ctx, gid)
	if err != nil {
		return fmt.Errorf("collection access could not be verified: %w", err)
	}
	if !usable {
		return fmt.Errorf("collection is no longer available for ordinary use: %w", repo.ErrCollectionUnavailable)
	}
	return nil
}

func (s *ExportService) runImport(ctx context.Context, gid, userID, importID uuid.UUID, uploadKey string, preserveIDs bool) error {
	ctx = s.importHistoryContext(ctx, userID)
	// setProgress is best-effort: a failed status update is logged but never
	// aborts the import itself — progress is observability, not correctness.
	setProgress := func(pct int) {
		if err := s.repos.Exports.SetProgress(ctx, gid, importID, pct); err != nil {
			log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Stringer("import_id", importID).Int("pct", pct).Msg("import job: failed to update progress")
		}
		s.publishImportFinished(gid)
	}

	// Precondition: no items (non-location entities) in this group. Default
	// seeded locations/tags/entity_types are fine; we wipe them below before
	// restoring.
	ready, err := s.IsGroupReadyForImport(ctx, gid)
	if err != nil {
		return fmt.Errorf("import precondition: %w", err)
	}
	if !ready {
		return errors.New("import requires a collection with no items")
	}

	// Stream the upload to a temp file so we can use archive/zip's seek API.
	bucket, err := blob.OpenBucket(ctx, s.repos.Attachments.GetConnString())
	if err != nil {
		return fmt.Errorf("open bucket: %w", err)
	}
	defer func() { _ = bucket.Close() }()

	r, err := bucket.NewReader(ctx, s.repos.Attachments.GetFullPath(uploadKey), nil)
	if err != nil {
		return fmt.Errorf("open upload: %w", err)
	}
	defer func() { _ = r.Close() }()

	tmp, err := os.CreateTemp("", "homebox-import-*.zip")
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()
	size, err := io.Copy(tmp, r)
	if err != nil {
		return fmt.Errorf("download upload: %w", err)
	}

	zr, err := zip.NewReader(tmp, size)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}

	if err := enforceZipUncompressedLimit(zr, size); err != nil {
		return err
	}

	mf, err := readManifest(zr)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	if mf.SchemaVersion != ExportSchemaVersion {
		return fmt.Errorf("unsupported schema version %d (this server expects %d)", mf.SchemaVersion, ExportSchemaVersion)
	}
	// Progress budget: 0–5% download + manifest, ~5–80% reserved for the DB
	// phase (reported once after commit because intermediate setProgress
	// calls would deadlock on SQLite — the write tx holds the single
	// writer lock and ent's pool can't take it), 80–95% per-file blob
	// restore, 95–100% finalization.
	setProgress(5)

	// All DB work — the seed wipe, every row insert, and the deferred FK
	// patches — runs in a single tx so the group never sits in a half-imported
	// state. If anything below fails, the deferred Rollback unwinds the wipe
	// too. Blob uploads and bus notifications run only after Commit because
	// (a) blobs are not transactional, and (b) restoreAttachmentBlobs needs to
	// look up rows via the ent client, which uses its own pool and would not
	// see uncommitted writes under Postgres READ COMMITTED.
	tx, err := s.db.Sql().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin import tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Wipe the seeded defaults (locations, tags, entity_types, notifiers,
	// etc.) so the imported collection isn't mixed with the auto-created
	// starter content. The empty-group precondition above guarantees this is
	// safe — there are no user-created items to lose.
	if err := wipeGroup(ctx, tx, s.dialect, gid); err != nil {
		return fmt.Errorf("wipe before import: %w", err)
	}

	idMap, err := s.replayImportRows(ctx, tx, zr, gid, userID, mf.GroupID, preserveIDs)
	if err != nil {
		return err
	}
	if err := s.recordImportedEntityHistory(ctx, tx, gid); err != nil {
		return fmt.Errorf("record imported entity history: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit import: %w", err)
	}
	setProgress(80)

	// Restore attachment blobs. The zip names them attachments/{old_uuid};
	// look up the new attachment row through the id map. Must run post-commit
	// because the lookup goes through the ent client, which uses a different
	// connection than our tx.
	blobProgress := func(done, total int) {
		if total <= 0 {
			return
		}
		setProgress(80 + int(float64(done)/float64(total)*15))
	}
	blobSizes, err := s.restoreAttachmentBlobs(ctx, zr, idMap["attachments"], blobProgress)
	if err != nil {
		s.rollbackImportedGroup(ctx, gid, "blob restore failed")
		return fmt.Errorf("restore attachments: %w", err)
	}
	if err := s.repos.Attachments.RecordImportedAttachmentAccounting(ctx, gid, blobSizes); err != nil {
		s.rollbackImportedGroup(ctx, gid, "attachment accounting failed")
		return fmt.Errorf("account imported attachments: %w", err)
	}
	setProgress(95)

	// Notify the frontend that lots of things just appeared.
	if s.bus != nil {
		s.bus.Publish(eventbus.EventEntityMutation, eventbus.GroupMutationEvent{GID: gid})
		s.bus.Publish(eventbus.EventTagMutation, eventbus.GroupMutationEvent{GID: gid})
	}
	return nil
}

func (s *ExportService) importHistoryContext(ctx context.Context, userID uuid.UUID) context.Context {
	user := UseUserCtx(ctx)
	if user == nil && userID != uuid.Nil {
		if loaded, err := s.repos.Users.GetOneID(ctx, userID); err == nil {
			user = &loaded
		}
	}
	var appKeyID uuid.UUID
	if key := UseAppKeyCtx(ctx); key != nil {
		appKeyID = key.ID
	}
	return withHistoryActor(ctx, user, appKeyID, repo.HistorySourceImport)
}

// restoreAttachmentBlobs iterates attachments/* in the zip and writes each
// file to blob storage at the path recorded on the matching attachment row.
// Filenames in the zip use the source-side attachment UUID; idMap translates
// to the new UUID assigned during the row import. It returns the measured
// size of every restored blob keyed by the destination attachment ID so the
// accounting pass can record the real file size even for archives (v0.27.1)
// that carry no size_bytes column. The optional onProgress callback is invoked
// after each blob is written so the import row's progress field stays current
// during what can be the slowest phase of a restore.
func (s *ExportService) restoreAttachmentBlobs(ctx context.Context, zr *zip.Reader, idMap map[string]string, onProgress func(done, total int)) (map[uuid.UUID]int64, error) {
	bucket, err := blob.OpenBucket(ctx, s.repos.Attachments.GetConnString())
	if err != nil {
		return nil, err
	}
	defer func() { _ = bucket.Close() }()

	// Pre-count blob entries so onProgress can report a meaningful ratio.
	total := 0
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, attachmentsDir) && !f.FileInfo().IsDir() {
			total++
		}
	}
	sizes := make(map[uuid.UUID]int64)
	done := 0

	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, attachmentsDir) || f.FileInfo().IsDir() {
			continue
		}
		oldIDStr := strings.TrimPrefix(f.Name, attachmentsDir)
		newIDStr, ok := idMap[oldIDStr]
		if !ok {
			if parsed, parseErr := uuid.Parse(oldIDStr); parseErr == nil {
				newIDStr, ok = idMap[parsed.String()]
			}
		}
		if !ok {
			log.Warn().Str("event", oplog.EventBackgroundExport).Str("code", "attachment_missing_for_blob").Msg("import: no attachment row matches blob, skipping")
			continue
		}
		id, err := uuid.Parse(newIDStr)
		if err != nil {
			log.Warn().Str("event", oplog.EventBackgroundExport).Str("code", "invalid_attachment_id").Msg("import: remapped attachment id is not a uuid")
			continue
		}
		att, err := s.db.Attachment.Get(ctx, id)
		if err != nil {
			log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Stringer("attachment_id", id).Msg("import: attachment row missing for blob")
			continue
		}
		zf, err := f.Open()
		if err != nil {
			return nil, err
		}
		w, err := bucket.NewWriter(ctx, s.repos.Attachments.GetFullPath(att.Path), &blob.WriterOptions{
			ContentType: att.MimeType,
		})
		if err != nil {
			_ = zf.Close()
			return nil, err
		}
		written, err := io.Copy(w, zf)
		if err != nil {
			_ = w.Close()
			_ = zf.Close()
			return nil, err
		}
		if err := w.Close(); err != nil {
			_ = zf.Close()
			return nil, err
		}
		_ = zf.Close()
		sizes[id] = written
		done++
		if onProgress != nil {
			onProgress(done, total)
		}
	}
	return sizes, nil
}

// rollbackImportedGroup undoes the post-commit import phase. The row tx is
// already committed, so a failed blob restore or accounting write leaves rows
// that would block any retry (IsGroupReadyForImport rejects non-empty groups).
// Wipe the freshly-imported rows so the group goes back to its pre-import
// state. Successfully uploaded blobs are left on disk; on retry the same
// content hashes write to the same paths.
func (s *ExportService) rollbackImportedGroup(ctx context.Context, gid uuid.UUID, cause string) {
	if werr := wipeGroup(ctx, s.db.Sql(), s.dialect, gid); werr != nil {
		log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(werr)).Stringer("gid", gid).Str("cause", cause).Msg("import job: rollback wipe failed; group left in partially imported state")
		return
	}
	// The initial wipe leaves attachment_bytes untouched, and an accounting
	// failure may have committed ambiguously. Reset the counter so a retry
	// starts from the group's pre-import usage.
	if uerr := s.repos.Attachments.ResetCollectionAttachmentBytes(ctx, gid); uerr != nil {
		log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(uerr)).Stringer("gid", gid).Str("cause", cause).Msg("import job: rollback failed to reset collection attachment accounting")
	}
}

// deleteUpload removes the staged import zip from blob storage.
func (s *ExportService) deleteUpload(ctx context.Context, uploadKey string) error {
	bucket, err := blob.OpenBucket(ctx, s.repos.Attachments.GetConnString())
	if err != nil {
		return err
	}
	defer func() { _ = bucket.Close() }()
	return bucket.Delete(ctx, s.repos.Attachments.GetFullPath(uploadKey))
}

func (s *ExportService) publishImportFinished(gid uuid.UUID) {
	if s.bus != nil {
		s.bus.Publish(eventbus.EventImportMutation, eventbus.GroupMutationEvent{GID: gid})
	}
}

// readManifest pulls and parses manifest.json out of the zip.
func readManifest(zr *zip.Reader) (Manifest, error) {
	var mf Manifest
	for _, f := range zr.File {
		if f.Name != manifestFile {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return mf, err
		}
		defer func() { _ = r.Close() }()
		return mf, json.NewDecoder(r).Decode(&mf)
	}
	return mf, errors.New("manifest.json missing from zip")
}

// readTableJSON loads a single table file from the zip, tolerating its
// absence (returns an empty slice — exports may legitimately omit a table
// with zero rows in future versions).
func readTableJSON(zr *zip.Reader, name string) ([]map[string]any, error) {
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer func() { _ = r.Close() }()
		var out []map[string]any
		if err := json.NewDecoder(r).Decode(&out); err != nil {
			return nil, err
		}
		return out, nil
	}
	return nil, nil
}

// sqlExecer is the minimal interface used by the import path so the same
// helpers work against a *sql.DB (auto-commit) and a *sql.Tx (transactional
// import). Both stdlib types implement ExecContext with this signature.
type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// sqlQuerier is the read-side counterpart of sqlExecer, used to introspect the
// destination schema before replaying rows into it.
type sqlQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// boolColumns returns the columns of table that the destination database
// stores as booleans.
//
// Exports are portable across engines and sqlite has no native boolean type:
// it returns int64 0/1 for a BOOLEAN column, which marshals to JSON as 0/1 and
// unmarshals back into a float64. Handing that number to a postgres bool
// column fails outright ("unable to encode 0 into binary format for bool
// (OID 16)"), so a sqlite-sourced backup could never be restored into
// postgres. Normalizing on the import side rather than in the dump means the
// export zips users already hold are repaired too.
func boolColumns(ctx context.Context, db sqlQuerier, dialect, table string) (map[string]struct{}, error) {
	if !isValidSQLIdent(table) {
		return nil, fmt.Errorf("invalid table identifier %q", table)
	}

	query := `SELECT name FROM pragma_table_info(?) WHERE lower(type) IN ('bool', 'boolean')`
	if dialect == dialectPostgres {
		query = `SELECT column_name FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = $1 AND data_type = 'boolean'`
	}

	rows, err := db.QueryContext(ctx, query, table)
	if err != nil {
		return nil, fmt.Errorf("introspect bool columns on %q: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	cols := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("introspect bool columns on %q: %w", table, err)
		}
		cols[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("introspect bool columns on %q: %w", table, err)
	}
	return cols, nil
}

// fkColumns returns the columns of table that participate in a foreign-key
// constraint on the destination database. The import uses this to make sure
// every FK column a row carries is one the tableSpec knows how to remap; see
// rejectUnmappedFKColumns.
func fkColumns(ctx context.Context, db sqlQuerier, dialect, table string) (map[string]struct{}, error) {
	if !isValidSQLIdent(table) {
		return nil, fmt.Errorf("invalid table identifier %q", table)
	}

	query := `SELECT "from" FROM pragma_foreign_key_list(?)`
	if dialect == dialectPostgres {
		query = `SELECT kcu.column_name
			FROM information_schema.table_constraints tc
			JOIN information_schema.key_column_usage kcu
			  ON kcu.constraint_name = tc.constraint_name
			 AND kcu.constraint_schema = tc.constraint_schema
			 AND kcu.table_name = tc.table_name
			WHERE tc.constraint_type = 'FOREIGN KEY'
			  AND tc.table_schema = current_schema()
			  AND tc.table_name = $1`
	}

	rows, err := db.QueryContext(ctx, query, table)
	if err != nil {
		return nil, fmt.Errorf("introspect foreign keys on %q: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	cols := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("introspect foreign keys on %q: %w", table, err)
		}
		cols[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("introspect foreign keys on %q: %w", table, err)
	}
	return cols, nil
}

// primaryKeyColumns returns the table's primary-key columns in key order.
// Unlike tableSpec.pkCol (used when remapping single-column IDs), this
// introspects the destination schema so composite keys such as
// tag_entities(tag_id, entity_id) are checked as a whole pair on collision.
func primaryKeyColumns(ctx context.Context, db sqlQuerier, dialect, table string) ([]string, error) {
	if !isValidSQLIdent(table) {
		return nil, fmt.Errorf("invalid table identifier %q", table)
	}

	query := `SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk`
	if dialect == dialectPostgres {
		query = `SELECT kcu.column_name
			FROM information_schema.table_constraints tc
			JOIN information_schema.key_column_usage kcu
			  ON kcu.constraint_name = tc.constraint_name
			 AND kcu.constraint_schema = tc.constraint_schema
			 AND kcu.table_name = tc.table_name
			WHERE tc.constraint_type = 'PRIMARY KEY'
			  AND tc.table_schema = current_schema()
			  AND tc.table_name = $1
			ORDER BY kcu.ordinal_position`
	}

	rows, err := db.QueryContext(ctx, query, table)
	if err != nil {
		return nil, fmt.Errorf("introspect primary key on %q: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	cols := make([]string, 0, 1)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("introspect primary key on %q: %w", table, err)
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("introspect primary key on %q: %w", table, err)
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("introspect primary key on %q: table has no primary key", table)
	}
	return cols, nil
}

// checkPreservedPKCollision rejects a preserved row when the same primary key
// already exists in table. The caller runs this inside the import transaction
// after the target collection has been wiped, so any existing row belongs to
// another collection; an earlier inserted row of the same archive also
// matches. The error names the table and value(s) so the failed import row is
// actionable without parsing a driver constraint message.
func checkPreservedPKCollision(ctx context.Context, db sqlQuerier, dialect, table string, pkCols []string, row map[string]any) error {
	predicates := make([]string, len(pkCols))
	args := make([]any, len(pkCols))
	values := make([]string, len(pkCols))
	for i, col := range pkCols {
		v, ok := row[col]
		if !ok || v == nil || fmt.Sprint(v) == "" {
			return fmt.Errorf("preserved primary key collision check on %q: column %q is missing", table, col)
		}
		predicates[i] = quoteIdent(dialect, col) + " = " + placeholder(dialect, i+1)
		args[i] = v
		values[i] = fmt.Sprint(v)
	}

	query := "SELECT 1 FROM " + quoteIdent(dialect, table) +
		" WHERE " + strings.Join(predicates, " AND ") + " LIMIT 1"
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("check primary key collision on %q: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	if rows.Next() {
		if len(pkCols) == 1 {
			return fmt.Errorf("preserved primary key collision in table %q: %s=%q already exists",
				table, pkCols[0], values[0])
		}
		quotedValues := make([]string, len(values))
		for i, value := range values {
			quotedValues[i] = strconv.Quote(value)
		}
		return fmt.Errorf("preserved primary key collision in table %q: (%s)=(%s) already exists",
			table, strings.Join(pkCols, ", "), strings.Join(quotedValues, ", "))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("check primary key collision on %q: %w", table, err)
	}
	return nil
}

// rejectUnmappedFKColumns fails if row carries a non-null value in a
// foreign-key column that the tableSpec does not remap. insertRow turns
// every JSON key into a column, so without this check a crafted archive
// could set e.g. entities.entity_location_entities to a UUID owned by
// another group and the id-only FK constraint would accept it.
func rejectUnmappedFKColumns(row map[string]any, table string, dbFKCols, knownFKCols map[string]struct{}) error {
	for col := range dbFKCols {
		if _, known := knownFKCols[col]; known {
			continue
		}
		v, present := row[col]
		if !present || v == nil || v == "" {
			continue
		}
		return fmt.Errorf("insert %s: foreign key column %q is not supported by this import and cannot be set", table, col)
	}
	return nil
}

// coerceBoolColumns rewrites the boolean-typed entries of row in place so the
// driver is handed a real bool regardless of how the source engine encoded it.
func coerceBoolColumns(row map[string]any, boolCols map[string]struct{}) error {
	for col := range boolCols {
		v, ok := row[col]
		if !ok || v == nil {
			continue
		}
		b, err := valueToBool(v)
		if err != nil {
			return fmt.Errorf("column %q: %w", col, err)
		}
		row[col] = b
	}
	return nil
}

// valueToBool converts a JSON-decoded export value into a bool. Numbers follow
// the sqlite convention (0 false, anything else true); strings cover engines
// and hand-edited exports that render booleans as "true"/"f"/"1".
func valueToBool(v any) (bool, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case float64:
		return x != 0, nil
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return false, fmt.Errorf("cannot interpret %q as a boolean", x.String())
		}
		return f != 0, nil
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(x))
		if err != nil {
			return false, fmt.Errorf("cannot interpret %q as a boolean", x)
		}
		return b, nil
	default:
		return false, fmt.Errorf("cannot interpret %T as a boolean", v)
	}
}

// insertRow builds and runs an INSERT for one row's worth of column-value
// pairs. Self-maintaining: every JSON key becomes a column.
func insertRow(ctx context.Context, db sqlExecer, dialect, table string, row map[string]any) error {
	if len(row) == 0 {
		return nil
	}
	// Reject any attacker-shaped identifiers before they reach the SQL
	// builder. Column names flow from JSON keys in an attacker-controlled
	// zip; quoteIdent also escapes embedded quotes, but rejecting up front
	// gives a clear error and keeps the SQL we generate trivial to audit.
	if !isValidSQLIdent(table) {
		return fmt.Errorf("invalid table identifier %q", table)
	}
	cols := make([]string, 0, len(row))
	for k := range row {
		if !isValidSQLIdent(k) {
			return fmt.Errorf("invalid column identifier %q on table %q", k, table)
		}
		cols = append(cols, k)
	}
	// Stable column order so generated SQL is deterministic in tests/logs.
	sortStrings(cols)

	args := make([]any, 0, len(cols))
	placeholders := make([]string, 0, len(cols))
	for i, c := range cols {
		args = append(args, row[c])
		placeholders = append(placeholders, placeholder(dialect, i+1))
	}

	q := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		quoteIdent(dialect, table),
		joinQuoted(dialect, cols),
		strings.Join(placeholders, ", "),
	)
	_, err := db.ExecContext(ctx, q, args...)
	return err
}

// placeholder returns the dialect-specific positional placeholder.
func placeholder(dialect string, n int) string {
	if dialect == dialectPostgres {
		return fmt.Sprintf("$%d", n)
	}
	return "?"
}

// quoteIdent quotes an identifier. Both supported dialects accept double
// quotes around identifiers — including sqlite for reserved words like
// "primary" on the attachments table. Any embedded double-quote is escaped
// per the SQL standard (and shared dialect behavior) by doubling it, so a
// stray quote can never close the identifier and inject SQL. Callers should
// still validate identifiers via isValidSQLIdent for attacker-supplied input;
// this escape is defence-in-depth, not the primary gate.
func quoteIdent(_ string, ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}

// isValidSQLIdent returns true if s is a syntactically conservative SQL
// identifier: an ASCII letter or underscore followed by letters, digits, or
// underscores. The import path runs JSON map keys through this before they
// are interpolated as column names, so a hostile export zip cannot smuggle
// SQL into a table name or column list. dumpTable populates these keys from
// rows.Columns(), which only ever returns plain identifiers, so every legit
// key satisfies this check.
func isValidSQLIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r == '_':
			// always allowed
		case (r >= '0' && r <= '9') && i > 0:
			// digits allowed anywhere except the first character
		default:
			return false
		}
	}
	return true
}

func joinQuoted(dialect string, cols []string) string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = quoteIdent(dialect, c)
	}
	return strings.Join(out, ", ")
}

// rewriteBlobPath swaps the leading "{srcGid}/" segment of an attachment's
// blob key for "{dstGid}/". Anything else (including paths without that
// prefix) is returned unchanged so we never mangle data that happens to
// already point at the destination, or paths from a future scheme that
// doesn't lead with the gid.
func rewriteBlobPath(path string, srcGid, dstGid uuid.UUID) string {
	prefix := srcGid.String() + "/"
	if !strings.HasPrefix(path, prefix) {
		return path
	}
	return dstGid.String() + "/" + strings.TrimPrefix(path, prefix)
}

// enforceZipUncompressedLimit rejects zip bombs before any member is opened.
// Legitimate exports compress ~3-10x (JSON tables compress well, attachment
// binaries barely at all); 100x the compressed upload is a generous ceiling
// that still flags any pathological expansion ratio. Both per-entry and
// cumulative caps are checked since either alone is bypassable. The declared
// uncompressed size in the central directory is what attackers control, but
// typical bombs declare accurate-but-tiny per-entry sizes that sum to a huge
// total — the cumulative check is what stops them.
func enforceZipUncompressedLimit(zr *zip.Reader, uploadSize int64) error {
	const maxZipExpansionRatio = 100
	maxUncompressed := uint64(uploadSize) * maxZipExpansionRatio
	var total uint64
	for _, f := range zr.File {
		if f.UncompressedSize64 > maxUncompressed {
			return fmt.Errorf("import rejected: zip entry %q declares uncompressed size %d, exceeds limit %d", f.Name, f.UncompressedSize64, maxUncompressed)
		}
		if f.UncompressedSize64 > maxUncompressed-total {
			return fmt.Errorf("import rejected: zip cumulative uncompressed size exceeds limit %d", maxUncompressed)
		}
		total += f.UncompressedSize64
	}
	return nil
}

type deferredImportUpdate struct {
	table, col, newID, oldFKValue, targetTable string
}

type deferredJSONUpdate struct {
	table, col, newID, targetTable string
	rawValue                       any
}

// importReplay carries the state shared while replaying archive tables into
// one transaction.
type importReplay struct {
	ctx             context.Context
	tx              *sql.Tx
	dialect         string
	gid, userID     uuid.UUID
	srcGroupID      uuid.UUID
	preserveIDs     bool
	idMap           map[string]map[string]string
	deferred        []deferredImportUpdate
	deferredJSON    []deferredJSONUpdate
	processedTables map[string]struct{}
}

// specFKCols is the set of FK columns the spec knows how to remap for each
// table. Any other FK column found on the destination schema is rejected if a
// row carries it: without a remap entry its value would be inserted verbatim
// and could point at another group's row.
func specFKCols(spec tableSpec) map[string]struct{} {
	out := make(map[string]struct{})
	for _, c := range spec.groupCols {
		out[c] = struct{}{}
	}
	for _, c := range spec.userCols {
		out[c] = struct{}{}
	}
	for c := range spec.fkCols {
		out[c] = struct{}{}
	}
	for c := range spec.deferCols {
		out[c] = struct{}{}
	}
	for c := range spec.jsonFKCols {
		out[c] = struct{}{}
	}
	return out
}

// replayImportRows reads each table file from the zip, regenerates every PK
// (or preserves valid source UUIDs when preserveIDs is set), remaps group/user/
// FK columns, rewrites attachment blob paths from the source gid prefix to the
// destination, and inserts the row into tx. Self-referential and
// forward-circular FKs are stashed and patched in a second pass so the first
// INSERT can succeed before the referenced row exists. Returns
// idMap[table][oldID]=newID so the post-commit blob restore can resolve
// attachment file names back to the just-inserted rows. preserveIDs is the
// persisted opt-in mode for retaining original primary keys.
func (s *ExportService) replayImportRows(ctx context.Context, tx *sql.Tx, zr *zip.Reader, gid, userID, srcGroupID uuid.UUID, preserveIDs bool) (map[string]map[string]string, error) {
	r := &importReplay{
		ctx:             ctx,
		tx:              tx,
		dialect:         s.dialect,
		gid:             gid,
		userID:          userID,
		srcGroupID:      srcGroupID,
		preserveIDs:     preserveIDs,
		idMap:           make(map[string]map[string]string),
		processedTables: make(map[string]struct{}, len(exportTables)),
	}
	for _, spec := range exportTables {
		if err := r.replayTable(zr, spec); err != nil {
			return nil, err
		}
	}
	if len(r.deferredJSON) > 0 {
		return nil, fmt.Errorf("JSON foreign-key target was not replayed for %s.%s", r.deferredJSON[0].table, r.deferredJSON[0].col)
	}
	if err := r.applyDeferredFKUpdates(); err != nil {
		return nil, err
	}
	return r.idMap, nil
}

// importedHistoryMaxAncestorDepth bounds the parent-chain walk used to build
// placement snapshots for synthetic imported events.
const importedHistoryMaxAncestorDepth = 64

// importedEntityPlacement carries the destination-side placement data needed
// to synthesize an imported event after the archive rows were replayed.
type importedEntityPlacement struct {
	id                string
	name              string
	parentID          string
	locationOverride  string
	entityTypeID      string
	isLocation        bool
	parent            map[string]any
	effectiveLocation map[string]any
}

// recordImportedEntityHistory inserts one imported event for every entity in
// gid that has no restored history after the archive was replayed. Entities
// whose history came from the archive keep only that history. The events are
// inserted in the import transaction so a failed import leaves none behind.
func (s *ExportService) recordImportedEntityHistory(ctx context.Context, tx *sql.Tx, gid uuid.UUID) error {
	entities, err := loadImportedEntityPlacements(ctx, tx, s.dialect, gid)
	if err != nil {
		return err
	}
	withHistory, err := entitiesWithRestoredHistory(ctx, tx, s.dialect, gid)
	if err != nil {
		return err
	}
	actor := repo.HistoryActorFromContext(ctx)
	occurredAt := time.Now().UTC()
	revisionID := uuid.NewString()
	for _, entity := range entities {
		if _, restored := withHistory[entity.id]; restored {
			continue
		}
		row, err := importedHistoryEventRow(entity, gid, actor, revisionID, occurredAt)
		if err != nil {
			return fmt.Errorf("encode imported history payload for entity %s: %w", entity.id, err)
		}
		if err := insertRow(ctx, tx, s.dialect, "entity_history_events", row); err != nil {
			return fmt.Errorf("insert imported history event for entity %s: %w", entity.id, err)
		}
	}
	return nil
}

// loadImportedEntityPlacements loads the imported entities with their parent
// and effective location snapshots from the destination transaction.
func loadImportedEntityPlacements(ctx context.Context, tx *sql.Tx, dialect string, gid uuid.UUID) ([]importedEntityPlacement, error) {
	locationTypes, err := importedLocationTypeIDs(ctx, tx, dialect, gid)
	if err != nil {
		return nil, err
	}

	query := `SELECT id, name, entity_children, entity_location_entities, entity_type_entities
		FROM entities WHERE group_entities = ` + placeholder(dialect, 1) + ` ORDER BY id`
	rows, err := tx.QueryContext(ctx, query, gid.String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	entities := make([]importedEntityPlacement, 0)
	for rows.Next() {
		var (
			entity               importedEntityPlacement
			parentID, overrideID sql.NullString
		)
		if err := rows.Scan(
			&entity.id,
			&entity.name,
			&parentID,
			&overrideID,
			&entity.entityTypeID,
		); err != nil {
			return nil, err
		}
		entity.parentID = parentID.String
		entity.locationOverride = overrideID.String
		entity.isLocation = locationTypes[entity.entityTypeID]
		entities = append(entities, entity)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	byID := make(map[string]int, len(entities))
	for i := range entities {
		byID[entities[i].id] = i
	}
	for i := range entities {
		entity := &entities[i]
		if parentIndex, ok := byID[entity.parentID]; ok {
			entity.parent = importedHistoryNamedRef(entities[parentIndex].id, entities[parentIndex].name)
		}
		if locationIndex, ok := effectiveImportedLocation(entity, byID, entities); ok {
			entity.effectiveLocation = importedHistoryNamedRef(entities[locationIndex].id, entities[locationIndex].name)
		}
	}
	return entities, nil
}

func importedLocationTypeIDs(ctx context.Context, tx *sql.Tx, dialect string, gid uuid.UUID) (map[string]bool, error) {
	query := `SELECT id FROM entity_types WHERE group_entity_types = ` +
		placeholder(dialect, 1) + ` AND is_location`
	rows, err := tx.QueryContext(ctx, query, gid.String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func effectiveImportedLocation(
	entity *importedEntityPlacement,
	byID map[string]int,
	entities []importedEntityPlacement,
) (int, bool) {
	if entity.locationOverride != "" {
		index, ok := byID[entity.locationOverride]
		return index, ok
	}
	current := entity.parentID
	visited := make(map[string]struct{})
	for depth := 0; current != "" && depth < importedHistoryMaxAncestorDepth; depth++ {
		if _, cycle := visited[current]; cycle {
			break
		}
		visited[current] = struct{}{}
		index, ok := byID[current]
		if !ok {
			break
		}
		if entities[index].isLocation {
			return index, true
		}
		current = entities[index].parentID
	}
	return 0, false
}

func entitiesWithRestoredHistory(ctx context.Context, tx *sql.Tx, dialect string, gid uuid.UUID) (map[string]struct{}, error) {
	query := `SELECT DISTINCT entity_id FROM entity_history_events WHERE group_id = ` + placeholder(dialect, 1)
	rows, err := tx.QueryContext(ctx, query, gid.String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]struct{})
	for rows.Next() {
		var entityID string
		if err := rows.Scan(&entityID); err != nil {
			return nil, err
		}
		out[entityID] = struct{}{}
	}
	return out, rows.Err()
}

func importedHistoryNamedRef(id, name string) map[string]any {
	return map[string]any{"id": id, "name": name}
}

func importedHistoryEventRow(
	entity importedEntityPlacement,
	gid uuid.UUID,
	actor repo.HistoryActor,
	revisionID string,
	occurredAt time.Time,
) (map[string]any, error) {
	payload, err := json.Marshal(map[string]any{
		"location": entity.effectiveLocation,
		"parent":   entity.parent,
	})
	if err != nil {
		return nil, err
	}
	row := map[string]any{
		"id":          uuid.NewString(),
		"group_id":    gid.String(),
		"entity_id":   entity.id,
		"revision_id": revisionID,
		"occurred_at": occurredAt,
		"kind":        string(repo.HistoryKindImported),
		"source":      string(repo.HistorySourceImport),
		"actor_name":  actor.Name,
		"actor_kind":  string(actor.Kind),
		"payload":     string(payload),
	}
	if actor.UserID != nil && *actor.UserID != uuid.Nil {
		row["actor_user_id"] = actor.UserID.String()
	}
	if actor.AppKeyID != nil && *actor.AppKeyID != uuid.Nil {
		row["app_key_id"] = actor.AppKeyID.String()
	}
	return row, nil
}

func (r *importReplay) rememberID(table, oldID, newID string) {
	if _, ok := r.idMap[table]; !ok {
		r.idMap[table] = make(map[string]string)
	}
	r.idMap[table][oldID] = newID
}

// remapFK substitutes an old FK value with its remapped new value. A value
// that is not in the id map is a hard error: every row an export can
// legitimately reference lives in the same zip, so an unknown id can only
// come from a hand-crafted archive. Passing the original value through would
// let it satisfy the DB FK constraint against a row owned by a different group
// (the FKs are id-only, with no group component), which is a cross-tenant
// write.
func (r *importReplay) remapFK(target string, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	s := fmt.Sprint(v)
	if s == "" {
		return nil, nil
	}
	newID, err := resolveImportFK(r.idMap, target, s)
	if err != nil {
		return nil, err
	}
	return newID, nil
}

func (r *importReplay) replayTable(zr *zip.Reader, spec tableSpec) error {
	rows, err := readTableJSON(zr, spec.name+".json")
	if err != nil {
		return fmt.Errorf("read %s.json: %w", spec.name, err)
	}
	if len(rows) > 0 {
		// Introspected once per table, not per row: the shape is fixed for the
		// whole file and an inventory can carry tens of thousands of entities.
		boolCols, err := boolColumns(r.ctx, r.tx, r.dialect, spec.name)
		if err != nil {
			return err
		}
		dbFKCols, err := fkColumns(r.ctx, r.tx, r.dialect, spec.name)
		if err != nil {
			return err
		}
		// The target collection was wiped above in this transaction, so a
		// preserved primary-key match belongs to another collection (or an
		// earlier row of this import). Introspect the destination PK shape
		// once per table so composite keys are checked as complete tuples.
		var pkCols []string
		if r.preserveIDs {
			pkCols, err = primaryKeyColumns(r.ctx, r.tx, r.dialect, spec.name)
			if err != nil {
				return err
			}
		}
		knownFKCols := specFKCols(spec)
		for _, row := range rows {
			if err := r.replayRow(spec, row, boolCols, dbFKCols, knownFKCols, pkCols); err != nil {
				return err
			}
		}
	}
	r.processedTables[spec.name] = struct{}{}
	return r.flushDeferredJSON()
}

func (r *importReplay) replayRow(
	spec tableSpec,
	row map[string]any,
	boolCols, dbFKCols, knownFKCols map[string]struct{},
	pkCols []string,
) error {
	if err := rejectUnmappedFKColumns(row, spec.name, dbFKCols, knownFKCols); err != nil {
		return err
	}
	if err := coerceBoolColumns(row, boolCols); err != nil {
		return fmt.Errorf("insert %s: %w", spec.name, err)
	}
	newID, err := remapImportRow(row, spec, r.gid, r.userID, r.srcGroupID, r.preserveIDs, r.remapFK, r.rememberID)
	if err != nil {
		return fmt.Errorf("insert %s: %w", spec.name, err)
	}
	if r.preserveIDs {
		if err := checkPreservedPKCollision(r.ctx, r.tx, r.dialect, spec.name, pkCols, row); err != nil {
			return err
		}
	}
	if err := r.stashJSONFKColumns(spec, row, newID); err != nil {
		return err
	}
	r.stashDeferredFKColumns(spec, row, newID)
	if err := insertRow(r.ctx, r.tx, r.dialect, spec.name, row); err != nil {
		return fmt.Errorf("insert %s: %w", spec.name, err)
	}
	return nil
}

func (r *importReplay) stashJSONFKColumns(spec tableSpec, row map[string]any, newID string) error {
	for col, target := range spec.jsonFKCols {
		v, ok := row[col]
		if !ok {
			continue
		}
		if v != nil {
			if newID == "" {
				return fmt.Errorf("insert %s: column %q requires a primary key", spec.name, col)
			}
			r.deferredJSON = append(r.deferredJSON, deferredJSONUpdate{
				table:       spec.name,
				col:         col,
				newID:       newID,
				targetTable: target,
				rawValue:    v,
			})
		}
		delete(row, col)
	}
	return nil
}

func (r *importReplay) stashDeferredFKColumns(spec tableSpec, row map[string]any, newID string) {
	for col, target := range spec.deferCols {
		if v, ok := row[col]; ok && v != nil && v != "" {
			if newID != "" {
				r.deferred = append(r.deferred, deferredImportUpdate{
					table:       spec.name,
					col:         col,
					newID:       newID,
					oldFKValue:  fmt.Sprint(v),
					targetTable: target,
				})
			}
			row[col] = nil
		}
	}
}

// flushDeferredJSON rewrites JSON foreign-key arrays as soon as their target
// table has been fully replayed, so every source UUID is validated against the
// archive's id map rather than trusted or passed through.
func (r *importReplay) flushDeferredJSON() error {
	remaining := r.deferredJSON[:0]
	for _, d := range r.deferredJSON {
		if _, ready := r.processedTables[d.targetTable]; !ready {
			remaining = append(remaining, d)
			continue
		}
		if err := applyDeferredJSONFKUpdate(r.ctx, r.tx, r.dialect, r.idMap, d); err != nil {
			return err
		}
	}
	r.deferredJSON = remaining
	return nil
}

// applyDeferredFKUpdates patches self-referential and forward-circular FKs.
func (r *importReplay) applyDeferredFKUpdates() error {
	for _, d := range r.deferred {
		newFK, err := r.remapFK(d.targetTable, d.oldFKValue)
		if err != nil {
			return fmt.Errorf("deferred update %s.%s: %w", d.table, d.col, err)
		}
		if err := updateImportRowColumn(r.ctx, r.tx, r.dialect, d.table, d.col, newFK, d.newID); err != nil {
			return fmt.Errorf("deferred update %s.%s: %w", d.table, d.col, err)
		}
	}
	return nil
}

// lookupRemappedID resolves an FK value through the import id map. Exact
// source strings win; otherwise a valid UUID is retried in canonical form so
// archives mixing representations of the same preserved UUID still resolve.
func lookupRemappedID(idMap map[string]map[string]string, target, value string) (string, bool) {
	mapping, ok := idMap[target]
	if !ok {
		return "", false
	}
	if newID, found := mapping[value]; found {
		return newID, true
	}
	parsed, err := uuid.Parse(value)
	if err != nil {
		return "", false
	}
	newID, found := mapping[parsed.String()]
	return newID, found
}

// resolveImportFK resolves an FK value or returns the shared archive-membership
// error used by scalar and JSON-array foreign keys.
func resolveImportFK(idMap map[string]map[string]string, target, value string) (string, error) {
	newID, found := lookupRemappedID(idMap, target, value)
	if !found {
		return "", fmt.Errorf("foreign key %q references a %s row that is not part of this export", value, target)
	}
	return newID, nil
}

// updateImportRowColumn patches one imported row by its new primary key.
func updateImportRowColumn(ctx context.Context, tx *sql.Tx, dialect, table, col string, value any, newID string) error {
	q := fmt.Sprintf("UPDATE %s SET %s = %s WHERE id = %s",
		quoteIdent(dialect, table), quoteIdent(dialect, col),
		placeholder(dialect, 1), placeholder(dialect, 2))
	_, err := tx.ExecContext(ctx, q, value, newID)
	return err
}

// applyDeferredJSONFKUpdate rewrites a JSON array of foreign-key UUIDs after
// its target table has been replayed. Every element must be a valid UUID that
// resolves through the target table's id map, so the array cannot keep raw
// archive IDs or point outside the imported collection.
func applyDeferredJSONFKUpdate(
	ctx context.Context,
	tx *sql.Tx,
	dialect string,
	idMap map[string]map[string]string,
	d deferredJSONUpdate,
) error {
	values, err := decodeJSONStringArray(d.rawValue)
	if err != nil {
		return fmt.Errorf("deferred update %s.%s: %w", d.table, d.col, err)
	}
	mapped := make([]string, 0, len(values))
	for _, value := range values {
		if _, err := uuid.Parse(value); err != nil {
			return fmt.Errorf("deferred update %s.%s: %q is not a valid UUID", d.table, d.col, value)
		}
		newValue, err := resolveImportFK(idMap, d.targetTable, value)
		if err != nil {
			return fmt.Errorf("deferred update %s.%s: %w", d.table, d.col, err)
		}
		mapped = append(mapped, newValue)
	}
	encoded, err := json.Marshal(mapped)
	if err != nil {
		return fmt.Errorf("deferred update %s.%s: encode JSON array: %w", d.table, d.col, err)
	}
	if err := updateImportRowColumn(ctx, tx, dialect, d.table, d.col, string(encoded), d.newID); err != nil {
		return fmt.Errorf("deferred update %s.%s: %w", d.table, d.col, err)
	}
	return nil
}

// decodeJSONStringArray accepts the shapes a JSON column can have in an
// archive: the JSON-encoded string HomeBox writes, or a decoded JSON array.
func decodeJSONStringArray(raw any) ([]string, error) {
	switch v := raw.(type) {
	case string:
		var values []string
		if err := json.Unmarshal([]byte(v), &values); err != nil {
			return nil, fmt.Errorf("column value must be a JSON array of UUID strings: %w", err)
		}
		return values, nil
	case []any:
		values := make([]string, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("array element %d must be a string, got %T", i, item)
			}
			values[i] = s
		}
		return values, nil
	default:
		return nil, fmt.Errorf("unsupported JSON array value type %T", raw)
	}
}

// remapImportRow rewrites a single row in place: regenerates its PK (or keeps
// and validates the source UUID when preserveIDs is set), swaps group/user/FK
// columns, and validates+rewrites attachment blob paths from the source gid
// prefix to the destination gid. Returns the new PK (empty for junction tables
// with no pkCol) so the caller can record deferred FK updates against it.
func remapImportRow(
	row map[string]any,
	spec tableSpec,
	gid, userID, srcGroupID uuid.UUID,
	preserveIDs bool,
	remapFK func(target string, v any) (any, error),
	rememberID func(table, oldID, newID string),
) (string, error) {
	var newID string
	if spec.pkCol != "" {
		v, ok := row[spec.pkCol]
		old := fmt.Sprint(v)
		switch {
		case preserveIDs:
			if !ok || v == nil || old == "" {
				return "", fmt.Errorf("primary key %q is missing", spec.pkCol)
			}
			parsed, err := uuid.Parse(old)
			if err != nil {
				return "", fmt.Errorf("primary key %q value %q is not a valid UUID", spec.pkCol, old)
			}
			newID = parsed.String()
		case ok && v != nil:
			newID = uuid.NewString()
		}
		if newID != "" {
			row[spec.pkCol] = newID
			rememberID(spec.name, old, newID)
			if preserveIDs && newID != old {
				// Uppercase/braced/32-hex source UUIDs are normalized to the
				// canonical form; map that form too so FKs written either way
				// resolve to the preserved row.
				rememberID(spec.name, newID, newID)
			}
		}
	}
	for _, col := range spec.groupCols {
		if _, ok := row[col]; ok {
			row[col] = gid.String()
		}
	}
	for _, col := range spec.userCols {
		if _, ok := row[col]; ok {
			row[col] = userID.String()
		}
	}
	for col, target := range spec.fkCols {
		if v, ok := row[col]; ok {
			newV, err := remapFK(target, v)
			if err != nil {
				return "", fmt.Errorf("column %q: %w", col, err)
			}
			row[col] = newV
		}
	}
	// Attachment paths are "{group_id}/documents/{hash}"; rewrite the source
	// gid prefix to the destination so the row points at where we will
	// actually upload the blob and so cascade-cleanup on group delete sweeps
	// it correctly.
	//
	// The zip is attacker-controlled (an admin imports a file they
	// uploaded). Without validation, a crafted path like
	// "{srcGid}/documents/../../etc/foo" would survive rewriteBlobPath
	// (it only swaps the gid prefix) and reach the blob writer; the
	// fileblob backend doesn't resolve ".." segments. Validate the
	// source shape strictly, then re-validate the result.
	if spec.name == "attachments" {
		if err := rewriteAttachmentPath(row, srcGroupID, gid); err != nil {
			return "", err
		}
		// v0.27.1 archives omit size_bytes and newer archives may carry stale
		// values. Start at zero; the post-commit blob restore measures the
		// actual restored file and updates the row (missing blobs stay zero).
		row["size_bytes"] = int64(0)
	}
	return newID, nil
}

// rewriteAttachmentPath validates the attachment row's path column, swaps
// the source gid prefix for the destination gid, and re-validates the
// result. Mutates row in place.
func rewriteAttachmentPath(row map[string]any, srcGroupID, dstGroupID uuid.UUID) error {
	v, ok := row["path"]
	if !ok {
		return fmt.Errorf("attachment row missing path column")
	}
	str, ok := v.(string)
	if !ok || str == "" {
		return fmt.Errorf("attachment row has empty/non-string path")
	}
	cleanPath := path.Clean(str)
	srcPrefix := srcGroupID.String() + "/documents/"
	if !strings.HasPrefix(cleanPath, srcPrefix) {
		return fmt.Errorf("attachment path %q does not live under source group's documents prefix", str)
	}
	newPath := rewriteBlobPath(cleanPath, srcGroupID, dstGroupID)
	dstPrefix := dstGroupID.String() + "/documents/"
	if !strings.HasPrefix(newPath, dstPrefix) {
		return fmt.Errorf("rewritten attachment path %q escapes destination group's documents prefix", newPath)
	}
	row["path"] = newPath
	return nil
}

// wipeGroup deletes every group-scoped row in the export table list, in
// reverse dependency order. Used before an import so the seeded
// defaults don't pollute the restored collection.
//
// Reusing exportTables means new tables are wiped automatically once they're
// added to the export schema — no separate list to keep in sync.
func wipeGroup(ctx context.Context, db sqlExecer, dialect string, gid uuid.UUID) error {
	for i := len(exportTables) - 1; i >= 0; i-- {
		spec := exportTables[i]
		if spec.scope == "" {
			continue
		}
		q := "DELETE FROM " + quoteIdent(dialect, spec.name) +
			" WHERE " + rebindPlaceholders(spec.scope, dialect)
		args := make([]any, 0, strings.Count(spec.scope, "?"))
		for j := 0; j < cap(args); j++ {
			args = append(args, gid.String())
		}
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			return fmt.Errorf("wipe %s: %w", spec.name, err)
		}
	}
	return nil
}

// sortStrings is a tiny inlined sort to keep the file dependency-light.
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j-1] > s[j]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
