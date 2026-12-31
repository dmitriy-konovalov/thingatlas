package repo

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

const (
	relatedHistoryPhoto1Title       = "Photo 1"
	relatedHistoryPhoto2Title       = "Photo 2"
	relatedHistoryPhotoType         = "photo"
	relatedHistoryManualType        = "manual"
	relatedHistoryOilChangeName     = "Oil change"
	relatedHistoryExternalLinkField = attachmentHistoryExternalLinkField
)

type relatedHistoryFixture struct {
	client   *ent.Client
	repos    *AllRepos
	gid      uuid.UUID
	itemType uuid.UUID
	item     EntityOut
}

func newRelatedHistoryFixture(t *testing.T, prefix string) relatedHistoryFixture {
	t.Helper()
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	ctx := context.Background()
	group, err := repos.Groups.GroupCreate(ctx, prefix, uuid.Nil)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	item, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
		Name:         "Related history item",
		EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)
	return relatedHistoryFixture{
		client:   client,
		repos:    repos,
		gid:      group.ID,
		itemType: itemType.ID,
		item:     item,
	}
}

func listRelatedHistory(t *testing.T, repos *AllRepos, gid, entityID uuid.UUID) []EntityHistoryEvent {
	t.Helper()
	page, err := repos.Entities.ListEntityHistory(context.Background(), gid, entityID, EntityHistoryQuery{Limit: EntityHistoryMaxLimit})
	require.NoError(t, err)
	return page.Items
}

func attachmentHistoryValue(t *testing.T, change map[string]any, side string) map[string]any {
	t.Helper()
	value, ok := change[side].(map[string]any)
	require.True(t, ok, "%s must be an attachment object: %#v", side, change)
	return value
}

func maintenanceHistoryValue(t *testing.T, change map[string]any, side string) map[string]any {
	t.Helper()
	value, ok := change[side].(map[string]any)
	require.True(t, ok, "%s must be a maintenance object: %#v", side, change)
	return value
}

func TestAttachmentHistoryLifecycle(t *testing.T) {
	f := newRelatedHistoryFixture(t, "attachment-history")
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)

	photo1, err := f.repos.Attachments.Create(ctx, f.item.ID, ItemCreateAttachment{
		Title: relatedHistoryPhoto1Title, Content: strings.NewReader("photo one"),
	}, attachment.TypePhoto, true)
	require.NoError(t, err)
	events := listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 2, "created item and attachment event")
	assert.Equal(t, HistoryKindUpdated, events[0].Kind)
	assert.Equal(t, HistorySourceWeb, events[0].Source)
	assert.Equal(t, HistoryActorUser, events[0].Actor.Kind)
	assert.Equal(t, "Alice", events[0].Actor.Name)
	change := historyChangeByKey(t, events[0].Payload, "attachment:"+photo1.ID.String())
	assert.Equal(t, relatedHistoryPhoto1Title, change["label"])
	assert.Nil(t, change["old"])
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: relatedHistoryPhoto1Title, attachmentHistoryTypeField: relatedHistoryPhotoType, offlineAttachmentFieldPrimary: true, relatedHistoryExternalLinkField: false,
	}, change["new"])

	photo2, err := f.repos.Attachments.Create(ctx, f.item.ID, ItemCreateAttachment{
		Title: relatedHistoryPhoto2Title, Content: strings.NewReader("photo two"),
	}, attachment.TypePhoto, false)
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 3)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+photo2.ID.String())
	assert.Nil(t, change["old"])
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: relatedHistoryPhoto2Title, attachmentHistoryTypeField: relatedHistoryPhotoType, offlineAttachmentFieldPrimary: false, relatedHistoryExternalLinkField: false,
	}, change["new"])

	_, err = f.repos.Attachments.Update(ctx, f.gid, photo2.ID, &ItemAttachmentUpdate{
		Type: attachment.TypeManual.String(),
	})
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 4)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+photo2.ID.String())
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: relatedHistoryPhoto2Title, attachmentHistoryTypeField: relatedHistoryPhotoType, offlineAttachmentFieldPrimary: false, relatedHistoryExternalLinkField: false,
	}, change["old"])
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: relatedHistoryPhoto2Title, attachmentHistoryTypeField: relatedHistoryManualType, offlineAttachmentFieldPrimary: false, relatedHistoryExternalLinkField: false,
	}, change["new"])

	_, err = f.repos.Attachments.Update(ctx, f.gid, photo2.ID, &ItemAttachmentUpdate{
		Type:    attachment.TypePhoto.String(),
		Title:   "Photo 2 renamed",
		Primary: true,
	})
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 5)
	changes, ok := events[0].Payload["changes"].([]any)
	require.True(t, ok)
	require.Len(t, changes, 2, "primary switch and target update share one updated event")
	photo2Change := historyChangeByKey(t, events[0].Payload, "attachment:"+photo2.ID.String())
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: relatedHistoryPhoto2Title, attachmentHistoryTypeField: relatedHistoryManualType, offlineAttachmentFieldPrimary: false, relatedHistoryExternalLinkField: false,
	}, photo2Change["old"])
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: "Photo 2 renamed", attachmentHistoryTypeField: relatedHistoryPhotoType, offlineAttachmentFieldPrimary: true, relatedHistoryExternalLinkField: false,
	}, photo2Change["new"])
	photo1Change := historyChangeByKey(t, events[0].Payload, "attachment:"+photo1.ID.String())
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: relatedHistoryPhoto1Title, attachmentHistoryTypeField: relatedHistoryPhotoType, offlineAttachmentFieldPrimary: true, relatedHistoryExternalLinkField: false,
	}, photo1Change["old"])
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: relatedHistoryPhoto1Title, attachmentHistoryTypeField: relatedHistoryPhotoType, offlineAttachmentFieldPrimary: false, relatedHistoryExternalLinkField: false,
	}, photo1Change["new"])

	_, err = f.repos.Attachments.Rename(ctx, f.gid, photo2.ID, "Photo 2 renamed")
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 5, "renaming to the same title writes nothing")

	_, err = f.repos.Attachments.Rename(ctx, f.gid, photo2.ID, "Final photo")
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 6)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+photo2.ID.String())
	assert.Equal(t, "Final photo", change["label"])
	assert.Equal(t, "Photo 2 renamed", attachmentHistoryValue(t, change, "old")[offlineAttachmentFieldTitle])
	assert.Equal(t, "Final photo", attachmentHistoryValue(t, change, "new")[offlineAttachmentFieldTitle])

	external, err := f.repos.Attachments.CreateExternalLink(
		ctx, f.item.ID, "https://example.test/manual", "External manual", MimeTypeLinkURL, attachment.TypeManual,
	)
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 7)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+external.ID.String())
	assert.Nil(t, change["old"])
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: "External manual", attachmentHistoryTypeField: relatedHistoryManualType, offlineAttachmentFieldPrimary: false, relatedHistoryExternalLinkField: true,
	}, change["new"])

	require.NoError(t, f.repos.Attachments.Delete(ctx, f.gid, photo2.ID))
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 8)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+photo2.ID.String())
	assert.Equal(t, "Final photo", change["label"])
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: "Final photo", attachmentHistoryTypeField: relatedHistoryPhotoType, offlineAttachmentFieldPrimary: true, relatedHistoryExternalLinkField: false,
	}, change["old"])
	assert.Nil(t, change["new"])

	require.NoError(t, f.repos.Attachments.Delete(ctx, f.gid, external.ID))
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 9)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+external.ID.String())
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: "External manual", attachmentHistoryTypeField: relatedHistoryManualType, offlineAttachmentFieldPrimary: false, relatedHistoryExternalLinkField: true,
	}, change["old"])
	assert.Nil(t, change["new"])

	thumbnailPhoto, err := f.repos.Attachments.Create(ctx, f.item.ID, ItemCreateAttachment{
		Title: "Thumb photo", Content: bytes.NewReader(offlineAttachmentTestPNG(t)),
	}, attachment.TypePhoto, false)
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 10)
	require.NoError(t, f.repos.Attachments.CreateThumbnail(ctx, f.gid, thumbnailPhoto.ID))
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 10, "derived thumbnails must not create history events")

	_, err = f.repos.Attachments.Update(ctx, f.gid, photo1.ID, &ItemAttachmentUpdate{
		Type:    attachment.TypePhoto.String(),
		Primary: false,
	})
	require.NoError(t, err)
	_, err = f.repos.Attachments.Rename(ctx, f.gid, photo1.ID, relatedHistoryPhoto1Title)
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 10, "unchanged attachment operations write nothing")
}

func TestMaintenanceHistoryLifecycle(t *testing.T) {
	f := newRelatedHistoryFixture(t, "maintenance-history")
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	completed := types.DateFromString("2026-12-30")

	entry, err := f.repos.MaintEntry.Create(ctx, f.gid, f.item.ID, MaintenanceEntryCreate{
		CompletedDate: completed,
		Name:          relatedHistoryOilChangeName,
		Description:   "Changed oil",
		Cost:          10,
	})
	require.NoError(t, err)
	events := listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 2, "created item and maintenance event")
	assert.Equal(t, HistoryKindUpdated, events[0].Kind)
	assert.Equal(t, HistorySourceWeb, events[0].Source)
	change := historyChangeByKey(t, events[0].Payload, "maintenance:"+entry.ID.String())
	assert.Equal(t, relatedHistoryOilChangeName, change["label"])
	assert.Nil(t, change["old"])
	newValue := maintenanceHistoryValue(t, change, "new")
	assert.Equal(t, relatedHistoryOilChangeName, newValue[offlineMaintenanceFieldName])
	assert.Equal(t, "2026-12-30", newValue[offlineMaintenanceFieldCompleted])
	assert.Nil(t, newValue[offlineMaintenanceFieldScheduled])
	assert.InDelta(t, 10, newValue[offlineMaintenanceFieldCost], 0.0001)

	_, err = f.repos.MaintEntry.Update(ctx, f.gid, entry.ID, MaintenanceEntryUpdate{
		CompletedDate: completed,
		Name:          relatedHistoryOilChangeName,
		Description:   "Changed oil again",
		Cost:          10,
	})
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 2, "description-only maintenance update stays outside the history contract")

	_, err = f.repos.MaintEntry.Update(ctx, f.gid, entry.ID, MaintenanceEntryUpdate{
		CompletedDate: completed,
		Name:          relatedHistoryOilChangeName,
		Description:   "Changed oil again",
		Cost:          10,
	})
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 2, "unchanged maintenance update writes nothing")

	updated, err := f.repos.MaintEntry.Update(ctx, f.gid, entry.ID, MaintenanceEntryUpdate{
		ScheduledDate: types.DateFromString("2027-01-15"),
		Name:          "Oil and filter",
		Description:   "Replaced filter too",
		Cost:          12.5,
	})
	require.NoError(t, err)
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 3)
	change = historyChangeByKey(t, events[0].Payload, "maintenance:"+entry.ID.String())
	assert.Equal(t, "Oil and filter", change["label"])
	oldValue := maintenanceHistoryValue(t, change, "old")
	assert.Equal(t, relatedHistoryOilChangeName, oldValue[offlineMaintenanceFieldName])
	assert.Equal(t, "2026-12-30", oldValue[offlineMaintenanceFieldCompleted])
	assert.Nil(t, oldValue[offlineMaintenanceFieldScheduled])
	assert.InDelta(t, 10, oldValue[offlineMaintenanceFieldCost], 0.0001)
	newValue = maintenanceHistoryValue(t, change, "new")
	assert.Equal(t, "Oil and filter", newValue[offlineMaintenanceFieldName])
	assert.Nil(t, newValue[offlineMaintenanceFieldCompleted])
	assert.Equal(t, "2027-01-15", newValue[offlineMaintenanceFieldScheduled])
	assert.InDelta(t, 12.5, newValue[offlineMaintenanceFieldCost], 0.0001)

	require.NoError(t, f.repos.MaintEntry.Delete(ctx, f.gid, updated.ID))
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 4)
	change = historyChangeByKey(t, events[0].Payload, "maintenance:"+updated.ID.String())
	assert.Equal(t, "Oil and filter", change["label"])
	assert.Equal(t, "Oil and filter", maintenanceHistoryValue(t, change, "old")[offlineMaintenanceFieldName])
	assert.Nil(t, change["new"])
}

func runOfflineHistoryCommand(
	t *testing.T,
	repos *AllRepos,
	fixture offlineCommandFixture,
	envelope OfflineCommandEnvelope,
	options OfflineCommandOptions,
	actor HistoryActor,
) OfflineCommandResponse {
	t.Helper()
	if !options.AutoIncrementAssetID {
		options.AutoIncrementAssetID = true
	}
	ctx := WithHistoryActor(context.Background(), actor)
	response, err := repos.Entities.ExecuteOfflineCommand(
		ctx, fixture.group.ID, fixture.user.ID, envelope, fixture.epoch, options,
	)
	require.NoError(t, err)
	return response
}

func offlineHistoryActor(fixture offlineCommandFixture) HistoryActor {
	userID := fixture.user.ID
	return HistoryActor{
		UserID: &userID,
		Name:   fixture.user.Name,
		Kind:   HistoryActorUser,
		Source: HistorySourceOffline,
	}
}

func TestOfflineAttachmentHistory(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "history-attachments")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Offline attachment item", EntityTypeID: fixture.itemType.ID,
	})
	require.NoError(t, err)
	actor := offlineHistoryActor(fixture)

	createFile := func(
		commandID, attachmentID uuid.UUID,
		attachmentType, title, mimeType string,
		content []byte,
		primary bool,
		expectedPrimary *uuid.UUID,
	) OfflineCommandResponse {
		t.Helper()
		upload := stageOfflineAttachmentForTest(t, repos, fixture.group.ID, commandID, content)
		payload := offlineAttachmentPayload(attachmentID, item.ID, attachmentType, title, mimeType, content)
		payload[offlineAttachmentFieldPrimary] = primary
		if expectedPrimary != nil {
			payload["expectedPrimaryPhotoId"] = expectedPrimary.String()
		}
		payload[testCollectionField] = fixture.group.ID.String()
		envelope := parseOfflineCommandForTest(t, commandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, payload, map[string]any{
			offlinePreconditionEntityExists:       true,
			offlinePreconditionAttachmentIDAbsent: true,
		})
		response := runOfflineHistoryCommand(t, repos, fixture, envelope, OfflineCommandOptions{Upload: &upload}, actor)
		require.Equal(t, 200, offlineResponseHTTPStatus(response), string(response.Body))
		return response
	}

	attachmentID := uuid.New()
	createFile(uuid.New(), attachmentID, "attachment", "First.txt", "text/plain", []byte("first"), false, nil)
	events := listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 2, "created item and offline attachment event")
	assert.Equal(t, HistorySourceOffline, events[0].Source)
	assert.Equal(t, HistoryActorUser, events[0].Actor.Kind)
	assert.Equal(t, fixture.user.Name, events[0].Actor.Name)
	require.NotNil(t, events[0].Actor.ID)
	assert.Equal(t, fixture.user.ID, *events[0].Actor.ID)
	change := historyChangeByKey(t, events[0].Payload, "attachment:"+attachmentID.String())
	assert.Equal(t, "First.txt", change["label"])
	assert.Nil(t, change["old"])
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: "First.txt", attachmentHistoryTypeField: "attachment", offlineAttachmentFieldPrimary: false, relatedHistoryExternalLinkField: false,
	}, change["new"])

	photo1ID := uuid.New()
	createFile(uuid.New(), photo1ID, relatedHistoryPhotoType, "First photo", "image/png", offlineAttachmentTestPNG(t), false, nil)
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 3)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+photo1ID.String())
	assert.Equal(t, true, attachmentHistoryValue(t, change, "new")[offlineAttachmentFieldPrimary])

	photo2ID := uuid.New()
	createFile(uuid.New(), photo2ID, relatedHistoryPhotoType, "Second photo", "image/png", offlineAttachmentTestPNG(t), true, &photo1ID)
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 4)
	changes, ok := events[0].Payload["changes"].([]any)
	require.True(t, ok)
	require.Len(t, changes, 2, "primary switch and new photo share one offline event")
	photo2Change := historyChangeByKey(t, events[0].Payload, "attachment:"+photo2ID.String())
	assert.Nil(t, photo2Change["old"])
	assert.Equal(t, true, attachmentHistoryValue(t, photo2Change, "new")[offlineAttachmentFieldPrimary])
	photo1Change := historyChangeByKey(t, events[0].Payload, "attachment:"+photo1ID.String())
	assert.Equal(t, true, attachmentHistoryValue(t, photo1Change, "old")[offlineAttachmentFieldPrimary])
	assert.Equal(t, false, attachmentHistoryValue(t, photo1Change, "new")[offlineAttachmentFieldPrimary])

	linkID := uuid.New()
	linkPayload := map[string]any{
		offlineAttachmentFieldAttachmentID: linkID.String(),
		testEntityIDField:                  item.ID.String(),
		"sourceType":                       "link",
		"externalId":                       "https://example.test/doc",
		offlineAttachmentFieldTitle:        "External doc",
		"attachmentType":                   relatedHistoryManualType,
		testCollectionField:                fixture.group.ID.String(),
	}
	linkEnvelope := parseOfflineCommandForTest(t, uuid.New(), "attachment.createLink", fixture.epoch, fixture.membership, linkPayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	})
	linkResponse := runOfflineHistoryCommand(t, repos, fixture, linkEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(linkResponse), string(linkResponse.Body))
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 5)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+linkID.String())
	assert.Nil(t, change["old"])
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: "External doc", attachmentHistoryTypeField: relatedHistoryManualType, offlineAttachmentFieldPrimary: false, relatedHistoryExternalLinkField: true,
	}, change["new"])

	replayed := runOfflineHistoryCommand(t, repos, fixture, linkEnvelope, OfflineCommandOptions{}, actor)
	assert.Equal(t, linkResponse.Body, replayed.Body)
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 5, "offline replay must not duplicate history")

	renamePayload := map[string]any{
		offlineAttachmentFieldAttachmentID: photo2ID.String(),
		testEntityIDField:                  item.ID.String(),
		"set":                              map[string]any{offlineAttachmentFieldTitle: "Second renamed.jpg"},
		testExpectedField:                  map[string]any{offlineAttachmentFieldTitle: "Second photo"},
		testCollectionField:                fixture.group.ID.String(),
	}
	renameEnvelope := parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, renamePayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	})
	renameResponse := runOfflineHistoryCommand(t, repos, fixture, renameEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(renameResponse), string(renameResponse.Body))
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 6)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+photo2ID.String())
	assert.Equal(t, "Second renamed.jpg", change["label"])
	assert.Equal(t, "Second photo", attachmentHistoryValue(t, change, "old")[offlineAttachmentFieldTitle])
	assert.Equal(t, "Second renamed.jpg", attachmentHistoryValue(t, change, "new")[offlineAttachmentFieldTitle])

	primaryPayload := map[string]any{
		offlineAttachmentFieldAttachmentID: photo1ID.String(),
		testEntityIDField:                  item.ID.String(),
		"set":                              map[string]any{offlineAttachmentFieldPrimary: true},
		testExpectedField:                  map[string]any{offlineAttachmentFieldPrimary: false},
		"expectedPrimaryPhotoId":           photo2ID.String(),
		testCollectionField:                fixture.group.ID.String(),
	}
	primaryEnvelope := parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, primaryPayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	})
	primaryResponse := runOfflineHistoryCommand(t, repos, fixture, primaryEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(primaryResponse), string(primaryResponse.Body))
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 7)
	changes, ok = events[0].Payload["changes"].([]any)
	require.True(t, ok)
	require.Len(t, changes, 2)
	photo1Change = historyChangeByKey(t, events[0].Payload, "attachment:"+photo1ID.String())
	assert.Equal(t, false, attachmentHistoryValue(t, photo1Change, "old")[offlineAttachmentFieldPrimary])
	assert.Equal(t, true, attachmentHistoryValue(t, photo1Change, "new")[offlineAttachmentFieldPrimary])
	photo2Change = historyChangeByKey(t, events[0].Payload, "attachment:"+photo2ID.String())
	assert.Equal(t, true, attachmentHistoryValue(t, photo2Change, "old")[offlineAttachmentFieldPrimary])
	assert.Equal(t, false, attachmentHistoryValue(t, photo2Change, "new")[offlineAttachmentFieldPrimary])

	unchangedPayload := map[string]any{
		offlineAttachmentFieldAttachmentID: photo1ID.String(),
		testEntityIDField:                  item.ID.String(),
		"set":                              map[string]any{offlineAttachmentFieldTitle: "First photo"},
		testExpectedField:                  map[string]any{offlineAttachmentFieldTitle: "First photo"},
		testCollectionField:                fixture.group.ID.String(),
	}
	unchangedEnvelope := parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, unchangedPayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	})
	unchangedResponse := runOfflineHistoryCommand(t, repos, fixture, unchangedEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(unchangedResponse), string(unchangedResponse.Body))
	assert.Equal(t, offlineCommandStatusUnchanged, decodeOfflineCommandResult(t, unchangedResponse).Status)
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 7, "unchanged offline attachment update writes nothing")

	snapshot := offlineAttachmentSnapshot(t, repos, fixture.group.ID, item.ID)
	require.NotNil(t, snapshot)
	photo2Entry := findAttachmentInEntity(t, *snapshot, photo2ID)
	deletePayload := map[string]any{
		offlineAttachmentFieldAttachmentID: photo2ID.String(),
		testEntityIDField:                  item.ID.String(),
		testExpectedVersionField:           photo2Entry.Version,
		testCollectionField:                fixture.group.ID.String(),
	}
	deleteEnvelope := parseOfflineCommandForTest(t, uuid.New(), "attachment.delete", fixture.epoch, fixture.membership, deletePayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	})
	deleteResponse := runOfflineHistoryCommand(t, repos, fixture, deleteEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(deleteResponse), string(deleteResponse.Body))
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 8)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+photo2ID.String())
	assert.Equal(t, "Second renamed.jpg", change["label"])
	assert.Equal(t, map[string]any{
		offlineAttachmentFieldTitle: "Second renamed.jpg", attachmentHistoryTypeField: relatedHistoryPhotoType, offlineAttachmentFieldPrimary: false, relatedHistoryExternalLinkField: false,
	}, change["old"])
	assert.Nil(t, change["new"])

	typePayload := map[string]any{
		offlineAttachmentFieldAttachmentID: attachmentID.String(),
		testEntityIDField:                  item.ID.String(),
		"set":                              map[string]any{attachmentHistoryTypeField: relatedHistoryManualType},
		testExpectedField:                  map[string]any{attachmentHistoryTypeField: "attachment"},
		testCollectionField:                fixture.group.ID.String(),
	}
	typeEnvelope := parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, typePayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	})
	typeResponse := runOfflineHistoryCommand(t, repos, fixture, typeEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(typeResponse), string(typeResponse.Body))
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 9)
	change = historyChangeByKey(t, events[0].Payload, "attachment:"+attachmentID.String())
	assert.Equal(t, relatedHistoryManualType, attachmentHistoryValue(t, change, "new")[attachmentHistoryTypeField])
	assert.Equal(t, "attachment", attachmentHistoryValue(t, change, "old")[attachmentHistoryTypeField])
}

func TestOfflineMaintenanceHistory(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "history-maintenance")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Offline maintenance item", EntityTypeID: fixture.itemType.ID,
	})
	require.NoError(t, err)
	actor := offlineHistoryActor(fixture)

	dateText := "2027-01-20"
	maintenanceID := uuid.New()
	createPayload := maintenanceCreatePayload(t, fixture, maintenanceID, item.ID, "Lubricate chuck", nil, dateText, "Light oil", "12.5")
	createEnvelope := parseOfflineCommandForTest(t, uuid.New(), "maintenance.create", fixture.epoch, fixture.membership, createPayload, map[string]any{
		offlinePreconditionEntityExists: true,
		testMaintenanceIDAbsentField:    true,
	})
	created := runOfflineHistoryCommand(t, repos, fixture, createEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	events := listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 2, "created item and offline maintenance event")
	assert.Equal(t, HistorySourceOffline, events[0].Source)
	assert.Equal(t, HistoryActorUser, events[0].Actor.Kind)
	assert.Equal(t, fixture.user.Name, events[0].Actor.Name)
	change := historyChangeByKey(t, events[0].Payload, "maintenance:"+maintenanceID.String())
	assert.Equal(t, "Lubricate chuck", change["label"])
	assert.Nil(t, change["old"])
	newValue := maintenanceHistoryValue(t, change, "new")
	assert.Equal(t, "Lubricate chuck", newValue[offlineMaintenanceFieldName])
	assert.Nil(t, newValue[offlineMaintenanceFieldCompleted])
	assert.Equal(t, dateText, newValue[offlineMaintenanceFieldScheduled])
	assert.InDelta(t, 12.5, newValue[offlineMaintenanceFieldCost], 0.0001)

	descriptionEnvelope := parseOfflineCommandForTest(t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership, map[string]any{
		testMaintenanceIDField:         maintenanceID.String(),
		testCollectionField:            fixture.group.ID.String(),
		"set":                          map[string]any{offlineMaintenanceFieldDescription: "Fresh description"},
		offlineAttachmentFieldExpected: map[string]any{offlineMaintenanceFieldDescription: "Light oil"},
	}, map[string]any{testMaintenanceExistsField: true})
	described := runOfflineHistoryCommand(t, repos, fixture, descriptionEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(described), string(described.Body))
	assert.Equal(t, offlineCommandStatusApplied, decodeOfflineCommandResult(t, described).Status)
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 2, "description-only offline update stays outside the history contract")

	renameEnvelope := parseOfflineCommandForTest(t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership, map[string]any{
		testMaintenanceIDField:         maintenanceID.String(),
		testCollectionField:            fixture.group.ID.String(),
		"set":                          map[string]any{offlineMaintenanceFieldName: "Renamed chuck"},
		offlineAttachmentFieldExpected: map[string]any{offlineMaintenanceFieldName: "Lubricate chuck"},
	}, map[string]any{testMaintenanceExistsField: true})
	renamed := runOfflineHistoryCommand(t, repos, fixture, renameEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(renamed), string(renamed.Body))
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 3)
	change = historyChangeByKey(t, events[0].Payload, "maintenance:"+maintenanceID.String())
	assert.Equal(t, "Renamed chuck", change["label"])
	assert.Equal(t, "Lubricate chuck", maintenanceHistoryValue(t, change, "old")[offlineMaintenanceFieldName])
	assert.Equal(t, "Renamed chuck", maintenanceHistoryValue(t, change, "new")[offlineMaintenanceFieldName])

	unchangedEnvelope := parseOfflineCommandForTest(t, uuid.New(), "maintenance.update", fixture.epoch, fixture.membership, map[string]any{
		testMaintenanceIDField:         maintenanceID.String(),
		testCollectionField:            fixture.group.ID.String(),
		"set":                          map[string]any{offlineMaintenanceFieldName: "Renamed chuck"},
		offlineAttachmentFieldExpected: map[string]any{offlineMaintenanceFieldName: "Renamed chuck"},
	}, map[string]any{testMaintenanceExistsField: true})
	unchanged := runOfflineHistoryCommand(t, repos, fixture, unchangedEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(unchanged), string(unchanged.Body))
	assert.Equal(t, offlineCommandStatusUnchanged, decodeOfflineCommandResult(t, unchanged).Status)
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 3, "unchanged offline maintenance update writes nothing")

	snapshot, err := repos.Entities.OfflineSnapshot(ctx, fixture.group.ID)
	require.NoError(t, err)
	var entry *OfflineSnapshotMaintenanceEntry
	for i := range snapshot.MaintenanceEntries {
		if snapshot.MaintenanceEntries[i].ID == maintenanceID {
			entry = &snapshot.MaintenanceEntries[i]
			break
		}
	}
	require.NotNil(t, entry)
	deleteEnvelope := parseOfflineCommandForTest(t, uuid.New(), "maintenance.delete", fixture.epoch, fixture.membership, map[string]any{
		testMaintenanceIDField:   maintenanceID.String(),
		testExpectedVersionField: entry.Version,
		testCollectionField:      fixture.group.ID.String(),
	}, map[string]any{testMaintenanceExistsField: true})
	deleted := runOfflineHistoryCommand(t, repos, fixture, deleteEnvelope, OfflineCommandOptions{}, actor)
	require.Equal(t, 200, offlineResponseHTTPStatus(deleted), string(deleted.Body))
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 4)
	change = historyChangeByKey(t, events[0].Payload, "maintenance:"+maintenanceID.String())
	assert.Equal(t, "Renamed chuck", change["label"])
	assert.Equal(t, "Renamed chuck", maintenanceHistoryValue(t, change, "old")[offlineMaintenanceFieldName])
	assert.Nil(t, change["new"])

	replayed := runOfflineHistoryCommand(t, repos, fixture, deleteEnvelope, OfflineCommandOptions{}, actor)
	assert.Equal(t, deleted.Body, replayed.Body)
	events = listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, events, 4, "offline replay must not duplicate maintenance history")
}

func TestRelatedRecordHistoryIgnoresTagTypeAndTemplateChanges(t *testing.T) {
	f := newRelatedHistoryFixture(t, "tag-type-template-history")
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	tag, err := f.repos.Tags.Create(ctx, f.gid, TagCreate{Name: historyTestFragileTag})
	require.NoError(t, err)
	require.NoError(t, f.repos.Entities.Patch(ctx, f.gid, f.item.ID, EntityPatch{
		TagIDs: []uuid.UUID{tag.ID},
	}))
	events := listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 2, "created item and tag update event")
	tagsChange := historyChangeByKey(t, events[0].Payload, "tags")
	require.Equal(t, []any{map[string]any{"id": tag.ID.String(), offlineMaintenanceFieldName: historyTestFragileTag}}, tagsChange["new"])

	_, err = f.repos.Tags.UpdateByGroup(ctx, f.gid, TagUpdate{
		ID:   tag.ID,
		Name: "Fragile renamed",
	})
	require.NoError(t, err)
	require.NoError(t, f.repos.Tags.DeleteByGroup(ctx, f.gid, tag.ID))
	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 2, "renaming and deleting a tag must not write item history")
	tagsChange = historyChangeByKey(t, events[0].Payload, "tags")
	assert.Equal(t, []any{map[string]any{"id": tag.ID.String(), offlineMaintenanceFieldName: historyTestFragileTag}}, tagsChange["new"],
		"old history keeps the tag name snapshot")

	_, err = f.repos.EntityTypes.Update(ctx, f.gid, EntityTypeUpdate{
		ID:   f.itemType,
		Name: "Renamed item type",
	})
	require.NoError(t, err)
	customType, err := f.repos.EntityTypes.Create(ctx, f.gid, EntityTypeCreate{Name: "Temporary type"})
	require.NoError(t, err)
	require.NoError(t, f.repos.EntityTypes.Delete(ctx, f.gid, customType.ID))

	template, err := f.repos.EntityTemplates.Create(ctx, f.gid, EntityTemplateCreate{
		Name:   "Temporary template",
		Fields: []TemplateField{},
	})
	require.NoError(t, err)
	_, err = f.repos.EntityTemplates.Update(ctx, f.gid, EntityTemplateUpdate{
		ID:     template.ID,
		Name:   "Renamed template",
		Fields: []TemplateField{},
	})
	require.NoError(t, err)
	require.NoError(t, f.repos.EntityTemplates.Delete(ctx, f.gid, template.ID))

	events = listRelatedHistory(t, f.repos, f.gid, f.item.ID)
	require.Len(t, events, 2, "type and template operations must not write item history")
}

func TestOfflineCommandHistoryRollsBack(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "offline-history-rollback")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Offline rollback item", EntityTypeID: fixture.itemType.ID,
	})
	require.NoError(t, err)
	actor := offlineHistoryActor(fixture)
	ctx = WithHistoryActor(context.Background(), actor)
	options := OfflineCommandOptions{AutoIncrementAssetID: true}

	var failHistory bool
	client.EntityHistoryEvent.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if failHistory {
				return nil, errors.New("injected history failure")
			}
			return next.Mutate(ctx, m)
		})
	})

	maintenanceID := uuid.New()
	createEnvelope := parseOfflineCommandForTest(t, uuid.New(), "maintenance.create", fixture.epoch, fixture.membership,
		maintenanceCreatePayload(t, fixture, maintenanceID, item.ID, "Rollback entry", nil, "2027-01-20", "", "5"),
		map[string]any{
			offlinePreconditionEntityExists: true,
			testMaintenanceIDAbsentField:    true,
		})

	failHistory = true
	_, err = repos.Entities.ExecuteOfflineCommand(ctx, fixture.group.ID, fixture.user.ID, createEnvelope, fixture.epoch, options)
	require.Error(t, err)
	maintenanceCount, err := client.MaintenanceEntry.Query().Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, maintenanceCount, "rolled-back offline maintenance create must not leave a row")
	rolledBackEvents := listRelatedHistory(t, repos, fixture.group.ID, item.ID)
	require.Len(t, rolledBackEvents, 1, "only the earlier item creation event remains")
	assert.Equal(t, HistoryKindCreated, rolledBackEvents[0].Kind)
	receipts, err := client.OfflineCommandReceipt.Query().Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, receipts)

	failHistory = false
	created, err := repos.Entities.ExecuteOfflineCommand(ctx, fixture.group.ID, fixture.user.ID, createEnvelope, fixture.epoch, options)
	require.NoError(t, err)
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	require.Len(t, listRelatedHistory(t, repos, fixture.group.ID, item.ID), 2)

	linkID := uuid.New()
	linkEnvelope := parseOfflineCommandForTest(t, uuid.New(), "attachment.createLink", fixture.epoch, fixture.membership, map[string]any{
		offlineAttachmentFieldAttachmentID: linkID.String(),
		testEntityIDField:                  item.ID.String(),
		"sourceType":                       "link",
		"externalId":                       "https://example.test/rollback",
		offlineAttachmentFieldTitle:        "Rollback link",
		testCollectionField:                fixture.group.ID.String(),
	}, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	})

	failHistory = true
	_, err = repos.Entities.ExecuteOfflineCommand(ctx, fixture.group.ID, fixture.user.ID, linkEnvelope, fixture.epoch, options)
	require.Error(t, err)
	attachmentCount, err := client.Attachment.Query().Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, attachmentCount, "rolled-back offline attachment create must not leave a row")
	assert.Len(t, listRelatedHistory(t, repos, fixture.group.ID, item.ID), 2)
	receipts, err = client.OfflineCommandReceipt.Query().Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, receipts)

	failHistory = false
	linked, err := repos.Entities.ExecuteOfflineCommand(ctx, fixture.group.ID, fixture.user.ID, linkEnvelope, fixture.epoch, options)
	require.NoError(t, err)
	require.Equal(t, 200, offlineResponseHTTPStatus(linked), string(linked.Body))
	assert.Len(t, listRelatedHistory(t, repos, fixture.group.ID, item.ID), 3)
}

func TestRelatedRecordHistoryCollectionIsolation(t *testing.T) {
	f := newRelatedHistoryFixture(t, "related-history-isolation")
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	foreign, err := f.repos.Groups.GroupCreate(ctx, "related-history-foreign", uuid.Nil)
	require.NoError(t, err)
	foreignType, err := f.repos.EntityTypes.GetDefault(ctx, foreign.ID, false)
	require.NoError(t, err)
	foreignItem, err := f.repos.Entities.Create(ctx, foreign.ID, EntityCreate{
		Name: "Foreign item", EntityTypeID: foreignType.ID,
	})
	require.NoError(t, err)

	att, err := f.repos.Attachments.Create(ctx, f.item.ID, ItemCreateAttachment{
		Title: "Owned attachment", Content: strings.NewReader("owned bytes"),
	}, attachment.TypeAttachment, false)
	require.NoError(t, err)
	entry, err := f.repos.MaintEntry.Create(ctx, f.gid, f.item.ID, MaintenanceEntryCreate{
		CompletedDate: types.DateFromString("2026-12-30"), Name: "Owned maintenance", Cost: 5,
	})
	require.NoError(t, err)
	require.Len(t, listRelatedHistory(t, f.repos, f.gid, f.item.ID), 3)

	_, err = f.repos.Attachments.Update(ctx, foreign.ID, att.ID, &ItemAttachmentUpdate{
		Type: attachment.TypeManual.String(),
	})
	require.Error(t, err)
	_, err = f.repos.Attachments.Rename(ctx, foreign.ID, att.ID, "Hijacked attachment")
	require.Error(t, err)
	require.Error(t, f.repos.Attachments.Delete(ctx, foreign.ID, att.ID))
	_, err = f.repos.MaintEntry.Update(ctx, foreign.ID, entry.ID, MaintenanceEntryUpdate{
		CompletedDate: types.DateFromString("2026-12-30"), Name: "Hijacked maintenance", Cost: 5,
	})
	require.Error(t, err)
	require.Error(t, f.repos.MaintEntry.Delete(ctx, foreign.ID, entry.ID))

	_, err = f.repos.Entities.ListEntityHistory(ctx, foreign.ID, f.item.ID, EntityHistoryQuery{})
	require.Error(t, err, "foreign collection must not read history")
	_, err = f.repos.Entities.ListEntityHistory(ctx, foreign.ID, foreignItem.ID, EntityHistoryQuery{})
	require.NoError(t, err)

	got, err := f.repos.Attachments.Get(ctx, f.gid, att.ID)
	require.NoError(t, err)
	assert.Equal(t, attachment.TypeAttachment, got.Type)
	assert.Equal(t, "Owned attachment", got.Title)
	entries, err := f.repos.MaintEntry.GetMaintenanceByItemID(ctx, f.gid, f.item.ID, MaintenanceFilters{})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "Owned maintenance", entries[0].Name)
	assert.Len(t, listRelatedHistory(t, f.repos, f.gid, f.item.ID), 3,
		"denied cross-collection writes must not create history")
	foreignEvents := listRelatedHistory(t, f.repos, foreign.ID, foreignItem.ID)
	require.Len(t, foreignEvents, 1, "foreign item has only its creation event")
	assert.Equal(t, HistoryKindCreated, foreignEvents[0].Kind)
}

func TestRelatedHistoryRollsBackWithTransaction(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	ctx := patchHistoryActorContext(uuid.New(), "Alice", HistorySourceWeb)
	group, err := repos.Groups.GroupCreate(ctx, "related-history-rollback", uuid.Nil)
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	item, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
		Name: "Rollback item", EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)

	var failHistory bool
	client.EntityHistoryEvent.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			if failHistory {
				return nil, errors.New("injected history failure")
			}
			return next.Mutate(ctx, m)
		})
	})

	failHistory = true
	_, err = repos.Attachments.Create(ctx, item.ID, ItemCreateAttachment{
		Title: "Rollback attachment", Content: strings.NewReader("rollback bytes"),
	}, attachment.TypeAttachment, false)
	require.Error(t, err)
	count, err := client.Attachment.Query().Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, count, "rolled-back attachment create must not leave a row")
	rolledBackEvents := listRelatedHistory(t, repos, group.ID, item.ID)
	require.Len(t, rolledBackEvents, 1, "only the earlier item creation event remains")
	assert.Equal(t, HistoryKindCreated, rolledBackEvents[0].Kind)

	failHistory = false
	created, err := repos.Attachments.Create(ctx, item.ID, ItemCreateAttachment{
		Title: "Kept attachment", Content: strings.NewReader("kept bytes"),
	}, attachment.TypeAttachment, false)
	require.NoError(t, err)
	require.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 2)

	failHistory = true
	_, err = repos.Attachments.Update(ctx, group.ID, created.ID, &ItemAttachmentUpdate{
		Type: attachment.TypeManual.String(),
	})
	require.Error(t, err)
	got, err := repos.Attachments.Get(ctx, group.ID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, attachment.TypeAttachment, got.Type, "rolled-back attachment update must keep old values")
	assert.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 2)

	failHistory = false
	_, err = repos.Attachments.Update(ctx, group.ID, created.ID, &ItemAttachmentUpdate{
		Type: attachment.TypeManual.String(),
	})
	require.NoError(t, err)
	require.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 3)

	failHistory = true
	_, err = repos.Attachments.Rename(ctx, group.ID, created.ID, "Rolled back title")
	require.Error(t, err)
	got, err = repos.Attachments.Get(ctx, group.ID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, "Kept attachment", got.Title)
	assert.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 3)

	failHistory = false
	_, err = repos.Attachments.Rename(ctx, group.ID, created.ID, "Renamed attachment")
	require.NoError(t, err)
	require.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 4)

	failHistory = true
	err = repos.Attachments.Delete(ctx, group.ID, created.ID)
	require.Error(t, err)
	_, err = repos.Attachments.Get(ctx, group.ID, created.ID)
	require.NoError(t, err, "rolled-back attachment delete must keep the row")
	assert.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 4)

	failHistory = false
	require.NoError(t, repos.Attachments.Delete(ctx, group.ID, created.ID))
	require.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 5)

	completed := types.DateFromString("2026-12-30")
	failHistory = true
	_, err = repos.MaintEntry.Create(ctx, group.ID, item.ID, MaintenanceEntryCreate{
		CompletedDate: completed, Name: "Rollback maintenance", Cost: 5,
	})
	require.Error(t, err)
	maintenanceCount, err := client.MaintenanceEntry.Query().Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, maintenanceCount, "rolled-back maintenance create must not leave a row")
	assert.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 5)

	failHistory = false
	entry, err := repos.MaintEntry.Create(ctx, group.ID, item.ID, MaintenanceEntryCreate{
		CompletedDate: completed, Name: "Kept maintenance", Cost: 5,
	})
	require.NoError(t, err)
	require.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 6)

	failHistory = true
	_, err = repos.MaintEntry.Update(ctx, group.ID, entry.ID, MaintenanceEntryUpdate{
		CompletedDate: completed, Name: "Rolled back maintenance", Cost: 5,
	})
	require.Error(t, err)
	updated, err := repos.MaintEntry.GetMaintenanceByItemID(ctx, group.ID, item.ID, MaintenanceFilters{})
	require.NoError(t, err)
	require.Len(t, updated, 1)
	assert.Equal(t, "Kept maintenance", updated[0].Name)
	assert.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 6)

	failHistory = false
	_, err = repos.MaintEntry.Update(ctx, group.ID, entry.ID, MaintenanceEntryUpdate{
		CompletedDate: completed, Name: "Updated maintenance", Cost: 5,
	})
	require.NoError(t, err)
	require.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 7)

	failHistory = true
	err = repos.MaintEntry.Delete(ctx, group.ID, entry.ID)
	require.Error(t, err)
	updated, err = repos.MaintEntry.GetMaintenanceByItemID(ctx, group.ID, item.ID, MaintenanceFilters{})
	require.NoError(t, err)
	require.Len(t, updated, 1, "rolled-back maintenance delete must keep the row")
	assert.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 7)

	failHistory = false
	require.NoError(t, repos.MaintEntry.Delete(ctx, group.ID, entry.ID))
	require.Len(t, listRelatedHistory(t, repos, group.ID, item.ID), 8)
}
