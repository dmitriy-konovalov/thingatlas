package repo

import (
	"context"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/hostedmaintenancereminder"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

// GroupNotificationSettings is the owner-managed hosted notification choice
// for one collection. Hosted mode exposes only this managed email summary; it
// does not accept custom recipients or arbitrary notifier URLs.
type GroupNotificationSettings struct {
	MaintenanceRemindersEnabled bool `json:"maintenanceRemindersEnabled"`
}

// HostedReminderStatus is the durable outcome of one collection's summary
// attempt for one deployment-local calendar day.
type HostedReminderStatus string

const (
	HostedReminderSending   HostedReminderStatus = "sending"
	HostedReminderRetryable HostedReminderStatus = "retryable"
	HostedReminderAccepted  HostedReminderStatus = "accepted"
	HostedReminderUnknown   HostedReminderStatus = "unknown"
	HostedReminderFailed    HostedReminderStatus = "failed"
	HostedReminderSkipped   HostedReminderStatus = "skipped"
)

// HostedOwnerIdentity is the current owner profile's immutable hosted identity
// key. The email is deliberately absent: recipient addresses are read from the
// identity provider before every send.
type HostedOwnerIdentity struct {
	UserID  uuid.UUID
	Issuer  string
	Subject string
}

// NotificationSettings reads one hosted collection's notification setting.
// Self-hosted collections and unknown collections are not found.
func (r *GroupRepository) NotificationSettings(ctx context.Context, gid uuid.UUID) (GroupNotificationSettings, error) {
	settings, err := r.db.Group.Query().
		Where(group.ID(gid), group.HostedEQ(true)).
		Select(group.FieldMaintenanceRemindersEnabled).
		Only(ctx)
	if err != nil {
		return GroupNotificationSettings{}, err
	}
	return GroupNotificationSettings{MaintenanceRemindersEnabled: settings.MaintenanceRemindersEnabled}, nil
}

// SetNotificationSettings changes one hosted collection's notification
// setting. Callers enforce owner authorization and ordinary access before
// calling it.
func (r *GroupRepository) SetNotificationSettings(ctx context.Context, gid uuid.UUID, enabled bool) (GroupNotificationSettings, error) {
	updated, err := r.db.Group.Update().
		Where(group.ID(gid), group.HostedEQ(true)).
		SetMaintenanceRemindersEnabled(enabled).
		Save(ctx)
	if err != nil {
		return GroupNotificationSettings{}, err
	}
	if updated == 0 {
		return GroupNotificationSettings{}, &ent.NotFoundError{}
	}
	return GroupNotificationSettings{MaintenanceRemindersEnabled: enabled}, nil
}

// HostedReminderCollectionIDs lists hosted collections whose owner enabled
// maintenance reminders. Every candidate is rechecked for ordinary access and
// journal recovery before an attempt.
func (r *GroupRepository) HostedReminderCollectionIDs(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := r.db.Group.Query().
		Where(group.HostedEQ(true), group.MaintenanceRemindersEnabledEQ(true)).
		Order(ent.Asc(group.FieldID)).
		Select(group.FieldID).
		All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids, nil
}

// HostedOwnerIdentityForCollection returns the current owner membership's
// hosted identity key for one collection. Calling it before every attempt
// observes an ownership or membership change rather than a cached owner.
func (r *GroupRepository) HostedOwnerIdentityForCollection(ctx context.Context, gid uuid.UUID) (HostedOwnerIdentity, error) {
	membership, err := r.db.UserGroup.Query().
		Where(
			usergroup.GroupID(gid),
			usergroup.RoleEQ(usergroup.RoleOwner),
		).
		QueryUser().
		Only(ctx)
	if err != nil {
		return HostedOwnerIdentity{}, err
	}
	if membership.OidcIssuer == nil || membership.OidcSubject == nil ||
		*membership.OidcIssuer == "" || *membership.OidcSubject == "" {
		return HostedOwnerIdentity{}, &ent.NotFoundError{}
	}
	return HostedOwnerIdentity{
		UserID:  membership.ID,
		Issuer:  *membership.OidcIssuer,
		Subject: *membership.OidcSubject,
	}, nil
}

// OwnerOfCollectionIs reports whether the collection still has this owner
// membership. It catches an ownership change between the first check and the
// send attempt.
func (r *GroupRepository) OwnerOfCollectionIs(ctx context.Context, gid, userID uuid.UUID) (bool, error) {
	return r.db.UserGroup.Query().
		Where(
			usergroup.GroupID(gid),
			usergroup.UserID(userID),
			usergroup.RoleEQ(usergroup.RoleOwner),
		).
		Exist(ctx)
}

// ClaimHostedMaintenanceReminder reserves the one attempt slot for a
// collection and deployment-local day. The unique constraint admits only one
// creator. A row can be claimed again only when its previous outcome was
// retryable; sending, accepted, unknown, failed and skipped rows are final for
// that day, including after a restart.
func (r *GroupRepository) ClaimHostedMaintenanceReminder(ctx context.Context, gid uuid.UUID, localDate string) (HostedReminderStatus, int, bool, error) {
	created, err := r.db.HostedMaintenanceReminder.Create().
		SetGroupID(gid).
		SetLocalDate(localDate).
		SetStatus(hostedmaintenancereminder.StatusSending).
		SetAttempts(1).
		Save(ctx)
	if err == nil {
		return HostedReminderStatus(created.Status), created.Attempts, true, nil
	}
	if !ent.IsConstraintError(err) {
		return "", 0, false, err
	}

	// A retryable row may be claimed by exactly one concurrent attempt.
	updated, err := r.db.HostedMaintenanceReminder.Update().
		Where(
			hostedmaintenancereminder.GroupID(gid),
			hostedmaintenancereminder.LocalDate(localDate),
			hostedmaintenancereminder.StatusEQ(hostedmaintenancereminder.StatusRetryable),
		).
		SetStatus(hostedmaintenancereminder.StatusSending).
		AddAttempts(1).
		ClearLastCode().
		Save(ctx)
	if err != nil {
		return "", 0, false, err
	}
	if updated == 0 {
		return "", 0, false, nil
	}
	attempts, err := r.db.HostedMaintenanceReminder.Query().
		Where(
			hostedmaintenancereminder.GroupID(gid),
			hostedmaintenancereminder.LocalDate(localDate),
		).
		Select(hostedmaintenancereminder.FieldAttempts).
		Int(ctx)
	if err != nil {
		return "", 0, false, err
	}
	return HostedReminderSending, attempts, true, nil
}

// FinishHostedMaintenanceReminder records the outcome of a claimed attempt.
// The status guard keeps an older concurrent attempt from overwriting a newer
// outcome. An empty code clears a previous retryable code.
func (r *GroupRepository) FinishHostedMaintenanceReminder(ctx context.Context, gid uuid.UUID, localDate string, status HostedReminderStatus, code string) error {
	update := r.db.HostedMaintenanceReminder.Update().
		Where(
			hostedmaintenancereminder.GroupID(gid),
			hostedmaintenancereminder.LocalDate(localDate),
			hostedmaintenancereminder.StatusEQ(hostedmaintenancereminder.StatusSending),
		).
		SetStatus(hostedmaintenancereminder.Status(status))
	if code == "" {
		update = update.ClearLastCode()
	} else {
		update = update.SetLastCode(code)
	}
	_, err := update.Save(ctx)
	return err
}

// HostedMaintenanceReminderOutcome exposes a stored outcome for focused tests
// and diagnostics without exposing any recipient data.
type HostedMaintenanceReminderOutcome struct {
	Status   HostedReminderStatus
	Attempts int
	LastCode string
}

func (r *GroupRepository) HostedMaintenanceReminderOutcomeForDay(ctx context.Context, gid uuid.UUID, localDate string) (HostedMaintenanceReminderOutcome, bool, error) {
	row, err := r.db.HostedMaintenanceReminder.Query().
		Where(
			hostedmaintenancereminder.GroupID(gid),
			hostedmaintenancereminder.LocalDate(localDate),
		).
		Only(ctx)
	if ent.IsNotFound(err) {
		return HostedMaintenanceReminderOutcome{}, false, nil
	}
	if err != nil {
		return HostedMaintenanceReminderOutcome{}, false, err
	}
	return HostedMaintenanceReminderOutcome{
		Status:   HostedReminderStatus(row.Status),
		Attempts: row.Attempts,
		LastCode: row.LastCode,
	}, true, nil
}
