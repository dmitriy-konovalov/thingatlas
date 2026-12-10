package repo

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/commercialsnapshot"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/groupinvitationtoken"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/user"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

const (
	// InvitationPurposeMember is an ordinary member invitation.
	InvitationPurposeMember = "member"
	// InvitationPurposeOwnerPreparation is the one-time link that confirms an
	// operator-prepared collection. It is the only link that can grant
	// ownership, and only to the prepared hosted identity key.
	InvitationPurposeOwnerPreparation = "owner-preparation"
)

var errCommercialIdentityNotFound = errors.New("no commercial snapshot for hosted identity")

var (
	// ErrPreparationIdentity is returned when a preparation request does not
	// carry a complete hosted identity key.
	ErrPreparationIdentity = errors.New("collection preparation requires a hosted identity key")
	// ErrPreparationConflict is returned when an operation UUID is reused for a
	// different preparation request.
	ErrPreparationConflict = errors.New("preparation operation conflicts with a different request")
	// ErrPreparationNotPending is returned when a collection is not an
	// unconfirmed operator preparation and cannot be cancelled as one.
	ErrPreparationNotPending = errors.New("collection is not an unconfirmed preparation")
)

// HostedPreparationInput is one operator request to reserve a collection place
// for a known hosted identity and issue its confirmation link.
type HostedPreparationInput struct {
	OperationID         uuid.UUID
	Name                string
	Issuer              string
	Subject             string
	Token               []byte
	InvitationExpiresAt time.Time
}

// HostedPreparation is the result of a preparation request. Created reports
// whether this call inserted the collection or resolved an exact retry.
type HostedPreparation struct {
	Group      Group
	Invitation GroupInvitation
	Created    bool
}

// PrepareHostedCollection reserves one collection place for a hosted identity
// before its owner has a profile or has signed in. The place is counted
// together with the identity's owned collections and other unconfirmed
// preparations, so concurrent self-service creation and preparations cannot
// exceed the same allowance. The collection stays unavailable until the owner
// confirms the preparation link.
func (r *GroupRepository) PrepareHostedCollection(ctx context.Context, in HostedPreparationInput) (HostedPreparation, error) {
	if in.OperationID == uuid.Nil || in.Issuer == "" || in.Subject == "" {
		return HostedPreparation{}, ErrPreparationIdentity
	}
	if len(in.Token) == 0 {
		return HostedPreparation{}, ErrPreparationIdentity
	}

	tx, err := r.db.Tx(ctx)
	if err != nil {
		return HostedPreparation{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Locking the commercial snapshot row serializes every place reservation
	// for this identity, including one that has no local profile yet. The
	// update changes no value but holds the row lock for the transaction.
	if err := lockHostedIdentity(ctx, tx, in.Issuer, in.Subject); err != nil {
		if errors.Is(err, errCommercialIdentityNotFound) {
			return HostedPreparation{}, ErrCollectionSlotUnavailable
		}
		return HostedPreparation{}, err
	}
	if err := accountDeletionBlocked(ctx, tx, in.Issuer, in.Subject); err != nil {
		return HostedPreparation{}, err
	}

	existing, err := tx.Group.Query().
		Where(group.ProvisioningOperationID(in.OperationID)).
		Only(ctx)
	switch {
	case err == nil:
		if existing.ProvisioningIssuer != in.Issuer || existing.ProvisioningSubject != in.Subject || existing.Name != in.Name {
			return HostedPreparation{}, ErrPreparationConflict
		}
		if err := tx.Commit(); err != nil {
			return HostedPreparation{}, err
		}
		return HostedPreparation{Group: r.groupMapper.Map(existing)}, nil
	case !ent.IsNotFound(err):
		return HostedPreparation{}, err
	}

	snapshot, err := snapshotForKey(ctx, tx.CommercialSnapshot.Query(), in.Issuer, in.Subject)
	if err != nil {
		return HostedPreparation{}, err
	}
	usable, err := snapshotUsable(ctx, tx.RestoreRun, snapshot, time.Now())
	if err != nil {
		return HostedPreparation{}, err
	}
	if !usable {
		return HostedPreparation{}, ErrCollectionSlotUnavailable
	}

	occupied, err := occupiedCollectionPlaces(ctx, tx, in.Issuer, in.Subject)
	if err != nil {
		return HostedPreparation{}, err
	}
	if occupied >= snapshot.CollectionSlots {
		return HostedPreparation{}, ErrCollectionSlotUnavailable
	}

	now := time.Now()
	created, err := newHostedCollection(tx).
		SetName(in.Name).
		SetProvisioningOperationID(in.OperationID).
		SetProvisioningIssuer(in.Issuer).
		SetProvisioningSubject(in.Subject).
		SetProvisioningPreparedAt(now).
		Save(ctx)
	if err != nil {
		return HostedPreparation{}, err
	}
	expiresAt := in.InvitationExpiresAt
	if expiresAt.IsZero() {
		expiresAt = now.Add(7 * 24 * time.Hour)
	}
	invitation, err := tx.GroupInvitationToken.Create().
		SetGroupID(created.ID).
		SetToken(in.Token).
		SetExpiresAt(expiresAt).
		SetUses(1).
		SetRecipientIssuer(in.Issuer).
		SetRecipientSubject(in.Subject).
		SetRole(usergroup.RoleOwner.String()).
		SetPurpose(InvitationPurposeOwnerPreparation).
		Save(ctx)
	if err != nil {
		return HostedPreparation{}, err
	}
	loaded, err := tx.GroupInvitationToken.Query().
		Where(groupinvitationtoken.ID(invitation.ID)).
		WithGroup().
		Only(ctx)
	if err != nil {
		return HostedPreparation{}, err
	}
	if err := tx.Commit(); err != nil {
		return HostedPreparation{}, err
	}
	return HostedPreparation{
		Group:      r.groupMapper.Map(created),
		Invitation: r.invitationMapper.Map(loaded),
		Created:    true,
	}, nil
}

// CancelPreparedCollection removes an unconfirmed operator preparation and
// therefore frees its place. A collection already claimed by its owner is not a
// preparation and is left untouched. Pause, closure and link expiry never
// cancel a preparation; only this explicit call does.
func (r *GroupRepository) CancelPreparedCollection(ctx context.Context, id uuid.UUID) error {
	deleted, err := r.db.Group.Delete().
		Where(
			group.ID(id),
			group.HostedEQ(true),
			group.ProvisioningPreparedAtNotNil(),
			group.PreparationConfirmedAtIsNil(),
			group.Not(group.HasUserGroupsWith(usergroup.RoleEQ(usergroup.RoleOwner))),
		).
		Exec(ctx)
	if err != nil {
		return err
	}
	if deleted == 0 {
		return ErrPreparationNotPending
	}
	return nil
}

// PendingInvitationsForRecipient lists usable invitations for the same address
// and purpose, so a reissue can journal every link it replaces.
func (r *GroupRepository) PendingInvitationsForRecipient(ctx context.Context, groupID uuid.UUID, issuer, subject, email, purpose string) ([]uuid.UUID, error) {
	now := time.Now()
	query := r.db.GroupInvitationToken.Query().
		Where(
			groupinvitationtoken.HasGroupWith(group.ID(groupID)),
			groupinvitationtoken.PurposeEQ(purpose),
			groupinvitationtoken.RevokedAtIsNil(),
			groupinvitationtoken.UsesGT(0),
			groupinvitationtoken.ExpiresAtGT(now),
		)
	switch {
	case email != "":
		query = query.Where(groupinvitationtoken.RecipientEmailEQ(normalizeInvitationEmail(email)))
	case issuer != "" && subject != "":
		query = query.Where(
			groupinvitationtoken.RecipientIssuerEQ(issuer),
			groupinvitationtoken.RecipientSubjectEQ(subject),
		)
	}
	rows, err := query.Select(groupinvitationtoken.FieldID).All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids, nil
}

// InvitationGroup returns one invitation only when it belongs to the named
// collection.
func (r *GroupRepository) InvitationGroup(ctx context.Context, groupID, id uuid.UUID) (GroupInvitation, error) {
	invitation, err := r.db.GroupInvitationToken.Query().
		Where(
			groupinvitationtoken.ID(id),
			groupinvitationtoken.HasGroupWith(group.ID(groupID)),
		).
		WithGroup().
		Only(ctx)
	if err != nil {
		return GroupInvitation{}, err
	}
	return r.invitationMapper.Map(invitation), nil
}

// InvitationPurpose returns the purpose of one invitation.
func (r *GroupRepository) InvitationPurpose(ctx context.Context, id uuid.UUID) (string, error) {
	invitation, err := r.db.GroupInvitationToken.Query().
		Where(groupinvitationtoken.ID(id)).
		Select(groupinvitationtoken.FieldPurpose).
		Only(ctx)
	if err != nil {
		return "", err
	}
	return invitation.Purpose, nil
}

// PreparationByID returns an unconfirmed operator preparation. A collection
// already claimed by its owner is not a preparation.
func (r *GroupRepository) PreparationByID(ctx context.Context, id uuid.UUID) (Group, error) {
	groupRow, err := r.db.Group.Query().
		Where(
			group.ID(id),
			group.HostedEQ(true),
			group.ProvisioningPreparedAtNotNil(),
			group.PreparationConfirmedAtIsNil(),
			group.Not(group.HasUserGroupsWith(usergroup.RoleEQ(usergroup.RoleOwner))),
		).
		Only(ctx)
	if err != nil {
		return Group{}, err
	}
	return r.groupMapper.Map(groupRow), nil
}

func lockHostedIdentity(ctx context.Context, tx *ent.Tx, issuer, subject string) error {
	result, err := tx.ExecContext(ctx,
		`UPDATE commercial_snapshots SET received_at = received_at WHERE issuer = $1 AND subject = $2`,
		issuer, subject)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return errCommercialIdentityNotFound
	}
	return nil
}

func snapshotForKey(ctx context.Context, q *ent.CommercialSnapshotQuery, issuer, subject string) (*ent.CommercialSnapshot, error) {
	snapshot, err := q.Where(
		commercialsnapshot.IssuerEQ(issuer),
		commercialsnapshot.SubjectEQ(subject),
	).Order(ent.Desc(commercialsnapshot.FieldRevision)).First(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	return snapshot, err
}

// occupiedCollectionPlaces counts the identity's owned collections plus every
// unconfirmed preparation. A confirmed preparation appears as an owner
// membership, not as a second place.
func occupiedCollectionPlaces(ctx context.Context, tx *ent.Tx, issuer, subject string) (int64, error) {
	profile, err := tx.User.Query().
		Where(user.OidcIssuerEQ(issuer), user.OidcSubjectEQ(subject)).
		Only(ctx)
	var owned int64
	switch {
	case err == nil:
		owned, err = ownedCollectionPlaceCount(ctx, tx, profile.ID)
		if err != nil {
			return 0, err
		}
	case !ent.IsNotFound(err):
		return 0, err
	}

	prepared, err := preparedCollectionPlaceCount(ctx, tx, issuer, subject)
	if err != nil {
		return 0, err
	}
	return owned + prepared, nil
}

// ownedCollectionPlaceCount counts the profile's owner memberships. Closing and
// over-limit collections still occupy a place while the core keeps counting
// them, and a guest membership of someone else's collection is not a place.
func ownedCollectionPlaceCount(ctx context.Context, tx *ent.Tx, userID uuid.UUID) (int64, error) {
	count, err := tx.UserGroup.Query().
		Where(usergroup.UserID(userID), usergroup.RoleEQ(usergroup.RoleOwner)).
		Count(ctx)
	return int64(count), err
}

// preparedCollectionPlaceCount counts unconfirmed operator preparations for the
// identity. A confirmed preparation appears as an owner membership instead, so
// it is never counted twice.
func preparedCollectionPlaceCount(ctx context.Context, tx *ent.Tx, issuer, subject string) (int64, error) {
	count, err := tx.Group.Query().
		Where(
			group.HostedEQ(true),
			group.ProvisioningIssuerEQ(issuer),
			group.ProvisioningSubjectEQ(subject),
			group.ProvisioningPreparedAtNotNil(),
			group.PreparationConfirmedAtIsNil(),
			group.Not(group.HasUserGroupsWith(usergroup.RoleEQ(usergroup.RoleOwner))),
		).
		Count(ctx)
	return int64(count), err
}
