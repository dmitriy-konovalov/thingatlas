package services

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityhistoryevent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

const (
	entityHistoryExportTable = "entity_history_events"
	historyAtticName         = "Attic"
	historyChairName         = "Chair"
	historyDescriptionKey    = "description"
	historyLocationKey       = "location"
	historyParentKey         = "parent"
)

type historySourceFixture struct {
	groupID     uuid.UUID
	locationID  uuid.UUID
	itemID      uuid.UUID
	childID     uuid.UUID
	revisionID  uuid.UUID
	occurredAt  time.Time
	actorUserID uuid.UUID
	appKeyID    uuid.UUID
	actorName   string
}

func TestCollectionImportRestoresEntityHistory(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name        string
		preserveIDs bool
	}{
		{name: "regenerates IDs", preserveIDs: false},
		{name: "preserves IDs", preserveIDs: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runCollectionHistoryRoundTripScenario(t, ctx, tClient, tRepos, tSvc.Exports, "sqlite3", tUser.ID, tc.preserveIDs)
		})
	}
}

func TestPostgresCollectionImportRestoresEntityHistory(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name        string
		preserveIDs bool
	}{
		{name: "regenerates IDs", preserveIDs: false},
		{name: "preserves IDs", preserveIDs: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, repos, svc := newPostgresImportTestEnv(t)
			bootstrap, err := repos.Groups.GroupCreate(ctx, "pg-history-roundtrip-user-"+fk.Str(6), uuid.Nil)
			require.NoError(t, err)
			user := createPostgresImportUser(t, ctx, repos, bootstrap.ID)
			runCollectionHistoryRoundTripScenario(t, ctx, client, repos, svc, "postgres", user.ID, tc.preserveIDs)
		})
	}
}

func runCollectionHistoryRoundTripScenario(
	t *testing.T,
	ctx context.Context,
	client *ent.Client,
	repos *repo.AllRepos,
	svc *ExportService,
	dialect string,
	userID uuid.UUID,
	preserveIDs bool,
) {
	t.Helper()
	fixture := seedHistorySourceFixture(t, ctx, client, repos)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(context.Background(), client.Sql(), dialect, fixture.groupID))
	})

	sourceEvents := entityHistoryByEntity(t, ctx, client, fixture.groupID)
	sourceTotal := countHistoryEvents(sourceEvents)
	require.Len(t, sourceEvents[fixture.locationID], 2, "location keeps its created and custom events")
	require.Len(t, sourceEvents[fixture.itemID], 2, "item keeps its created and snapshot-author event")
	require.Len(t, sourceEvents[fixture.childID], 1, "child keeps its created event")

	archive := exportHistoryArchive(t, ctx, repos, svc, fixture.groupID)
	assertArchiveIncludesHistory(t, archive, sourceTotal)
	if preserveIDs {
		// Preserved IDs must be globally unique across collections; remove the
		// source collection first to model moving an archive to another server.
		require.NoError(t, wipeGroup(ctx, client.Sql(), dialect, fixture.groupID))
	}

	dst, err := repos.Groups.GroupCreate(ctx, "history-roundtrip-dst-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(context.Background(), client.Sql(), dialect, dst.ID))
	})

	_, finished := runStagedImport(t, ctx, repos, svc, dst.ID, userID, archive, preserveIDs)
	require.Equal(t, "completed", finished.Status, "history round-trip import failed: %s", finished.Error)

	entityMap := destinationEntityMap(t, ctx, client, dst.ID, map[string]uuid.UUID{
		historyAtticName: fixture.locationID,
		historyChairName: fixture.itemID,
		"Battery":        fixture.childID,
	}, preserveIDs)

	dstEvents := entityHistoryByEntity(t, ctx, client, dst.ID)
	assert.Len(t, dstEvents, len(sourceEvents),
		"import must not synthesize imported events when history was restored")
	assert.Equal(t, sourceTotal, countHistoryEvents(dstEvents),
		"restored history must keep the exact archive event count")

	for sourceEntityID, sourceList := range sourceEvents {
		dstEntityID := entityMap[sourceEntityID]
		dstList := dstEvents[dstEntityID]
		require.Len(t, dstList, len(sourceList), "event count for entity %s", sourceEntityID)
		for i := range sourceList {
			assertRestoredHistoryEvent(t, sourceList[i], dstList[i], dst.ID, dstEntityID, preserveIDs)
		}
	}
}

func TestCollectionImportHistorySynthesis(t *testing.T) {
	ctx := context.Background()
	runHistorySynthesisScenarios(t, ctx, tClient, tRepos, tSvc.Exports, "sqlite3", tUser.ID)
}

func TestPostgresCollectionImportHistorySynthesis(t *testing.T) {
	ctx := context.Background()
	client, repos, svc := newPostgresImportTestEnv(t)
	bootstrap, err := repos.Groups.GroupCreate(ctx, "pg-history-synthesis-user-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	user := createPostgresImportUser(t, ctx, repos, bootstrap.ID)
	runHistorySynthesisScenarios(t, ctx, client, repos, svc, "postgres", user.ID)
}

func runHistorySynthesisScenarios(
	t *testing.T,
	ctx context.Context,
	client *ent.Client,
	repos *repo.AllRepos,
	svc *ExportService,
	dialect string,
	userID uuid.UUID,
) {
	t.Helper()
	fixture := seedHistorySourceFixture(t, ctx, client, repos)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(context.Background(), client.Sql(), dialect, fixture.groupID))
	})
	sourceEvents := entityHistoryByEntity(t, ctx, client, fixture.groupID)
	sourceTotal := countHistoryEvents(sourceEvents)
	archive := exportHistoryArchive(t, ctx, repos, svc, fixture.groupID)
	user, err := repos.Users.GetOneID(ctx, userID)
	require.NoError(t, err)

	t.Run("old archive without history gets imported events", func(t *testing.T) {
		oldArchive := rewriteHistoryArchive(t, archive, func(entries map[string][]byte) {
			delete(entries, entityHistoryExportTable+".json")
		})
		dst, err := repos.Groups.GroupCreate(ctx, "history-old-archive-dst-"+fk.Str(6), uuid.Nil)
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, wipeGroup(context.Background(), client.Sql(), dialect, dst.ID))
		})

		_, finished := runStagedImport(t, ctx, repos, svc, dst.ID, userID, oldArchive, false)
		require.Equal(t, "completed", finished.Status, "old archive import failed: %s", finished.Error)

		entityMap := destinationEntityMap(t, ctx, client, dst.ID, map[string]uuid.UUID{
			historyAtticName: fixture.locationID,
			historyChairName: fixture.itemID,
			"Battery":        fixture.childID,
		}, false)
		dstEvents := entityHistoryByEntity(t, ctx, client, dst.ID)
		require.Len(t, dstEvents, 3, "old archive import must add one event per imported entity")
		atticID := entityMap[fixture.locationID]
		chairID := entityMap[fixture.itemID]
		batteryID := entityMap[fixture.childID]

		require.Len(t, dstEvents[atticID], 1)
		assertSyntheticImportedEvent(t, dstEvents[atticID][0], dst.ID, atticID, userID, user.Name, map[string]any{
			historyLocationKey: nil,
			historyParentKey:   nil,
		})
		require.Len(t, dstEvents[chairID], 1)
		assertSyntheticImportedEvent(t, dstEvents[chairID][0], dst.ID, chairID, userID, user.Name, map[string]any{
			historyLocationKey: historyNamedRef(atticID, historyAtticName),
			historyParentKey:   historyNamedRef(atticID, historyAtticName),
		})
		require.Len(t, dstEvents[batteryID], 1)
		assertSyntheticImportedEvent(t, dstEvents[batteryID][0], dst.ID, batteryID, userID, user.Name, map[string]any{
			historyLocationKey: historyNamedRef(atticID, historyAtticName),
			historyParentKey:   historyNamedRef(chairID, historyChairName),
		})
	})

	t.Run("restored history skips synthetic imported event", func(t *testing.T) {
		mixedArchive := rewriteHistoryArchive(t, archive, func(entries map[string][]byte) {
			var rows []map[string]any
			require.NoError(t, json.Unmarshal(entries[entityHistoryExportTable+".json"], &rows))
			filtered := make([]map[string]any, 0, len(rows))
			for _, row := range rows {
				if row["entity_id"] != fixture.childID.String() {
					filtered = append(filtered, row)
				}
			}
			data, err := json.Marshal(filtered)
			require.NoError(t, err)
			entries[entityHistoryExportTable+".json"] = data
		})
		dst, err := repos.Groups.GroupCreate(ctx, "history-mixed-dst-"+fk.Str(6), uuid.Nil)
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, wipeGroup(context.Background(), client.Sql(), dialect, dst.ID))
		})

		_, finished := runStagedImport(t, ctx, repos, svc, dst.ID, userID, mixedArchive, false)
		require.Equal(t, "completed", finished.Status, "mixed history import failed: %s", finished.Error)

		entityMap := destinationEntityMap(t, ctx, client, dst.ID, map[string]uuid.UUID{
			historyAtticName: fixture.locationID,
			historyChairName: fixture.itemID,
			"Battery":        fixture.childID,
		}, false)
		dstEvents := entityHistoryByEntity(t, ctx, client, dst.ID)

		for _, sourceEntityID := range []uuid.UUID{fixture.locationID, fixture.itemID} {
			dstEntityID := entityMap[sourceEntityID]
			sourceList := sourceEvents[sourceEntityID]
			dstList := dstEvents[dstEntityID]
			require.Len(t, dstList, len(sourceList), "restored entity %s must not gain an imported event", sourceEntityID)
			for i := range sourceList {
				assertRestoredHistoryEvent(t, sourceList[i], dstList[i], dst.ID, dstEntityID, false)
			}
		}

		childID := entityMap[fixture.childID]
		require.Len(t, dstEvents[childID], 1, "entity without restored history gets exactly one imported event")
		atticID := entityMap[fixture.locationID]
		chairID := entityMap[fixture.itemID]
		assertSyntheticImportedEvent(t, dstEvents[childID][0], dst.ID, childID, userID, user.Name, map[string]any{
			historyLocationKey: historyNamedRef(atticID, historyAtticName),
			historyParentKey:   historyNamedRef(chairID, historyChairName),
		})
	})

	t.Run("legacy archive history source offline normalizes to app", func(t *testing.T) {
		legacyArchive := rewriteHistoryArchive(t, archive, func(entries map[string][]byte) {
			var rows []map[string]any
			require.NoError(t, json.Unmarshal(entries[entityHistoryExportTable+".json"], &rows))
			require.NotEmpty(t, rows)
			for _, row := range rows {
				row["source"] = "offline"
			}
			data, err := json.Marshal(rows)
			require.NoError(t, err)
			entries[entityHistoryExportTable+".json"] = data
		})
		dst, err := repos.Groups.GroupCreate(ctx, "history-legacy-source-dst-"+fk.Str(6), uuid.Nil)
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, wipeGroup(context.Background(), client.Sql(), dialect, dst.ID))
		})

		_, finished := runStagedImport(t, ctx, repos, svc, dst.ID, userID, legacyArchive, false)
		require.Equal(t, "completed", finished.Status, "legacy history source import failed: %s", finished.Error)

		dstEvents := entityHistoryByEntity(t, ctx, client, dst.ID)
		require.Equal(t, sourceTotal, countHistoryEvents(dstEvents))
		for _, events := range dstEvents {
			for _, event := range events {
				assert.Equal(t, entityhistoryevent.SourceApp, event.Source,
					"older archives with source offline must import as app")
			}
		}
	})

	t.Run("repeated import does not duplicate events", func(t *testing.T) {
		for _, preserveIDs := range []bool{false, true} {
			name := "regenerates IDs"
			if preserveIDs {
				name = "preserves IDs"
			}
			t.Run(name, func(t *testing.T) {
				dst, err := repos.Groups.GroupCreate(ctx, "history-repeat-dst-"+fk.Str(6), uuid.Nil)
				require.NoError(t, err)
				t.Cleanup(func() {
					require.NoError(t, wipeGroup(context.Background(), client.Sql(), dialect, dst.ID))
				})

				if preserveIDs {
					// Preserved IDs must not exist in another collection on the
					// same server; remove the source before importing.
					require.NoError(t, wipeGroup(ctx, client.Sql(), dialect, fixture.groupID))
				}
				_, first := runStagedImport(t, ctx, repos, svc, dst.ID, userID, archive, preserveIDs)
				require.Equal(t, "completed", first.Status, "first import failed: %s", first.Error)
				firstEvents := entityHistoryByEntity(t, ctx, client, dst.ID)
				require.Equal(t, sourceTotal, countHistoryEvents(firstEvents))

				require.NoError(t, wipeGroup(ctx, client.Sql(), dialect, dst.ID))
				_, second := runStagedImport(t, ctx, repos, svc, dst.ID, userID, archive, preserveIDs)
				require.Equal(t, "completed", second.Status, "repeated import failed: %s", second.Error)
				secondEvents := entityHistoryByEntity(t, ctx, client, dst.ID)
				assert.Equal(t, sourceTotal, countHistoryEvents(secondEvents),
					"repeated import must keep the same event count, not duplicate it")
				assert.Len(t, secondEvents, len(firstEvents))
			})
		}
	})
}

func TestCollectionImportRejectsHistoryEntityOutsideArchive(t *testing.T) {
	ctx := context.Background()
	fixture := seedHistorySourceFixture(t, ctx, tClient, tRepos)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(context.Background(), tClient.Sql(), "sqlite3", fixture.groupID))
	})
	archive := exportHistoryArchive(t, ctx, tRepos, tSvc.Exports, fixture.groupID)

	victim, err := tRepos.Groups.GroupCreate(ctx, "history-victim-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	victimType, err := tRepos.EntityTypes.GetDefault(ctx, victim.ID, true)
	require.NoError(t, err)
	victimEntity, err := tRepos.Entities.Create(ctx, victim.ID, repo.EntityCreate{
		Name:         "Victim Vault",
		EntityTypeID: victimType.ID,
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(context.Background(), tClient.Sql(), "sqlite3", victim.ID))
	})

	tampered := rewriteHistoryArchive(t, archive, func(entries map[string][]byte) {
		var rows []map[string]any
		require.NoError(t, json.Unmarshal(entries[entityHistoryExportTable+".json"], &rows))
		require.NotEmpty(t, rows)
		rows[0]["entity_id"] = victimEntity.ID.String()
		data, err := json.Marshal(rows)
		require.NoError(t, err)
		entries[entityHistoryExportTable+".json"] = data
	})

	dst, err := tRepos.Groups.GroupCreate(ctx, "history-tampered-dst-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(context.Background(), tClient.Sql(), "sqlite3", dst.ID))
	})

	_, finished := runStagedImport(t, ctx, tRepos, tSvc.Exports, dst.ID, tUser.ID, tampered, false)
	require.Equal(t, "failed", finished.Status, "history row referencing a foreign entity must fail the import")
	assert.Contains(t, finished.Error, "not part of this export")

	dstEntities, err := tClient.Entity.Query().Where(entity.HasGroupWith(group.ID(dst.ID))).Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, dstEntities, "failed import must roll back imported entities")
	dstHistory, err := tClient.EntityHistoryEvent.Query().Where(entityhistoryevent.GroupID(dst.ID)).Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, dstHistory, "failed import must roll back imported history")
}

func TestCollectionImportHistoryIsTransactional(t *testing.T) {
	ctx := context.Background()
	fixture := seedHistorySourceFixture(t, ctx, tClient, tRepos)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(context.Background(), tClient.Sql(), "sqlite3", fixture.groupID))
	})
	archive := exportHistoryArchive(t, ctx, tRepos, tSvc.Exports, fixture.groupID)
	oldArchive := rewriteHistoryArchive(t, archive, func(entries map[string][]byte) {
		delete(entries, entityHistoryExportTable+".json")
	})

	for _, tc := range []struct {
		name    string
		archive []byte
	}{
		{name: "restored history insert fails", archive: archive},
		{name: "synthetic imported event insert fails", archive: oldArchive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trigger := "block_history_insert_" + uuid.NewString()[:8]
			_, err := tClient.Sql().ExecContext(ctx, `CREATE TRIGGER `+trigger+`
				BEFORE INSERT ON entity_history_events
				BEGIN
					SELECT RAISE(ABORT, 'history insert blocked');
				END`)
			require.NoError(t, err)
			t.Cleanup(func() {
				_, _ = tClient.Sql().ExecContext(context.Background(), `DROP TRIGGER IF EXISTS `+trigger)
			})

			dst, err := tRepos.Groups.GroupCreate(ctx, "history-tx-dst-"+fk.Str(6), uuid.Nil)
			require.NoError(t, err)
			t.Cleanup(func() {
				require.NoError(t, wipeGroup(context.Background(), tClient.Sql(), "sqlite3", dst.ID))
			})

			_, finished := runStagedImport(t, ctx, tRepos, tSvc.Exports, dst.ID, tUser.ID, tc.archive, false)
			require.Equal(t, "failed", finished.Status, "blocked history insert must fail the import")
			assert.Contains(t, finished.Error, "history insert blocked")

			entities, err := tClient.Entity.Query().Where(entity.HasGroupWith(group.ID(dst.ID))).Count(ctx)
			require.NoError(t, err)
			assert.Zero(t, entities, "failed history insert must roll back the imported entities")
			history, err := tClient.EntityHistoryEvent.Query().Where(entityhistoryevent.GroupID(dst.ID)).Count(ctx)
			require.NoError(t, err)
			assert.Zero(t, history, "failed import must leave no history rows")
		})
	}
}

func seedHistorySourceFixture(
	t *testing.T,
	ctx context.Context,
	client *ent.Client,
	repos *repo.AllRepos,
) historySourceFixture {
	t.Helper()
	groupRow, err := repos.Groups.GroupCreate(ctx, "history-source-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)

	locationType, err := repos.EntityTypes.GetDefault(ctx, groupRow.ID, true)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, groupRow.ID, false)
	require.NoError(t, err)

	location, err := repos.Entities.Create(ctx, groupRow.ID, repo.EntityCreate{
		Name:         historyAtticName,
		EntityTypeID: locationType.ID,
	})
	require.NoError(t, err)
	item, err := repos.Entities.Create(ctx, groupRow.ID, repo.EntityCreate{
		Name:         historyChairName,
		ParentID:     location.ID,
		EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)
	child, err := repos.Entities.Create(ctx, groupRow.ID, repo.EntityCreate{
		Name:         "Battery",
		ParentID:     item.ID,
		LocationID:   location.ID,
		EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)

	fixture := historySourceFixture{
		groupID:     groupRow.ID,
		locationID:  location.ID,
		itemID:      item.ID,
		childID:     child.ID,
		revisionID:  uuid.New(),
		occurredAt:  time.Date(2026, 12, 30, 10, 15, 30, 0, time.UTC),
		actorUserID: uuid.New(),
		appKeyID:    uuid.New(),
		actorName:   "Snapshot Author",
	}

	tx, err := client.Tx(ctx)
	require.NoError(t, err)
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	require.NoError(t, repos.Entities.AppendHistoryEvents(ctx, tx, []repo.EntityHistoryEventCreate{
		{
			GroupID:    fixture.groupID,
			EntityID:   fixture.itemID,
			RevisionID: fixture.revisionID,
			OccurredAt: fixture.occurredAt,
			Kind:       repo.HistoryKindUpdated,
			Actor: repo.HistoryActor{
				UserID:   &fixture.actorUserID,
				AppKeyID: &fixture.appKeyID,
				Name:     fixture.actorName,
				Kind:     repo.HistoryActorUser,
				Source:   repo.HistorySourceAPI,
			},
			Payload: map[string]any{
				"changes": []any{
					map[string]any{"key": "name", "old": historyChairName, "new": "Armchair"},
					map[string]any{
						"key": "tags",
						"old": []any{},
						"new": []any{map[string]any{
							"id":   "11111111-1111-4111-8111-111111111111",
							"name": "Fragile",
						}},
					},
				},
			},
		},
		{
			GroupID:    fixture.groupID,
			EntityID:   fixture.locationID,
			RevisionID: uuid.New(),
			OccurredAt: fixture.occurredAt.Add(-time.Hour),
			Kind:       repo.HistoryKindUpdated,
			Actor: repo.HistoryActor{
				UserID: &fixture.actorUserID,
				Name:   "Location Keeper",
				Kind:   repo.HistoryActorUser,
				Source: repo.HistorySourceWeb,
			},
			Payload: map[string]any{
				"changes": []any{
					map[string]any{"key": historyDescriptionKey, "old": nil, "new": "Storage"},
				},
			},
		},
	}))
	require.NoError(t, tx.Commit())
	committed = true
	return fixture
}

func exportHistoryArchive(t *testing.T, ctx context.Context, repos *repo.AllRepos, svc *ExportService, gid uuid.UUID) []byte {
	t.Helper()
	row, err := repos.Exports.Create(ctx, gid)
	require.NoError(t, err)
	artifactPath, _, err := svc.buildArtifact(ctx, row.ID, gid)
	require.NoError(t, err)

	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	raw, err := bucket.ReadAll(ctx, repos.Attachments.GetFullPath(artifactPath))
	require.NoError(t, err)
	return raw
}

func assertArchiveIncludesHistory(t *testing.T, archive []byte, expectedEvents int) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	require.NoError(t, err)
	manifest, err := readManifest(zr)
	require.NoError(t, err)
	assert.Equal(t, ExportSchemaVersion, manifest.SchemaVersion,
		"adding the additive history table must not bump the export schema version")
	assert.Equal(t, expectedEvents, manifest.Counts[entityHistoryExportTable])
	rows, err := readTableJSON(zr, entityHistoryExportTable+".json")
	require.NoError(t, err)
	assert.Len(t, rows, expectedEvents, "archive must contain the entity history table")
}

func destinationEntityMap(
	t *testing.T,
	ctx context.Context,
	client *ent.Client,
	gid uuid.UUID,
	sourceIDsByName map[string]uuid.UUID,
	preserveIDs bool,
) map[uuid.UUID]uuid.UUID {
	t.Helper()
	entities, err := client.Entity.Query().Where(entity.HasGroupWith(group.ID(gid))).All(ctx)
	require.NoError(t, err)
	require.Len(t, entities, len(sourceIDsByName))
	byName := make(map[string]uuid.UUID, len(entities))
	for _, row := range entities {
		byName[row.Name] = row.ID
	}
	out := make(map[uuid.UUID]uuid.UUID, len(sourceIDsByName))
	for name, sourceID := range sourceIDsByName {
		dstID, ok := byName[name]
		require.True(t, ok, "imported entity %q must exist", name)
		if preserveIDs {
			assert.Equal(t, sourceID, dstID, "preserveIds must keep %q's original ID", name)
		} else {
			assert.NotEqual(t, sourceID, dstID, "default import must remap %q's ID", name)
		}
		out[sourceID] = dstID
	}
	return out
}

func entityHistoryByEntity(t *testing.T, ctx context.Context, client *ent.Client, gid uuid.UUID) map[uuid.UUID][]*ent.EntityHistoryEvent {
	t.Helper()
	events, err := client.EntityHistoryEvent.Query().
		Where(entityhistoryevent.GroupID(gid)).
		All(ctx)
	require.NoError(t, err)
	byEntity := make(map[uuid.UUID][]*ent.EntityHistoryEvent)
	for _, event := range events {
		byEntity[event.EntityID] = append(byEntity[event.EntityID], event)
	}
	for entityID := range byEntity {
		sort.Slice(byEntity[entityID], func(i, j int) bool {
			left, right := byEntity[entityID][i], byEntity[entityID][j]
			if !left.OccurredAt.Equal(right.OccurredAt) {
				return left.OccurredAt.Before(right.OccurredAt)
			}
			if left.RevisionID != right.RevisionID {
				return left.RevisionID.String() < right.RevisionID.String()
			}
			if left.Kind != right.Kind {
				return left.Kind < right.Kind
			}
			return left.ActorName < right.ActorName
		})
	}
	return byEntity
}

func countHistoryEvents(byEntity map[uuid.UUID][]*ent.EntityHistoryEvent) int {
	total := 0
	for _, events := range byEntity {
		total += len(events)
	}
	return total
}

func assertRestoredHistoryEvent(
	t *testing.T,
	source, restored *ent.EntityHistoryEvent,
	groupID, entityID uuid.UUID,
	preserveIDs bool,
) {
	t.Helper()
	assert.Equal(t, groupID, restored.GroupID)
	assert.Equal(t, entityID, restored.EntityID)
	assert.Equal(t, source.RevisionID, restored.RevisionID, "revision_id must be preserved")
	assert.True(t, source.OccurredAt.Equal(restored.OccurredAt),
		"occurred_at must be preserved: source %s, restored %s", source.OccurredAt, restored.OccurredAt)
	assert.Equal(t, source.Kind, restored.Kind)
	assert.Equal(t, source.Source, restored.Source)
	assert.Equal(t, source.ActorName, restored.ActorName, "actor_name must be preserved")
	assert.Equal(t, source.ActorKind, restored.ActorKind)
	assertOptionalUUIDEqual(t, source.ActorUserID, restored.ActorUserID, "actor_user_id must stay a snapshot")
	assertOptionalUUIDEqual(t, source.AppKeyID, restored.AppKeyID, "app_key_id must stay a snapshot")
	assert.Equal(t, source.Payload, restored.Payload, "payload must be restored unchanged")
	if preserveIDs {
		assert.Equal(t, source.ID, restored.ID)
	} else {
		assert.NotEqual(t, source.ID, restored.ID)
	}
}

func assertOptionalUUIDEqual(t *testing.T, expected, actual *uuid.UUID, message string) {
	t.Helper()
	if expected == nil {
		assert.Nil(t, actual, message)
		return
	}
	require.NotNil(t, actual, message)
	assert.Equal(t, *expected, *actual, message)
}

func assertSyntheticImportedEvent(
	t *testing.T,
	event *ent.EntityHistoryEvent,
	gid, entityID, userID uuid.UUID,
	userName string,
	expectedPayload map[string]any,
) {
	t.Helper()
	require.NotNil(t, event)
	assert.Equal(t, gid, event.GroupID)
	assert.Equal(t, entityID, event.EntityID)
	assert.Equal(t, entityhistoryevent.KindImported, event.Kind)
	assert.Equal(t, entityhistoryevent.SourceImport, event.Source)
	assert.Equal(t, entityhistoryevent.ActorKindUser, event.ActorKind)
	require.NotNil(t, event.ActorUserID)
	assert.Equal(t, userID, *event.ActorUserID)
	assert.Nil(t, event.AppKeyID)
	assert.Equal(t, userName, event.ActorName)
	assert.False(t, event.OccurredAt.IsZero())
	assert.Equal(t, expectedPayload, event.Payload)
}

func historyNamedRef(id uuid.UUID, name string) map[string]any {
	return map[string]any{"id": id.String(), "name": name}
}

func rewriteHistoryArchive(t *testing.T, raw []byte, mutate func(entries map[string][]byte)) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	entries := make(map[string][]byte, len(zr.File))
	order := make([]string, 0, len(zr.File))
	for _, file := range zr.File {
		rc, err := file.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.NoError(t, rc.Close())
		entries[file.Name] = data
		order = append(order, file.Name)
	}
	mutate(entries)

	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, name := range order {
		data, ok := entries[name]
		if !ok {
			continue
		}
		writer, err := zw.Create(name)
		require.NoError(t, err)
		_, err = writer.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return out.Bytes()
}
