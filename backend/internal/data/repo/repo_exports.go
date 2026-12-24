package repo

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/export"
)

// ExportRepository persists Export job rows. User-facing methods are
// group-scoped: callers pass the requesting tenant's gid and the repo refuses
// to act on rows owned by a different group. The worker queue methods
// (CountPending, CountRunning, NextPending, ClaimAnyPending,
// FailInterruptedBefore, FailPendingBefore) are explicitly global because one
// worker drains jobs for every collection.
type ExportRepository struct {
	db *ent.Client
}

// unfinishedExportStatuses is the set of states that block a new export for
// the same collection. Keep it in sync with the partial unique index.
var unfinishedExportStatuses = []export.Status{export.StatusPending, export.StatusRunning}

// ExportOrigin records the admission channel that created an export task.
// Rows created before the field existed, and rows created through legacy
// helpers, leave it empty and keep their previous authorization semantics.
type ExportOrigin string

const (
	ExportOriginREST ExportOrigin = "rest"
	ExportOriginMCP  ExportOrigin = "mcp"
)

// IsMCP reports whether the task came through the trusted hosted MCP channel.
func (o ExportOrigin) IsMCP() bool {
	return o == ExportOriginMCP
}

type ExportOut struct {
	ID      uuid.UUID `json:"id"`
	GroupID uuid.UUID `json:"groupId"`
	// Kind is "export" for server-produced backup artifacts, "import" for
	// user-uploaded restore zips. The lifecycle fields below behave the
	// same for both.
	Kind         string    `json:"kind"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
	Status       string    `json:"status"`
	Progress     int       `json:"progress"`
	ArtifactPath string    `json:"artifactPath,omitempty"`
	SizeBytes    int64     `json:"sizeBytes"`
	// PreserveIDs records whether an import job was admitted with the opt-in
	// preserveIds query flag. Exports always report false.
	PreserveIDs bool       `json:"preserveIds"`
	Error       string     `json:"error,omitempty"`
	SessionID   *uuid.UUID `json:"sessionId,omitempty"`
	AppKeyID    *uuid.UUID `json:"appKeyId,omitempty"`
	// Origin is internal task provenance used by the background worker. It is
	// never part of the REST or MCP result projection.
	Origin ExportOrigin `json:"-"`
}

func mapExport(e *ent.Export) ExportOut {
	var origin ExportOrigin
	if e.Origin != nil {
		origin = ExportOrigin(*e.Origin)
	}
	return ExportOut{
		ID:           e.ID,
		GroupID:      e.GroupID,
		Kind:         string(e.Kind),
		CreatedAt:    e.CreatedAt,
		UpdatedAt:    e.UpdatedAt,
		Status:       string(e.Status),
		Progress:     e.Progress,
		ArtifactPath: e.ArtifactPath,
		SizeBytes:    e.SizeBytes,
		PreserveIDs:  e.PreserveIds,
		Error:        e.Error,
		SessionID:    e.SessionID,
		AppKeyID:     e.AppKeyID,
		Origin:       origin,
	}
}

func (r *ExportRepository) Create(ctx context.Context, gid uuid.UUID) (ExportOut, error) {
	return r.CreateForOrigin(ctx, gid, nil, nil)
}

// CreateForSession records the hosted application session that requested the
// export. The worker refuses to commit a protected result when that session is
// no longer authorized.
func (r *ExportRepository) CreateForSession(ctx context.Context, gid uuid.UUID, sessionID *uuid.UUID) (ExportOut, error) {
	return r.CreateForOrigin(ctx, gid, sessionID, nil)
}

// CreateForOrigin records the hosted session or App key that requested the
// export, plus an optional admission origin. Rows created without an origin by
// older callers keep the pre-migration semantics. The worker rechecks that
// origin and the collection before publishing the archive.
func (r *ExportRepository) CreateForOrigin(ctx context.Context, gid uuid.UUID, sessionID, appKeyID *uuid.UUID, origins ...ExportOrigin) (ExportOut, error) {
	create := r.db.Export.Create().SetGroupID(gid)
	if err := applyExportAttribution(create, sessionID, appKeyID, origins...); err != nil {
		return ExportOut{}, err
	}
	e, err := create.Save(ctx)
	if err != nil {
		return ExportOut{}, err
	}
	return mapExport(e), nil
}

// applyExportAttribution records the hosted origin columns shared by export
// and import task rows. An empty origin or nil identifiers leave the columns
// unset for legacy and self-hosted callers.
func applyExportAttribution(create *ent.ExportCreate, sessionID, appKeyID *uuid.UUID, origins ...ExportOrigin) error {
	if sessionID != nil && *sessionID != uuid.Nil {
		create.SetSessionID(*sessionID)
	}
	if appKeyID != nil && *appKeyID != uuid.Nil {
		create.SetAppKeyID(*appKeyID)
	}
	if len(origins) > 0 && origins[0] != "" {
		origin := export.Origin(origins[0])
		if err := export.OriginValidator(origin); err != nil {
			return err
		}
		create.SetOrigin(origin)
	}
	return nil
}

// CreateImport stages a new pending row representing an upload that the
// worker will restore. The uploadKey points at the blob already written
// to "{gid}/imports/{uuid}.zip", and sizeBytes is the streamed upload
// size so the UI can show "X MB queued" before the worker even starts.
// preserveIDs records the opt-in request to keep the archive's original IDs.
func (r *ExportRepository) CreateImport(ctx context.Context, gid uuid.UUID, uploadKey string, sizeBytes int64, preserveIDs bool) (ExportOut, error) {
	return r.CreateImportForSession(ctx, gid, uploadKey, sizeBytes, preserveIDs, nil)
}

// CreateImportForSession stages an import job and records the hosted session
// that admitted it. The worker refuses to apply the staged archive when that
// session is no longer authorized. Self-hosted imports leave the session unset.
func (r *ExportRepository) CreateImportForSession(ctx context.Context, gid uuid.UUID, uploadKey string, sizeBytes int64, preserveIDs bool, sessionID *uuid.UUID) (ExportOut, error) {
	return r.CreateImportForOrigin(ctx, gid, uploadKey, sizeBytes, preserveIDs, sessionID, nil)
}

// CreateImportForOrigin stages an import job and records its admission
// provenance: the hosted session when present, the App key when present and
// the admission channel. Rows created without provenance keep legacy
// semantics; the worker rechecks any recorded origin before applying work.
func (r *ExportRepository) CreateImportForOrigin(ctx context.Context, gid uuid.UUID, uploadKey string, sizeBytes int64, preserveIDs bool, sessionID, appKeyID *uuid.UUID, origins ...ExportOrigin) (ExportOut, error) {
	create := r.db.Export.Create().
		SetGroupID(gid).
		SetKind(export.KindImport).
		SetArtifactPath(uploadKey).
		SetSizeBytes(sizeBytes).
		SetPreserveIds(preserveIDs)
	if err := applyExportAttribution(create, sessionID, appKeyID, origins...); err != nil {
		return ExportOut{}, err
	}
	e, err := create.Save(ctx)
	if err != nil {
		return ExportOut{}, err
	}
	return mapExport(e), nil
}

// CountUnfinishedByGroup returns how many exports for gid are still pending
// or running. Used by the admission check that allows at most one unfinished
// export per collection.
func (r *ExportRepository) CountUnfinishedByGroup(ctx context.Context, gid uuid.UUID) (int, error) {
	return r.db.Export.Query().
		Where(
			export.GroupID(gid),
			export.KindEQ(export.KindExport),
			export.StatusIn(unfinishedExportStatuses...),
		).
		Count(ctx)
}

// CountPending returns the instance-wide number of export jobs waiting for a
// worker. Running jobs are counted separately by the worker limit.
func (r *ExportRepository) CountPending(ctx context.Context) (int, error) {
	return r.db.Export.Query().
		Where(
			export.KindEQ(export.KindExport),
			export.StatusEQ(export.StatusPending),
		).
		Count(ctx)
}

// NextPending returns the oldest pending export, if any. The caller must
// still claim it with ClaimPending because another worker may take it first.
func (r *ExportRepository) NextPending(ctx context.Context) (ExportOut, bool, error) {
	e, err := r.db.Export.Query().
		Where(
			export.KindEQ(export.KindExport),
			export.StatusEQ(export.StatusPending),
		).
		Order(ent.Asc(export.FieldCreatedAt), ent.Asc(export.FieldID)).
		First(ctx)
	if ent.IsNotFound(err) {
		return ExportOut{}, false, nil
	}
	if err != nil {
		return ExportOut{}, false, err
	}
	return mapExport(e), true, nil
}

// ClaimAnyPending atomically moves any collection's pending export to
// running. It returns false when another worker got there first or the row is
// no longer pending.
func (r *ExportRepository) ClaimAnyPending(ctx context.Context, id uuid.UUID) (bool, error) {
	n, err := r.db.Export.Update().
		Where(
			export.ID(id),
			export.KindEQ(export.KindExport),
			export.StatusEQ(export.StatusPending),
		).
		SetStatus(export.StatusRunning).
		SetProgress(0).
		Save(ctx)
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// TouchRunning refreshes a running export's updated_at. Workers call it while
// they build so the recovery sweep can tell a live job from a stale one.
func (r *ExportRepository) TouchRunning(ctx context.Context, gid, id uuid.UUID) error {
	return r.db.Export.UpdateOneID(id).
		Where(export.GroupID(gid), export.StatusEQ(export.StatusRunning)).
		SetUpdatedAt(time.Now()).
		Exec(ctx)
}

// CountRunning returns the instance-wide number of exports currently being
// built.
func (r *ExportRepository) CountRunning(ctx context.Context) (int, error) {
	return r.db.Export.Query().
		Where(
			export.KindEQ(export.KindExport),
			export.StatusEQ(export.StatusRunning),
		).
		Count(ctx)
}

// FailInterruptedBefore marks running exports older than cutoff as failed.
// A live worker touches its row regularly, so only work abandoned by a
// stopped process is matched. Returns the affected group IDs so callers can
// notify those collections.
func (r *ExportRepository) FailInterruptedBefore(ctx context.Context, cutoff time.Time, reason string) ([]uuid.UUID, error) {
	rows, err := r.FailInterruptedRowsBefore(ctx, cutoff, reason)
	if err != nil {
		return nil, err
	}
	return exportGroupIDs(rows), nil
}

// FailInterruptedRowsBefore is FailInterruptedBefore for callers that also
// need the failed row IDs to remove an archive the abandoned worker may have
// written before it stopped.
func (r *ExportRepository) FailInterruptedRowsBefore(ctx context.Context, cutoff time.Time, reason string) ([]ExportOut, error) {
	return r.failStaleRows(ctx, export.StatusRunning, cutoff, reason)
}

// FailPendingBefore marks queued exports older than cutoff as failed. The
// worker calls this only while nothing is running, so a healthy queue is
// never cleared.
func (r *ExportRepository) FailPendingBefore(ctx context.Context, cutoff time.Time, reason string) ([]uuid.UUID, error) {
	rows, err := r.FailPendingRowsBefore(ctx, cutoff, reason)
	if err != nil {
		return nil, err
	}
	return exportGroupIDs(rows), nil
}

// FailPendingRowsBefore is FailPendingBefore returning the failed rows.
func (r *ExportRepository) FailPendingRowsBefore(ctx context.Context, cutoff time.Time, reason string) ([]ExportOut, error) {
	return r.failStaleRows(ctx, export.StatusPending, cutoff, reason)
}

// FailUnfinished cancels every queued or running export. An instance restore
// cannot trust work started against the lost working copy: its collection may
// be deleted, its session revoked, or its artifact half-written. Failing all
// unfinished work before writes reopen means a retry starts a new request
// instead of reviving a stale result. Completed artifacts are left to the
// ordinary retention and per-collection access checks.
func (r *ExportRepository) FailUnfinished(ctx context.Context, reason string) (int, error) {
	rows, err := r.FailUnfinishedRows(ctx, reason)
	if err != nil {
		return 0, err
	}
	return len(rows), nil
}

// FailUnfinishedRows is FailUnfinished returning the failed rows so the
// caller can remove a half-written archive for each of them.
func (r *ExportRepository) FailUnfinishedRows(ctx context.Context, reason string) ([]ExportOut, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.Export.Query().
		Where(
			export.KindEQ(export.KindExport),
			export.StatusIn(unfinishedExportStatuses...),
		).
		All(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	message := truncateError(reason)
	n, err := tx.Export.Update().
		Where(
			export.IDIn(ids...),
			export.KindEQ(export.KindExport),
			export.StatusIn(unfinishedExportStatuses...),
		).
		SetStatus(export.StatusFailed).
		SetError(message).
		Save(ctx)
	if err != nil || n == 0 {
		return nil, err
	}
	failed, err := tx.Export.Query().
		Where(
			export.IDIn(ids...),
			export.StatusEQ(export.StatusFailed),
			export.ErrorEQ(message),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := make([]ExportOut, len(failed))
	for i, row := range failed {
		out[i] = mapExport(row)
	}
	return out, nil
}

// CountUnfinished returns how many exports are queued or running instance-wide.
func (r *ExportRepository) CountUnfinished(ctx context.Context) (int, error) {
	return r.db.Export.Query().
		Where(
			export.KindEQ(export.KindExport),
			export.StatusIn(unfinishedExportStatuses...),
		).
		Count(ctx)
}

func exportGroupIDs(rows []ExportOut) []uuid.UUID {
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

func (r *ExportRepository) failStaleRows(ctx context.Context, status export.Status, cutoff time.Time, reason string) ([]ExportOut, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.Export.Query().
		Where(
			export.KindEQ(export.KindExport),
			export.StatusEQ(status),
			export.UpdatedAtLT(cutoff),
		).
		All(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	message := truncateError(reason)
	n, err := tx.Export.Update().
		Where(
			export.IDIn(ids...),
			export.KindEQ(export.KindExport),
			export.StatusEQ(status),
			export.UpdatedAtLT(cutoff),
		).
		SetStatus(export.StatusFailed).
		SetError(message).
		Save(ctx)
	if err != nil || n == 0 {
		return nil, err
	}
	failed, err := tx.Export.Query().
		Where(
			export.IDIn(ids...),
			export.StatusEQ(export.StatusFailed),
			export.ErrorEQ(message),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := make([]ExportOut, len(failed))
	for i, row := range failed {
		out[i] = mapExport(row)
	}
	return out, nil
}

func (r *ExportRepository) ListByGroup(ctx context.Context, gid uuid.UUID) ([]ExportOut, error) {
	rows, err := r.db.Export.Query().
		Where(export.GroupID(gid)).
		Order(ent.Desc(export.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ExportOut, len(rows))
	for i, e := range rows {
		out[i] = mapExport(e)
	}
	return out, nil
}

// Get returns an export iff it exists AND is owned by gid.
func (r *ExportRepository) Get(ctx context.Context, gid uuid.UUID, id uuid.UUID) (ExportOut, error) {
	e, err := r.db.Export.Query().
		Where(export.ID(id), export.GroupID(gid)).
		Only(ctx)
	if err != nil {
		return ExportOut{}, err
	}
	return mapExport(e), nil
}

// SetRunning, SetProgress, SetCompleted, and SetFailed all carry gid so the
// underlying UPDATE matches only when the row belongs to that group. A
// mismatched gid yields ent.NotFoundError rather than a silent cross-tenant
// mutation — matching the package contract documented on ExportRepository.
func (r *ExportRepository) SetRunning(ctx context.Context, gid, id uuid.UUID) error {
	return r.db.Export.UpdateOneID(id).
		Where(export.GroupID(gid)).
		SetStatus(export.StatusRunning).
		SetProgress(0).
		Exec(ctx)
}

func (r *ExportRepository) SetProgress(ctx context.Context, gid, id uuid.UUID, pct int) error {
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	return r.db.Export.UpdateOneID(id).
		Where(export.GroupID(gid)).
		SetProgress(pct).
		Exec(ctx)
}

func (r *ExportRepository) SetCompleted(ctx context.Context, gid, id uuid.UUID, artifactPath string, sizeBytes int64) error {
	return r.db.Export.UpdateOneID(id).
		Where(export.GroupID(gid)).
		SetStatus(export.StatusCompleted).
		SetProgress(100).
		SetArtifactPath(artifactPath).
		SetSizeBytes(sizeBytes).
		Exec(ctx)
}

func (r *ExportRepository) SetFailed(ctx context.Context, gid, id uuid.UUID, errMsg string) error {
	return r.db.Export.UpdateOneID(id).
		Where(export.GroupID(gid)).
		SetStatus(export.StatusFailed).
		SetError(truncateError(errMsg)).
		Exec(ctx)
}

// CompleteRunning completes an export only if it is still running. A recovery
// sweep may have already failed a stale row; in that case the worker must not
// resurrect it. Returns false when the row was no longer running.
func (r *ExportRepository) CompleteRunning(ctx context.Context, gid, id uuid.UUID, artifactPath string, sizeBytes int64) (bool, error) {
	n, err := r.db.Export.Update().
		Where(
			export.ID(id),
			export.GroupID(gid),
			export.StatusEQ(export.StatusRunning),
		).
		SetStatus(export.StatusCompleted).
		SetProgress(100).
		SetArtifactPath(artifactPath).
		SetSizeBytes(sizeBytes).
		Save(ctx)
	return n == 1, err
}

// FailRunning fails an export only if it is still running, so a stale-row
// recovery cannot be undone by a worker that finishes later.
func (r *ExportRepository) FailRunning(ctx context.Context, gid, id uuid.UUID, errMsg string) (bool, error) {
	n, err := r.db.Export.Update().
		Where(
			export.ID(id),
			export.GroupID(gid),
			export.StatusEQ(export.StatusRunning),
		).
		SetStatus(export.StatusFailed).
		SetError(truncateError(errMsg)).
		Save(ctx)
	return n == 1, err
}

func truncateError(errMsg string) string {
	const maxErrBytes = 1000
	if len(errMsg) <= maxErrBytes {
		return errMsg
	}
	// Cut at the last rune boundary that keeps the total ≤ maxErrBytes. Plain
	// byte-slicing can split a multibyte rune and the resulting invalid UTF-8
	// fails Postgres' UTF8 encoding check on insert, masking the real failure
	// with a database error.
	cut := 0
	for i, r := range errMsg {
		end := i + utf8.RuneLen(r)
		if end > maxErrBytes {
			break
		}
		cut = end
	}
	return errMsg[:cut]
}

// Delete removes an export row scoped to gid. Callers must remove the blob
// artifact separately if one exists.
func (r *ExportRepository) Delete(ctx context.Context, gid uuid.UUID, id uuid.UUID) (int, error) {
	return r.db.Export.Delete().
		Where(export.ID(id), export.GroupID(gid)).
		Exec(ctx)
}

// ListOlderThan returns rows older than cutoff so the sweep task can drop
// each one's blob artifact before removing the DB row. The row carries the
// only persisted pointer to the blob, so the caller MUST delete the row only
// after the blob is gone (or confirmed absent) — otherwise a transient bucket
// outage would orphan the blob with no path to find it again. Not scoped by
// group on purpose: this is the cleanup task that sweeps every tenant.
func (r *ExportRepository) ListOlderThan(ctx context.Context, cutoff time.Time) ([]ExportOut, error) {
	rows, err := r.db.Export.Query().
		Where(export.CreatedAtLT(cutoff)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ExportOut, len(rows))
	for i, e := range rows {
		out[i] = mapExport(e)
	}
	return out, nil
}
