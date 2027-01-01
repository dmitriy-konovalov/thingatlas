package repo

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityfield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/templatefield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

func TestEntityRepository_OfflineSnapshotComposition(t *testing.T) {
	ctx := context.Background()

	groupA, err := tRepos.Groups.GroupCreate(ctx, "Snapshot A", uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tRepos.Groups.GroupDelete(context.Background(), groupA.ID) })

	groupB, err := tRepos.Groups.GroupCreate(ctx, "Snapshot B", uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tRepos.Groups.GroupDelete(context.Background(), groupB.ID) })

	legacyLabelOrigins := []string{"https://homebox.example.com", "http://localhost:7745"}
	_, err = tRepos.Groups.GroupUpdate(ctx, groupA.ID, GroupUpdate{
		Name:               "Snapshot A",
		Currency:           "usd",
		LegacyLabelOrigins: legacyLabelOrigins,
	})
	require.NoError(t, err)

	itemTypeA, err := tRepos.EntityTypes.GetDefault(ctx, groupA.ID, false)
	require.NoError(t, err)
	locationTypeA, err := tRepos.EntityTypes.GetDefault(ctx, groupA.ID, true)
	require.NoError(t, err)
	itemTypeB, err := tRepos.EntityTypes.GetDefault(ctx, groupB.ID, false)
	require.NoError(t, err)

	parentTag, err := tRepos.Tags.Create(ctx, groupA.ID, TagCreate{
		Name:        "Tools",
		Description: "Tool tags",
		Color:       "#123456",
		Icon:        "wrench",
	})
	require.NoError(t, err)
	childTag, err := tRepos.Tags.Create(ctx, groupA.ID, TagCreate{
		Name:        "Cordless",
		Description: "Battery tools",
		ParentID:    parentTag.ID,
	})
	require.NoError(t, err)
	foreignTag, err := tRepos.Tags.Create(ctx, groupB.ID, TagCreate{Name: "Foreign tag"})
	require.NoError(t, err)
	require.NotEqual(t, uuid.Nil, foreignTag.ID)

	location, err := tRepos.Entities.Create(ctx, groupA.ID, EntityCreate{
		Name:         "Workshop",
		Description:  "Main room",
		EntityTypeID: locationTypeA.ID,
	})
	require.NoError(t, err)

	purchaseDate := types.DateFromString("2026-01-15")
	soldDate := types.DateFromString("2026-03-20")
	warrantyExpires := types.DateFromString("2028-01-15")
	item, err := tRepos.Entities.Create(ctx, groupA.ID, EntityCreate{
		Name:         "Cordless drill",
		Description:  "18 V drill",
		ParentID:     location.ID,
		EntityTypeID: itemTypeA.ID,
		Quantity:     2,
		TagIDs:       []uuid.UUID{childTag.ID},
	})
	require.NoError(t, err)
	item, err = tRepos.Entities.UpdateByGroup(ctx, groupA.ID, EntityUpdate{
		ID:               item.ID,
		Name:             "Cordless drill",
		Description:      "18 V drill",
		Notes:            "Battery included",
		Quantity:         2,
		ParentID:         location.ID,
		EntityTypeID:     itemTypeA.ID,
		TagIDs:           []uuid.UUID{childTag.ID},
		AssetID:          42,
		SerialNumber:     "SN-001",
		ModelNumber:      "DR-18",
		Manufacturer:     "Drillco",
		PurchaseDate:     purchaseDate,
		PurchaseFrom:     "Hardware store",
		PurchasePrice:    199.99,
		SoldDate:         soldDate,
		SoldTo:           "Neighbor",
		SoldPrice:        120,
		SoldNotes:        "Sold used",
		LifetimeWarranty: false,
		WarrantyExpires:  warrantyExpires,
		WarrantyDetails:  "Two years",
		Insured:          true,
		Archived:         false,
		Fields: []EntityFieldData{
			{Name: testVoltageName, Type: "text", TextValue: "18 V"},
			{Name: "Cycles", Type: "number", NumberValue: 3},
			{Name: "Checked", Type: "boolean", BooleanValue: true},
			{Name: "Next service", Type: "time", TimeValue: stringPtr("2026-06-01T10:00:00Z")},
		},
	})
	require.NoError(t, err)

	nextService := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	_, err = tClient.EntityField.Update().
		Where(
			entityfield.NameEQ("Next service"),
			entityfield.HasEntityWith(entity.ID(item.ID)),
		).
		SetTimeValue(nextService).
		Save(ctx)
	require.NoError(t, err)

	nested, err := tRepos.Entities.Create(ctx, groupA.ID, EntityCreate{
		Name:         "Drill bit",
		ParentID:     item.ID,
		LocationID:   location.ID,
		EntityTypeID: itemTypeA.ID,
	})
	require.NoError(t, err)

	archived, err := tRepos.Entities.Create(ctx, groupA.ID, EntityCreate{
		Name:         "Old charger",
		ParentID:     location.ID,
		EntityTypeID: itemTypeA.ID,
	})
	require.NoError(t, err)
	archived, err = tRepos.Entities.UpdateByGroup(ctx, groupA.ID, EntityUpdate{
		ID:           archived.ID,
		Name:         "Old charger",
		ParentID:     location.ID,
		EntityTypeID: itemTypeA.ID,
		Archived:     true,
		Fields:       []EntityFieldData{},
	})
	require.NoError(t, err)

	photo := createTestAttachment(t, item.ID, "drill.png", attachmentTestPNG(t, 33), attachment.TypePhoto, true)
	require.NoError(t, tRepos.Attachments.CreateThumbnail(ctx, groupA.ID, photo.ID))
	thumbnail := loadAttachmentThumbnail(t, ctx, photo.ID)
	require.NotNil(t, thumbnail)
	t.Cleanup(func() {
		_ = tClient.Attachment.DeleteOneID(thumbnail.ID).Exec(context.Background())
		deleteAttachmentBlob(t, context.Background(), thumbnail.Path)
	})

	externalURL := "https://example.test/manual?id=1#page=2"
	external, err := tRepos.Attachments.CreateExternalLink(ctx, item.ID, externalURL, "Manual", MimeTypeLinkURL, attachment.TypeManual)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tClient.Attachment.DeleteOneID(external.ID).Exec(context.Background()) })

	legacy := createTestAttachment(t, item.ID, "legacy.bin", []byte("legacy"), attachment.TypeAttachment, false)
	legacyPath := groupB.ID.String() + "/documents/foreign-legacy-secret"
	_, err = tClient.Attachment.UpdateOneID(legacy.ID).SetPath(legacyPath).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { deleteAttachmentBlob(t, context.Background(), legacyPath) })

	// Foreign collection rows with unique names and ids must never appear.
	foreignItem, err := tRepos.Entities.Create(ctx, groupB.ID, EntityCreate{
		Name:         "Foreign secret drill",
		Description:  "Foreign secret description",
		EntityTypeID: itemTypeB.ID,
	})
	require.NoError(t, err)
	require.NotEqual(t, uuid.Nil, foreignItem.ID)

	snapshot, err := tRepos.Entities.OfflineSnapshot(ctx, groupA.ID)
	require.NoError(t, err)

	assert.Equal(t, 1, snapshot.ContractVersion)
	assert.Equal(t, groupA.ID, snapshot.CollectionID)
	assert.True(t, strings.HasPrefix(snapshot.SnapshotVersion, "snap_"))
	assert.NotEmpty(t, snapshot.SnapshotVersion)
	capturedAt, err := time.Parse(time.RFC3339, snapshot.CapturedAt)
	require.NoError(t, err)
	assert.Equal(t, time.UTC, capturedAt.Location())

	assert.Equal(t, OfflineSnapshotCollection{
		ID:                 groupA.ID,
		Name:               "Snapshot A",
		Currency:           "USD",
		LegacyLabelOrigins: legacyLabelOrigins,
		LabelSettings: LabelSettings{
			ShowDescription: false,
			ShowTags:        false,
			ShowLocation:    true,
		},
	}, snapshot.Collection)

	require.NotNil(t, snapshot.Tags)
	require.Len(t, snapshot.Tags, 2)
	tagsByID := make(map[uuid.UUID]OfflineSnapshotTag, len(snapshot.Tags))
	for _, tag := range snapshot.Tags {
		tagsByID[tag.ID] = tag
	}
	assert.Equal(t, uuid.Nil, tagsByID[parentTag.ID].ParentID)
	assert.Equal(t, "Tools", tagsByID[parentTag.ID].Name)
	assert.Equal(t, "Tool tags", tagsByID[parentTag.ID].Description)
	assert.Equal(t, "#123456", tagsByID[parentTag.ID].Color)
	assert.Equal(t, "wrench", tagsByID[parentTag.ID].Icon)
	assert.Equal(t, parentTag.ID, tagsByID[childTag.ID].ParentID)
	assert.Equal(t, "Cordless", tagsByID[childTag.ID].Name)

	require.NotNil(t, snapshot.EntityTypes)
	typesByID := make(map[uuid.UUID]OfflineSnapshotEntityType, len(snapshot.EntityTypes))
	for _, entityType := range snapshot.EntityTypes {
		typesByID[entityType.ID] = entityType
	}
	assert.True(t, typesByID[locationTypeA.ID].IsLocation)
	assert.False(t, typesByID[itemTypeA.ID].IsLocation)
	assert.Equal(t, itemTypeA.Name, typesByID[itemTypeA.ID].Name)

	require.NotNil(t, snapshot.Entities)
	require.Len(t, snapshot.Entities, 4)
	entitiesByID := make(map[uuid.UUID]OfflineSnapshotEntity, len(snapshot.Entities))
	for _, entity := range snapshot.Entities {
		entitiesByID[entity.ID] = entity
	}

	gotLocation := entitiesByID[location.ID]
	assert.Equal(t, "Workshop", gotLocation.Name)
	assert.Equal(t, locationTypeA.ID, *gotLocation.EntityTypeID)
	assert.Nil(t, gotLocation.ParentID)
	assert.Nil(t, gotLocation.LocationID)
	assert.NotNil(t, gotLocation.Fields)
	assert.NotNil(t, gotLocation.Attachments)

	gotItem := entitiesByID[item.ID]
	assert.Equal(t, "000-042", gotItem.AssetID)
	assert.Equal(t, "Cordless drill", gotItem.Name)
	assert.Equal(t, "18 V drill", gotItem.Description)
	assert.Equal(t, "Battery included", gotItem.Notes)
	assert.InDelta(t, 2.0, gotItem.Quantity, 0.000001)
	assert.True(t, gotItem.Insured)
	assert.False(t, gotItem.Archived)
	assert.Equal(t, location.ID, *gotItem.ParentID)
	assert.Nil(t, gotItem.LocationID)
	assert.Equal(t, itemTypeA.ID, *gotItem.EntityTypeID)
	assert.Equal(t, []uuid.UUID{childTag.ID}, gotItem.TagIDs)
	assert.Equal(t, "SN-001", gotItem.SerialNumber)
	assert.Equal(t, "DR-18", gotItem.ModelNumber)
	assert.Equal(t, "Drillco", gotItem.Manufacturer)
	require.NotNil(t, gotItem.PurchaseDate)
	assert.Equal(t, "2026-01-15", *gotItem.PurchaseDate)
	assert.Equal(t, "Hardware store", gotItem.PurchaseFrom)
	assert.InDelta(t, 199.99, gotItem.PurchasePrice, 0.000001)
	require.NotNil(t, gotItem.SoldDate)
	assert.Equal(t, "2026-03-20", *gotItem.SoldDate)
	assert.Equal(t, "Neighbor", gotItem.SoldTo)
	assert.InDelta(t, 120.0, gotItem.SoldPrice, 0.000001)
	assert.Equal(t, "Sold used", gotItem.SoldNotes)
	assert.False(t, gotItem.LifetimeWarranty)
	require.NotNil(t, gotItem.WarrantyExpires)
	assert.Equal(t, "2028-01-15", *gotItem.WarrantyExpires)
	assert.Equal(t, "Two years", gotItem.WarrantyDetails)
	assert.NotEmpty(t, gotItem.CreatedAt)
	assert.NotEmpty(t, gotItem.UpdatedAt)

	require.Len(t, gotItem.Fields, 4)
	fieldsByName := make(map[string]OfflineSnapshotField, len(gotItem.Fields))
	for _, field := range gotItem.Fields {
		fieldsByName[field.Name] = field
	}
	assert.Equal(t, "text", fieldsByName[testVoltageName].Type)
	assert.Equal(t, "18 V", fieldsByName[testVoltageName].TextValue)
	assert.Equal(t, 3, fieldsByName["Cycles"].NumberValue)
	assert.True(t, fieldsByName["Checked"].BooleanValue)
	require.NotNil(t, fieldsByName["Next service"].TimeValue)
	assert.Equal(t, "2026-06-01T10:00:00Z", *fieldsByName["Next service"].TimeValue)

	require.NotNil(t, gotItem.Attachments)
	originalID, thumbnailID, externalID, legacyID := photo.ID, thumbnail.ID, external.ID, legacy.ID
	var gotOriginal, gotThumbnail, gotExternal, gotLegacy *OfflineSnapshotAttachment
	for i := range gotItem.Attachments {
		switch gotItem.Attachments[i].ID {
		case originalID:
			gotOriginal = &gotItem.Attachments[i]
		case thumbnailID:
			gotThumbnail = &gotItem.Attachments[i]
		case externalID:
			gotExternal = &gotItem.Attachments[i]
		case legacyID:
			gotLegacy = &gotItem.Attachments[i]
		}
	}
	require.NotNil(t, gotOriginal)
	assert.Equal(t, offlineAttachmentKindOriginal, gotOriginal.Kind)
	assert.Equal(t, "photo", gotOriginal.Type)
	assert.True(t, gotOriginal.Primary)
	assert.Equal(t, "drill.png", gotOriginal.Title)
	assert.Equal(t, photo.MimeType, gotOriginal.MimeType)
	assert.Equal(t, photo.SizeBytes, gotOriginal.SizeBytes)
	assert.False(t, gotOriginal.ExternalLink)
	assert.Nil(t, gotOriginal.URL)
	require.NotNil(t, gotOriginal.ThumbnailID)
	assert.Equal(t, thumbnail.ID, *gotOriginal.ThumbnailID)
	assert.Nil(t, gotOriginal.ParentAttachmentID)

	require.NotNil(t, gotThumbnail)
	assert.Equal(t, "thumbnail", gotThumbnail.Kind)
	require.NotNil(t, gotThumbnail.ParentAttachmentID)
	assert.Equal(t, photo.ID, *gotThumbnail.ParentAttachmentID)
	assert.Equal(t, "thumbnail", gotThumbnail.Type)
	assert.False(t, gotThumbnail.Primary)
	assert.Equal(t, thumbnail.SizeBytes, gotThumbnail.SizeBytes)
	assert.False(t, gotThumbnail.ExternalLink)
	assert.Nil(t, gotThumbnail.URL)

	require.NotNil(t, gotExternal)
	assert.Equal(t, offlineAttachmentKindOriginal, gotExternal.Kind)
	assert.Equal(t, "manual", gotExternal.Type)
	assert.True(t, gotExternal.ExternalLink)
	require.NotNil(t, gotExternal.URL)
	assert.Equal(t, externalURL, *gotExternal.URL)
	assert.Equal(t, MimeTypeLinkURL, gotExternal.MimeType)
	assert.Equal(t, int64(0), gotExternal.SizeBytes)

	require.NotNil(t, gotLegacy, "online attachment metadata must stay present even with a legacy/foreign stored path")
	assert.Equal(t, offlineAttachmentKindOriginal, gotLegacy.Kind)
	assert.Equal(t, "attachment", gotLegacy.Type)
	assert.Equal(t, "legacy.bin", gotLegacy.Title)
	assert.False(t, gotLegacy.ExternalLink)
	assert.Nil(t, gotLegacy.URL)

	gotNested := entitiesByID[nested.ID]
	require.NotNil(t, gotNested.ParentID)
	assert.Equal(t, item.ID, *gotNested.ParentID)
	require.NotNil(t, gotNested.LocationID)
	assert.Equal(t, location.ID, *gotNested.LocationID)

	gotArchived := entitiesByID[archived.ID]
	assert.True(t, gotArchived.Archived)
	assert.Equal(t, location.ID, *gotArchived.ParentID)

	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	body := string(raw)
	assert.NotContains(t, body, groupB.ID.String())
	assert.NotContains(t, body, foreignTag.ID.String())
	assert.NotContains(t, body, foreignItem.ID.String())
	assert.NotContains(t, body, "Foreign secret drill")
	assert.NotContains(t, body, "Foreign secret description")
	assert.NotContains(t, body, photo.Path)
	assert.NotContains(t, body, thumbnail.Path)
	assert.NotContains(t, body, legacyPath)
	assert.Contains(t, body, `"parentId":null`)
	assert.Contains(t, body, `"locationId":null`)
}

func TestEntityRepository_OfflineSnapshotEmptyCollection(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "Empty snapshot", uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tRepos.Groups.GroupDelete(context.Background(), group.ID) })

	snapshot, err := tRepos.Entities.OfflineSnapshot(ctx, group.ID)
	require.NoError(t, err)
	assert.Equal(t, group.ID, snapshot.CollectionID)
	assert.Equal(t, group.ID, snapshot.Collection.ID)
	assert.Equal(t, "Empty snapshot", snapshot.Collection.Name)
	require.NotNil(t, snapshot.Collection.LegacyLabelOrigins)
	assert.Empty(t, snapshot.Collection.LegacyLabelOrigins)
	assert.NotNil(t, snapshot.Tags)
	assert.Empty(t, snapshot.Tags)
	assert.NotNil(t, snapshot.EntityTypes)
	assert.NotNil(t, snapshot.Entities)
	assert.Empty(t, snapshot.Entities)
}

func stringPtr(v string) *string { return &v }

func newOfflineSnapshotSQLiteRepos(t testing.TB) (*ent.Client, *AllRepos) {
	t.Helper()
	ctx := context.Background()
	dsn := "file:" + filepath.Join(t.TempDir(), "snapshot.db") +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout=5000&_fk=1&_time_format=sqlite"
	client, err := ent.Open("sqlite3", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))
	repos := New(client, tbus, config.Storage{
		PrefixPath: "/",
		ConnString: "file://" + t.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	return client, repos
}

func newOfflineSnapshotPostgresRepos(t testing.TB) (*ent.Client, *AllRepos) {
	t.Helper()
	client := postgresRevocationClient(t)
	repos := New(client, tbus, config.Storage{
		PrefixPath: "/",
		ConnString: "file://" + t.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	return client, repos
}

func runOfflineSnapshotSingleReadPoint(t *testing.T, client *ent.Client, repos *AllRepos) {
	t.Helper()
	ctx := context.Background()
	group, err := repos.Groups.GroupCreate(ctx, "Read point", uuid.Nil)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	tagRow, err := repos.Tags.Create(ctx, group.ID, TagCreate{Name: "before-tag"})
	require.NoError(t, err)
	secondTag, err := repos.Tags.Create(ctx, group.ID, TagCreate{Name: "second-tag"})
	require.NoError(t, err)
	item, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
		Name:         "before",
		EntityTypeID: itemType.ID,
		TagIDs:       []uuid.UUID{tagRow.ID},
	})
	require.NoError(t, err)
	_, err = repos.Groups.GroupUpdate(ctx, group.ID, GroupUpdate{
		Name:               "Read point",
		Currency:           "usd",
		LegacyLabelOrigins: []string{"https://before.example.com"},
	})
	require.NoError(t, err)
	item, err = repos.Entities.UpdateByGroup(ctx, group.ID, EntityUpdate{
		ID:           item.ID,
		Name:         "before",
		EntityTypeID: itemType.ID,
		TagIDs:       []uuid.UUID{tagRow.ID},
		Fields: []EntityFieldData{
			{Name: "State", Type: "text", TextValue: "before"},
		},
	})
	require.NoError(t, err)
	require.Len(t, item.Fields, 1)

	defaultName := "before-template"
	template, err := repos.EntityTemplates.Create(ctx, group.ID, EntityTemplateCreate{
		Name:        "Read point template",
		DefaultName: &defaultName,
		Fields:      []TemplateField{{Type: "text", Name: "State", TextValue: "before"}},
	})
	require.NoError(t, err)
	maintenance, err := repos.MaintEntry.Create(ctx, group.ID, item.ID, MaintenanceEntryCreate{
		ScheduledDate: types.DateFromString("2027-01-15"),
		Name:          "before-maintenance",
	})
	require.NoError(t, err)

	var writerErr error
	hook := func(context.Context) {
		writerCtx := context.Background()
		tx, err := client.Tx(writerCtx)
		if err != nil {
			writerErr = err
			return
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.Entity.UpdateOneID(item.ID).
			SetName("after").
			ClearTag().
			AddTagIDs(secondTag.ID).
			Save(writerCtx); err != nil {
			writerErr = err
			return
		}
		if _, err := tx.Tag.UpdateOneID(tagRow.ID).SetName("after-tag").Save(writerCtx); err != nil {
			writerErr = err
			return
		}
		if _, err := tx.Group.UpdateOneID(group.ID).
			SetLegacyLabelOrigins([]string{"https://after.example.com"}).
			Save(writerCtx); err != nil {
			writerErr = err
			return
		}
		if _, err := tx.EntityField.UpdateOneID(item.Fields[0].ID).SetTextValue("after").Save(writerCtx); err != nil {
			writerErr = err
			return
		}
		if _, err := tx.Entity.Create().
			SetName("created-after").
			SetEntityTypeID(itemType.ID).
			SetGroupID(group.ID).
			Save(writerCtx); err != nil {
			writerErr = err
			return
		}
		if _, err := tx.TemplateField.Update().
			Where(templatefield.HasEntityTemplateWith(entitytemplate.ID(template.ID))).
			SetTextValue("after").
			Save(writerCtx); err != nil {
			writerErr = err
			return
		}
		if _, err := tx.MaintenanceEntry.UpdateOneID(maintenance.ID).
			SetName("after-maintenance").
			Save(writerCtx); err != nil {
			writerErr = err
			return
		}
		if err := repos.Entities.AppendHistoryEvents(writerCtx, tx, []EntityHistoryEventCreate{{
			GroupID:    group.ID,
			EntityID:   item.ID,
			RevisionID: uuid.New(),
			OccurredAt: time.Now().UTC(),
			Kind:       HistoryKindUpdated,
			Actor: HistoryActor{
				Name:   "System",
				Kind:   HistoryActorSystem,
				Source: HistorySourceSystem,
			},
			Payload: map[string]any{"marker": "concurrent-history"},
		}}); err != nil {
			writerErr = err
			return
		}
		writerErr = tx.Commit()
	}
	hookCtx := context.WithValue(ctx, offlineSnapshotHookKey{}, hook)
	snapshot, err := repos.Entities.OfflineSnapshot(hookCtx, group.ID)
	require.NoError(t, err)
	require.NoError(t, writerErr, "concurrent writer must commit while the snapshot read point is open")

	require.Len(t, snapshot.Entities, 1, "an entity committed after the read point must be absent")
	assert.Equal(t, "before", snapshot.Entities[0].Name, "entity name must come from the snapshot read point")
	assert.Equal(t, []string{"https://before.example.com"}, snapshot.Collection.LegacyLabelOrigins,
		"legacy label origins must come from the snapshot read point")
	assert.Equal(t, []uuid.UUID{tagRow.ID}, snapshot.Entities[0].TagIDs, "tag links must come from the same read point")
	require.Len(t, snapshot.Entities[0].Fields, 1)
	assert.Equal(t, "before", snapshot.Entities[0].Fields[0].TextValue, "custom field must match the same read point")
	require.Len(t, snapshot.Tags, 2)
	tagNames := map[uuid.UUID]string{}
	for _, snapshotTag := range snapshot.Tags {
		tagNames[snapshotTag.ID] = snapshotTag.Name
	}
	assert.Equal(t, "before-tag", tagNames[tagRow.ID], "tag names must match the same read point")
	assert.Equal(t, "second-tag", tagNames[secondTag.ID])
	require.Len(t, snapshot.Templates, 1)
	assert.Equal(t, "before-template", snapshot.Templates[0].DefaultName)
	require.Len(t, snapshot.Templates[0].Fields, 1)
	assert.Equal(t, "before", snapshot.Templates[0].Fields[0].TextValue, "template value must match the same read point")
	require.Len(t, snapshot.MaintenanceEntries, 1)
	assert.Equal(t, "before-maintenance", snapshot.MaintenanceEntries[0].Name, "maintenance value must match the same read point")
	for _, event := range snapshot.History {
		assert.NotEqual(t, "concurrent-history", event.Payload["marker"],
			"history committed after the read point must be absent")
	}

	next, err := repos.Entities.OfflineSnapshot(ctx, group.ID)
	require.NoError(t, err)
	require.Len(t, next.Entities, 2)
	var concurrentHistoryFound bool
	for _, event := range next.History {
		if event.Payload["marker"] == "concurrent-history" {
			concurrentHistoryFound = true
		}
	}
	assert.True(t, concurrentHistoryFound, "history committed after the read point appears in the next snapshot")
	var updatedItem *OfflineSnapshotEntity
	for i := range next.Entities {
		if next.Entities[i].ID == item.ID {
			updatedItem = &next.Entities[i]
		}
	}
	require.NotNil(t, updatedItem)
	assert.Equal(t, "after", updatedItem.Name)
	assert.Equal(t, []string{"https://after.example.com"}, next.Collection.LegacyLabelOrigins)
	assert.Equal(t, []uuid.UUID{secondTag.ID}, updatedItem.TagIDs)
	require.Len(t, updatedItem.Fields, 1)
	assert.Equal(t, "after", updatedItem.Fields[0].TextValue)
	tagNames = map[uuid.UUID]string{}
	for _, snapshotTag := range next.Tags {
		tagNames[snapshotTag.ID] = snapshotTag.Name
	}
	assert.Equal(t, "after-tag", tagNames[tagRow.ID])
	require.Len(t, next.Templates, 1)
	assert.Equal(t, "after", next.Templates[0].Fields[0].TextValue)
	require.Len(t, next.MaintenanceEntries, 1)
	assert.Equal(t, "after-maintenance", next.MaintenanceEntries[0].Name)
}

func TestOfflineSnapshotSingleReadPointSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineSnapshotSingleReadPoint(t, client, repos)
}

func TestOfflineSnapshotSingleReadPointPostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineSnapshotSingleReadPoint(t, client, repos)
}

type countingOfflineTx struct {
	dialect.Tx
	count *atomic.Int64
}

func (tx *countingOfflineTx) Exec(ctx context.Context, query string, args, v any) error {
	tx.count.Add(1)
	return tx.Tx.Exec(ctx, query, args, v)
}

func (tx *countingOfflineTx) Query(ctx context.Context, query string, args, v any) error {
	tx.count.Add(1)
	return tx.Tx.Query(ctx, query, args, v)
}

type countingOfflineDriver struct {
	*entsql.Driver
	count *atomic.Int64
}

func (d *countingOfflineDriver) Exec(ctx context.Context, query string, args, v any) error {
	d.count.Add(1)
	return d.Driver.Exec(ctx, query, args, v)
}

func (d *countingOfflineDriver) Query(ctx context.Context, query string, args, v any) error {
	d.count.Add(1)
	return d.Driver.Query(ctx, query, args, v)
}

func (d *countingOfflineDriver) BeginTx(ctx context.Context, opts *sql.TxOptions) (dialect.Tx, error) {
	tx, err := d.Driver.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &countingOfflineTx{Tx: tx, count: d.count}, nil
}

func newOfflineSnapshotCountingRepos(t *testing.T, dbName string) (*ent.Client, *AllRepos, *atomic.Int64) {
	t.Helper()
	ctx := context.Background()
	dsn := "file:" + filepath.Join(t.TempDir(), dbName) +
		"?_pragma=busy_timeout=5000&_fk=1&_time_format=sqlite"
	db, err := sql.Open("sqlite3", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	queryCount := &atomic.Int64{}
	driver := &countingOfflineDriver{Driver: entsql.OpenDB(dialect.SQLite, db), count: queryCount}
	client := ent.NewClient(ent.Driver(driver))
	require.NoError(t, client.Schema.Create(ctx))
	repos := New(client, tbus, config.Storage{
		PrefixPath: "/",
		ConnString: "file://" + t.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	return client, repos, queryCount
}

func TestOfflineSnapshotBatchQueryCount(t *testing.T) {
	ctx := context.Background()
	_, repos, queryCount := newOfflineSnapshotCountingRepos(t, "snapshot-count.db")

	group, err := repos.Groups.GroupCreate(ctx, "Query count", uuid.Nil)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	_, err = repos.Entities.Create(ctx, group.ID, EntityCreate{Name: "single", EntityTypeID: itemType.ID})
	require.NoError(t, err)

	countQueries := func() int64 {
		queryCount.Store(0)
		_, err := repos.Entities.OfflineSnapshot(ctx, group.ID)
		require.NoError(t, err)
		return queryCount.Load()
	}
	smallCount := countQueries()

	for i := 0; i < 50; i++ {
		_, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
			Name:         fmt.Sprintf("item %02d", i),
			EntityTypeID: itemType.ID,
		})
		require.NoError(t, err)
	}
	largeCount := countQueries()
	t.Logf("snapshot SQL query count: 1 entity=%d, 51 entities=%d", smallCount, largeCount)
	assert.Positive(t, smallCount)
	assert.Equal(t, smallCount, largeCount, "snapshot query count must not grow with the number of entities")
}

func TestOfflineSnapshotPostgresComposition(t *testing.T) {
	_, repos := newOfflineSnapshotPostgresRepos(t)
	ctx := context.Background()

	groupA, err := repos.Groups.GroupCreate(ctx, "Postgres A", uuid.Nil)
	require.NoError(t, err)
	groupB, err := repos.Groups.GroupCreate(ctx, "Postgres B", uuid.Nil)
	require.NoError(t, err)
	itemTypeA, err := repos.EntityTypes.GetDefault(ctx, groupA.ID, false)
	require.NoError(t, err)
	locationTypeA, err := repos.EntityTypes.GetDefault(ctx, groupA.ID, true)
	require.NoError(t, err)
	itemTypeB, err := repos.EntityTypes.GetDefault(ctx, groupB.ID, false)
	require.NoError(t, err)

	legacyLabelOrigins := []string{"https://postgres-homebox.example.com"}
	_, err = repos.Groups.GroupUpdate(ctx, groupA.ID, GroupUpdate{
		Name:               "Postgres A",
		Currency:           "usd",
		LegacyLabelOrigins: legacyLabelOrigins,
	})
	require.NoError(t, err)

	parentTag, err := repos.Tags.Create(ctx, groupA.ID, TagCreate{Name: "Parent tag"})
	require.NoError(t, err)
	childTag, err := repos.Tags.Create(ctx, groupA.ID, TagCreate{Name: "Child tag", ParentID: parentTag.ID})
	require.NoError(t, err)
	foreignTag, err := repos.Tags.Create(ctx, groupB.ID, TagCreate{Name: "Postgres foreign tag"})
	require.NoError(t, err)

	location, err := repos.Entities.Create(ctx, groupA.ID, EntityCreate{
		Name: testShelfLocationName, EntityTypeID: locationTypeA.ID,
	})
	require.NoError(t, err)
	item, err := repos.Entities.Create(ctx, groupA.ID, EntityCreate{
		Name: "Postgres drill", ParentID: location.ID, EntityTypeID: itemTypeA.ID,
		TagIDs: []uuid.UUID{childTag.ID},
	})
	require.NoError(t, err)
	item, err = repos.Entities.UpdateByGroup(ctx, groupA.ID, EntityUpdate{
		ID: item.ID, Name: "Postgres drill", ParentID: location.ID, EntityTypeID: itemTypeA.ID,
		TagIDs:  []uuid.UUID{childTag.ID},
		AssetID: 7,
		Fields:  []EntityFieldData{{Name: testVoltageName, Type: "text", TextValue: "18 V"}},
	})
	require.NoError(t, err)

	photo, err := repos.Attachments.Create(ctx, item.ID, ItemCreateAttachment{
		Title: "drill.png", Content: bytes.NewReader(attachmentTestPNG(t, 44)),
	}, attachment.TypePhoto, true)
	require.NoError(t, err)
	require.NoError(t, repos.Attachments.CreateThumbnail(ctx, groupA.ID, photo.ID))
	foreignItem, err := repos.Entities.Create(ctx, groupB.ID, EntityCreate{
		Name: "Postgres foreign item", EntityTypeID: itemTypeB.ID,
	})
	require.NoError(t, err)

	snapshot, err := repos.Entities.OfflineSnapshot(ctx, groupA.ID)
	require.NoError(t, err)
	assert.Equal(t, groupA.ID, snapshot.CollectionID)
	assert.Equal(t, legacyLabelOrigins, snapshot.Collection.LegacyLabelOrigins)
	require.Len(t, snapshot.Tags, 2)
	require.Len(t, snapshot.Entities, 2)
	require.Len(t, snapshot.EntityTypes, 2)

	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	body := string(raw)
	assert.NotContains(t, body, groupB.ID.String())
	assert.NotContains(t, body, foreignTag.ID.String())
	assert.NotContains(t, body, foreignItem.ID.String())
	assert.NotContains(t, body, "Postgres foreign item")
	assert.NotContains(t, body, photo.Path)

	var gotItem *OfflineSnapshotEntity
	for i := range snapshot.Entities {
		if snapshot.Entities[i].ID == item.ID {
			gotItem = &snapshot.Entities[i]
		}
	}
	require.NotNil(t, gotItem)
	assert.Equal(t, "000-007", gotItem.AssetID)
	assert.Equal(t, location.ID, *gotItem.ParentID)
	assert.Equal(t, []uuid.UUID{childTag.ID}, gotItem.TagIDs)
	require.Len(t, gotItem.Fields, 1)
	assert.Equal(t, "18 V", gotItem.Fields[0].TextValue)
	require.Len(t, gotItem.Attachments, 2)
}

type offlineSnapshotBenchCase struct {
	name        string
	entities    int
	tags        int
	types       int
	fields      int
	attachments int
}

var offlineSnapshotBenchCases = []offlineSnapshotBenchCase{
	{name: "typical", entities: 300, tags: 30, types: 10, fields: 150, attachments: 60},
	{name: "large", entities: 3000, tags: 300, types: 30, fields: 1500, attachments: 600},
}

func seedOfflineSnapshotBenchmark(b *testing.B, repos *AllRepos, tc offlineSnapshotBenchCase) uuid.UUID {
	b.Helper()
	ctx := context.Background()
	db := repos.Entities.db
	group, err := repos.Groups.GroupCreate(ctx, "Benchmark "+tc.name, uuid.Nil)
	if err != nil {
		b.Fatal(err)
	}
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < tc.types; i++ {
		if _, err := repos.EntityTypes.Create(ctx, group.ID, EntityTypeCreate{
			Name: fmt.Sprintf("Type %02d", i),
		}); err != nil {
			b.Fatal(err)
		}
	}
	tags := make([]uuid.UUID, 0, tc.tags)
	for i := 0; i < tc.tags; i++ {
		var parentID uuid.UUID
		if i > 0 && i%5 != 0 {
			parentID = tags[i-1]
		}
		created, err := repos.Tags.Create(ctx, group.ID, TagCreate{
			Name:     fmt.Sprintf("Tag %03d", i),
			ParentID: parentID,
		})
		if err != nil {
			b.Fatal(err)
		}
		tags = append(tags, created.ID)
	}
	entities := make([]uuid.UUID, 0, tc.entities)
	for i := 0; i < tc.entities; i++ {
		created, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
			Name:         fmt.Sprintf("Item %05d", i),
			Description:  "Inventory item with a representative description",
			EntityTypeID: itemType.ID,
			Quantity:     float64(i%3 + 1),
			TagIDs:       []uuid.UUID{tags[i%len(tags)]},
		})
		if err != nil {
			b.Fatal(err)
		}
		entities = append(entities, created.ID)
	}
	for i := 0; i < tc.fields; i++ {
		if _, err := db.EntityField.Create().
			SetEntityID(entities[i%len(entities)]).
			SetType("text").
			SetName(testVoltageName).
			SetTextValue("18 V").
			Save(ctx); err != nil {
			b.Fatal(err)
		}
	}
	for i := 0; i < tc.attachments; i++ {
		if _, err := db.Attachment.Create().
			SetEntityID(entities[i%len(entities)]).
			SetType(attachment.TypePhoto).
			SetTitle(fmt.Sprintf("photo-%04d.jpg", i)).
			SetPath(group.ID.String() + "/documents/benchmark-" + uuid.NewString()).
			SetMimeType("image/jpeg").
			SetSizeBytes(123456).
			SetPrimary(true).
			Save(ctx); err != nil {
			b.Fatal(err)
		}
	}
	return group.ID
}

func runOfflineSnapshotBenchmark(b *testing.B, repos *AllRepos, groupID uuid.UUID) {
	b.Helper()
	ctx := context.Background()
	b.ResetTimer()
	var size int
	for i := 0; i < b.N; i++ {
		snapshot, err := repos.Entities.OfflineSnapshot(ctx, groupID)
		if err != nil {
			b.Fatal(err)
		}
		body, err := json.Marshal(snapshot)
		if err != nil {
			b.Fatal(err)
		}
		size = len(body)
	}
	b.StopTimer()
	b.ReportMetric(float64(size), "json-bytes/op")
}

func BenchmarkEntityRepository_OfflineSnapshot(b *testing.B) {
	for _, tc := range offlineSnapshotBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			_, repos := newOfflineSnapshotSQLiteRepos(b)
			groupID := seedOfflineSnapshotBenchmark(b, repos, tc)
			runOfflineSnapshotBenchmark(b, repos, groupID)
		})
	}
}

func BenchmarkEntityRepository_OfflineSnapshotPostgres(b *testing.B) {
	if os.Getenv("TEST_POSTGRES_URL") == "" {
		b.Skip("TEST_POSTGRES_URL not set")
	}
	for _, tc := range offlineSnapshotBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			_, repos := newOfflineSnapshotPostgresRepos(b)
			groupID := seedOfflineSnapshotBenchmark(b, repos, tc)
			runOfflineSnapshotBenchmark(b, repos, groupID)
		})
	}
}
