package repo

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/samber/lo"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
)

type EntityTypeRepository struct {
	db  *ent.Client
	bus *eventbus.EventBus
}

type (
	EntityTypeCreate struct {
		Name              string     `json:"name"`
		IsLocation        bool       `json:"isLocation"`
		Icon              string     `json:"icon"`
		DefaultTemplateID *uuid.UUID `json:"defaultTemplateId,omitempty"`
	}

	EntityTypeUpdate struct {
		ID                uuid.UUID  `json:"id"`
		Name              string     `json:"name"`
		IsLocation        bool       `json:"isLocation"`
		Icon              string     `json:"icon"`
		DefaultTemplateID *uuid.UUID `json:"defaultTemplateId,omitempty"`
	}

	EntityTypeSummary struct {
		ID                uuid.UUID              `json:"id"`
		Name              string                 `json:"name"`
		Description       string                 `json:"description"`
		IsLocation        bool                   `json:"isLocation"`
		Icon              string                 `json:"icon"`
		DefaultTemplateID *uuid.UUID             `json:"defaultTemplateId,omitempty"`
		DefaultTemplate   *EntityTemplateSummary `json:"defaultTemplate,omitempty"`
		CreatedAt         time.Time              `json:"createdAt"`
		UpdatedAt         time.Time              `json:"updatedAt"`
	}
)

func mapEntityTypeSummary(et *ent.EntityType) EntityTypeSummary {
	s := EntityTypeSummary{
		ID:          et.ID,
		Name:        et.Name,
		Description: et.Description,
		IsLocation:  et.IsLocation,
		Icon:        et.Icon,
		CreatedAt:   et.CreatedAt,
		UpdatedAt:   et.UpdatedAt,
	}

	if et.Edges.DefaultTemplate != nil {
		tmpl := et.Edges.DefaultTemplate
		id := tmpl.ID
		s.DefaultTemplateID = &id
		summary := EntityTemplateSummary{
			ID:          tmpl.ID,
			Name:        tmpl.Name,
			Description: tmpl.Description,
			CreatedAt:   tmpl.CreatedAt,
			UpdatedAt:   tmpl.UpdatedAt,
		}
		s.DefaultTemplate = &summary
	}

	return s
}

func (r *EntityTypeRepository) publishMutationEvent(gid uuid.UUID) {
	if r.bus != nil {
		r.bus.Publish(eventbus.EventEntityMutation, eventbus.GroupMutationEvent{GID: gid})
	}
}

// GetAll returns all entity types for a group.
func (r *EntityTypeRepository) GetAll(ctx context.Context, gid uuid.UUID) ([]EntityTypeSummary, error) {
	types, err := r.db.EntityType.Query().
		Where(entitytype.HasGroupWith(group.ID(gid))).
		WithDefaultTemplate(func(q *ent.EntityTemplateQuery) {
			q.Where(entitytemplate.HasGroupWith(group.ID(gid)))
		}).
		Order(entitytype.ByName()).
		All(ctx)
	if err != nil {
		return nil, err
	}

	return lo.Map(types, func(et *ent.EntityType, _ int) EntityTypeSummary {
		return mapEntityTypeSummary(et)
	}), nil
}

// createWithID creates a type with a caller-supplied ID inside the
// repository's current database or transaction client without publishing an
// event, so offline commands can publish after commit.
func (r *EntityTypeRepository) createWithID(ctx context.Context, gid, id uuid.UUID, data EntityTypeCreate) (EntityTypeSummary, error) {
	if data.DefaultTemplateID != nil {
		if err := assertEntityTemplateInGroup(ctx, r.db.EntityTemplate, gid, *data.DefaultTemplateID); err != nil {
			return EntityTypeSummary{}, err
		}
	}

	q := r.db.EntityType.Create().
		SetName(data.Name).
		SetIsLocation(data.IsLocation).
		SetIcon(data.Icon).
		SetGroupID(gid)
	if id != uuid.Nil {
		q.SetID(id)
	}

	if data.DefaultTemplateID != nil && *data.DefaultTemplateID != uuid.Nil {
		q.SetDefaultTemplateID(*data.DefaultTemplateID)
	}

	et, err := q.Save(ctx)
	if err != nil {
		return EntityTypeSummary{}, err
	}
	return mapEntityTypeSummary(et), nil
}

// Create creates a new entity type for a group.
func (r *EntityTypeRepository) Create(ctx context.Context, gid uuid.UUID, data EntityTypeCreate) (EntityTypeSummary, error) {
	summary, err := r.createWithID(ctx, gid, uuid.Nil, data)
	if err != nil {
		return EntityTypeSummary{}, err
	}

	r.publishMutationEvent(gid)
	return summary, nil
}

// Update updates an existing entity type.
func (r *EntityTypeRepository) Update(ctx context.Context, gid uuid.UUID, data EntityTypeUpdate) (EntityTypeSummary, error) {
	// The update below is group-scoped and becomes a silent no-op for a
	// foreign id. Fail closed before any write so a foreign id is
	// indistinguishable from a missing one and never falls through to an
	// unscoped read of the other group's row.
	if err := assertEntityTypeInGroup(ctx, r.db.EntityType, gid, data.ID); err != nil {
		return EntityTypeSummary{}, err
	}

	if data.DefaultTemplateID != nil {
		if err := assertEntityTemplateInGroup(ctx, r.db.EntityTemplate, gid, *data.DefaultTemplateID); err != nil {
			return EntityTypeSummary{}, err
		}
	}

	q := r.db.EntityType.Update().
		Where(
			entitytype.ID(data.ID),
			entitytype.HasGroupWith(group.ID(gid)),
		).
		SetName(data.Name).
		SetIsLocation(data.IsLocation).
		SetIcon(data.Icon)

	if data.DefaultTemplateID != nil && *data.DefaultTemplateID != uuid.Nil {
		q.SetDefaultTemplateID(*data.DefaultTemplateID)
	} else {
		q.ClearDefaultTemplate()
	}

	_, err := q.Save(ctx)
	if err != nil {
		return EntityTypeSummary{}, err
	}

	et, err := r.db.EntityType.Query().
		Where(
			entitytype.ID(data.ID),
			entitytype.HasGroupWith(group.ID(gid)),
		).
		WithDefaultTemplate(func(q *ent.EntityTemplateQuery) {
			q.Where(entitytemplate.HasGroupWith(group.ID(gid)))
		}).
		Only(ctx)
	if err != nil {
		return EntityTypeSummary{}, err
	}

	r.publishMutationEvent(gid)
	return mapEntityTypeSummary(et), nil
}

type entityTypeFieldPatch struct {
	Name       *string
	IsLocation *bool
	Icon       *string
	// DefaultTemplateSet distinguishes an omitted field from clearing it.
	DefaultTemplateSet bool
	DefaultTemplateID  *uuid.UUID
}

// updateFields applies an addressed partial update to an entity type inside the
// repository's current database or transaction client without publishing an
// event.
func (r *EntityTypeRepository) updateFields(ctx context.Context, gid, id uuid.UUID, patch entityTypeFieldPatch) (bool, error) {
	if patch.DefaultTemplateSet && patch.DefaultTemplateID != nil {
		if err := assertEntityTemplateInGroup(ctx, r.db.EntityTemplate, gid, *patch.DefaultTemplateID); err != nil {
			return false, err
		}
	}
	q := r.db.EntityType.Update().Where(
		entitytype.ID(id),
		entitytype.HasGroupWith(group.ID(gid)),
	)
	if patch.Name != nil {
		q.SetName(*patch.Name)
	}
	if patch.IsLocation != nil {
		q.SetIsLocation(*patch.IsLocation)
	}
	if patch.Icon != nil {
		q.SetIcon(*patch.Icon)
	}
	if patch.DefaultTemplateSet {
		if patch.DefaultTemplateID == nil || *patch.DefaultTemplateID == uuid.Nil {
			q.ClearDefaultTemplate()
		} else {
			q.SetDefaultTemplateID(*patch.DefaultTemplateID)
		}
	}
	affected, err := q.Save(ctx)
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// Delete deletes an entity type by ID, verified to belong to the specified group.
func (r *EntityTypeRepository) Delete(ctx context.Context, gid uuid.UUID, id uuid.UUID) error {
	_, err := r.db.EntityType.Delete().
		Where(
			entitytype.ID(id),
			entitytype.HasGroupWith(group.ID(gid)),
		).Exec(ctx)
	if err != nil {
		return err
	}

	r.publishMutationEvent(gid)
	return nil
}

// GetDefault returns the first entity type matching the isLocation flag for the group.
// If none exists, it creates a default one.
func (r *EntityTypeRepository) GetDefault(ctx context.Context, gid uuid.UUID, isLocation bool) (EntityTypeSummary, error) {
	et, err := r.db.EntityType.Query().
		Where(
			entitytype.HasGroupWith(group.ID(gid)),
			entitytype.IsLocation(isLocation),
		).
		WithDefaultTemplate(func(q *ent.EntityTemplateQuery) {
			q.Where(entitytemplate.HasGroupWith(group.ID(gid)))
		}).
		Order(entitytype.ByCreatedAt()).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			// Create a default entity type
			name := "Item"
			if isLocation {
				name = "Location"
			}
			return r.Create(ctx, gid, EntityTypeCreate{
				Name:       name,
				IsLocation: isLocation,
			})
		}
		return EntityTypeSummary{}, err
	}

	return mapEntityTypeSummary(et), nil
}
