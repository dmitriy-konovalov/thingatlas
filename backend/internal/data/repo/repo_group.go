package repo

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/samber/lo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/groupinvitationtoken"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/notifier"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/user"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

var (
	ErrInvitationExpired            = errors.New("invitation expired")
	ErrInvitationUsedUp             = errors.New("invitation used up")
	ErrInvitationAlreadyMember      = errors.New("user already a member of this group")
	ErrInvitationRevoked            = errors.New("invitation revoked")
	ErrInvitationRecipientMismatch  = errors.New("invitation is addressed to another recipient")
	ErrInvitationFreshEmailRequired = errors.New("a fresh verified email is required to accept this invitation")
	ErrInvitationContinuation       = errors.New("invitation continuation is not valid")
	ErrInvitationBinding            = errors.New("invitation binding is not available")
	ErrInvitationBindingConsumed    = errors.New("invitation binding was already used")
	ErrPreparationConfirmation      = errors.New("a prepared collection requires explicit owner confirmation")
)

type GroupRepository struct {
	db               *ent.Client
	groupMapper      MapFunc[*ent.Group, Group]
	invitationMapper MapFunc[*ent.GroupInvitationToken, GroupInvitation]
	attachments      *AttachmentRepo
	// acceptanceLocks serializes guest-consuming acceptance for one owner
	// across the pre-check, the independent journal write and the local
	// membership insert. A database transaction cannot span the journal, and
	// hosted mode runs one ThingAtlas process.
	acceptanceLocks ownerAcceptanceLocks
}

// ownerAcceptanceLocks is a keyed, reference-counted mutex set. Entries are
// removed when no holder or waiter remains, so a long-lived process does not
// accumulate one entry per owner forever.
type ownerAcceptanceLocks struct {
	mu    sync.Mutex
	locks map[uuid.UUID]*ownerAcceptanceLock
}

type ownerAcceptanceLock struct {
	mu   sync.Mutex
	refs int
}

func (l *ownerAcceptanceLocks) lock(ownerID uuid.UUID) func() {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = make(map[uuid.UUID]*ownerAcceptanceLock)
	}
	entry := l.locks[ownerID]
	if entry == nil {
		entry = &ownerAcceptanceLock{}
		l.locks[ownerID] = entry
	}
	entry.refs++
	l.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(l.locks, ownerID)
		}
		l.mu.Unlock()
	}
}

// LockGuestAcceptance serializes the guest-consuming acceptance for the
// collection's owner so two acceptances into different collections cannot both
// pass the allowance check before either membership is stored. Hold it across
// the invitation pre-check, the durable journal write and the local apply. A
// self-hosted collection has no guest allowance and gets a no-op release.
func (r *GroupRepository) LockGuestAcceptance(ctx context.Context, gid uuid.UUID) (func(), error) {
	hosted, err := r.db.Group.Query().Where(group.ID(gid), group.HostedEQ(true)).Exist(ctx)
	if err != nil {
		return nil, err
	}
	if !hosted {
		return func() {}, nil
	}
	owner, err := ownerOfGroup(ctx, r.db.UserGroup.Query(), gid)
	if ent.IsNotFound(err) {
		return nil, ErrCollectionUnavailable
	}
	if err != nil {
		return nil, err
	}
	return r.acceptanceLocks.lock(owner.ID), nil
}

func NewGroupRepository(db *ent.Client, attachments *AttachmentRepo) *GroupRepository {
	gmap := func(g *ent.Group) Group {
		legacyLabelOrigins := g.LegacyLabelOrigins
		if legacyLabelOrigins == nil {
			legacyLabelOrigins = []string{}
		}
		return Group{
			ID:                 g.ID,
			Name:               g.Name,
			CreatedAt:          g.CreatedAt,
			UpdatedAt:          g.UpdatedAt,
			Currency:           strings.ToUpper(g.Currency),
			LegacyLabelOrigins: legacyLabelOrigins,
			LabelSettings: LabelSettings{
				ShowDescription: g.LabelShowDescription,
				ShowTags:        g.LabelShowTags,
				ShowLocation:    g.LabelShowLocation,
			},
			StateRevision:       g.StateRevision,
			Hosted:              g.Hosted,
			ClosureRevision:     g.ClosureRevision,
			ProvisioningIssuer:  g.ProvisioningIssuer,
			ProvisioningSubject: g.ProvisioningSubject,
			Closure:             closureFromGroup(g, time.Now()),
			DeletionConfirmedAt: g.DeletionConfirmedAt,
		}
	}

	imap := func(i *ent.GroupInvitationToken) GroupInvitation {
		return GroupInvitation{
			ID:               i.ID,
			ExpiresAt:        i.ExpiresAt,
			Uses:             i.Uses,
			RecipientIssuer:  i.RecipientIssuer,
			RecipientSubject: i.RecipientSubject,
			RecipientEmail:   i.RecipientEmail,
			Role:             i.Role,
			Purpose:          i.Purpose,
			RevokedAt:        i.RevokedAt,
			Group:            gmap(i.Edges.Group),
		}
	}

	return &GroupRepository{
		db:               db,
		groupMapper:      gmap,
		invitationMapper: imap,
		attachments:      attachments,
	}
}

type (
	Group struct {
		ID                 uuid.UUID        `json:"id,omitempty"`
		Name               string           `json:"name,omitempty"`
		CreatedAt          time.Time        `json:"createdAt,omitempty"`
		UpdatedAt          time.Time        `json:"updatedAt,omitempty"`
		Currency           string           `json:"currency,omitempty"`
		LegacyLabelOrigins []string         `json:"legacyLabelOrigins"`
		LabelSettings      LabelSettings    `json:"labelSettings"`
		StateRevision      int64            `json:"-"`
		CommercialStatus   CommercialStatus `json:"commercialStatus,omitempty" enums:"unconfirmed,active,inactive"`
		Hosted             bool             `json:"-"`
		// ClosureRevision is the last recorded closure or cancellation
		// revision, exposed internally so an owner action can continue the same
		// stream when no closure row is present.
		ClosureRevision int64 `json:"-"`
		// Role is the acting user's role in this collection. It is set by list
		// queries that know the user and omitted elsewhere.
		Role    string        `json:"role,omitempty"`
		Closure *GroupClosure `json:"closure,omitempty"`
		// DeletionConfirmedAt is internal: a set value closes every path and
		// means the collection is waiting for its final cleanup.
		DeletionConfirmedAt *time.Time `json:"-"`
		// Preparation identity is internal and never serialized to a client.
		ProvisioningIssuer  string `json:"-"`
		ProvisioningSubject string `json:"-"`
	}

	LabelSettings struct {
		ShowDescription bool `json:"showDescription"`
		ShowTags        bool `json:"showTags"`
		ShowLocation    bool `json:"showLocation"`
	}

	LabelSettingsUpdate struct {
		ShowDescription *bool `json:"showDescription,omitempty" extensions:"x-nullable,x-omitempty"`
		ShowTags        *bool `json:"showTags,omitempty"        extensions:"x-nullable,x-omitempty"`
		ShowLocation    *bool `json:"showLocation,omitempty"    extensions:"x-nullable,x-omitempty"`
	}

	GroupUpdate struct {
		Name               string               `json:"name"`
		Currency           string               `json:"currency"`
		LegacyLabelOrigins []string             `json:"legacyLabelOrigins,omitempty"`
		LabelSettings      *LabelSettingsUpdate `json:"labelSettings,omitempty"      extensions:"x-nullable,x-omitempty"`
	}

	GroupInvitationCreate struct {
		Token            []byte    `json:"-"`
		ExpiresAt        time.Time `json:"expiresAt"`
		Uses             int       `json:"uses"`
		RecipientIssuer  string    `json:"recipientIssuer,omitempty"`
		RecipientSubject string    `json:"recipientSubject,omitempty"`
		RecipientEmail   string    `json:"recipientEmail,omitempty"`
		Role             string    `json:"role,omitempty"`
		Purpose          string    `json:"purpose,omitempty"`
	}

	GroupInvitation struct {
		ID               uuid.UUID  `json:"id"`
		ExpiresAt        time.Time  `json:"expiresAt"`
		Uses             int        `json:"uses"`
		RecipientIssuer  string     `json:"recipientIssuer,omitempty"`
		RecipientSubject string     `json:"recipientSubject,omitempty"`
		RecipientEmail   string     `json:"recipientEmail,omitempty"`
		Role             string     `json:"role"`
		Purpose          string     `json:"purpose,omitempty"`
		RevokedAt        *time.Time `json:"revokedAt,omitempty"`
		Group            Group      `json:"group"`
	}

	GroupStatistics struct {
		TotalUsers        int     `json:"totalUsers"`
		TotalItems        int     `json:"totalItems"`
		TotalLocations    int     `json:"totalLocations"`
		TotalTags         int     `json:"totalTags"`
		TotalItemPrice    float64 `json:"totalItemPrice"`
		TotalWithWarranty int     `json:"totalWithWarranty"`
	}

	ValueOverTimeEntry struct {
		Date  time.Time `json:"date"`
		Value float64   `json:"value"`
		Name  string    `json:"name"`
	}

	ValueOverTime struct {
		PriceAtStart float64              `json:"valueAtStart"`
		PriceAtEnd   float64              `json:"valueAtEnd"`
		Start        time.Time            `json:"start"`
		End          time.Time            `json:"end"`
		Entries      []ValueOverTimeEntry `json:"entries"`
	}

	TotalsByOrganizer struct {
		ID    uuid.UUID `json:"id"`
		Name  string    `json:"name"`
		Total float64   `json:"total"`
	}
)

func (r *GroupRepository) GetAllGroups(ctx context.Context, userID uuid.UUID) ([]Group, error) {
	q := r.db.Group.Query()
	if userID != uuid.Nil {
		q.Where(group.HasUsersWith(user.ID(userID)))
		q.WithUserGroups(func(q *ent.UserGroupQuery) {
			q.Where(usergroup.UserID(userID))
		})
	}
	entGroups, err := q.All(ctx)
	if err != nil {
		return nil, err
	}
	groups := make([]Group, 0, len(entGroups))
	for _, entGroup := range entGroups {
		mapped := r.groupMapper.Map(entGroup)
		if userID != uuid.Nil && len(entGroup.Edges.UserGroups) > 0 {
			mapped.Role = entGroup.Edges.UserGroups[0].Role.String()
		}
		if entGroup.Hosted {
			mapped.CommercialStatus, err = r.commercialStatusForGroup(ctx, entGroup)
			if err != nil {
				return nil, err
			}
		}
		groups = append(groups, mapped)
	}
	return groups, nil
}

func (r *GroupRepository) StatsLocationsByPurchasePrice(ctx context.Context, gid uuid.UUID) ([]TotalsByOrganizer, error) {
	var v []TotalsByOrganizer

	// Query entities that are containers (is_location=true) and sum purchase prices of their children
	q := `
		SELECT parent.id, parent.name,
			COALESCE(SUM(child.purchase_price), 0) AS total
		FROM entities parent
		JOIN entity_types et ON et.id = parent.entity_type_entities
		LEFT JOIN entities child ON child.entity_children = parent.id
			AND child.entity_type_entities IN (SELECT id FROM entity_types WHERE is_location = false)
		WHERE parent.group_entities = $1 AND et.is_location = true
		GROUP BY parent.id, parent.name
		HAVING COALESCE(SUM(child.purchase_price), 0) > 0
	`

	rows, err := r.db.Sql().QueryContext(ctx, q, gid)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var item TotalsByOrganizer
		if err := rows.Scan(&item.ID, &item.Name, &item.Total); err != nil {
			return nil, err
		}
		v = append(v, item)
	}

	return v, rows.Err()
}

func (r *GroupRepository) StatsTagsByPurchasePrice(ctx context.Context, gid uuid.UUID) ([]TotalsByOrganizer, error) {
	var v []TotalsByOrganizer

	err := r.db.Tag.Query().
		Where(
			tag.HasGroupWith(group.ID(gid)),
		).
		GroupBy(tag.FieldID, tag.FieldName).
		Aggregate(func(sq *sql.Selector) string {
			entityTable := sql.Table(entity.Table)

			jt := sql.Table(tag.EntitiesTable)

			sq.Join(jt).On(sq.C(tag.FieldID), jt.C(tag.EntitiesPrimaryKey[0]))
			sq.Join(entityTable).On(jt.C(tag.EntitiesPrimaryKey[1]), entityTable.C(entity.FieldID))
			// The tag is group-scoped, but a legacy or crafted link must not
			// let another collection's prices reach this collection's facet.
			sq.Where(sql.EQ(entityTable.C(entity.GroupColumn), gid))

			return sql.As(sql.Sum(entityTable.C(entity.FieldPurchasePrice)), "total")
		}).
		Scan(ctx, &v)
	if err != nil {
		return nil, err
	}

	return v, err
}

func (r *GroupRepository) StatsPurchasePrice(ctx context.Context, gid uuid.UUID, start, end time.Time) (*ValueOverTime, error) {
	// Get the Totals for the Start and End of the Given Time Period
	q := `
	SELECT
		SUM(CASE WHEN e.created_at < $1 THEN e.purchase_price ELSE 0 END) AS price_at_start,
		SUM(CASE WHEN e.created_at < $2 THEN e.purchase_price ELSE 0 END) AS price_at_end
	FROM entities e
	JOIN entity_types et ON et.id = e.entity_type_entities
	WHERE e.group_entities = $3 AND e.archived = false AND et.is_location = false
`
	stats := ValueOverTime{
		Start: start,
		End:   end,
	}

	var maybeStart *float64
	var maybeEnd *float64

	row := r.db.Sql().QueryRowContext(ctx, q, sqliteDateFormat(start), sqliteDateFormat(end), gid)
	err := row.Scan(&maybeStart, &maybeEnd)
	if err != nil {
		return nil, err
	}

	stats.PriceAtStart = orDefault(maybeStart, 0)
	stats.PriceAtEnd = orDefault(maybeEnd, 0)

	type itemPriceEntry struct {
		Name          string    `json:"name"`
		CreatedAt     time.Time `json:"created_at"`
		PurchasePrice float64   `json:"purchase_price"`
	}

	var v []itemPriceEntry

	// Get Created Date and Price of all entities between start and end
	err = r.db.Entity.Query().
		Where(
			entity.HasGroupWith(group.ID(gid)),
			entity.CreatedAtGTE(start),
			entity.CreatedAtLTE(end),
			entity.Archived(false),
			entity.HasEntityTypeWith(entitytype.IsLocation(false)),
		).
		Select(
			entity.FieldName,
			entity.FieldCreatedAt,
			entity.FieldPurchasePrice,
		).
		Scan(ctx, &v)

	if err != nil {
		return nil, err
	}

	stats.Entries = lo.Map(v, func(vv itemPriceEntry, _ int) ValueOverTimeEntry {
		return ValueOverTimeEntry{
			Date:  vv.CreatedAt,
			Value: vv.PurchasePrice,
		}
	})

	return &stats, nil
}

func (r *GroupRepository) StatsGroup(ctx context.Context, gid uuid.UUID) (GroupStatistics, error) {
	q := `
		SELECT
            (SELECT COUNT(*) FROM user_groups WHERE group_id = $2) AS total_users,
            (SELECT COUNT(*) FROM entities e JOIN entity_types et ON et.id = e.entity_type_entities WHERE e.group_entities = $2 AND e.archived = false AND et.is_location = false) AS total_items,
            (SELECT COUNT(*) FROM entities e JOIN entity_types et ON et.id = e.entity_type_entities WHERE e.group_entities = $2 AND et.is_location = true) AS total_locations,
            (SELECT COUNT(*) FROM tags WHERE group_tags = $2) AS total_tags,
            (SELECT SUM(e.purchase_price*e.quantity) FROM entities e JOIN entity_types et ON et.id = e.entity_type_entities WHERE e.group_entities = $2 AND e.archived = false AND et.is_location = false) AS total_item_price,
            (SELECT COUNT(*)
                FROM entities e
                JOIN entity_types et ON et.id = e.entity_type_entities
                    WHERE e.group_entities = $2
                    AND e.archived = false
                    AND et.is_location = false
                    AND (e.lifetime_warranty = true OR e.warranty_expires > $1)
                ) AS total_with_warranty;
`
	var stats GroupStatistics
	row := r.db.Sql().QueryRowContext(ctx, q, sqliteDateFormat(time.Now()), gid)

	var maybeTotalItemPrice *float64
	var maybeTotalWithWarranty *int

	err := row.Scan(&stats.TotalUsers, &stats.TotalItems, &stats.TotalLocations, &stats.TotalTags, &maybeTotalItemPrice, &maybeTotalWithWarranty)
	if err != nil {
		return GroupStatistics{}, err
	}

	stats.TotalItemPrice = orDefault(maybeTotalItemPrice, 0)
	stats.TotalWithWarranty = orDefault(maybeTotalWithWarranty, 0)

	return stats, nil
}

func (r *GroupRepository) GroupCreate(ctx context.Context, name string, userID uuid.UUID) (Group, error) {
	if userID == uuid.Nil {
		return r.groupMapper.MapErr(r.db.Group.Create().SetName(name).Save(ctx))
	}

	tx, err := r.db.Tx(ctx)
	if err != nil {
		return Group{}, err
	}

	g, err := tx.Group.Create().SetName(name).Save(ctx)
	if err != nil {
		_ = tx.Rollback()
		return Group{}, err
	}

	// The user creating a group is its owner. This is the only place a fresh
	// owner membership comes from outside registration.
	if _, err := tx.UserGroup.Create().
		SetUserID(userID).
		SetGroupID(g.ID).
		SetRole(usergroup.RoleOwner).
		Save(ctx); err != nil {
		_ = tx.Rollback()
		return Group{}, err
	}

	if err := tx.Commit(); err != nil {
		return Group{}, err
	}
	return r.groupMapper.Map(g), nil
}

func (r *GroupRepository) GroupUpdate(ctx context.Context, id uuid.UUID, data GroupUpdate) (Group, error) {
	// The repository stores the value it receives; service callers resolve
	// omitted request fields before reaching this method. A nil slice becomes
	// an empty list so the column never stores JSON null.
	legacyLabelOrigins := data.LegacyLabelOrigins
	if legacyLabelOrigins == nil {
		legacyLabelOrigins = []string{}
	}
	update := r.db.Group.UpdateOneID(id).
		SetName(data.Name).
		SetCurrency(strings.ToLower(data.Currency)).
		SetLegacyLabelOrigins(legacyLabelOrigins)
	if data.LabelSettings != nil {
		if data.LabelSettings.ShowDescription != nil {
			update.SetLabelShowDescription(*data.LabelSettings.ShowDescription)
		}
		if data.LabelSettings.ShowTags != nil {
			update.SetLabelShowTags(*data.LabelSettings.ShowTags)
		}
		if data.LabelSettings.ShowLocation != nil {
			update.SetLabelShowLocation(*data.LabelSettings.ShowLocation)
		}
	}
	entity, err := update.Save(ctx)

	return r.groupMapper.MapErr(entity, err)
}

func (r *GroupRepository) GroupByID(ctx context.Context, id uuid.UUID) (Group, error) {
	entGroup, err := r.db.Group.Get(ctx, id)
	if err != nil {
		return Group{}, err
	}
	group := r.groupMapper.Map(entGroup)
	if entGroup.Hosted {
		group.CommercialStatus, err = r.commercialStatusForGroup(ctx, entGroup)
		if err != nil {
			return Group{}, err
		}
	}
	return group, nil
}

func (r *GroupRepository) GroupDelete(ctx context.Context, id uuid.UUID) error {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}

	itm, err := tx.Entity.Query().
		Where(entity.HasGroupWith(group.ID(id))).
		WithAttachments().
		All(ctx)
	if err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			log.Error().Str("event", oplog.EventRepo).Str("error_type", oplog.ErrorType(rerr)).Msg("failed to rollback transaction")
		}
		return err
	}

	// Keep attachment row operations on the same transaction.
	attachments := *r.attachments
	attachments.db = tx.Client()
	attachments.inTx = true

	// Delete all attachments (and their files) before deleting the entities.
	for _, it := range itm {
		for _, att := range it.Edges.Attachments {
			if err := attachments.Delete(ctx, id, att.ID); err != nil {
				log.Error().Str("event", oplog.EventRepo).Str("error_type", oplog.ErrorType(err)).Str("attachment_id", att.ID.String()).Msg("failed to delete attachment during group deletion")
				// Continue with other attachments even if one fails.
			}
		}
	}

	// Delete all entities from the database
	if _, err := tx.Entity.Delete().
		Where(entity.HasGroupWith(group.ID(id))).
		Exec(ctx); err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			log.Error().Str("event", oplog.EventRepo).Str("error_type", oplog.ErrorType(rerr)).Msg("failed to rollback transaction")
		}
		return err
	}

	// Delete any associated notifiers
	if _, err := tx.Notifier.Delete().
		Where(notifier.HasGroupWith(group.ID(id))).
		Exec(ctx); err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			log.Error().Str("event", oplog.EventRepo).Str("error_type", oplog.ErrorType(rerr)).Msg("failed to rollback transaction")
		}
		return err
	}

	// Delete the group
	if err := tx.Group.DeleteOneID(id).Exec(ctx); err != nil {
		if rerr := tx.Rollback(); rerr != nil {
			log.Error().Str("event", oplog.EventRepo).Str("error_type", oplog.ErrorType(rerr)).Msg("failed to rollback transaction")
		}
		return err
	}

	return tx.Commit()
}

func (r *GroupRepository) InvitationGet(ctx context.Context, token []byte) (GroupInvitation, error) {
	return r.invitationMapper.MapErr(r.db.GroupInvitationToken.Query().
		Where(groupinvitationtoken.Token(token)).
		WithGroup().
		Only(ctx))
}

func (r *GroupRepository) InvitationGetAll(ctx context.Context, groupID uuid.UUID) ([]GroupInvitation, error) {
	invitations, err := r.db.GroupInvitationToken.Query().
		Where(
			groupinvitationtoken.HasGroupWith(group.ID(groupID)),
			groupinvitationtoken.RevokedAtIsNil(),
		).
		WithGroup().
		All(ctx)
	if err != nil {
		return nil, err
	}

	return r.invitationMapper.MapEach(invitations), nil
}

func (r *GroupRepository) InvitationCreate(ctx context.Context, groupID uuid.UUID, invite GroupInvitationCreate) (GroupInvitation, error) {
	role := invite.Role
	if role == "" {
		role = string(usergroup.RoleUser)
	}
	entity, err := r.db.GroupInvitationToken.Create().
		SetGroupID(groupID).
		SetToken(invite.Token).
		SetExpiresAt(invite.ExpiresAt).
		SetUses(invite.Uses).
		SetRecipientIssuer(invite.RecipientIssuer).
		SetRecipientSubject(invite.RecipientSubject).
		SetRecipientEmail(invite.RecipientEmail).
		SetRole(role).
		Save(ctx)
	if err != nil {
		return GroupInvitation{}, err
	}

	return r.InvitationGet(ctx, entity.Token)
}

func (r *GroupRepository) InvitationUpdate(ctx context.Context, id uuid.UUID, uses int) error {
	_, err := r.db.GroupInvitationToken.UpdateOneID(id).SetUses(uses).Save(ctx)
	return err
}

func (r *GroupRepository) InvitationDelete(ctx context.Context, groupID uuid.UUID, id uuid.UUID) error {
	hosted, err := r.db.Group.Query().Where(group.ID(groupID), group.HostedEQ(true)).Exist(ctx)
	if err != nil {
		return err
	}
	if hosted {
		return r.InvitationRevoke(ctx, groupID, id)
	}

	n, err := r.db.GroupInvitationToken.Delete().
		Where(
			groupinvitationtoken.ID(id),
			groupinvitationtoken.HasGroupWith(group.ID(groupID)),
		).
		Exec(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return &ent.NotFoundError{}
	}
	return nil
}

// InvitationRevoke marks an unused invitation as revoked without deleting its
// membership history. A later reissue can replace it atomically.
func (r *GroupRepository) InvitationRevoke(ctx context.Context, groupID uuid.UUID, id uuid.UUID) error {
	n, err := r.db.GroupInvitationToken.Update().
		Where(
			groupinvitationtoken.ID(id),
			groupinvitationtoken.HasGroupWith(group.ID(groupID)),
			groupinvitationtoken.RevokedAtIsNil(),
		).
		SetRevokedAt(time.Now()).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return &ent.NotFoundError{}
	}
	return nil
}

// InvitationPurge removes all expired invitations or those that have been used up.
// It returns the number of deleted invitations.
func (r *GroupRepository) InvitationPurge(ctx context.Context) (amount int, err error) {
	q := r.db.GroupInvitationToken.Delete()
	q.Where(groupinvitationtoken.Or(
		groupinvitationtoken.ExpiresAtLT(time.Now()),
		groupinvitationtoken.UsesLTE(0),
		groupinvitationtoken.RevokedAtNotNil(),
	))

	return q.Exec(ctx)
}

func (r *GroupRepository) IsMember(ctx context.Context, groupID, userID uuid.UUID) (bool, error) {
	return r.db.Group.Query().
		Where(group.ID(groupID), group.HasUsersWith(user.ID(userID))).
		Exist(ctx)
}

// OfflineCollectionAccessibleMember reports whether userID is a member of a
// collection that has not confirmed final deletion. Hosted ordinary-access
// checks are applied separately by the offline route.
func (r *GroupRepository) OfflineCollectionAccessibleMember(ctx context.Context, groupID, userID uuid.UUID) (bool, error) {
	return r.db.Group.Query().
		Where(
			group.ID(groupID),
			group.DeletionConfirmedAtIsNil(),
			group.HasUsersWith(user.ID(userID)),
		).
		Exist(ctx)
}

// OfflineMembershipIncarnation returns the non-empty opaque membership
// incarnation of one active member. Legacy rows with a NULL or nil stored
// incarnation map to the stable OfflineLegacyMembershipID token.
func (r *GroupRepository) OfflineMembershipIncarnation(ctx context.Context, groupID, userID uuid.UUID) (string, bool, error) {
	row, err := r.db.UserGroup.Query().
		Where(usergroup.GroupID(groupID), usergroup.UserID(userID)).
		Only(ctx)
	if ent.IsNotFound(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if row.MembershipID == nil || *row.MembershipID == uuid.Nil {
		return OfflineLegacyMembershipID, true, nil
	}
	return row.MembershipID.String(), true, nil
}

// IsOwnerOf reports whether userID has role=owner on groupID. This is the
// authoritative per-group ownership check and the only one authorization
// code should consult — there is intentionally no global owner flag.
func (r *GroupRepository) IsOwnerOf(ctx context.Context, userID, groupID uuid.UUID) (bool, error) {
	return r.db.UserGroup.Query().
		Where(
			usergroup.UserID(userID),
			usergroup.GroupID(groupID),
			usergroup.RoleEQ(usergroup.RoleOwner),
		).
		Exist(ctx)
}

func (r *GroupRepository) RemoveMember(ctx context.Context, groupID, userID uuid.UUID) error {
	return r.db.Group.UpdateOneID(groupID).RemoveUserIDs(userID).Exec(ctx)
}

func (r *GroupRepository) InvitationDecrement(ctx context.Context, id uuid.UUID) error {
	n, err := r.db.GroupInvitationToken.Update().
		Where(
			groupinvitationtoken.ID(id),
			groupinvitationtoken.UsesGT(0),
		).
		AddUses(-1).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrInvitationUsedUp
	}
	return nil
}

// InvitationRefund returns a use claimed with InvitationDecrement, for when the
// registration it was reserved for fails afterwards.
func (r *GroupRepository) InvitationRefund(ctx context.Context, id uuid.UUID) error {
	return r.db.GroupInvitationToken.UpdateOneID(id).AddUses(1).Exec(ctx)
}

func consumeMemberInvitation(ctx context.Context, tx *ent.Tx, id uuid.UUID) error {
	n, err := tx.GroupInvitationToken.Update().
		Where(
			groupinvitationtoken.ID(id),
			groupinvitationtoken.UsesGT(0),
			groupinvitationtoken.RevokedAtIsNil(),
		).
		AddUses(-1).
		Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrInvitationUsedUp
	}
	return nil
}
