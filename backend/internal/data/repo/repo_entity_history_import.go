package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// importedHistoryEntity carries one destination entity's placement data while
// recording synthetic imported events for an archive without history.
type importedHistoryEntity struct {
	id               uuid.UUID
	name             string
	parentID         *uuid.UUID
	locationOverride *uuid.UUID
	entityTypeID     uuid.UUID
	isLocation       bool
}

// RecordImportedEntityHistory inserts one imported event for every entity in
// gid that has no history after collection archive replay. It runs on the raw
// SQL transaction used by import, before commit, and writes through the shared
// repository history writer so entity validation and the event shape match
// every other history path.
func (r *EntityRepository) RecordImportedEntityHistory(ctx context.Context, tx *sql.Tx, gid uuid.UUID) error {
	ctx, span := entityTracer().Start(ctx, "repo.EntityRepository.RecordImportedEntityHistory",
		trace.WithAttributes(attribute.String("group.id", gid.String())))
	defer span.End()

	if tx == nil {
		err := errors.New("record imported entity history requires a transaction")
		recordSpanError(span, err)
		return err
	}
	entities, err := loadImportedHistoryEntities(ctx, tx, gid)
	if err != nil {
		recordSpanError(span, err)
		return err
	}
	restored, err := entitiesWithHistory(ctx, tx, gid)
	if err != nil {
		recordSpanError(span, err)
		return err
	}
	events, err := buildImportedHistoryEvents(ctx, entities, restored, gid)
	if err != nil {
		recordSpanError(span, err)
		return err
	}
	if _, err := appendHistoryEvents(ctx, sqlHistoryEventWriter{tx: tx}, events); err != nil {
		recordSpanError(span, err)
		return err
	}
	span.SetAttributes(attribute.Int("history.events.count", len(events)))
	return nil
}

func loadImportedHistoryEntities(ctx context.Context, tx *sql.Tx, gid uuid.UUID) ([]importedHistoryEntity, error) {
	locationTypes, err := importedLocationTypes(ctx, tx, gid)
	if err != nil {
		return nil, err
	}

	rows, err := tx.QueryContext(ctx, `SELECT id, name, entity_children, entity_location_entities, entity_type_entities
		FROM entities WHERE group_entities = $1 ORDER BY id`, gid.String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	entities := make([]importedHistoryEntity, 0)
	for rows.Next() {
		var (
			idRaw, name, entityTypeRaw string
			parentRaw, overrideRaw     sql.NullString
		)
		if err := rows.Scan(&idRaw, &name, &parentRaw, &overrideRaw, &entityTypeRaw); err != nil {
			return nil, err
		}
		id, err := uuid.Parse(idRaw)
		if err != nil {
			return nil, fmt.Errorf("parse imported entity id %q: %w", idRaw, err)
		}
		entityTypeID, err := uuid.Parse(entityTypeRaw)
		if err != nil {
			return nil, fmt.Errorf("parse imported entity type id %q: %w", entityTypeRaw, err)
		}
		parentID, err := parseNullableHistoryUUID(parentRaw)
		if err != nil {
			return nil, fmt.Errorf("parse imported entity parent id: %w", err)
		}
		locationOverride, err := parseNullableHistoryUUID(overrideRaw)
		if err != nil {
			return nil, fmt.Errorf("parse imported entity location override id: %w", err)
		}
		entities = append(entities, importedHistoryEntity{
			id:               id,
			name:             name,
			parentID:         parentID,
			locationOverride: locationOverride,
			entityTypeID:     entityTypeID,
			isLocation:       locationTypes[entityTypeID],
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return entities, nil
}

func importedLocationTypes(ctx context.Context, tx *sql.Tx, gid uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM entity_types
		WHERE group_entity_types = $1 AND is_location`, gid.String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make(map[uuid.UUID]bool)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("parse imported location type id %q: %w", raw, err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

func entitiesWithHistory(ctx context.Context, tx *sql.Tx, gid uuid.UUID) (map[uuid.UUID]struct{}, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT entity_id FROM entity_history_events
		WHERE group_id = $1`, gid.String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make(map[uuid.UUID]struct{})
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("parse history entity id %q: %w", raw, err)
		}
		out[id] = struct{}{}
	}
	return out, rows.Err()
}

func buildImportedHistoryEvents(
	ctx context.Context,
	entities []importedHistoryEntity,
	restored map[uuid.UUID]struct{},
	gid uuid.UUID,
) ([]EntityHistoryEventCreate, error) {
	actor := HistoryActorFromContext(ctx)
	actor.Source = HistorySourceImport
	revisionID := uuid.New()
	occurredAt := time.Now().UTC()

	byID := make(map[uuid.UUID]int, len(entities))
	for i := range entities {
		byID[entities[i].id] = i
	}
	events := make([]EntityHistoryEventCreate, 0, len(entities))
	for i := range entities {
		entity := &entities[i]
		if _, ok := restored[entity.id]; ok {
			continue
		}
		snapshot := entityHistorySnapshot{EntityID: entity.id}
		if entity.parentID != nil {
			if index, ok := byID[*entity.parentID]; ok {
				snapshot.Parent = &historyNamedRef{ID: entities[index].id, Name: entities[index].name}
			}
		}
		if index, ok := effectiveImportedLocation(entity, byID, entities); ok {
			snapshot.EffectiveLocation = &historyNamedRef{ID: entities[index].id, Name: entities[index].name}
		}
		events = append(events, EntityHistoryEventCreate{
			GroupID:    gid,
			EntityID:   entity.id,
			RevisionID: revisionID,
			OccurredAt: occurredAt,
			Kind:       HistoryKindImported,
			Actor:      actor,
			Payload:    historyPlacementPayload(snapshot),
		})
	}
	return events, nil
}

// effectiveImportedLocation mirrors resolveEntityLocation/nearestLocationAncestor
// for entities loaded from the raw SQL import transaction.
func effectiveImportedLocation(
	entity *importedHistoryEntity,
	byID map[uuid.UUID]int,
	entities []importedHistoryEntity,
) (int, bool) {
	if entity.locationOverride != nil {
		index, ok := byID[*entity.locationOverride]
		return index, ok
	}
	current := entity.parentID
	visited := make(map[uuid.UUID]struct{})
	for depth := 0; current != nil && depth < maxAncestorDepth; depth++ {
		if _, cycle := visited[*current]; cycle {
			break
		}
		visited[*current] = struct{}{}
		index, ok := byID[*current]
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

func parseNullableHistoryUUID(raw sql.NullString) (*uuid.UUID, error) {
	if !raw.Valid || raw.String == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw.String)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// sqlHistoryEventWriter writes through the raw SQL transaction used by
// collection archive replay while sharing appendHistoryEvents validation and
// event normalization with Ent-backed history paths.
type sqlHistoryEventWriter struct {
	tx *sql.Tx
}

func (w sqlHistoryEventWriter) entityExists(ctx context.Context, groupID, entityID uuid.UUID) (bool, error) {
	rows, err := w.tx.QueryContext(ctx,
		`SELECT 1 FROM entities WHERE id = $1 AND group_entities = $2 LIMIT 1`,
		entityID.String(), groupID.String())
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	exists := rows.Next()
	if err := rows.Err(); err != nil {
		return false, err
	}
	return exists, nil
}

func (w sqlHistoryEventWriter) createHistoryEvent(ctx context.Context, event EntityHistoryEventCreate) (uuid.UUID, error) {
	payload := event.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	_, err = w.tx.ExecContext(ctx, `INSERT INTO entity_history_events
		(id, group_id, entity_id, revision_id, occurred_at, kind, source,
		 actor_user_id, actor_name, actor_kind, app_key_id, payload)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		id.String(),
		event.GroupID.String(),
		event.EntityID.String(),
		event.RevisionID.String(),
		event.OccurredAt.UTC(),
		string(event.Kind),
		string(NormalizeHistorySource(event.Actor.Source)),
		historyUUIDValue(event.Actor.UserID),
		event.Actor.Name,
		string(event.Actor.Kind),
		historyUUIDValue(event.Actor.AppKeyID),
		string(encoded),
	)
	if err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

func historyUUIDValue(id *uuid.UUID) any {
	if id == nil || *id == uuid.Nil {
		return nil
	}
	return id.String()
}
