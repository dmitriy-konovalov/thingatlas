package services

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	_ "github.com/sysadminsmedia/homebox/backend/pkgs/cgofreesqlite"
	"github.com/sysadminsmedia/homebox/backend/pkgs/mailer"
)

const (
	tReminderSenderEmail = "sender@example.test"
	tReminderOwnerEmail  = "owner@example.test"
)

type fakeReminderMailer struct {
	mu       sync.Mutex
	from     string
	fromName string
	ready    bool
	messages []*mailer.Message
	send     func(*mailer.Message) error
}

func (m *fakeReminderMailer) Ready() bool { return m.ready }

func (m *fakeReminderMailer) SenderAddress() string { return m.from }

func (m *fakeReminderMailer) SenderName(fallback string) string {
	if strings.TrimSpace(m.fromName) != "" {
		return m.fromName
	}
	return fallback
}

func (m *fakeReminderMailer) Send(msg *mailer.Message) error {
	m.mu.Lock()
	handler := m.send
	m.mu.Unlock()
	if handler != nil {
		if err := handler(msg); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.messages = append(m.messages, msg)
	m.mu.Unlock()
	return nil
}

func (m *fakeReminderMailer) sent() []*mailer.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*mailer.Message(nil), m.messages...)
}

type fakeIdentityContacts struct {
	mu       sync.Mutex
	contact  IdentityContact
	err      error
	calls    int
	contacts map[string]IdentityContact
}

func (f *fakeIdentityContacts) ReadCurrentEmail(_ context.Context, issuer, subject string) (IdentityContact, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.contacts != nil {
		if contact, ok := f.contacts[issuer+"\x00"+subject]; ok {
			return contact, nil
		}
	}
	if f.err != nil {
		return IdentityContact{}, f.err
	}
	return f.contact, nil
}

type fakeCollectionVerifier struct {
	calls int
	err   error
}

func (f *fakeCollectionVerifier) CheckVerifiedCollection(_ context.Context, _ uuid.UUID) error {
	f.calls++
	return f.err
}

type reminderFixture struct {
	ctx     context.Context
	client  *ent.Client
	repos   *repo.AllRepos
	groups  *GroupService
	restore *RestoreService

	issuer  string
	subject string
	owner   repo.UserOut
	groupID uuid.UUID
}

func newReminderFixture(t *testing.T) *reminderFixture {
	t.Helper()
	ctx := context.Background()
	client, err := ent.Open("sqlite3",
		"file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite&_pragma=busy_timeout=5000")
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))

	repos := repo.New(client, eventbus.New(), config.Storage{
		PrefixPath: "/",
		ConnString: "file://" + t.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	groups := &GroupService{repos: repos}
	restore := newRestoreService(repos)

	f := &reminderFixture{
		ctx:     ctx,
		client:  client,
		repos:   repos,
		groups:  groups,
		restore: restore,
		issuer:  "https://identity.example.test/realms/thingatlas",
		subject: "owner-" + uuid.NewString(),
	}
	owner, err := repos.Users.CreateHostedProfile(ctx, "Owner", "profile-old@example.test", f.issuer, f.subject)
	require.NoError(t, err)
	f.owner = owner
	f.groupID = f.createHostedGroup(t, owner, f.issuer, f.subject)
	f.recordSnapshot(t, f.issuer, f.subject)
	return f
}

func (f *reminderFixture) createHostedGroup(t *testing.T, owner repo.UserOut, issuer, subject string) uuid.UUID {
	t.Helper()
	g, err := f.client.Group.Create().
		SetName("Household " + uuid.NewString()[:6]).
		SetHosted(true).
		Save(f.ctx)
	require.NoError(t, err)
	_, err = f.client.UserGroup.Create().
		SetUserID(owner.ID).
		SetGroupID(g.ID).
		SetRole(usergroup.RoleOwner).
		Save(f.ctx)
	require.NoError(t, err)
	// Keep the identity columns on the owner row aligned with the hosted key.
	if owner.OidcSubject == nil {
		require.NoError(t, f.repos.Users.SetOIDCIdentity(f.ctx, owner.ID, issuer, subject))
	}
	return g.ID
}

func (f *reminderFixture) recordSnapshot(t *testing.T, issuer, subject string, active ...bool) {
	t.Helper()
	enabled := true
	if len(active) > 0 {
		enabled = active[0]
	}
	status := repo.CommercialEnabled
	if !enabled {
		status = repo.CommercialDisabled
	}
	now := time.Now()
	_, _, err := f.repos.Commercial.RecordCommercialSnapshot(f.ctx, repo.CommercialSnapshot{
		InstanceID:           "11111111-1111-4111-8111-111111111111",
		Issuer:               issuer,
		Subject:              subject,
		Version:              1,
		Revision:             time.Now().UnixNano(),
		IssuedAt:             now.Add(-time.Hour),
		ExpiresAt:            now.AddDate(10, 0, 0),
		ReceivedAt:           now,
		OwnedStatus:          status,
		PersonalStatus:       repo.CommercialEnabled,
		CollectionSlots:      100,
		ItemsLimit:           1000,
		AttachmentBytesLimit: 1 << 30,
		CanonicalContent:     uuid.NewString(),
	})
	require.NoError(t, err)
}

func (f *reminderFixture) enableReminders(t *testing.T, gid uuid.UUID) {
	t.Helper()
	_, err := f.repos.Groups.SetNotificationSettings(f.ctx, gid, true)
	require.NoError(t, err)
}

func (f *reminderFixture) addMaintenance(t *testing.T, gid uuid.UUID, day time.Time, name string) {
	t.Helper()
	entityType, err := f.repos.EntityTypes.GetDefault(f.ctx, gid, false)
	require.NoError(t, err)
	item, err := f.repos.Entities.Create(f.ctx, gid, repo.EntityCreate{
		Name:         "Item " + name,
		Quantity:     1,
		EntityTypeID: entityType.ID,
	})
	require.NoError(t, err)
	_, err = f.repos.MaintEntry.Create(f.ctx, gid, item.ID, repo.MaintenanceEntryCreate{
		ScheduledDate: types.DateFromTime(day),
		Name:          name,
	})
	require.NoError(t, err)
}

func (f *reminderFixture) service(m *fakeReminderMailer, identity IdentityContactReader, loc *time.Location, now *time.Time) *MaintenanceReminderService {
	return newMaintenanceReminderService(f.repos, f.groups, f.restore, MaintenanceReminderSettings{
		Mailer:   m,
		Identity: identity,
		Location: loc,
		Now:      func() time.Time { return *now },
		BaseURL:  "https://pilot.example.test",
	})
}

func testReminderDay() time.Time {
	return time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
}

func TestMaintenanceRemindersSendOnlyEnabledCollectionWithAgreedFields(t *testing.T) {
	f := newReminderFixture(t)
	day := testReminderDay()

	// The same owner owns a second collection. Only the first collection is
	// enabled, so the other one must not deliver or affect the link.
	secondGroup := f.createHostedGroup(t, f.owner, f.issuer, f.subject)
	f.enableReminders(t, f.groupID)
	secondSettings, err := f.repos.Groups.NotificationSettings(f.ctx, secondGroup)
	require.NoError(t, err)
	require.False(t, secondSettings.MaintenanceRemindersEnabled)
	f.addMaintenance(t, f.groupID, day, "Replace filter secret-name")
	f.addMaintenance(t, f.groupID, day, "Clean boiler second-secret-name")
	f.addMaintenance(t, secondGroup, day, "Second owned collection work")

	mail := &fakeReminderMailer{from: "noreply@thingatlas.ru", fromName: "Атлас Вещей", ready: true}
	identity := &fakeIdentityContacts{contact: IdentityContact{Email: "current@example.test", EmailVerified: true}}
	now := day
	svc := f.service(mail, identity, time.UTC, &now)
	svc.RunMaintenanceReminders(f.ctx)

	sent := mail.sent()
	require.Len(t, sent, 1)
	msg := sent[0]
	assert.Equal(t, "noreply@thingatlas.ru", msg.From.Address)
	assert.Equal(t, "Атлас Вещей", msg.From.Name)
	assert.Equal(t, "current@example.test", msg.To.Address)
	assert.Contains(t, msg.Body, "2026-12-20")
	assert.Contains(t, msg.Body, "2")
	assert.Contains(t, msg.Body, "https://pilot.example.test/maintenance?collection="+f.groupID.String())
	assert.NotContains(t, msg.Body, "Replace filter")
	assert.NotContains(t, msg.Body, "Clean boiler")
	assert.NotContains(t, msg.Body, "secret-name")
	assert.NotContains(t, msg.Body, "token")
}

func TestMaintenanceRemindersStartAtEightAndUseDeploymentTimezone(t *testing.T) {
	f := newReminderFixture(t)
	loc, err := time.LoadLocation("Europe/Moscow")
	require.NoError(t, err)
	localDay := time.Date(2026, 12, 20, 8, 0, 0, 0, loc)
	f.enableReminders(t, f.groupID)
	f.addMaintenance(t, f.groupID, localDay, "Inspection")

	mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
	identity := &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}
	before := localDay.Add(-time.Minute)
	svc := f.service(mail, identity, loc, &before)
	svc.RunMaintenanceReminders(f.ctx)
	assert.Empty(t, mail.sent(), "no attempt may start before 08:00 deployment time")

	atEight := localDay
	svc = f.service(mail, identity, loc, &atEight)
	svc.RunMaintenanceReminders(f.ctx)
	require.Len(t, mail.sent(), 1)
	assert.Contains(t, mail.sent()[0].Body, "2026-12-20")
}

func TestMaintenanceRemindersReadCurrentVerifiedEmailWithoutReloginOrFallback(t *testing.T) {
	f := newReminderFixture(t)
	day := testReminderDay()
	f.enableReminders(t, f.groupID)
	f.addMaintenance(t, f.groupID, day, "Inspection")

	mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
	identity := &fakeIdentityContacts{contact: IdentityContact{Email: "changed@example.test", EmailVerified: true}}
	now := day
	svc := f.service(mail, identity, time.UTC, &now)
	svc.RunMaintenanceReminders(f.ctx)
	require.Len(t, mail.sent(), 1)
	assert.Equal(t, "changed@example.test", mail.sent()[0].To.Address)
	assert.NotEqual(t, f.owner.Email, mail.sent()[0].To.Address, "the saved profile email must not be used")

	// Day two uses whatever the provider currently confirms.
	nextDay := day.AddDate(0, 0, 1)
	f.addMaintenance(t, f.groupID, nextDay, "Next inspection")
	identity.mu.Lock()
	identity.contact = IdentityContact{Email: "second-change@example.test", EmailVerified: true}
	identity.mu.Unlock()
	now = nextDay
	svc.RunMaintenanceReminders(f.ctx)
	require.Len(t, mail.sent(), 2)
	assert.Equal(t, "second-change@example.test", mail.sent()[1].To.Address)
}

func TestMaintenanceRemindersDoNotSendWithoutVerifiedEmailOrSource(t *testing.T) {
	for name, identity := range map[string]*fakeIdentityContacts{
		"unverified":  {err: ErrIdentityReadUnverified},
		"unavailable": {err: ErrIdentityReadUnavailable},
		"missing":     {err: ErrIdentityReadMissing},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReminderFixture(t)
			day := testReminderDay()
			f.enableReminders(t, f.groupID)
			f.addMaintenance(t, f.groupID, day, "Inspection")
			mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
			now := day
			svc := f.service(mail, identity, time.UTC, &now)
			svc.RunMaintenanceReminders(f.ctx)
			assert.Empty(t, mail.sent(), "no email may fall back to the saved profile address")
		})
	}
}

func TestMaintenanceRemindersStopWhenSettingOwnerAccessOrCollectionCloses(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		f := newReminderFixture(t)
		day := testReminderDay()
		f.enableReminders(t, f.groupID)
		f.addMaintenance(t, f.groupID, day, "Inspection")
		_, err := f.repos.Groups.SetNotificationSettings(f.ctx, f.groupID, false)
		require.NoError(t, err)
		mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
		now := day
		f.service(mail, &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}, time.UTC, &now).RunMaintenanceReminders(f.ctx)
		assert.Empty(t, mail.sent())
	})

	t.Run("ordinary access closed", func(t *testing.T) {
		f := newReminderFixture(t)
		day := testReminderDay()
		f.enableReminders(t, f.groupID)
		f.addMaintenance(t, f.groupID, day, "Inspection")
		f.recordSnapshot(t, f.issuer, f.subject, false)
		mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
		now := day
		f.service(mail, &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}, time.UTC, &now).RunMaintenanceReminders(f.ctx)
		assert.Empty(t, mail.sent())
	})

	t.Run("collection closure", func(t *testing.T) {
		f := newReminderFixture(t)
		day := testReminderDay()
		f.enableReminders(t, f.groupID)
		f.addMaintenance(t, f.groupID, day, "Inspection")
		_, err := f.repos.Groups.SetHostedClosure(f.ctx, f.groupID, 1, time.Now().Add(-time.Hour))
		require.NoError(t, err)
		mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
		now := day
		f.service(mail, &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}, time.UTC, &now).RunMaintenanceReminders(f.ctx)
		assert.Empty(t, mail.sent())
	})

	t.Run("recovery gate", func(t *testing.T) {
		f := newReminderFixture(t)
		day := testReminderDay()
		f.enableReminders(t, f.groupID)
		f.addMaintenance(t, f.groupID, day, "Inspection")
		f.restore.state.Store(&restoreState{writesOpen: false})
		mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
		now := day
		svc := f.service(mail, &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}, time.UTC, &now)
		svc.RunMaintenanceReminders(f.ctx)
		assert.Empty(t, mail.sent())
		f.restore.state.Store(&restoreState{writesOpen: true})
		svc.RunMaintenanceReminders(f.ctx)
		assert.Len(t, mail.sent(), 1)
	})

	t.Run("confirmed deletion", func(t *testing.T) {
		f := newReminderFixture(t)
		day := testReminderDay()
		f.enableReminders(t, f.groupID)
		f.addMaintenance(t, f.groupID, day, "Inspection")
		_, err := f.client.Group.UpdateOneID(f.groupID).SetDeletionConfirmedAt(time.Now().UTC()).Save(f.ctx)
		require.NoError(t, err)
		mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
		now := day
		f.service(mail, &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}, time.UTC, &now).RunMaintenanceReminders(f.ctx)
		assert.Empty(t, mail.sent())
	})

	t.Run("verification journal unavailable", func(t *testing.T) {
		f := newReminderFixture(t)
		day := testReminderDay()
		f.enableReminders(t, f.groupID)
		f.addMaintenance(t, f.groupID, day, "Inspection")
		mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
		now := day
		svc := f.service(mail, &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}, time.UTC, &now)
		verifier := &fakeCollectionVerifier{err: errors.New("journal unavailable")}
		svc.groups = verifier
		svc.RunMaintenanceReminders(f.ctx)
		assert.Empty(t, mail.sent())
		assert.Equal(t, 1, verifier.calls)
	})

	t.Run("current owner changes before attempt", func(t *testing.T) {
		f := newReminderFixture(t)
		day := testReminderDay()
		f.enableReminders(t, f.groupID)
		f.addMaintenance(t, f.groupID, day, "Inspection")

		newOwner, err := f.repos.Users.CreateHostedProfile(f.ctx, "New Owner", "new-profile@example.test", f.issuer, "new-owner-"+uuid.NewString())
		require.NoError(t, err)
		require.NotNil(t, newOwner.OidcSubject)
		f.recordSnapshot(t, f.issuer, *newOwner.OidcSubject)
		_, err = f.client.UserGroup.Delete().
			Where(usergroup.GroupID(f.groupID), usergroup.UserID(f.owner.ID)).
			Exec(f.ctx)
		require.NoError(t, err)
		_, err = f.client.UserGroup.Create().
			SetUserID(newOwner.ID).
			SetGroupID(f.groupID).
			SetRole(usergroup.RoleOwner).
			Save(f.ctx)
		require.NoError(t, err)

		mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
		identity := &fakeIdentityContacts{contacts: map[string]IdentityContact{
			f.issuer + "\x00" + f.subject:             {Email: "old-owner@example.test", EmailVerified: true},
			f.issuer + "\x00" + *newOwner.OidcSubject: {Email: "new-owner@example.test", EmailVerified: true},
		}}
		now := day
		f.service(mail, identity, time.UTC, &now).RunMaintenanceReminders(f.ctx)
		require.Len(t, mail.sent(), 1)
		assert.Equal(t, "new-owner@example.test", mail.sent()[0].To.Address)
		assert.Contains(t, mail.sent()[0].Body, "https://pilot.example.test/maintenance?collection="+f.groupID.String())
	})
}

func TestMaintenanceRemindersRetryOnlyConfirmedTemporaryPreAcceptanceFailureSameDay(t *testing.T) {
	f := newReminderFixture(t)
	day := testReminderDay()
	f.enableReminders(t, f.groupID)
	f.addMaintenance(t, f.groupID, day, "Inspection")

	var attempts atomic.Int32
	mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true, send: func(*mailer.Message) error {
		if attempts.Add(1) == 1 {
			return &mailer.SendError{Phase: "rcpt", Retryable: true, Err: errors.New("451 temporary")}
		}
		return nil
	}}
	identity := &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}
	now := day
	svc := f.service(mail, identity, time.UTC, &now)
	svc.RunMaintenanceReminders(f.ctx)
	outcome, found, err := f.repos.Groups.HostedMaintenanceReminderOutcomeForDay(f.ctx, f.groupID, "2026-12-20")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, repo.HostedReminderRetryable, outcome.Status)
	assert.Equal(t, 1, outcome.Attempts)

	svc.RunMaintenanceReminders(f.ctx)
	outcome, _, err = f.repos.Groups.HostedMaintenanceReminderOutcomeForDay(f.ctx, f.groupID, "2026-12-20")
	require.NoError(t, err)
	assert.Equal(t, repo.HostedReminderAccepted, outcome.Status)
	assert.Equal(t, 2, outcome.Attempts)
	require.Len(t, mail.sent(), 1, "only the accepted attempt is a delivered summary")

	svc.RunMaintenanceReminders(f.ctx)
	assert.Equal(t, int32(2), attempts.Load(), "an accepted summary is never retried")
}

func TestMaintenanceRemindersNeverRetryAcceptedOrUnknownOutcomeAfterRestart(t *testing.T) {
	for name, result := range map[string]error{
		"accepted":      nil,
		"accepted quit": &mailer.SendError{Phase: "quit", Accepted: true, Err: errors.New("quit failed")},
		"unknown":       &mailer.SendError{Phase: "data-close", Uncertain: true, Err: errors.New("connection lost")},
		"permanent":     &mailer.SendError{Phase: "rcpt", Err: errors.New("550 rejected")},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReminderFixture(t)
			day := testReminderDay()
			f.enableReminders(t, f.groupID)
			f.addMaintenance(t, f.groupID, day, "Inspection")

			mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true, send: func(*mailer.Message) error { return result }}
			identity := &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}
			now := day
			f.service(mail, identity, time.UTC, &now).RunMaintenanceReminders(f.ctx)
			outcome, found, err := f.repos.Groups.HostedMaintenanceReminderOutcomeForDay(f.ctx, f.groupID, "2026-12-20")
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, 1, outcome.Attempts)

			// A fresh service over the same database represents a restart.
			restartedMail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
			f.service(restartedMail, identity, time.UTC, &now).RunMaintenanceReminders(f.ctx)
			assert.Empty(t, restartedMail.sent(), "accepted, unknown and permanent outcomes must not be retried")
			after, _, err := f.repos.Groups.HostedMaintenanceReminderOutcomeForDay(f.ctx, f.groupID, "2026-12-20")
			require.NoError(t, err)
			assert.Equal(t, outcome.Status, after.Status)
			assert.Equal(t, 1, after.Attempts)
		})
	}
}

func TestMaintenanceRemindersCompetingRunsSendAtMostOnce(t *testing.T) {
	f := newReminderFixture(t)
	day := testReminderDay()
	f.enableReminders(t, f.groupID)
	f.addMaintenance(t, f.groupID, day, "Inspection")

	var sends atomic.Int32
	mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true, send: func(*mailer.Message) error {
		sends.Add(1)
		time.Sleep(20 * time.Millisecond)
		return nil
	}}
	identity := &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}
	now := day
	svc := f.service(mail, identity, time.UTC, &now)

	const runs = 6
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < runs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			svc.RunMaintenanceReminders(f.ctx)
		}()
	}
	close(start)
	wg.Wait()

	assert.Equal(t, int32(1), sends.Load(), "competing runs must send at most one summary")
	outcome, found, err := f.repos.Groups.HostedMaintenanceReminderOutcomeForDay(f.ctx, f.groupID, "2026-12-20")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, repo.HostedReminderAccepted, outcome.Status)
	assert.Equal(t, 1, outcome.Attempts)
}

func TestMaintenanceRemindersDoNotCatchUpOldDaysAndNewDayCanSend(t *testing.T) {
	f := newReminderFixture(t)
	day := testReminderDay()
	f.enableReminders(t, f.groupID)
	f.addMaintenance(t, f.groupID, day, "Day one inspection")

	// Day one fails with a confirmed temporary pre-acceptance error.
	var failFirst atomic.Bool
	failFirst.Store(true)
	mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true, send: func(*mailer.Message) error {
		if failFirst.Load() {
			return &mailer.SendError{Phase: "rcpt", Retryable: true, Err: errors.New("451")}
		}
		return nil
	}}
	identity := &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}
	now := day
	svc := f.service(mail, identity, time.UTC, &now)
	svc.RunMaintenanceReminders(f.ctx)
	require.Empty(t, mail.sent())

	// Day two has no scheduled maintenance; the old retryable row is never
	// retried or caught up.
	nextDay := day.AddDate(0, 0, 1)
	now = nextDay
	svc.RunMaintenanceReminders(f.ctx)
	assert.Empty(t, mail.sent(), "no summary may be sent without entries for the new day")
	outcome, found, err := f.repos.Groups.HostedMaintenanceReminderOutcomeForDay(f.ctx, f.groupID, "2026-12-20")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, repo.HostedReminderRetryable, outcome.Status)
	assert.Equal(t, 1, outcome.Attempts, "the previous day's retryable row must never be retried")

	// A fresh entry on day two sends a fresh summary for day two.
	failFirst.Store(false)
	f.addMaintenance(t, f.groupID, nextDay, "Day two inspection")
	svc.RunMaintenanceReminders(f.ctx)
	require.Len(t, mail.sent(), 1)
	assert.Contains(t, mail.sent()[0].Body, "2026-12-21")
}

func TestMaintenanceRemindersSkipDaysWithoutEntries(t *testing.T) {
	f := newReminderFixture(t)
	day := testReminderDay()
	f.enableReminders(t, f.groupID)
	mail := &fakeReminderMailer{from: tReminderSenderEmail, ready: true}
	identity := &fakeIdentityContacts{contact: IdentityContact{Email: tReminderOwnerEmail, EmailVerified: true}}
	now := day
	f.service(mail, identity, time.UTC, &now).RunMaintenanceReminders(f.ctx)
	assert.Empty(t, mail.sent())
	_, found, err := f.repos.Groups.HostedMaintenanceReminderOutcomeForDay(f.ctx, f.groupID, "2026-12-20")
	require.NoError(t, err)
	assert.False(t, found, "no-entries checks do not consume the day's attempt")
}

func TestMaintenanceReminderMessageContainsNoMaintenanceNames(t *testing.T) {
	msg := buildMaintenanceSummaryMessage("ThingAtlas", tReminderSenderEmail, tReminderOwnerEmail, "2026-12-20", 3, "https://pilot.example.test/maintenance?collection="+uuid.NewString())
	assert.Contains(t, msg.Body, "2026-12-20")
	assert.Contains(t, msg.Body, "3")
	assert.Contains(t, msg.Body, "/maintenance?collection=")
}
