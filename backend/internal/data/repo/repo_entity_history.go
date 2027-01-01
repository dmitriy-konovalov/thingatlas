package repo

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityhistoryevent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/predicate"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	EntityHistoryDefaultLimit = 50
	EntityHistoryMaxLimit     = 200
)

var (
	ErrInvalidEntityHistoryFilter = errors.New("invalid entity history filter")
	ErrInvalidEntityHistoryLimit  = errors.New("invalid entity history limit")
	ErrInvalidEntityHistoryCursor = errors.New("invalid entity history cursor")
)

type HistoryKind string

const (
	HistoryKindCreated    HistoryKind = "created"
	HistoryKindMoved      HistoryKind = "moved"
	HistoryKindUpdated    HistoryKind = "updated"
	HistoryKindImported   HistoryKind = "imported"
	HistoryKindDuplicated HistoryKind = "duplicated"
)

type HistorySource string

const (
	HistorySourceWeb    HistorySource = "web"
	HistorySourceAPI    HistorySource = "api"
	HistorySourceMCP    HistorySource = "mcp"
	HistorySourceApp    HistorySource = "app"
	HistorySourceImport HistorySource = "import"
	HistorySourceSystem HistorySource = "system"
)

// NormalizeHistorySource maps the retired offline source to app so older
// archives, snapshots and stored events keep one current source value.
func NormalizeHistorySource(source HistorySource) HistorySource {
	if string(source) == "offline" {
		return HistorySourceApp
	}
	return source
}

type HistoryActorKind string

const (
	HistoryActorUser   HistoryActorKind = "user"
	HistoryActorSystem HistoryActorKind = "system"
)

// HistoryActor is the author snapshot recorded with each history event. The
// source is carried alongside the author so every write path records both in
// the same event.
type HistoryActor struct {
	UserID   *uuid.UUID
	AppKeyID *uuid.UUID
	Name     string
	Kind     HistoryActorKind
	Source   HistorySource
}

// EntityHistoryEventCreate describes one append-only journal row. Callers
// write events in the same transaction as the change they describe.
type EntityHistoryEventCreate struct {
	GroupID    uuid.UUID
	EntityID   uuid.UUID
	RevisionID uuid.UUID
	OccurredAt time.Time
	Kind       HistoryKind
	Actor      HistoryActor
	Payload    map[string]any
}

type EntityHistoryFilter string

const (
	EntityHistoryFilterAll EntityHistoryFilter = "all"
	// EntityHistoryFilterMovement selects only moved events.
	EntityHistoryFilterMovement EntityHistoryFilter = "movement"
	// EntityHistoryFilterChange selects every non-move event: created, updated,
	// imported and duplicated.
	EntityHistoryFilterChange EntityHistoryFilter = "change"
)

// EntityHistoryQuery selects one entity's history. Cursor is the opaque
// base64url token returned as NextCursor by the previous page.
type EntityHistoryQuery struct {
	Filter EntityHistoryFilter
	Limit  int
	Cursor string
}

type EntityHistoryActor struct {
	ID   *uuid.UUID       `json:"id,omitempty" extensions:"x-nullable,x-omitempty"`
	Name string           `json:"name"`
	Kind HistoryActorKind `json:"kind"`
}

// EntityHistoryEvent is the public history event shape shared by REST and the
// offline snapshot.
type EntityHistoryEvent struct {
	ID         uuid.UUID          `json:"id"`
	RevisionID uuid.UUID          `json:"revisionId"`
	OccurredAt time.Time          `json:"occurredAt"`
	Kind       HistoryKind        `json:"kind"`
	Source     HistorySource      `json:"source"`
	Actor      EntityHistoryActor `json:"actor"`
	Payload    map[string]any     `json:"payload"`
}

type EntityHistoryPage struct {
	Items      []EntityHistoryEvent `json:"items"`
	NextCursor *string              `json:"nextCursor" extensions:"x-nullable"`
}

// AppendHistoryEvents inserts history rows in the supplied transaction so a
// rolled-back business change leaves no history behind.
func (r *EntityRepository) AppendHistoryEvents(ctx context.Context, tx *ent.Tx, events []EntityHistoryEventCreate) error {
	return appendEntityHistoryEvents(ctx, tx, events)
}

// historyEventWriter abstracts the storage used by appendHistoryEvents so the
// same validation and event shape apply to Ent transactions and the raw SQL
// transaction used by collection archive replay.
type historyEventWriter interface {
	entityExists(ctx context.Context, groupID, entityID uuid.UUID) (bool, error)
	createHistoryEvent(ctx context.Context, event EntityHistoryEventCreate) (uuid.UUID, error)
}

type entHistoryEventWriter struct {
	tx *ent.Tx
}

func (w entHistoryEventWriter) entityExists(ctx context.Context, groupID, entityID uuid.UUID) (bool, error) {
	return w.tx.Entity.Query().
		Where(entity.ID(entityID), entity.HasGroupWith(group.ID(groupID))).
		Exist(ctx)
}

func (w entHistoryEventWriter) createHistoryEvent(ctx context.Context, event EntityHistoryEventCreate) (uuid.UUID, error) {
	payload := event.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	create := w.tx.EntityHistoryEvent.Create().
		SetGroupID(event.GroupID).
		SetEntityID(event.EntityID).
		SetRevisionID(event.RevisionID).
		SetOccurredAt(event.OccurredAt.UTC()).
		SetKind(entityhistoryevent.Kind(event.Kind)).
		SetSource(entityhistoryevent.Source(NormalizeHistorySource(event.Actor.Source))).
		SetActorName(event.Actor.Name).
		SetActorKind(entityhistoryevent.ActorKind(event.Actor.Kind)).
		SetPayload(payload)
	if event.Actor.UserID != nil && *event.Actor.UserID != uuid.Nil {
		create.SetActorUserID(*event.Actor.UserID)
	}
	if event.Actor.AppKeyID != nil && *event.Actor.AppKeyID != uuid.Nil {
		create.SetAppKeyID(*event.Actor.AppKeyID)
	}
	saved, err := create.Save(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	return saved.ID, nil
}

// appendEntityHistoryEvents is the shared transactional history writer used by
// every repository path that records entity history.
func appendEntityHistoryEvents(ctx context.Context, tx *ent.Tx, events []EntityHistoryEventCreate) error {
	_, err := appendEntityHistoryEventsReturningIDs(ctx, tx, events)
	return err
}

// appendEntityHistoryEventsReturningIDs inserts history rows in order and
// returns their generated IDs. Callers that write implicit descendant moves use
// the direct event ID as their causeEventId.
func appendEntityHistoryEventsReturningIDs(
	ctx context.Context,
	tx *ent.Tx,
	events []EntityHistoryEventCreate,
) ([]uuid.UUID, error) {
	if len(events) == 0 {
		return nil, nil
	}
	if tx == nil {
		_, span := entityTracer().Start(ctx, "repo.EntityRepository.AppendHistoryEvents",
			trace.WithAttributes(attribute.Int("history.events.count", len(events))))
		defer span.End()
		err := errors.New("append entity history requires a transaction")
		recordSpanError(span, err)
		return nil, err
	}
	return appendHistoryEvents(ctx, entHistoryEventWriter{tx: tx}, events)
}

func appendHistoryEvents(ctx context.Context, writer historyEventWriter, events []EntityHistoryEventCreate) ([]uuid.UUID, error) {
	ctx, span := entityTracer().Start(ctx, "repo.EntityRepository.AppendHistoryEvents",
		trace.WithAttributes(attribute.Int("history.events.count", len(events))))
	defer span.End()

	if len(events) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, len(events))
	type entityKey struct {
		groupID  uuid.UUID
		entityID uuid.UUID
	}
	checkedEntities := make(map[entityKey]struct{}, len(events))
	for _, event := range events {
		key := entityKey{groupID: event.GroupID, entityID: event.EntityID}
		if _, checked := checkedEntities[key]; !checked {
			exists, err := writer.entityExists(ctx, event.GroupID, event.EntityID)
			if err != nil {
				recordSpanError(span, err)
				return nil, err
			}
			if !exists {
				err := &ent.NotFoundError{}
				recordSpanError(span, err)
				return nil, err
			}
			checkedEntities[key] = struct{}{}
		}
		id, err := writer.createHistoryEvent(ctx, event)
		if err != nil {
			recordSpanError(span, err)
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// ListEntityHistory returns one entity's history newest first. The entity must
// belong to gid; a missing or foreign entity returns ent.NotFoundError.
func (r *EntityRepository) ListEntityHistory(
	ctx context.Context,
	gid, entityID uuid.UUID,
	q EntityHistoryQuery,
) (EntityHistoryPage, error) {
	ctx, span := entityTracer().Start(ctx, "repo.EntityRepository.ListEntityHistory",
		trace.WithAttributes(
			attribute.String("group.id", gid.String()),
			attribute.String("entity.id", entityID.String()),
			attribute.String("history.filter", string(q.Filter)),
			attribute.Int("history.limit", q.Limit),
		))
	defer span.End()

	filter := q.Filter
	if filter == "" {
		filter = EntityHistoryFilterAll
	}
	kindPredicate, validFilter := entityHistoryFilterPredicate(filter)
	if !validFilter {
		recordSpanError(span, ErrInvalidEntityHistoryFilter)
		return EntityHistoryPage{}, ErrInvalidEntityHistoryFilter
	}

	limit := q.Limit
	if limit == 0 {
		limit = EntityHistoryDefaultLimit
	}
	if limit < 1 || limit > EntityHistoryMaxLimit {
		recordSpanError(span, ErrInvalidEntityHistoryLimit)
		return EntityHistoryPage{}, ErrInvalidEntityHistoryLimit
	}

	var (
		cursorAt  time.Time
		cursorID  uuid.UUID
		hasCursor bool
	)
	if q.Cursor != "" {
		at, id, err := decodeEntityHistoryCursor(q.Cursor)
		if err != nil {
			recordSpanError(span, ErrInvalidEntityHistoryCursor)
			return EntityHistoryPage{}, ErrInvalidEntityHistoryCursor
		}
		cursorAt, cursorID, hasCursor = at, id, true
	}

	exists, err := r.db.Entity.Query().
		Where(entity.ID(entityID), entity.HasGroupWith(group.ID(gid))).
		Exist(ctx)
	if err != nil {
		recordSpanError(span, err)
		return EntityHistoryPage{}, err
	}
	if !exists {
		err := &ent.NotFoundError{}
		recordSpanError(span, err)
		return EntityHistoryPage{}, err
	}

	qb := r.db.EntityHistoryEvent.Query().Where(
		entityhistoryevent.GroupID(gid),
		entityhistoryevent.EntityID(entityID),
	)
	if kindPredicate != nil {
		qb = qb.Where(kindPredicate)
	}
	if hasCursor {
		qb = qb.Where(entityhistoryevent.Or(
			entityhistoryevent.OccurredAtLT(cursorAt),
			entityhistoryevent.And(
				entityhistoryevent.OccurredAtEQ(cursorAt),
				entityhistoryevent.IDLT(cursorID),
			),
		))
	}

	rows, err := qb.
		Order(
			ent.Desc(entityhistoryevent.FieldOccurredAt),
			ent.Desc(entityhistoryevent.FieldID),
		).
		Limit(limit + 1).
		All(ctx)
	if err != nil {
		recordSpanError(span, err)
		return EntityHistoryPage{}, err
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	items := make([]EntityHistoryEvent, 0, len(rows))
	for _, row := range rows {
		items = append(items, mapEntityHistoryEvent(row))
	}
	var nextCursor *string
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		encoded := encodeEntityHistoryCursor(last.OccurredAt, last.ID)
		nextCursor = &encoded
	}
	span.SetAttributes(attribute.Int("history.results.count", len(items)))
	return EntityHistoryPage{Items: items, NextCursor: nextCursor}, nil
}

func entityHistoryFilterPredicate(filter EntityHistoryFilter) (predicate.EntityHistoryEvent, bool) {
	switch filter {
	case EntityHistoryFilterAll:
		return nil, true
	case EntityHistoryFilterMovement:
		return entityhistoryevent.KindEQ(entityhistoryevent.KindMoved), true
	case EntityHistoryFilterChange:
		return entityhistoryevent.KindIn(
			entityhistoryevent.KindCreated,
			entityhistoryevent.KindUpdated,
			entityhistoryevent.KindImported,
			entityhistoryevent.KindDuplicated,
		), true
	default:
		return nil, false
	}
}

func mapEntityHistoryEvent(e *ent.EntityHistoryEvent) EntityHistoryEvent {
	return newEntityHistoryEvent(
		e.ID,
		e.RevisionID,
		e.OccurredAt,
		HistoryKind(e.Kind),
		HistorySource(e.Source),
		e.ActorUserID,
		e.ActorName,
		HistoryActorKind(e.ActorKind),
		e.Payload,
	)
}

// newEntityHistoryEvent builds the public history event shape shared by REST
// and the offline snapshot.
func newEntityHistoryEvent(
	id, revisionID uuid.UUID,
	occurredAt time.Time,
	kind HistoryKind,
	source HistorySource,
	actorUserID *uuid.UUID,
	actorName string,
	actorKind HistoryActorKind,
	payload map[string]any,
) EntityHistoryEvent {
	var actorID *uuid.UUID
	if actorUserID != nil && *actorUserID != uuid.Nil {
		copied := *actorUserID
		actorID = &copied
	}
	if payload == nil {
		payload = map[string]any{}
	}
	return EntityHistoryEvent{
		ID:         id,
		RevisionID: revisionID,
		OccurredAt: occurredAt.UTC(),
		Kind:       kind,
		Source:     NormalizeHistorySource(source),
		Actor: EntityHistoryActor{
			ID:   actorID,
			Name: actorName,
			Kind: actorKind,
		},
		Payload: payload,
	}
}

func encodeEntityHistoryCursor(occurredAt time.Time, id uuid.UUID) string {
	raw := occurredAt.UTC().Format(time.RFC3339Nano) + "|" + id.String()
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeEntityHistoryCursor(raw string) (time.Time, uuid.UUID, error) {
	if raw == "" {
		return time.Time{}, uuid.Nil, ErrInvalidEntityHistoryCursor
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(raw)
	}
	if err != nil {
		return time.Time{}, uuid.Nil, ErrInvalidEntityHistoryCursor
	}
	occurredRaw, idRaw, ok := strings.Cut(string(decoded), "|")
	if !ok || strings.Contains(idRaw, "|") {
		return time.Time{}, uuid.Nil, ErrInvalidEntityHistoryCursor
	}
	occurredAt, err := time.Parse(time.RFC3339Nano, occurredRaw)
	if err != nil {
		return time.Time{}, uuid.Nil, ErrInvalidEntityHistoryCursor
	}
	id, err := uuid.Parse(idRaw)
	if err != nil || id == uuid.Nil {
		return time.Time{}, uuid.Nil, ErrInvalidEntityHistoryCursor
	}
	return occurredAt.UTC(), id, nil
}
