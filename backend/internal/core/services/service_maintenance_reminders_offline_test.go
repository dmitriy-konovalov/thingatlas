package services

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

const (
	serviceMaintenanceIDField            = "maintenanceId"
	serviceMaintenanceScheduledDateField = "scheduledDate"
	serviceOfflineEntityIDField          = "entityId"
	serviceOfflineEntityExistsField      = "entityExists"
)

func hostedMaintenanceItem(t *testing.T, f *reminderFixture) uuid.UUID {
	t.Helper()
	entityType, err := f.repos.EntityTypes.GetDefault(f.ctx, f.groupID, false)
	require.NoError(t, err)
	item, err := f.repos.Entities.Create(f.ctx, f.groupID, repo.EntityCreate{
		Name: "Reminder maintenance item", EntityTypeID: entityType.ID,
	})
	require.NoError(t, err)
	return item.ID
}

func runHostedOfflineMaintenanceCommand(
	t *testing.T,
	f *reminderFixture,
	commandType string,
	payload map[string]any,
	preconditions map[string]any,
) repo.OfflineCommandResult {
	t.Helper()
	state, err := f.repos.Offline.Current(f.ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	membership, ok, err := f.repos.Groups.OfflineMembershipIncarnation(f.ctx, f.groupID, f.owner.ID)
	require.NoError(t, err)
	require.True(t, ok)
	raw, err := json.Marshal(map[string]any{
		"contractVersion": 1,
		"commandId":       uuid.NewString(),
		"collectionId":    f.groupID.String(),
		"instanceEpoch":   state.InstanceEpoch,
		"membershipId":    membership,
		"type":            commandType,
		"payload":         payload,
		"preconditions":   preconditions,
	})
	require.NoError(t, err)
	envelope, err := repo.ParseOfflineCommandEnvelope(raw)
	require.NoError(t, err)
	response, err := f.repos.Entities.ExecuteOfflineCommand(
		f.ctx, f.groupID, f.owner.ID, envelope, state.InstanceEpoch, repo.OfflineCommandOptions{},
	)
	require.NoError(t, err)
	var result repo.OfflineCommandResult
	require.NoError(t, json.Unmarshal(response.Body, &result))
	require.Equal(t, "applied", result.Status, string(response.Body))
	return result
}

func hostedReminderRun(t *testing.T, f *reminderFixture, day time.Time) []string {
	t.Helper()
	mail := &fakeReminderMailer{from: "noreply@thingatlas.ru", ready: true}
	identity := &fakeIdentityContacts{contact: IdentityContact{Email: "current@example.test", EmailVerified: true}}
	now := day
	f.service(mail, identity, time.UTC, &now).RunMaintenanceReminders(f.ctx)
	subjects := make([]string, 0, len(mail.sent()))
	for _, message := range mail.sent() {
		subjects = append(subjects, message.Subject)
	}
	return subjects
}

func TestHostedMaintenanceRemindersSeeAcceptedOfflineCommands(t *testing.T) {
	day := testReminderDay()
	dayText := day.Format("2006-01-02")

	t.Run("create makes a scheduled entry visible to the next reminder run", func(t *testing.T) {
		f := newReminderFixture(t)
		f.enableReminders(t, f.groupID)
		itemID := hostedMaintenanceItem(t, f)
		assert.Empty(t, hostedReminderRun(t, f, day), "no reminder before the accepted command")

		maintenanceID := uuid.New()
		result := runHostedOfflineMaintenanceCommand(t, f, "maintenance.create", map[string]any{
			serviceMaintenanceIDField:            maintenanceID.String(),
			serviceOfflineEntityIDField:          itemID.String(),
			"completedDate":                      nil,
			serviceMaintenanceScheduledDateField: dayText,
			"name":                               "Created offline",
			"description":                        "",
			"cost":                               "0",
		}, map[string]any{serviceOfflineEntityExistsField: true, "maintenanceIdAbsent": true})
		require.NotNil(t, result.Records)
		require.Len(t, result.Records.MaintenanceEntries, 1)

		subjects := hostedReminderRun(t, f, day)
		require.Len(t, subjects, 1)
		assert.Contains(t, subjects[0], dayText)
	})

	t.Run("update makes a moved schedule visible to the reminder run", func(t *testing.T) {
		f := newReminderFixture(t)
		f.enableReminders(t, f.groupID)
		itemID := hostedMaintenanceItem(t, f)
		maintenanceID := uuid.New()
		runHostedOfflineMaintenanceCommand(t, f, "maintenance.create", map[string]any{
			serviceMaintenanceIDField:            maintenanceID.String(),
			serviceOfflineEntityIDField:          itemID.String(),
			"completedDate":                      nil,
			serviceMaintenanceScheduledDateField: day.AddDate(0, 0, 1).Format("2006-01-02"),
			"name":                               "Moved schedule",
			"description":                        "",
			"cost":                               "0",
		}, map[string]any{serviceOfflineEntityExistsField: true, "maintenanceIdAbsent": true})
		assert.Empty(t, hostedReminderRun(t, f, day), "a future schedule does not trigger today's reminder")

		runHostedOfflineMaintenanceCommand(t, f, "maintenance.update", map[string]any{
			serviceMaintenanceIDField: maintenanceID.String(),
			"set":                     map[string]any{serviceMaintenanceScheduledDateField: dayText},
			"expected":                map[string]any{serviceMaintenanceScheduledDateField: day.AddDate(0, 0, 1).Format("2006-01-02")},
		}, map[string]any{"maintenanceExists": true})
		subjects := hostedReminderRun(t, f, day)
		require.Len(t, subjects, 1)
		assert.Contains(t, subjects[0], dayText)
	})

	t.Run("delete removes the entry before the reminder run", func(t *testing.T) {
		f := newReminderFixture(t)
		f.enableReminders(t, f.groupID)
		itemID := hostedMaintenanceItem(t, f)
		maintenanceID := uuid.New()
		runHostedOfflineMaintenanceCommand(t, f, "maintenance.create", map[string]any{
			serviceMaintenanceIDField:            maintenanceID.String(),
			serviceOfflineEntityIDField:          itemID.String(),
			"completedDate":                      nil,
			serviceMaintenanceScheduledDateField: dayText,
			"name":                               "Removed before reminder",
			"description":                        "",
			"cost":                               "0",
		}, map[string]any{serviceOfflineEntityExistsField: true, "maintenanceIdAbsent": true})
		snapshot, err := f.repos.Entities.OfflineSnapshot(f.ctx, f.groupID)
		require.NoError(t, err)
		require.Len(t, snapshot.MaintenanceEntries, 1)
		version := snapshot.MaintenanceEntries[0].Version
		runHostedOfflineMaintenanceCommand(t, f, "maintenance.delete", map[string]any{
			serviceMaintenanceIDField: maintenanceID.String(),
			"expectedVersion":         version,
		}, map[string]any{"maintenanceExists": true})
		assert.Empty(t, hostedReminderRun(t, f, day))
	})
}

func TestSelfHostBackgroundNotifierSeesAcceptedOfflineMaintenanceCommands(t *testing.T) {
	f := newReminderFixture(t)
	var mu sync.Mutex
	var bodies []string
	var readErr error
	webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		mu.Lock()
		if err != nil && readErr == nil {
			readErr = err
		}
		bodies = append(bodies, string(body))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer webhook.Close()
	_, err := f.repos.Notifiers.Create(f.ctx, f.groupID, f.owner.ID, repo.NotifierCreate{
		Name:     "Self-host webhook",
		URL:      "generic+http://" + strings.TrimPrefix(webhook.URL, "http://") + "/webhook",
		IsActive: true,
	})
	require.NoError(t, err)
	itemID := hostedMaintenanceItem(t, f)
	service := &BackgroundService{
		repos: f.repos,
		notifierConfig: &config.NotifierConf{
			AllowNets:      []string{"127.0.0.0/8"},
			BlockLocalhost: false,
			BlockBogonNets: false,
		},
	}
	messageCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(bodies)
	}
	require.NoError(t, service.SendNotifiersToday(f.ctx))
	assert.Zero(t, messageCount(), "self-host notifiers see no scheduled work before acceptance")

	today := types.DateFromTime(time.Now()).String()
	maintenanceID := uuid.New()
	runHostedOfflineMaintenanceCommand(t, f, "maintenance.create", map[string]any{
		serviceMaintenanceIDField:            maintenanceID.String(),
		serviceOfflineEntityIDField:          itemID.String(),
		"completedDate":                      nil,
		serviceMaintenanceScheduledDateField: today,
		"name":                               "Self-host reminder entry",
		"description":                        "",
		"cost":                               "0",
	}, map[string]any{serviceOfflineEntityExistsField: true, "maintenanceIdAbsent": true})
	require.NoError(t, service.SendNotifiersToday(f.ctx))
	require.Equal(t, 1, messageCount(), "self-host notifier sees the accepted maintenance entry")
	mu.Lock()
	assert.Contains(t, bodies[0], "Self-host reminder entry")
	mu.Unlock()

	snapshot, err := f.repos.Entities.OfflineSnapshot(f.ctx, f.groupID)
	require.NoError(t, err)
	require.Len(t, snapshot.MaintenanceEntries, 1)
	runHostedOfflineMaintenanceCommand(t, f, "maintenance.delete", map[string]any{
		serviceMaintenanceIDField: maintenanceID.String(),
		"expectedVersion":         snapshot.MaintenanceEntries[0].Version,
	}, map[string]any{"maintenanceExists": true})
	require.NoError(t, service.SendNotifiersToday(f.ctx))
	assert.Equal(t, 1, messageCount(), "self-host notifier sees accepted deletion and sends nothing")
	mu.Lock()
	err = readErr
	mu.Unlock()
	require.NoError(t, err)
}
