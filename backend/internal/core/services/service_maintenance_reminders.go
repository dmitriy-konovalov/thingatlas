package services

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/pkgs/mailer"
)

const maintenanceReminderFirstHour = 8

const (
	reminderLogDebug = iota
	reminderLogInfo
	reminderLogWarn
)

// MaintenanceMailer is the subset of the core SMTP mailer used by hosted
// maintenance summaries. SenderAddress is the deployment's shared From address.
type MaintenanceMailer interface {
	Ready() bool
	SenderAddress() string
	SenderName(fallback string) string
	Send(*mailer.Message) error
}

// MaintenanceReminderSettings wires the hosted morning maintenance email
// summary worker. Missing Mailer or Identity keeps every send fail-closed.
type collectionAccessVerifier interface {
	CheckVerifiedCollection(ctx context.Context, id uuid.UUID) error
}

type MaintenanceReminderSettings struct {
	Mailer   MaintenanceMailer
	Identity IdentityContactReader
	Location *time.Location
	Now      func() time.Time
	BaseURL  string
}

// MaintenanceReminderService sends at most one managed morning email summary
// per collection and deployment-local day. It uses the existing maintenance
// entries and core SMTP mailer, and reads the current confirmed recipient from
// the identity provider immediately before each attempt.
type MaintenanceReminderService struct {
	repos    *repo.AllRepos
	groups   collectionAccessVerifier
	restore  *RestoreService
	mailer   MaintenanceMailer
	identity IdentityContactReader
	loc      *time.Location
	now      func() time.Time
	baseURL  string
}

func newMaintenanceReminderService(repos *repo.AllRepos, groups *GroupService, restore *RestoreService, settings MaintenanceReminderSettings) *MaintenanceReminderService {
	loc := settings.Location
	if loc == nil {
		loc = time.UTC
	}
	now := settings.Now
	if now == nil {
		now = time.Now
	}
	return &MaintenanceReminderService{
		repos:    repos,
		groups:   groups,
		restore:  restore,
		mailer:   settings.Mailer,
		identity: settings.Identity,
		loc:      loc,
		now:      now,
		baseURL:  strings.TrimRight(strings.TrimSpace(settings.BaseURL), "/"),
	}
}

// RunMaintenanceReminders checks every enabled hosted collection once. It only
// attempts sends from 08:00 in the shared deployment timezone and always uses
// the current local calendar day, so summaries for older days are never
// caught up.
func (svc *MaintenanceReminderService) RunMaintenanceReminders(ctx context.Context) {
	if svc == nil {
		return
	}
	local := svc.now().In(svc.loc)
	if local.Hour() < maintenanceReminderFirstHour {
		return
	}
	if svc.restore != nil && !svc.restore.WritesOpen() {
		oplog.Debug(ctx, oplog.EventHostedMaintenanceReminder).
			Str("code", "restore_gate_closed").
			Msg("maintenance reminders paused until instance restore reconciliation")
		return
	}

	collections, err := svc.repos.Groups.HostedReminderCollectionIDs(ctx)
	if err != nil {
		oplog.Error(ctx, oplog.EventHostedMaintenanceReminder).
			Str("error_type", oplog.ErrorType(err)).
			Msg("could not list collections with maintenance reminders enabled")
		return
	}
	for _, gid := range collections {
		if ctx.Err() != nil {
			return
		}
		svc.attemptCollection(ctx, gid, local)
	}
}

func (svc *MaintenanceReminderService) attemptCollection(ctx context.Context, gid uuid.UUID, local time.Time) {
	localDate := local.Format("2006-01-02")
	today := types.DateFromTime(local)

	// Every attempt starts from current state: setting, current owner, ordinary
	// access and recovery/journal readiness.
	if svc.restore != nil && !svc.restore.WritesOpen() {
		svc.logResult(ctx, reminderLogDebug, gid, "restore_gate_closed", 0)
		return
	}
	if err := svc.groups.CheckVerifiedCollection(ctx, gid); err != nil {
		svc.logResult(ctx, reminderLogWarn, gid, "journal_unavailable", 0)
		return
	}
	enabled, err := svc.remindersEnabled(ctx, gid)
	if err != nil {
		if !ent.IsNotFound(err) {
			oplog.Error(ctx, oplog.EventHostedMaintenanceReminder).
				Str("collection_id", gid.String()).
				Str("error_type", oplog.ErrorType(err)).
				Msg("could not read maintenance reminder setting")
		}
		return
	}
	if !enabled {
		return
	}
	usable, err := svc.repos.Groups.HostedCollectionUsable(ctx, gid)
	if err != nil {
		oplog.Error(ctx, oplog.EventHostedMaintenanceReminder).
			Str("collection_id", gid.String()).
			Str("error_type", oplog.ErrorType(err)).
			Msg("could not verify ordinary collection access for maintenance reminder")
		return
	}
	if !usable {
		svc.logResult(ctx, reminderLogDebug, gid, "ordinary_access_closed", 0)
		return
	}
	owner, err := svc.repos.Groups.HostedOwnerIdentityForCollection(ctx, gid)
	if err != nil {
		if !ent.IsNotFound(err) {
			oplog.Error(ctx, oplog.EventHostedMaintenanceReminder).
				Str("collection_id", gid.String()).
				Str("error_type", oplog.ErrorType(err)).
				Msg("could not find current collection owner for maintenance reminder")
		}
		return
	}
	count, err := svc.repos.MaintEntry.CountScheduled(ctx, gid, today)
	if err != nil {
		oplog.Error(ctx, oplog.EventHostedMaintenanceReminder).
			Str("collection_id", gid.String()).
			Str("error_type", oplog.ErrorType(err)).
			Msg("could not count scheduled maintenance for reminder")
		return
	}
	if count == 0 {
		svc.logResult(ctx, reminderLogDebug, gid, "no_entries", 0)
		return
	}
	if svc.baseURL == "" {
		svc.logResult(ctx, reminderLogWarn, gid, "link_unavailable", 0)
		return
	}

	_, attempts, claimed, err := svc.repos.Groups.ClaimHostedMaintenanceReminder(ctx, gid, localDate)
	if err != nil {
		oplog.Error(ctx, oplog.EventHostedMaintenanceReminder).
			Str("collection_id", gid.String()).
			Str("error_type", oplog.ErrorType(err)).
			Msg("could not claim maintenance reminder delivery")
		return
	}
	if !claimed {
		svc.logResult(ctx, reminderLogDebug, gid, "already_attempted", 0)
		return
	}

	svc.sendClaimed(ctx, gid, localDate, today, owner, attempts)
}

func (svc *MaintenanceReminderService) sendClaimed(
	ctx context.Context,
	gid uuid.UUID,
	localDate string,
	today types.Date,
	owner repo.HostedOwnerIdentity,
	attempts int,
) {
	finish := func(status repo.HostedReminderStatus, code string) {
		if err := svc.repos.Groups.FinishHostedMaintenanceReminder(ctx, gid, localDate, status, code); err != nil {
			oplog.Error(ctx, oplog.EventHostedMaintenanceReminder).
				Str("collection_id", gid.String()).
				Str("error_type", oplog.ErrorType(err)).
				Msg("could not record maintenance reminder outcome")
		}
		svc.logResult(ctx, reminderLogLevel(status), gid, code, attempts)
	}

	// Recheck state immediately before the external side effect. A disabled
	// setting, closed/deleted collection, owner change or lost ordinary access
	// stops this attempt permanently for the day.
	if svc.restore != nil && !svc.restore.WritesOpen() {
		finish(repo.HostedReminderRetryable, "restore_gate_closed")
		return
	}
	if err := svc.groups.CheckVerifiedCollection(ctx, gid); err != nil {
		finish(repo.HostedReminderRetryable, "journal_unavailable")
		return
	}
	enabled, err := svc.remindersEnabled(ctx, gid)
	if err != nil {
		if ent.IsNotFound(err) {
			finish(repo.HostedReminderSkipped, "setting_unavailable")
		} else {
			finish(repo.HostedReminderRetryable, "setting_unavailable")
		}
		return
	}
	if !enabled {
		finish(repo.HostedReminderSkipped, "disabled")
		return
	}
	usable, err := svc.repos.Groups.HostedCollectionUsable(ctx, gid)
	if err != nil || !usable {
		finish(repo.HostedReminderSkipped, "ordinary_access_closed")
		return
	}
	stillOwner, err := svc.repos.Groups.OwnerOfCollectionIs(ctx, gid, owner.UserID)
	if err != nil || !stillOwner {
		finish(repo.HostedReminderSkipped, "owner_changed")
		return
	}
	currentCount, err := svc.repos.MaintEntry.CountScheduled(ctx, gid, today)
	if err != nil {
		finish(repo.HostedReminderRetryable, "maintenance_unavailable")
		return
	}
	if currentCount == 0 {
		finish(repo.HostedReminderSkipped, "no_entries")
		return
	}

	if svc.identity == nil {
		finish(repo.HostedReminderSkipped, "identity_not_configured")
		return
	}
	contact, err := svc.identity.ReadCurrentEmail(ctx, owner.Issuer, owner.Subject)
	if err != nil {
		switch {
		case errors.Is(err, ErrIdentityReadUnavailable):
			finish(repo.HostedReminderRetryable, "identity_unavailable")
		case errors.Is(err, ErrIdentityReadUnverified):
			finish(repo.HostedReminderSkipped, "identity_unverified")
		case errors.Is(err, ErrIdentityReadMissing), errors.Is(err, ErrIdentityReadIssuerMismatch):
			finish(repo.HostedReminderSkipped, "identity_unavailable")
		default:
			finish(repo.HostedReminderRetryable, "identity_unavailable")
		}
		return
	}
	if !contact.EmailVerified || !validRecipientEmail(strings.TrimSpace(contact.Email)) {
		finish(repo.HostedReminderSkipped, "identity_unverified")
		return
	}

	if svc.mailer == nil || !svc.mailer.Ready() {
		finish(repo.HostedReminderSkipped, "mailer_unavailable")
		return
	}
	msg := buildMaintenanceSummaryMessage(
		svc.mailer.SenderName("ThingAtlas"),
		svc.mailer.SenderAddress(),
		strings.TrimSpace(contact.Email),
		localDate,
		currentCount,
		maintenanceCollectionLink(svc.baseURL, gid),
	)
	err = svc.mailer.Send(msg)
	switch {
	case err == nil || mailer.IsAccepted(err):
		finish(repo.HostedReminderAccepted, "sent")
	case mailer.IsRetryable(err):
		finish(repo.HostedReminderRetryable, "smtp_retryable")
	case mailer.IsUncertain(err):
		finish(repo.HostedReminderUnknown, "delivery_unknown")
	default:
		finish(repo.HostedReminderFailed, "delivery_failed")
	}
}

func (svc *MaintenanceReminderService) remindersEnabled(ctx context.Context, gid uuid.UUID) (bool, error) {
	settings, err := svc.repos.Groups.NotificationSettings(ctx, gid)
	if err != nil {
		return false, err
	}
	return settings.MaintenanceRemindersEnabled, nil
}

func (svc *MaintenanceReminderService) logResult(ctx context.Context, level int, gid uuid.UUID, code string, attempts int) {
	var event = oplog.Debug(ctx, oplog.EventHostedMaintenanceReminder)
	switch level {
	case reminderLogInfo:
		event = oplog.Info(ctx, oplog.EventHostedMaintenanceReminder)
	case reminderLogWarn:
		event = oplog.Warn(ctx, oplog.EventHostedMaintenanceReminder)
	}
	event = event.Str("collection_id", gid.String()).Str("code", code)
	if attempts > 0 {
		event = event.Int("attempt", attempts)
	}
	event.Msg("hosted maintenance reminder result")
}

func reminderLogLevel(status repo.HostedReminderStatus) int {
	switch status {
	case repo.HostedReminderAccepted:
		return reminderLogInfo
	case repo.HostedReminderFailed, repo.HostedReminderUnknown:
		return reminderLogWarn
	default:
		return reminderLogDebug
	}
}

func maintenanceCollectionLink(baseURL string, gid uuid.UUID) string {
	return baseURL + "/maintenance?collection=" + url.QueryEscape(gid.String())
}

func buildMaintenanceSummaryMessage(fromName, from, to, date string, count int, link string) *mailer.Message {
	subject := fmt.Sprintf("Обслуживание на %s", date)
	body := fmt.Sprintf(`<!doctype html>
<html><body style="font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif; line-height: 1.5; color: #1f2937;">
<p>Дата: %s</p>
<p>Количество работ: %d</p>
<p><a href="%s" style="display: inline-block; padding: 10px 18px; background: #0ea5e9; color: white; text-decoration: none; border-radius: 6px;">Открыть коллекцию</a></p>
</body></html>`, html.EscapeString(date), count, html.EscapeString(link))
	return mailer.NewMessageBuilder().
		SetTo("", to).
		SetFrom(fromName, from).
		SetSubject(subject).
		SetBody(body).
		Build()
}
