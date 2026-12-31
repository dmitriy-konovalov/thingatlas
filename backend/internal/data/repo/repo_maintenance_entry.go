package repo

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/maintenanceentry"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

// MaintenanceEntryRepository is a repository for maintenance entries that are
// associated with an item in the database. An entry represents a maintenance event
// that has been performed on an item.
type MaintenanceEntryRepository struct {
	db *ent.Client
}

type MaintenanceEntryCreate struct {
	CompletedDate types.Date `json:"completedDate"`
	ScheduledDate types.Date `json:"scheduledDate"`
	Name          string     `json:"name"          validate:"required"`
	Description   string     `json:"description"`
	Cost          float64    `json:"cost,string"`
}

func (mc MaintenanceEntryCreate) Validate() error {
	return validateMaintenanceDates(mc.CompletedDate, mc.ScheduledDate)
}

type MaintenanceEntryUpdate struct {
	CompletedDate types.Date `json:"completedDate"`
	ScheduledDate types.Date `json:"scheduledDate"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Cost          float64    `json:"cost,string"`
}

func (mu MaintenanceEntryUpdate) Validate() error {
	return validateMaintenanceDates(mu.CompletedDate, mu.ScheduledDate)
}

func validateMaintenanceDates(completedDate, scheduledDate types.Date) error {
	if !completedDate.Time().IsZero() || !scheduledDate.Time().IsZero() {
		return nil
	}

	const message = "either completedDate or scheduledDate must be set"
	return validate.NewFieldErrors(
		validate.NewFieldError("completedDate", message),
		validate.NewFieldError("scheduledDate", message),
	)
}

type (
	MaintenanceEntry struct {
		ID            uuid.UUID  `json:"id"`
		CompletedDate types.Date `json:"completedDate"`
		ScheduledDate types.Date `json:"scheduledDate"`
		Name          string     `json:"name"`
		Description   string     `json:"description"`
		Cost          float64    `json:"cost,string"`
	}
)

var mapEachMaintenanceEntry = mapTEachFunc(mapMaintenanceEntry)

func mapMaintenanceEntry(entry *ent.MaintenanceEntry) MaintenanceEntry {
	return MaintenanceEntry{
		ID:            entry.ID,
		CompletedDate: types.DateFromDBTime(entry.Date),
		ScheduledDate: types.DateFromDBTime(entry.ScheduledDate),
		Name:          entry.Name,
		Description:   entry.Description,
		Cost:          entry.Cost,
	}
}

func (r *MaintenanceEntryRepository) GetScheduled(ctx context.Context, gid uuid.UUID, dt types.Date) ([]MaintenanceEntry, error) {
	entries, err := r.db.MaintenanceEntry.Query().
		Where(
			maintenanceentry.HasEntityWith(
				entity.HasGroupWith(group.ID(gid)),
			),
			maintenanceentry.ScheduledDate(dt.Time()),
			maintenanceentry.Or(
				maintenanceentry.DateIsNil(),
				maintenanceentry.DateEQ(time.Time{}),
			),
		).
		All(ctx)

	if err != nil {
		return nil, err
	}

	return mapEachMaintenanceEntry(entries), nil
}

// CountScheduled counts scheduled maintenance entries for one collection and
// calendar day. It uses the same predicate as GetScheduled so a summary can
// count without loading entry names.
func (r *MaintenanceEntryRepository) CountScheduled(ctx context.Context, gid uuid.UUID, dt types.Date) (int, error) {
	return r.db.MaintenanceEntry.Query().
		Where(
			maintenanceentry.HasEntityWith(
				entity.HasGroupWith(group.ID(gid)),
			),
			maintenanceentry.ScheduledDate(dt.Time()),
			maintenanceentry.Or(
				maintenanceentry.DateIsNil(),
				maintenanceentry.DateEQ(time.Time{}),
			),
		).
		Count(ctx)
}

func (r *MaintenanceEntryRepository) Create(ctx context.Context, gid, itemID uuid.UUID, input MaintenanceEntryCreate) (MaintenanceEntry, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return MaintenanceEntry{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Verify the target item belongs to the caller's group before creating an
	// entry against it. Without this check, a caller in group A could POST a
	// maintenance entry to any item UUID guessed in group B; the entry would
	// then surface in B's maintenance log with no audit trail.
	owned, err := tx.Entity.Query().
		Where(entity.ID(itemID), entity.HasGroupWith(group.ID(gid))).
		Exist(ctx)
	if err != nil {
		return MaintenanceEntry{}, err
	}
	if !owned {
		return MaintenanceEntry{}, &ent.NotFoundError{}
	}

	item, err := tx.MaintenanceEntry.Create().
		SetEntityID(itemID).
		SetDate(input.CompletedDate.Time()).
		SetScheduledDate(input.ScheduledDate.Time()).
		SetName(input.Name).
		SetDescription(input.Description).
		SetCost(input.Cost).
		Save(ctx)
	if err != nil {
		return MaintenanceEntry{}, err
	}

	newSnapshot := maintenanceHistorySnapshotFromRow(item)
	changes := appendMaintenanceHistoryChange(nil, nil, &newSnapshot)
	if err := recordRelatedEntityHistory(ctx, tx, gid, itemID, nil, changes); err != nil {
		return MaintenanceEntry{}, err
	}

	if err := tx.Commit(); err != nil {
		return MaintenanceEntry{}, err
	}
	return mapMaintenanceEntry(item), nil
}

func (r *MaintenanceEntryRepository) Update(ctx context.Context, gid uuid.UUID, id uuid.UUID, input MaintenanceEntryUpdate) (MaintenanceEntry, error) {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return MaintenanceEntry{}, err
	}
	defer func() { _ = tx.Rollback() }()

	current, err := tx.MaintenanceEntry.Query().Where(
		maintenanceentry.ID(id),
		maintenanceentry.HasEntityWith(entity.HasGroupWith(group.ID(gid))),
	).Only(ctx)
	if err != nil {
		return MaintenanceEntry{}, err
	}

	item, err := tx.MaintenanceEntry.UpdateOneID(id).
		SetDate(input.CompletedDate.Time()).
		SetScheduledDate(input.ScheduledDate.Time()).
		SetName(input.Name).
		SetDescription(input.Description).
		SetCost(input.Cost).
		Save(ctx)
	if err != nil {
		return MaintenanceEntry{}, err
	}

	before := maintenanceHistorySnapshotFromRow(current)
	after := maintenanceHistorySnapshotFromRow(item)
	changes := appendMaintenanceHistoryChange(nil, &before, &after)
	if err := recordRelatedEntityHistory(ctx, tx, gid, current.EntityID, nil, changes); err != nil {
		return MaintenanceEntry{}, err
	}

	if err := tx.Commit(); err != nil {
		return MaintenanceEntry{}, err
	}
	return mapMaintenanceEntry(item), nil
}

func (r *MaintenanceEntryRepository) GetMaintenanceByItemID(ctx context.Context, groupID, itemID uuid.UUID, filters MaintenanceFilters) ([]MaintenanceEntryWithDetails, error) {
	query := r.db.MaintenanceEntry.Query().Where(
		maintenanceentry.EntityID(itemID),
		maintenanceentry.HasEntityWith(
			entity.HasGroupWith(group.IDEQ(groupID)),
		),
	)
	switch filters.Status {
	case MaintenanceFilterStatusScheduled:
		query = query.Where(maintenanceentry.Or(
			maintenanceentry.DateIsNil(),
			maintenanceentry.DateEQ(time.Time{}),
			maintenanceentry.DateGT(time.Now()),
		))
		// Sort scheduled entries by ascending scheduled date
		query = query.Order(
			maintenanceentry.ByScheduledDate(sql.OrderAsc()),
		)
	case MaintenanceFilterStatusCompleted:
		query = query.Where(
			maintenanceentry.Not(maintenanceentry.Or(
				maintenanceentry.DateIsNil(),
				maintenanceentry.DateEQ(time.Time{}),
				maintenanceentry.DateGT(time.Now()),
			)))
		// Sort completed entries by descending completion date
		query = query.Order(
			maintenanceentry.ByDate(sql.OrderDesc()),
		)
	default:
		// Sort entries by default by scheduled and maintenance date in descending order
		query = query.Order(
			maintenanceentry.ByScheduledDate(sql.OrderDesc()),
			maintenanceentry.ByDate(sql.OrderDesc()),
		)
	}
	entries, err := query.WithEntity().All(ctx)

	if err != nil {
		return []MaintenanceEntryWithDetails{}, err
	}

	return mapEachMaintenanceEntryWithDetails(entries), nil
}

func (r *MaintenanceEntryRepository) Delete(ctx context.Context, gid uuid.UUID, id uuid.UUID) error {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	current, err := tx.MaintenanceEntry.Query().Where(
		maintenanceentry.ID(id),
		maintenanceentry.HasEntityWith(entity.HasGroupWith(group.ID(gid))),
	).Only(ctx)
	if err != nil {
		return err
	}

	deleted, err := tx.MaintenanceEntry.Delete().Where(
		maintenanceentry.ID(id),
		maintenanceentry.HasEntityWith(entity.HasGroupWith(group.ID(gid))),
	).Exec(ctx)
	if err != nil {
		return err
	}
	if deleted == 0 {
		return &ent.NotFoundError{}
	}

	before := maintenanceHistorySnapshotFromRow(current)
	changes := appendMaintenanceHistoryChange(nil, &before, nil)
	if err := recordRelatedEntityHistory(ctx, tx, gid, current.EntityID, nil, changes); err != nil {
		return err
	}
	return tx.Commit()
}
