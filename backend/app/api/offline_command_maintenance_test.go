package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/maintenanceentry"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/pkgs/mailer"
)

const (
	apiTestMaintenanceIDField       = "maintenanceId"
	apiTestMaintenanceExistsField   = "maintenanceExists"
	apiTestMaintenanceIDAbsentField = "maintenanceIdAbsent"
)

type apiReminderMailer struct {
	messages []*mailer.Message
}

func (m *apiReminderMailer) Ready() bool           { return true }
func (m *apiReminderMailer) SenderAddress() string { return "noreply@thingatlas.ru" }
func (m *apiReminderMailer) SenderName(string) string {
	return "ThingAtlas"
}
func (m *apiReminderMailer) Send(message *mailer.Message) error {
	m.messages = append(m.messages, message)
	return nil
}

type apiReminderIdentity struct{}

func (apiReminderIdentity) ReadCurrentEmail(context.Context, string, string) (services.IdentityContact, error) {
	return services.IdentityContact{Email: "owner@example.test", EmailVerified: true}, nil
}

func apiMaintenanceCreatePayload(
	entityID, maintenanceID uuid.UUID,
	name, scheduledDate string,
) map[string]any {
	return map[string]any{
		apiTestMaintenanceIDField: maintenanceID.String(),
		testCommandEntityIDField:  entityID.String(),
		"completedDate":           nil,
		"scheduledDate":           scheduledDate,
		"name":                    name,
		"description":             "API maintenance notes",
		"cost":                    "5",
	}
}

func TestOfflineCommandMaintenanceSelfHostAPI(t *testing.T) {
	a, token, router, group, foreignGroup, snapshot, markerPath := selfHostOfflineFixture(t)
	ctx := context.Background()
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "Self-host maintenance item", EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)
	today := types.DateFromString("2026-12-20")
	todayText := today.String()

	before := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), token, nil))
	require.NotNil(t, before.Write)
	require.Empty(t, before.MaintenanceEntries)
	beforeScheduled, err := a.repos.MaintEntry.GetScheduled(ctx, group.ID, today)
	require.NoError(t, err)
	assert.Empty(t, beforeScheduled)

	maintenanceID := uuid.New()
	createBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"maintenance.create",
		apiMaintenanceCreatePayload(item.ID, maintenanceID, "Self-host service", todayText),
		map[string]any{testOfflineEntityExistsField: true, apiTestMaintenanceIDAbsentField: true})
	createdResponse := offlineCommandPOST(t, router, token, group.ID, createBody)
	require.Equal(t, http.StatusOK, createdResponse.Code, createdResponse.Body.String())
	assertOfflineNoStore(t, createdResponse)
	created := decodeOfflineCommandAPIResult(t, createdResponse)
	assert.Equal(t, "applied", created.Status)
	require.NotNil(t, created.Records)
	require.Len(t, created.Records.MaintenanceEntries, 1)
	assert.Equal(t, maintenanceID, created.Records.MaintenanceEntries[0].ID)
	assert.Equal(t, "Self-host service", created.Records.MaintenanceEntries[0].Name)
	require.Len(t, created.Records.Entities, 1, "accepted maintenance create returns the updated parent entity")
	assert.Equal(t, item.ID, created.Records.Entities[0].ID)

	// Repeat after a lost response returns the exact recorded result and one row.
	replayResponse := offlineCommandPOST(t, router, token, group.ID, createBody)
	require.Equal(t, http.StatusOK, replayResponse.Code, replayResponse.Body.String())
	assert.Equal(t, createdResponse.Body.Bytes(), replayResponse.Body.Bytes())
	rows, err := a.db.MaintenanceEntry.Query().Where(maintenanceentry.ID(maintenanceID)).Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, rows)

	afterAccept := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), token, nil))
	require.Len(t, afterAccept.MaintenanceEntries, 1)
	assert.Equal(t, maintenanceID, afterAccept.MaintenanceEntries[0].ID)
	assert.Equal(t, "Self-host service", afterAccept.MaintenanceEntries[0].Name)
	scheduled, err := a.repos.MaintEntry.GetScheduled(ctx, group.ID, today)
	require.NoError(t, err)
	require.Len(t, scheduled, 1)
	assert.Equal(t, maintenanceID, scheduled[0].ID, "self-host reminder query sees the accepted entry")
	count, err := a.repos.MaintEntry.CountScheduled(ctx, group.ID, today)
	require.NoError(t, err)
	assert.Equal(t, 1, count)

	// Foreign collections still receive the ordinary final access refusal.
	foreignBody := offlineCommandBody(t, uuid.New(), foreignGroup.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"maintenance.create",
		apiMaintenanceCreatePayload(item.ID, uuid.New(), "Foreign service", todayText),
		map[string]any{testOfflineEntityExistsField: true, apiTestMaintenanceIDAbsentField: true})
	foreignResponse := offlineCommandPOST(t, router, token, foreignGroup.ID, foreignBody)
	require.Equal(t, http.StatusForbidden, foreignResponse.Code, foreignResponse.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreignResponse))

	// A closed self-host epoch refuses maintenance writes without a partial effect.
	writeOfflineMarker(t, markerPath, snapshot.Write.InstanceEpoch, false)
	closedBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"maintenance.update",
		map[string]any{
			apiTestMaintenanceIDField: maintenanceID.String(),
			"set":                     map[string]any{"name": "Should not apply"},
			"expected":                map[string]any{"name": "Self-host service"},
		},
		map[string]any{apiTestMaintenanceExistsField: true})
	closedResponse := offlineCommandPOST(t, router, token, group.ID, closedBody)
	require.Equal(t, http.StatusConflict, closedResponse.Code, closedResponse.Body.String())
	closedResult := decodeOfflineCommandAPIResult(t, closedResponse)
	assert.Equal(t, "outcome_unknown", closedResult.Status)
	assert.Equal(t, "epoch_closed", closedResult.Code)
	writeOfflineMarker(t, markerPath, snapshot.Write.InstanceEpoch, true)

	// Updating the schedule updates reminder visibility after acceptance.
	tomorrow := today.Time().AddDate(0, 0, 1).Format("2006-01-02")
	updateBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"maintenance.update",
		map[string]any{
			apiTestMaintenanceIDField: maintenanceID.String(),
			"set":                     map[string]any{"scheduledDate": tomorrow},
			"expected":                map[string]any{"scheduledDate": todayText},
		},
		map[string]any{apiTestMaintenanceExistsField: true})
	updateResponse := offlineCommandPOST(t, router, token, group.ID, updateBody)
	require.Equal(t, http.StatusOK, updateResponse.Code, updateResponse.Body.String())
	count, err = a.repos.MaintEntry.CountScheduled(ctx, group.ID, today)
	require.NoError(t, err)
	assert.Zero(t, count)

	// Deleting removes the entry from both the snapshot and reminder data.
	currentVersion := decodeOfflineCommandAPIResult(t, updateResponse).Records.MaintenanceEntries[0].Version
	deleteBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"maintenance.delete",
		map[string]any{
			apiTestMaintenanceIDField: maintenanceID.String(),
			"expectedVersion":         currentVersion,
		},
		map[string]any{apiTestMaintenanceExistsField: true})
	deleteResponse := offlineCommandPOST(t, router, token, group.ID, deleteBody)
	require.Equal(t, http.StatusOK, deleteResponse.Code, deleteResponse.Body.String())
	deleted := decodeOfflineCommandAPIResult(t, deleteResponse)
	require.NotNil(t, deleted.Removed)
	assert.Equal(t, []uuid.UUID{maintenanceID}, deleted.Removed.MaintenanceEntries)
	afterDelete := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), token, nil))
	assert.Empty(t, afterDelete.MaintenanceEntries)
	count, err = a.repos.MaintEntry.CountScheduled(ctx, group.ID, today)
	require.NoError(t, err)
	assert.Zero(t, count)

	// A maintenance entry created offline for an item deleted later is refused explicitly.
	deletedItemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	deletedItem, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "Deleted maintenance item", EntityTypeID: deletedItemType.ID,
	})
	require.NoError(t, err)
	require.NoError(t, a.repos.Entities.DeleteByGroup(ctx, group.ID, deletedItem.ID))
	orphanBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"maintenance.create",
		apiMaintenanceCreatePayload(deletedItem.ID, uuid.New(), "Orphan", todayText),
		map[string]any{testOfflineEntityExistsField: true, apiTestMaintenanceIDAbsentField: true})
	orphanResponse := offlineCommandPOST(t, router, token, group.ID, orphanBody)
	require.Equal(t, http.StatusConflict, orphanResponse.Code, orphanResponse.Body.String())
	orphanResult := decodeOfflineCommandAPIResult(t, orphanResponse)
	assert.Equal(t, "conflict", orphanResult.Status)
	assert.Equal(t, "record_missing", orphanResult.Code)
	require.NotNil(t, orphanResult.Conflicts)
	assert.Equal(t, "entity", (*orphanResult.Conflicts)[0].RecordType)
	assert.Equal(t, deletedItem.ID, (*orphanResult.Conflicts)[0].RecordID)

	// Notification settings are not an offline command type.
	notifierBody := offlineCommandBody(t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"notifier.update", map[string]any{"notifierId": uuid.NewString()}, map[string]any{})
	notifierResponse := offlineCommandPOST(t, router, token, group.ID, notifierBody)
	require.Equal(t, http.StatusConflict, notifierResponse.Code, notifierResponse.Body.String())
	notifierResult := decodeOfflineCommandAPIResult(t, notifierResponse)
	assert.Equal(t, "rejected", notifierResult.Status)
	assert.Equal(t, "invalid_request", notifierResult.Code)
}

func TestOfflineCommandMaintenanceHostedAPI(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()
	owner, subject := newHostedProfile(t, a)
	now := time.Now().UTC().Truncate(time.Second)
	commercialBody := snapshotBody(
		testCloudInstanceID, subject, 1, 10, now.Add(-time.Minute), now.Add(30*time.Minute),
	)
	deliverCommercial(t, router, testCloudCommercialToken, commercialBody, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Maintenance hosted", http.StatusCreated)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, collection, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{
		Name: "Hosted maintenance item", EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)
	_, err = a.repos.Groups.SetNotificationSettings(ctx, collection, true)
	require.NoError(t, err)

	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, snapshot.Write)
	reminderDay := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	today := types.DateFromString(reminderDay.Format("2006-01-02"))
	countBefore, err := a.repos.MaintEntry.CountScheduled(ctx, collection, today)
	require.NoError(t, err)
	assert.Zero(t, countBefore)
	reminderMailer := &apiReminderMailer{}
	reminderServices := services.New(a.repos, services.WithMaintenanceReminders(services.MaintenanceReminderSettings{
		Mailer:   reminderMailer,
		Identity: apiReminderIdentity{},
		Location: time.UTC,
		Now:      func() time.Time { return reminderDay },
		BaseURL:  "https://pilot.example.test",
	}))
	reminderServices.MaintenanceReminders.RunMaintenanceReminders(ctx)
	assert.Empty(t, reminderMailer.messages, "no reminder before the accepted maintenance command")

	// Foreign users retain the ordinary final refusal for maintenance commands.
	foreignUser, foreignSubject := newHostedProfile(t, a)
	grantCommercialRight(t, a, foreignSubject, 1, 10, true)
	foreignToken := loginHosted(t, a, foreignUser)
	maintenanceID := uuid.New()
	foreignBody := offlineCommandBody(t, uuid.New(), collection, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"maintenance.create",
		apiMaintenanceCreatePayload(item.ID, maintenanceID, "Hosted service", today.String()),
		map[string]any{testOfflineEntityExistsField: true, apiTestMaintenanceIDAbsentField: true})
	foreignResponse := offlineCommandPOST(t, router, foreignToken, collection, foreignBody)
	require.Equal(t, http.StatusForbidden, foreignResponse.Code, foreignResponse.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreignResponse))
	assertOfflineNoStore(t, foreignResponse)

	createBody := offlineCommandBody(t, uuid.New(), collection, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"maintenance.create",
		apiMaintenanceCreatePayload(item.ID, maintenanceID, "Hosted service", today.String()),
		map[string]any{testOfflineEntityExistsField: true, apiTestMaintenanceIDAbsentField: true})
	createdResponse := offlineCommandPOST(t, router, token, collection, createBody)
	require.Equal(t, http.StatusOK, createdResponse.Code, createdResponse.Body.String())
	created := decodeOfflineCommandAPIResult(t, createdResponse)
	assert.Equal(t, "applied", created.Status)
	require.Len(t, created.Records.MaintenanceEntries, 1)
	assert.Equal(t, maintenanceID, created.Records.MaintenanceEntries[0].ID)
	require.Len(t, created.Records.Entities, 1)
	assert.Equal(t, item.ID, created.Records.Entities[0].ID)

	afterAccept := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.Len(t, afterAccept.MaintenanceEntries, 1)
	assert.Equal(t, maintenanceID, afterAccept.MaintenanceEntries[0].ID)
	countAfter, err := a.repos.MaintEntry.CountScheduled(ctx, collection, today)
	require.NoError(t, err)
	assert.Equal(t, 1, countAfter, "hosted reminder count sees the accepted maintenance entry")
	settings, err := a.repos.Groups.NotificationSettings(ctx, collection)
	require.NoError(t, err)
	assert.True(t, settings.MaintenanceRemindersEnabled, "notification settings remain unchanged by offline maintenance commands")
	reminderServices.MaintenanceReminders.RunMaintenanceReminders(ctx)
	require.Len(t, reminderMailer.messages, 1, "hosted reminder run sees the accepted maintenance entry")
	assert.Contains(t, reminderMailer.messages[0].Subject, today.String())

	// Temporary commercial refusal preserves hosted access rules and applies nothing.
	grantCommercialRightWithLimits(t, a, subject, 2, 10, 1000, 1<<30, false)
	temporaryBody := offlineCommandBody(t, uuid.New(), collection, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"maintenance.update",
		map[string]any{
			apiTestMaintenanceIDField: maintenanceID.String(),
			"set":                     map[string]any{"name": "Suspended edit"},
			"expected":                map[string]any{"name": "Hosted service"},
		},
		map[string]any{apiTestMaintenanceExistsField: true})
	temporaryResponse := offlineCommandPOST(t, router, token, collection, temporaryBody)
	require.Equal(t, http.StatusForbidden, temporaryResponse.Code, temporaryResponse.Body.String())
	assert.Equal(t, "collection_suspended", offlineErrorCode(t, temporaryResponse))
	rows, err := a.db.MaintenanceEntry.Query().Where(maintenanceentry.ID(maintenanceID)).All(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "Hosted service", rows[0].Name)

	grantCommercialRightWithLimits(t, a, subject, 3, 10, 1000, 1<<30, true)
	token = loginHosted(t, a, owner)
	currentVersion := created.Records.MaintenanceEntries[0].Version
	deleteBody := offlineCommandBody(t, uuid.New(), collection, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		"maintenance.delete",
		map[string]any{
			apiTestMaintenanceIDField: maintenanceID.String(),
			"expectedVersion":         currentVersion,
		},
		map[string]any{apiTestMaintenanceExistsField: true})
	deleteResponse := offlineCommandPOST(t, router, token, collection, deleteBody)
	require.Equal(t, http.StatusOK, deleteResponse.Code, deleteResponse.Body.String())
	countAfterDelete, err := a.repos.MaintEntry.CountScheduled(ctx, collection, today)
	require.NoError(t, err)
	assert.Zero(t, countAfterDelete)
}
