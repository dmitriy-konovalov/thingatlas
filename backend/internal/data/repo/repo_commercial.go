package repo

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/commercialsnapshot"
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
	// ErrCollectionSlotUnavailable is returned when the owner has no fresh
	// enabled owned-collections scope or no free collection place.
	ErrCollectionSlotUnavailable = errors.New("no collection place is available for this owner")
	// ErrHostedIdentityRequired is returned when a signed-in profile has no
	// hosted identity key to match a commercial snapshot.
	ErrHostedIdentityRequired = errors.New("a hosted identity is required to create a hosted collection")
)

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
	CanonicalContent     string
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
		created, createErr := tx.CommercialSnapshot.Create().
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
			SetAttachmentBytesLimit(snapshot.AttachmentBytesLimit).
			Save(ctx)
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
			return commercialSnapshotFromEnt(existing), CommercialDeliveryReplay, nil
		}
		return CommercialSnapshot{}, "", ErrCommercialRevisionConflict
	}

	updated, err := tx.CommercialSnapshot.Update().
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
		SetAttachmentBytesLimit(snapshot.AttachmentBytesLimit).
		Save(ctx)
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
		CanonicalContent:     s.CanonicalContent,
	}
}

// snapshotUsable reports whether a recorded scope grants ordinary collection
// use at now. Expiry is exclusive and is evaluated locally.
func snapshotUsable(snapshot *ent.CommercialSnapshot, now time.Time) bool {
	if snapshot == nil {
		return false
	}
	return snapshot.OwnedStatus == string(CommercialEnabled) &&
		!now.Before(snapshot.IssuedAt) && now.Before(snapshot.ExpiresAt)
}

// ownerOfGroup returns the single owner profile of a collection.
func ownerOfGroup(ctx context.Context, q *ent.UserGroupQuery, groupID uuid.UUID) (*ent.User, error) {
	return q.
		Where(usergroup.GroupID(groupID), usergroup.RoleEQ(usergroup.RoleOwner)).
		QueryUser().
		Only(ctx)
}

func snapshotForIdentity(ctx context.Context, q *ent.CommercialSnapshotQuery, owner *ent.User) (*ent.CommercialSnapshot, error) {
	if owner.OidcIssuer == nil || owner.OidcSubject == nil || *owner.OidcIssuer == "" || *owner.OidcSubject == "" {
		return nil, nil
	}
	snapshot, err := q.Where(
		commercialsnapshot.IssuerEQ(*owner.OidcIssuer),
		commercialsnapshot.SubjectEQ(*owner.OidcSubject),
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
	if snapshotUsable(snapshot, time.Now()) {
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
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return Group{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := lockCollectionOwner(ctx, tx, userID); err != nil {
		return Group{}, err
	}

	owner, err := tx.User.Get(ctx, userID)
	if err != nil {
		return Group{}, err
	}
	if owner.OidcIssuer == nil || owner.OidcSubject == nil {
		return Group{}, ErrHostedIdentityRequired
	}
	snapshot, err := snapshotForIdentity(ctx, tx.CommercialSnapshot.Query(), owner)
	if err != nil {
		return Group{}, err
	}
	now := time.Now()
	if !snapshotUsable(snapshot, now) {
		return Group{}, ErrCollectionSlotUnavailable
	}

	occupied, err := tx.UserGroup.Query().
		Where(usergroup.UserID(userID), usergroup.RoleEQ(usergroup.RoleOwner)).
		Count(ctx)
	if err != nil {
		return Group{}, err
	}
	if int64(occupied) >= snapshot.CollectionSlots {
		return Group{}, ErrCollectionSlotUnavailable
	}

	created, err := tx.Group.Create().
		SetName(name).
		SetHosted(true).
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
