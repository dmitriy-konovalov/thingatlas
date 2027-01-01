package repo

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
)

const (
	// OfflineHistoryWindowMonths is the age bound of the offline history window.
	OfflineHistoryWindowMonths = 12
	// OfflineHistoryMaxPerEntity is the per-entity event limit of the offline
	// history window.
	OfflineHistoryMaxPerEntity = 100
	// OfflineHistoryMaxTotal is the per-collection event limit of the offline
	// history window.
	OfflineHistoryMaxTotal = 20000
)

// OfflineHistoryWindow describes the bounds applied to snapshot history and
// whether any collection event was left out of the snapshot.
type OfflineHistoryWindow struct {
	Months       int  `json:"months"`
	MaxPerEntity int  `json:"maxPerEntity"`
	MaxTotal     int  `json:"maxTotal"`
	Truncated    bool `json:"truncated"`
}

// OfflineHistoryEvent is one history event in the offline snapshot. It carries
// the REST entity history event shape plus the entity ID needed because the
// snapshot stores all collection events in one list.
type OfflineHistoryEvent struct {
	EntityID uuid.UUID `json:"entityId"`
	EntityHistoryEvent
}

// offlineSnapshotHistoryQuery selects the newest events of each entity within
// the age window, keeps at most maxPerEntity per entity, and orders the result
// newest first. maxEntityRank exposes whether a per-entity limit was exceeded.
const offlineSnapshotHistoryQuery = `
WITH ranked AS (
	SELECT
		id, entity_id, revision_id, occurred_at, kind, source,
		actor_user_id, actor_name, actor_kind, payload,
		ROW_NUMBER() OVER (
			PARTITION BY entity_id
			ORDER BY occurred_at DESC, id DESC
		) AS entity_rank
	FROM entity_history_events
	WHERE group_id = $1 AND occurred_at >= $2
),
ranked_with_max AS (
	SELECT ranked.*, MAX(entity_rank) OVER () AS max_entity_rank
	FROM ranked
)
SELECT
	id, entity_id, revision_id, occurred_at, kind, source,
	actor_user_id, actor_name, actor_kind, payload, max_entity_rank
FROM ranked_with_max
WHERE entity_rank <= $3
ORDER BY occurred_at DESC, id DESC
LIMIT $4`

const offlineSnapshotHistoryOlderQuery = `
SELECT CASE WHEN EXISTS (
	SELECT 1
	FROM entity_history_events
	WHERE group_id = $1 AND occurred_at < $2
) THEN 1 ELSE 0 END`

func readOfflineSnapshotHistory(
	ctx context.Context,
	client *ent.Client,
	gid uuid.UUID,
	capturedAt time.Time,
) ([]OfflineHistoryEvent, OfflineHistoryWindow, error) {
	window := OfflineHistoryWindow{
		Months:       OfflineHistoryWindowMonths,
		MaxPerEntity: OfflineHistoryMaxPerEntity,
		MaxTotal:     OfflineHistoryMaxTotal,
	}
	cutoff := capturedAt.UTC().AddDate(0, -OfflineHistoryWindowMonths, 0)

	rows, err := client.QueryContext(
		ctx,
		offlineSnapshotHistoryQuery,
		gid,
		cutoff,
		OfflineHistoryMaxPerEntity,
		OfflineHistoryMaxTotal+1,
	)
	if err != nil {
		return nil, OfflineHistoryWindow{}, err
	}
	defer func() { _ = rows.Close() }()

	events := make([]OfflineHistoryEvent, 0)
	var maxEntityRank int64
	for rows.Next() {
		var (
			entityID         uuid.UUID
			eventID          uuid.UUID
			revisionID       uuid.UUID
			occurredAt       time.Time
			kind             string
			source           string
			actorID          uuid.UUID
			actorName        string
			actorKind        string
			payloadRaw       []byte
			rowMaxEntityRank int64
		)
		if err := rows.Scan(
			&eventID,
			&entityID,
			&revisionID,
			&occurredAt,
			&kind,
			&source,
			&actorID,
			&actorName,
			&actorKind,
			&payloadRaw,
			&rowMaxEntityRank,
		); err != nil {
			return nil, OfflineHistoryWindow{}, err
		}
		var actorIDPtr *uuid.UUID
		if actorID != uuid.Nil {
			id := actorID
			actorIDPtr = &id
		}
		var payload map[string]any
		if len(payloadRaw) > 0 {
			if err := json.Unmarshal(payloadRaw, &payload); err != nil {
				return nil, OfflineHistoryWindow{}, err
			}
		}
		events = append(events, OfflineHistoryEvent{
			EntityID: entityID,
			EntityHistoryEvent: newEntityHistoryEvent(
				eventID,
				revisionID,
				occurredAt,
				HistoryKind(kind),
				HistorySource(source),
				actorIDPtr,
				actorName,
				HistoryActorKind(actorKind),
				payload,
			),
		})
		if rowMaxEntityRank > maxEntityRank {
			maxEntityRank = rowMaxEntityRank
		}
	}
	if err := rows.Err(); err != nil {
		return nil, OfflineHistoryWindow{}, err
	}

	if len(events) > OfflineHistoryMaxTotal {
		events = events[:OfflineHistoryMaxTotal]
		window.Truncated = true
	}
	if maxEntityRank > int64(OfflineHistoryMaxPerEntity) {
		window.Truncated = true
	}

	olderRows, err := client.QueryContext(ctx, offlineSnapshotHistoryOlderQuery, gid, cutoff)
	if err != nil {
		return nil, OfflineHistoryWindow{}, err
	}
	defer func() { _ = olderRows.Close() }()
	if !olderRows.Next() {
		if err := olderRows.Err(); err != nil {
			return nil, OfflineHistoryWindow{}, err
		}
		return nil, OfflineHistoryWindow{}, errors.New("offline snapshot history window check returned no rows")
	}
	var older int64
	if err := olderRows.Scan(&older); err != nil {
		return nil, OfflineHistoryWindow{}, err
	}
	if err := olderRows.Err(); err != nil {
		return nil, OfflineHistoryWindow{}, err
	}
	if older != 0 {
		window.Truncated = true
	}

	return events, window, nil
}
