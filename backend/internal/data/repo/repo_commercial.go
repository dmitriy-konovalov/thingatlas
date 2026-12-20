package repo

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/commercialsnapshot"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/predicate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/user"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

// CommercialScopeOutcome is the recorded interpretation of one snapshot scope.
// It is not a decision about the current clock: expiry and local enforcement
// are applied when the right is checked.
type CommercialScopeOutcome string

const (
	CommercialEnabled     CommercialScopeOutcome = "enabled"
	CommercialDisabled    CommercialScopeOutcome = "disabled"
	CommercialUnsupported CommercialScopeOutcome = "unsupported"
)

// hostedCollectionCurrency is the starting currency for every new hosted
// collection. It does not depend on the interface language, and the owner may
// change it later. Self-hosted collections keep the schema default.
const hostedCollectionCurrency = "rub"

// newHostedCollection applies the defaults shared by both hosted creation
// paths: the collection is hosted and starts in hostedCollectionCurrency.
func newHostedCollection(tx *ent.Tx) *ent.GroupCreate {
	return tx.Group.Create().
		SetHosted(true).
		SetCurrency(hostedCollectionCurrency)
}

// CommercialStatus is the collection status shown to clients. It describes
// whether the owner's recorded commercial scope currently grants ordinary
// collection use; it does not replace membership, role, isolation or lifecycle
// checks.
type CommercialStatus string

const (
	CommercialStatusUnconfirmed CommercialStatus = "unconfirmed"
	CommercialStatusActive      CommercialStatus = "active"
	CommercialStatusInactive    CommercialStatus = "inactive"
)

var (
	// ErrCommercialRevisionConflict is returned when the same revision is
	// delivered with different content.
	ErrCommercialRevisionConflict = errors.New("commercial snapshot revision was already recorded with different content")
	// ErrCollectionSlotUnavailable is returned when the owner's fresh enabled
	// owned-collections scope has no free collection place left.
	ErrCollectionSlotUnavailable = errors.New("no collection place is available for this owner")
	// ErrCommercialLimitExceeded is returned when a write would push one of the
	// owner's aggregate counters above its current commercial limit. Reads,
	// decreases and writes that leave the counter unchanged remain allowed.
	// Callers that need the exhausted resource should inspect the error for a
	// *CommercialLimitError.
	ErrCommercialLimitExceeded = errors.New("commercial usage limit reached")
	// ErrHostedIdentityRequired is returned when a signed-in profile has no
	// hosted identity key to match a commercial snapshot.
	ErrHostedIdentityRequired = errors.New("a hosted identity is required to create a hosted collection")
)

// CommercialLimitResource names the owner allowance a growth check exhausted.
type CommercialLimitResource string

const (
	CommercialLimitItems       CommercialLimitResource = "items"
	CommercialLimitAttachments CommercialLimitResource = "attachments"
	CommercialLimitGuests      CommercialLimitResource = "guests"
)

// CommercialLimitError reports which owner allowance a write would exhaust. It
// unwraps to ErrCommercialLimitExceeded so generic callers keep working and the
// public error text stays unchanged.
type CommercialLimitError struct {
	Resource CommercialLimitResource
}

func (e *CommercialLimitError) Error() string {
	return ErrCommercialLimitExceeded.Error()
}

func (e *CommercialLimitError) Unwrap() error {
	return ErrCommercialLimitExceeded
}

// CommercialUsageCounter reports one owner-wide allowance: how much the
// profile currently uses and the limit the core applies. Limit is nil when the
// current rights set no limit for this counter or when no rights apply;
// LimitsActive on the summary separates those cases. A non-nil zero is a real
// quota.
type CommercialUsageCounter struct {
	Used  int64  `json:"used"`
	Limit *int64 `json:"limit,omitempty" extensions:"x-nullable,x-omitempty"`
}

// CommercialUsageSummary is the owner-wide usage shown in the hosted profile.
// It follows the same rules as the core's growth checks and does not depend on
// the selected collection.
type CommercialUsageSummary struct {
	LimitsActive     bool                   `json:"limitsActive"`
	CollectionPlaces CommercialUsageCounter `json:"collectionPlaces"`
	Items            CommercialUsageCounter `json:"items"`
	AttachmentBytes  CommercialUsageCounter `json:"attachmentBytes"`
	Guests           CommercialUsageCounter `json:"guests"`
}

// CommercialSnapshot is one recorded statement of commercial rights for a
// hosted identity on this instance.
type CommercialSnapshot struct {
	InstanceID           string
	Issuer               string
	Subject              string
	Version              int64
	Revision             int64
	IssuedAt             time.Time
	ExpiresAt            time.Time
	ReceivedAt           time.Time
	OwnedStatus          CommercialScopeOutcome
	PersonalStatus       CommercialScopeOutcome
	PersonalFeatures     []string
	CollectionSlots      int64
	ItemsLimit           int64
	AttachmentBytesLimit int64
	// GuestsLimit is nil when the snapshot does not limit the owner's distinct
	// guest membership. Zero is a real allowance that permits no new guest.
	GuestsLimit      *int64
	CanonicalContent string
}

// CommercialDelivery names the revision outcome of a delivery.
type CommercialDelivery string

const (
	CommercialDeliveryRecorded CommercialDelivery = "recorded"
	CommercialDeliveryReplay   CommercialDelivery = "replay"
	CommercialDeliveryStale    CommercialDelivery = "stale"
)

// CommercialRepository records and reads commercial snapshots. The table is
// keyed by instance, issuer and subject; one database serves one logical
// instance, and delivery for any other instance is rejected before storage.
type CommercialRepository struct {
	db *ent.Client
}

// RecordCommercialSnapshot atomically compares and stores one snapshot. It
// returns the snapshot that is now recorded, which may be an earlier revision
// for a stale delivery, and the delivery outcome.
func (r *CommercialRepository) RecordCommercialSnapshot(ctx context.Context, snapshot CommercialSnapshot) (CommercialSnapshot, CommercialDelivery, error) {
	// A short retry loop covers a concurrent insert at the same revision. The
	// unique key makes one writer win; the other resolves against the winner.
	for attempt := 0; attempt < 4; attempt++ {
		recorded, delivery, err := r.recordOnce(ctx, snapshot)
		if errors.Is(err, errCommercialRetry) {
			continue
		}
		return recorded, delivery, err
	}
	return CommercialSnapshot{}, "", errors.New("commercial snapshot could not be recorded")
}

var errCommercialRetry = errors.New("retry commercial snapshot comparison")

func (r *CommercialRepository) recordOnce(ctx context.Context, snapshot CommercialSnapshot) (CommercialSnapshot, CommercialDelivery, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return CommercialSnapshot{}, "", err
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := tx.CommercialSnapshot.Query().Where(
		commercialsnapshot.InstanceIDEQ(snapshot.InstanceID),
		commercialsnapshot.IssuerEQ(snapshot.Issuer),
		commercialsnapshot.SubjectEQ(snapshot.Subject),
	).Only(ctx)
	switch {
	case ent.IsNotFound(err):
		create := tx.CommercialSnapshot.Create().
			SetInstanceID(snapshot.InstanceID).
			SetIssuer(snapshot.Issuer).
			SetSubject(snapshot.Subject).
			SetVersion(snapshot.Version).
			SetRevision(snapshot.Revision).
			SetIssuedAt(snapshot.IssuedAt).
			SetExpiresAt(snapshot.ExpiresAt).
			SetReceivedAt(snapshot.ReceivedAt).
			SetCanonicalContent(snapshot.CanonicalContent).
			SetOwnedStatus(string(snapshot.OwnedStatus)).
			SetPersonalStatus(string(snapshot.PersonalStatus)).
			SetPersonalFeatures(snapshot.PersonalFeatures).
			SetCollectionSlots(snapshot.CollectionSlots).
			SetItemsLimit(snapshot.ItemsLimit).
			SetAttachmentBytesLimit(snapshot.AttachmentBytesLimit)
		if snapshot.GuestsLimit != nil {
			create = create.SetGuestsLimit(*snapshot.GuestsLimit)
		}
		created, createErr := create.Save(ctx)
		if ent.IsConstraintError(createErr) {
			return CommercialSnapshot{}, "", errCommercialRetry
		}
		if createErr != nil {
			return CommercialSnapshot{}, "", createErr
		}
		if err := tx.Commit(); err != nil {
			return CommercialSnapshot{}, "", err
		}
		return commercialSnapshotFromEnt(created), CommercialDeliveryRecorded, nil
	case err != nil:
		return CommercialSnapshot{}, "", err
	}

	if snapshot.Revision < existing.Revision {
		return commercialSnapshotFromEnt(existing), CommercialDeliveryStale, nil
	}
	if snapshot.Revision == existing.Revision {
		if snapshot.CanonicalContent == existing.CanonicalContent {
			// An exact replay still proves the producer currently asserts this
			// revision. Refresh received_at so a post-restore redelivery of the
			// same revision reconciles rights that the restored row predates.
			recorded := existing
			if snapshot.ReceivedAt.After(existing.ReceivedAt) {
				updated, updateErr := tx.CommercialSnapshot.UpdateOneID(existing.ID).
					SetReceivedAt(snapshot.ReceivedAt).
					Save(ctx)
				if updateErr != nil {
					return CommercialSnapshot{}, "", updateErr
				}
				recorded = updated
			}
			if err := tx.Commit(); err != nil {
				return CommercialSnapshot{}, "", err
			}
			return commercialSnapshotFromEnt(recorded), CommercialDeliveryReplay, nil
		}
		return CommercialSnapshot{}, "", ErrCommercialRevisionConflict
	}

	update := tx.CommercialSnapshot.Update().
		Where(commercialsnapshot.ID(existing.ID), commercialsnapshot.RevisionLT(snapshot.Revision)).
		SetVersion(snapshot.Version).
		SetRevision(snapshot.Revision).
		SetIssuedAt(snapshot.IssuedAt).
		SetExpiresAt(snapshot.ExpiresAt).
		SetReceivedAt(snapshot.ReceivedAt).
		SetCanonicalContent(snapshot.CanonicalContent).
		SetOwnedStatus(string(snapshot.OwnedStatus)).
		SetPersonalStatus(string(snapshot.PersonalStatus)).
		SetPersonalFeatures(snapshot.PersonalFeatures).
		SetCollectionSlots(snapshot.CollectionSlots).
		SetItemsLimit(snapshot.ItemsLimit).
		SetAttachmentBytesLimit(snapshot.AttachmentBytesLimit)
	if snapshot.GuestsLimit != nil {
		update = update.SetGuestsLimit(*snapshot.GuestsLimit)
	} else {
		// Dropping the guest allowance restores unlimited membership. Leaving
		// the previous value would keep a limit the new snapshot no longer has.
		update = update.ClearGuestsLimit()
	}
	updated, err := update.Save(ctx)
	if err != nil {
		return CommercialSnapshot{}, "", err
	}
	if updated == 0 {
		return CommercialSnapshot{}, "", errCommercialRetry
	}
	recorded, err := tx.CommercialSnapshot.Get(ctx, existing.ID)
	if err != nil {
		return CommercialSnapshot{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return CommercialSnapshot{}, "", err
	}
	return commercialSnapshotFromEnt(recorded), CommercialDeliveryRecorded, nil
}

// PurgeOtherInstances removes snapshots recorded for a different logical
// instance. A deployment has one stable instance ID; a changed ID must not
// leave the previous instance's rights granting access.
func (r *CommercialRepository) PurgeOtherInstances(ctx context.Context, instanceID string) (int, error) {
	return r.db.CommercialSnapshot.Delete().
		Where(commercialsnapshot.InstanceIDNEQ(instanceID)).
		Exec(ctx)
}

// SnapshotForIdentity returns the currently recorded snapshot for a hosted
// identity key. One database serves one logical instance, so the pair selects
// the record; the instance ID is retained on the row for contract fidelity.
func (r *CommercialRepository) SnapshotForIdentity(ctx context.Context, issuer, subject string) (CommercialSnapshot, error) {
	snapshot, err := r.db.CommercialSnapshot.Query().
		Where(commercialsnapshot.IssuerEQ(issuer), commercialsnapshot.SubjectEQ(subject)).
		Order(ent.Desc(commercialsnapshot.FieldRevision)).
		First(ctx)
	if err != nil {
		return CommercialSnapshot{}, err
	}
	return commercialSnapshotFromEnt(snapshot), nil
}

const commercialSnapshotVersionV1 int64 = 1

// MCPEntitlementUsable reports whether the latest recorded commercial snapshot
// for one hosted identity grants the personal mcp capability at now. The
// personal grant is independent of ownedCollections, but it still honours the
// exclusive expiresAt and the instance restore floor. A missing snapshot is
// simply not enabled; a storage or restore lookup failure is returned so the
// caller can fail closed with an unavailable error instead of an empty grant.
func (r *CommercialRepository) MCPEntitlementUsable(ctx context.Context, issuer, subject string, now time.Time) (bool, error) {
	snapshot, err := r.db.CommercialSnapshot.Query().
		Where(commercialsnapshot.IssuerEQ(issuer), commercialsnapshot.SubjectEQ(subject)).
		Order(ent.Desc(commercialsnapshot.FieldRevision)).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	if snapshot.Version != commercialSnapshotVersionV1 ||
		snapshot.PersonalStatus != string(CommercialEnabled) ||
		!personalFeaturesContain(snapshot.PersonalFeatures, "mcp") {
		return false, nil
	}
	return snapshotWithinValidity(ctx, r.db.RestoreRun, snapshot, now)
}

func personalFeaturesContain(features []string, target string) bool {
	for _, feature := range features {
		if feature == target {
			return true
		}
	}
	return false
}

// UsageSummary reports the owner-wide commercial usage for one profile. The
// counters are the same ones growth checks use: collection places include
// unconfirmed preparations, items include archived non-location records, and
// attachment bytes count each original blob once per collection. When the
// profile has no fresh enabled owned-collections snapshot, actual usage is
// still reported while every limit stays nil.
func (r *CommercialRepository) UsageSummary(ctx context.Context, userID uuid.UUID) (CommercialUsageSummary, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return CommercialUsageSummary{}, err
	}
	defer func() { _ = tx.Rollback() }()

	profile, err := tx.User.Get(ctx, userID)
	if err != nil {
		return CommercialUsageSummary{}, err
	}

	var summary CommercialUsageSummary

	places, err := ownedCollectionPlaceCount(ctx, tx, profile.ID)
	if err != nil {
		return CommercialUsageSummary{}, err
	}

	if issuer, subject, ok := hostedIdentity(profile); ok {
		prepared, err := preparedCollectionPlaceCount(ctx, tx, issuer, subject)
		if err != nil {
			return CommercialUsageSummary{}, err
		}
		places += prepared

		snapshot, err := snapshotForIdentity(ctx, tx.CommercialSnapshot.Query(), profile)
		if err != nil {
			return CommercialUsageSummary{}, err
		}
		if snapshot != nil {
			usable, err := snapshotUsable(ctx, tx.RestoreRun, snapshot, time.Now())
			if err != nil {
				return CommercialUsageSummary{}, err
			}
			if usable {
				summary.LimitsActive = true
				slots := snapshot.CollectionSlots
				items := snapshot.ItemsLimit
				bytes := snapshot.AttachmentBytesLimit
				summary.CollectionPlaces.Limit = &slots
				summary.Items.Limit = &items
				summary.AttachmentBytes.Limit = &bytes
				// Absence of the optional guest allowance means unlimited, so
				// a nil limit stays distinguishable from a real zero quota.
				if snapshot.GuestsLimit != nil {
					guests := *snapshot.GuestsLimit
					summary.Guests.Limit = &guests
				}
			}
		}
	}

	summary.CollectionPlaces.Used = places

	items, err := commercialItemCount(ctx, tx, profile.ID)
	if err != nil {
		return CommercialUsageSummary{}, err
	}
	summary.Items.Used = items

	bytes, err := commercialAttachmentBytes(ctx, tx, profile.ID)
	if err != nil {
		return CommercialUsageSummary{}, err
	}
	summary.AttachmentBytes.Used = bytes

	// The same rule as acceptance: one person counts once across every
	// collection this profile owns, whatever collection is currently selected.
	guests, err := commercialGuestCount(ctx, tx.UserGroup, profile.ID)
	if err != nil {
		return CommercialUsageSummary{}, err
	}
	summary.Guests.Used = guests

	return summary, nil
}

// UsageSummaryForIdentity reports the owner-wide commercial usage for one
// hosted identity key. A profile that has not signed in has no usage to report,
// and this read never creates one. The not-found error is returned unchanged so
// the service boundary can tell a missing profile from a storage failure.
func (r *CommercialRepository) UsageSummaryForIdentity(ctx context.Context, issuer, subject string) (CommercialUsageSummary, error) {
	profile, err := r.db.User.Query().
		Where(user.OidcIssuerEQ(issuer), user.OidcSubjectEQ(subject)).
		Only(ctx)
	if err != nil {
		return CommercialUsageSummary{}, err
	}
	return r.UsageSummary(ctx, profile.ID)
}

// hostedIdentity returns the profile's hosted identity key when both parts are
// recorded and non-empty.
func hostedIdentity(profile *ent.User) (string, string, bool) {
	if profile.OidcIssuer == nil || profile.OidcSubject == nil {
		return "", "", false
	}
	if *profile.OidcIssuer == "" || *profile.OidcSubject == "" {
		return "", "", false
	}
	return *profile.OidcIssuer, *profile.OidcSubject, true
}

func commercialSnapshotFromEnt(s *ent.CommercialSnapshot) CommercialSnapshot {
	return CommercialSnapshot{
		InstanceID:           s.InstanceID,
		Issuer:               s.Issuer,
		Subject:              s.Subject,
		Version:              s.Version,
		Revision:             s.Revision,
		IssuedAt:             s.IssuedAt,
		ExpiresAt:            s.ExpiresAt,
		ReceivedAt:           s.ReceivedAt,
		OwnedStatus:          CommercialScopeOutcome(s.OwnedStatus),
		PersonalStatus:       CommercialScopeOutcome(s.PersonalStatus),
		PersonalFeatures:     s.PersonalFeatures,
		CollectionSlots:      s.CollectionSlots,
		ItemsLimit:           s.ItemsLimit,
		AttachmentBytesLimit: s.AttachmentBytesLimit,
		GuestsLimit:          s.GuestsLimit,
		CanonicalContent:     s.CanonicalContent,
	}
}

// recoveryFloor returns the start of the latest restore run. A commercial
// snapshot received before that instant came from the restored copy and cannot
// grant ordinary access until the commercial service delivers it again. No run
// means ordinary operation and a zero floor.
func recoveryFloor(ctx context.Context, q restoreRunQuerier) (time.Time, error) {
	run, err := latestRestoreRun(ctx, q)
	if err != nil || run == nil {
		return time.Time{}, err
	}
	return run.StartedAt, nil
}

// snapshotUsable reports whether a recorded scope grants ordinary collection
// use at now. Expiry is exclusive and evaluated locally. A snapshot must also
// have been received after the current restore point: a restored row alone does
// not prove the producer still asserts those rights.
func snapshotUsable(ctx context.Context, q restoreRunQuerier, snapshot *ent.CommercialSnapshot, now time.Time) (bool, error) {
	if snapshot == nil || snapshot.OwnedStatus != string(CommercialEnabled) {
		return false, nil
	}
	return snapshotWithinValidity(ctx, q, snapshot, now)
}

// snapshotWithinValidity applies the locally evaluated inclusive issuedAt and
// exclusive expiresAt window plus the instance restore floor. Callers check
// the scope they need before sharing this timing rule.
func snapshotWithinValidity(ctx context.Context, q restoreRunQuerier, snapshot *ent.CommercialSnapshot, now time.Time) (bool, error) {
	if now.Before(snapshot.IssuedAt) || !now.Before(snapshot.ExpiresAt) {
		return false, nil
	}
	floor, err := recoveryFloor(ctx, q)
	if err != nil {
		return false, err
	}
	return !snapshot.ReceivedAt.Before(floor), nil
}

// requireSnapshotUsable returns ErrCollectionUnavailable when the recorded
// snapshot no longer grants ordinary use.
func requireSnapshotUsable(ctx context.Context, q restoreRunQuerier, snapshot *ent.CommercialSnapshot, now time.Time) error {
	usable, err := snapshotUsable(ctx, q, snapshot, now)
	if err != nil {
		return err
	}
	if !usable {
		return ErrCollectionUnavailable
	}
	return nil
}

// ownerOfGroup returns the single owner profile of a collection.
func ownerOfGroup(ctx context.Context, q *ent.UserGroupQuery, groupID uuid.UUID) (*ent.User, error) {
	return q.
		Where(usergroup.GroupID(groupID), usergroup.RoleEQ(usergroup.RoleOwner)).
		QueryUser().
		Only(ctx)
}

func snapshotForIdentity(ctx context.Context, q *ent.CommercialSnapshotQuery, owner *ent.User) (*ent.CommercialSnapshot, error) {
	issuer, subject, ok := hostedIdentity(owner)
	if !ok {
		return nil, nil
	}
	snapshot, err := q.Where(
		commercialsnapshot.IssuerEQ(issuer),
		commercialsnapshot.SubjectEQ(subject),
	).Order(ent.Desc(commercialsnapshot.FieldRevision)).First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	return snapshot, err
}

// commercialStatusForGroup computes the owner-derived status shown on a
// collection. It is empty for self-hosted collections.
func (r *GroupRepository) commercialStatusForGroup(ctx context.Context, g *ent.Group) (CommercialStatus, error) {
	if !g.Hosted {
		return "", nil
	}
	owner, err := ownerOfGroup(ctx, r.db.UserGroup.Query(), g.ID)
	if ent.IsNotFound(err) {
		return CommercialStatusUnconfirmed, nil
	}
	if err != nil {
		return "", err
	}
	snapshot, err := snapshotForIdentity(ctx, r.db.CommercialSnapshot.Query(), owner)
	if err != nil {
		return "", err
	}
	if snapshot == nil {
		return CommercialStatusUnconfirmed, nil
	}
	usable, err := snapshotUsable(ctx, r.db.RestoreRun, snapshot, time.Now())
	if err != nil {
		return "", err
	}
	if usable {
		return CommercialStatusActive, nil
	}
	return CommercialStatusInactive, nil
}

// lockCollectionOwner serializes collection-place accounting for one owner.
// The update takes the user row's write lock in PostgreSQL and the database
// write lock in SQLite; the count and insert that follow see one committed
// state, so concurrent requests cannot take the same last place.
func lockCollectionOwner(ctx context.Context, tx *ent.Tx, userID uuid.UUID) error {
	_, err := tx.User.Update().
		Where(user.ID(userID)).
		SetUpdatedAt(time.Now()).
		Save(ctx)
	return err
}

// CreateHostedCollection creates an owner's collection after atomically
// checking the fresh owned-collections scope and a free collection place. The
// user row is updated first so concurrent creations for the same owner
// serialize on one row in both PostgreSQL and SQLite; the count and insert
// then observe the same committed state.
func (r *GroupRepository) CreateHostedCollection(ctx context.Context, userID uuid.UUID, name string) (Group, error) {
	// Read the identity before the transaction so the snapshot row is the
	// first lock this path takes. Concurrent creations then queue there
	// instead of holding a users-table read lock while another creation waits
	// for its snapshot lock.
	identity, err := r.db.User.Get(ctx, userID)
	if err != nil {
		return Group{}, err
	}
	if identity.OidcIssuer == nil || identity.OidcSubject == nil {
		return Group{}, ErrHostedIdentityRequired
	}

	tx, err := r.db.Tx(ctx)
	if err != nil {
		return Group{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// A preparation may exist before this profile signed in, so both place
	// reservations lock the identity's snapshot row rather than only the user.
	if err := lockHostedIdentity(ctx, tx, *identity.OidcIssuer, *identity.OidcSubject); err != nil {
		if errors.Is(err, errCommercialIdentityNotFound) {
			return Group{}, ErrCollectionUnavailable
		}
		return Group{}, err
	}
	// Account deletion takes the same snapshot lock before recording its
	// request, so this check and the collection insert cannot race a profile
	// deletion that started for the identity.
	if err := accountDeletionBlocked(ctx, tx, *identity.OidcIssuer, *identity.OidcSubject); err != nil {
		return Group{}, err
	}
	if err := lockCollectionOwner(ctx, tx, userID); err != nil {
		return Group{}, err
	}
	owner, err := tx.User.Get(ctx, userID)
	if err != nil {
		return Group{}, err
	}
	snapshot, err := snapshotForIdentity(ctx, tx.CommercialSnapshot.Query(), owner)
	if err != nil {
		return Group{}, err
	}
	now := time.Now()
	usable, err := snapshotUsable(ctx, tx.RestoreRun, snapshot, now)
	if err != nil {
		return Group{}, err
	}
	if !usable {
		return Group{}, ErrCollectionUnavailable
	}

	occupied, err := occupiedCollectionPlaces(ctx, tx, *owner.OidcIssuer, *owner.OidcSubject)
	if err != nil {
		return Group{}, err
	}
	if occupied >= snapshot.CollectionSlots {
		return Group{}, ErrCollectionSlotUnavailable
	}

	created, err := newHostedCollection(tx).
		SetName(name).
		Save(ctx)
	if err != nil {
		return Group{}, err
	}
	if _, err := tx.UserGroup.Create().
		SetUserID(userID).
		SetGroupID(created.ID).
		SetRole(usergroup.RoleOwner).
		Save(ctx); err != nil {
		return Group{}, err
	}
	if owner.DefaultGroupID == nil || *owner.DefaultGroupID == uuid.Nil {
		if err := tx.User.UpdateOneID(userID).SetDefaultGroupID(created.ID).Exec(ctx); err != nil {
			return Group{}, err
		}
	}

	types := EntityTypeRepository{db: tx.Client()}
	for _, isLocation := range []bool{false, true} {
		if _, err := types.GetDefault(ctx, created.ID, isLocation); err != nil {
			return Group{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return Group{}, err
	}

	group := r.groupMapper.Map(created)
	group.CommercialStatus = CommercialStatusActive
	return group, nil
}

// lockedHostedOwner returns the owner of a hosted collection after taking the
// owner row lock that serializes usage accounting. It returns a nil owner for a
// self-hosted collection, which keeps autonomous behavior and never consults a
// commercial snapshot.
func lockedHostedOwner(ctx context.Context, tx *ent.Tx, gid uuid.UUID) (*ent.User, error) {
	hosted, err := tx.Group.Query().Where(group.ID(gid), group.HostedEQ(true)).Exist(ctx)
	if err != nil {
		return nil, err
	}
	if !hosted {
		return nil, nil
	}
	owner, err := ownerOfGroup(ctx, tx.UserGroup.Query(), gid)
	if ent.IsNotFound(err) {
		return nil, ErrCollectionUnavailable
	}
	if err != nil {
		return nil, err
	}
	if err := lockCollectionOwner(ctx, tx, owner.ID); err != nil {
		return nil, err
	}
	return owner, nil
}

// freshOwnedSnapshot loads the owner's recorded rights and rejects growth when
// ordinary access is closed. Expiry is exclusive and evaluated locally.
func freshOwnedSnapshot(ctx context.Context, tx *ent.Tx, owner *ent.User) (*ent.CommercialSnapshot, error) {
	snapshot, err := snapshotForIdentity(ctx, tx.CommercialSnapshot.Query(), owner)
	if err != nil {
		return nil, err
	}
	usable, err := snapshotUsable(ctx, tx.RestoreRun, snapshot, time.Now())
	if err != nil {
		return nil, err
	}
	if !usable {
		return nil, ErrCollectionUnavailable
	}
	return snapshot, nil
}

// ensureCommercialItemGrowth allows one more saved non-location record across
// all the owner's collections. The owner row is locked before the count so
// concurrent writes in different collections, including by guests, cannot both
// take the last place. Archived records are part of the count.
func ensureCommercialItemGrowth(ctx context.Context, tx *ent.Tx, gid uuid.UUID) error {
	owner, err := lockedHostedOwner(ctx, tx, gid)
	if err != nil || owner == nil {
		return err
	}
	snapshot, err := freshOwnedSnapshot(ctx, tx, owner)
	if err != nil {
		return err
	}
	used, err := commercialItemCount(ctx, tx, owner.ID)
	if err != nil {
		return err
	}
	if used >= snapshot.ItemsLimit {
		return &CommercialLimitError{Resource: CommercialLimitItems}
	}
	return nil
}

// ownerMembership selects the owner role for one profile. Usage limits apply to
// every collection the profile owns, including closing and over-limit ones.
func ownerMembership(ownerID uuid.UUID) predicate.UserGroup {
	return usergroup.And(
		usergroup.UserID(ownerID), usergroup.RoleEQ(usergroup.RoleOwner),
	)
}

// ensureItemTypeChangeGrowth allows a type change that turns a location into a
// saved item record. Moving an item to a location reduces the counter and is
// always allowed.
func ensureItemTypeChangeGrowth(ctx context.Context, tx *ent.Tx, gid, id, nextTypeID uuid.UUID) error {
	current, err := tx.Entity.Query().
		Where(entity.ID(id), entity.HasGroupWith(group.ID(gid))).
		QueryEntityType().
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	next, err := tx.EntityType.Query().
		Where(entitytype.ID(nextTypeID), entitytype.HasGroupWith(group.ID(gid))).
		Only(ctx)
	if err != nil {
		return err
	}
	if current.IsLocation && !next.IsLocation {
		return ensureCommercialItemGrowth(ctx, tx, gid)
	}
	return nil
}

func commercialItemCount(ctx context.Context, tx *ent.Tx, ownerID uuid.UUID) (int64, error) {
	count, err := tx.Entity.Query().
		Where(
			entity.HasGroupWith(group.HasUserGroupsWith(ownerMembership(ownerID))),
			entity.HasEntityTypeWith(entitytype.IsLocationEQ(false)),
		).
		Count(ctx)
	return int64(count), err
}

// ensureCommercialAttachmentGrowth allows a new original blob inside gid when
// the owner's combined usage stays within the commercial limit. Original
// bytes count once per distinct blob in a collection; derived previews are
// excluded. Reusing a blob already recorded in this collection is unchanged
// usage and is always allowed.
func ensureCommercialAttachmentGrowth(ctx context.Context, tx *ent.Tx, gid uuid.UUID, path string, size int64) error {
	if size <= 0 {
		return nil
	}
	owner, err := lockedHostedOwner(ctx, tx, gid)
	if err != nil || owner == nil {
		return err
	}
	snapshot, err := freshOwnedSnapshot(ctx, tx, owner)
	if err != nil {
		return err
	}
	present, err := commercialBlobPresent(ctx, tx, gid, path)
	if err != nil {
		return err
	}
	if present {
		return nil
	}
	used, err := commercialAttachmentBytes(ctx, tx, owner.ID)
	if err != nil {
		return err
	}
	if size > snapshot.AttachmentBytesLimit-used {
		return &CommercialLimitError{Resource: CommercialLimitAttachments}
	}
	return nil
}

// ensureCommercialGuestGrowth allows one new distinct guest to join gid under
// the owner's recorded guest allowance. A person already counted in any of the
// owner's collections does not consume another place, so joining a second
// collection of the same owner stays possible at the limit. The owner's own
// ownership membership is role owner and is never counted.
func ensureCommercialGuestGrowth(ctx context.Context, tx *ent.Tx, gid, userID uuid.UUID) error {
	owner, err := lockedHostedOwner(ctx, tx, gid)
	if err != nil || owner == nil {
		return err
	}
	snapshot, err := freshOwnedSnapshot(ctx, tx, owner)
	if err != nil {
		return err
	}
	return ensureCommercialGuestAllowance(ctx, tx.UserGroup, owner.ID, userID, snapshot)
}

// ensureCommercialGuestPlace reserves one place for a new profile registering
// through a hosted invitation. The profile does not exist yet, so it can only
// be a new distinct guest.
func ensureCommercialGuestPlace(ctx context.Context, tx *ent.Tx, gid uuid.UUID) error {
	return ensureCommercialGuestGrowth(ctx, tx, gid, uuid.Nil)
}

// ensureGuestAllowanceForAcceptance performs the same check without a
// transaction lock. It lets acceptance reject an exhausted allowance before
// the durable invitation use is recorded, which keeps the link usable.
func (r *GroupRepository) ensureGuestAllowanceForAcceptance(ctx context.Context, gid, userID uuid.UUID, now time.Time) error {
	owner, err := ownerOfGroup(ctx, r.db.UserGroup.Query(), gid)
	if ent.IsNotFound(err) {
		return ErrCollectionUnavailable
	}
	if err != nil {
		return err
	}
	snapshot, err := snapshotForIdentity(ctx, r.db.CommercialSnapshot.Query(), owner)
	if err != nil {
		return err
	}
	usable, err := snapshotUsable(ctx, r.db.RestoreRun, snapshot, now)
	if err != nil {
		return err
	}
	if !usable {
		return ErrCollectionUnavailable
	}
	return ensureCommercialGuestAllowance(ctx, r.db.UserGroup, owner.ID, userID, snapshot)
}

// ensureCommercialGuestAllowance enforces the owner's distinct guest limit. An
// absent limit allows every guest. A user already counted across the owner's
// collections is unchanged usage and is always allowed.
func ensureCommercialGuestAllowance(ctx context.Context, userGroups *ent.UserGroupClient, ownerID, userID uuid.UUID, snapshot *ent.CommercialSnapshot) error {
	if snapshot.GuestsLimit == nil {
		return nil
	}
	if userID != uuid.Nil {
		present, err := guestMembershipExists(ctx, userGroups, ownerID, userID)
		if err != nil {
			return err
		}
		if present {
			return nil
		}
	}
	used, err := commercialGuestCount(ctx, userGroups, ownerID)
	if err != nil {
		return err
	}
	if used >= *snapshot.GuestsLimit {
		return &CommercialLimitError{Resource: CommercialLimitGuests}
	}
	return nil
}

// guestMembershipExists reports whether the profile already counts as a guest
// somewhere among the owner's collections.
func guestMembershipExists(ctx context.Context, userGroups *ent.UserGroupClient, ownerID, userID uuid.UUID) (bool, error) {
	return userGroups.Query().
		Where(
			usergroup.UserID(userID),
			usergroup.RoleEQ(usergroup.RoleUser),
			usergroup.HasGroupWith(group.HasUserGroupsWith(ownerMembership(ownerID))),
		).
		Exist(ctx)
}

// commercialGuestCount counts a person once even when they belong to several of
// the owner's collections. Revoked memberships are deleted rows and stop
// counting; unaccepted invitations are not memberships and never count.
func commercialGuestCount(ctx context.Context, userGroups *ent.UserGroupClient, ownerID uuid.UUID) (int64, error) {
	rows, err := userGroups.Query().
		Where(
			usergroup.RoleEQ(usergroup.RoleUser),
			usergroup.HasGroupWith(group.HasUserGroupsWith(ownerMembership(ownerID))),
		).
		Select(usergroup.FieldUserID).
		All(ctx)
	if err != nil {
		return 0, err
	}
	guests := make(map[uuid.UUID]struct{}, len(rows))
	for _, row := range rows {
		guests[row.UserID] = struct{}{}
	}
	return int64(len(guests)), nil
}

func commercialBlobPresent(ctx context.Context, tx *ent.Tx, gid uuid.UUID, path string) (bool, error) {
	return tx.Attachment.Query().
		Where(
			attachment.PathIn(blobPathVariants(path)...),
			attachment.TypeNEQ(attachment.TypeThumbnail),
			attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid))),
		).
		Exist(ctx)
}

// commercialAttachmentBytes sums the owner's original attachment bytes once per
// distinct blob in each collection. Paths include the collection prefix, so the
// same content stored in two collections is counted twice. Thumbnail rows are
// excluded because previews only consume a collection's technical ceiling.
func commercialAttachmentBytes(ctx context.Context, tx *ent.Tx, ownerID uuid.UUID) (int64, error) {
	rows, err := tx.Attachment.Query().
		Where(
			attachment.TypeNEQ(attachment.TypeThumbnail),
			attachment.HasEntityWith(entity.HasGroupWith(
				group.HasUserGroupsWith(ownerMembership(ownerID)),
			)),
		).
		Select(attachment.FieldPath, attachment.FieldSizeBytes).
		All(ctx)
	if err != nil {
		return 0, err
	}
	// Normalize legacy Windows spellings before grouping so one blob can never
	// occupy two entries. Rows from before size accounting are zero and do not
	// change the maximum.
	blobs := make(map[string]int64, len(rows))
	for _, row := range rows {
		path := strings.ReplaceAll(row.Path, "\\", "/")
		if row.SizeBytes > blobs[path] {
			blobs[path] = row.SizeBytes
		}
	}
	var total int64
	for _, size := range blobs {
		total += size
	}
	return total, nil
}
