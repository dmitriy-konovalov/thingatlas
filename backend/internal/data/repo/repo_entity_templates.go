package repo

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/samber/lo"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/templatefield"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

type EntityTemplatesRepository struct {
	db  *ent.Client
	bus *eventbus.EventBus
}

type (
	TemplateField struct {
		ID           *uuid.UUID `json:"id,omitempty"`
		Type         string     `json:"type"`
		Name         string     `json:"name"`
		TextValue    string     `json:"textValue"`
		NumberValue  int        `json:"numberValue"`
		BooleanValue bool       `json:"booleanValue"`
		TimeValue    time.Time  `json:"timeValue"`
	}

	TemplateTagSummary struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	}

	TemplateLocationSummary struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	}

	EntityTemplateCreate struct {
		// Default values for entities
		DefaultQuantity        *float64     `json:"defaultQuantity,omitempty"        extensions:"x-nullable"`
		DefaultName            *string      `json:"defaultName,omitempty"            validate:"omitempty,max=255"      extensions:"x-nullable"`
		DefaultDescription     *string      `json:"defaultDescription,omitempty"     validate:"omitempty,max=1000"     extensions:"x-nullable"`
		DefaultManufacturer    *string      `json:"defaultManufacturer,omitempty"    validate:"omitempty,max=255"      extensions:"x-nullable"`
		DefaultModelNumber     *string      `json:"defaultModelNumber,omitempty"     validate:"omitempty,max=255"      extensions:"x-nullable"`
		DefaultWarrantyDetails *string      `json:"defaultWarrantyDetails,omitempty" validate:"omitempty,max=1000"     extensions:"x-nullable"`
		DefaultTagIDs          *[]uuid.UUID `json:"defaultTagIds,omitempty"          extensions:"x-nullable"`
		Name                   string       `json:"name"                             validate:"required,min=1,max=255"`
		Description            string       `json:"description"                      validate:"max=1000"`
		Notes                  string       `json:"notes"                            validate:"max=1000"`
		// Custom fields
		Fields []TemplateField `json:"fields"`
		// Default location and tags
		DefaultLocationID       uuid.UUID `json:"defaultLocationId,omitempty" extensions:"x-nullable"`
		DefaultInsured          bool      `json:"defaultInsured"`
		DefaultLifetimeWarranty bool      `json:"defaultLifetimeWarranty"`
		// Metadata flags
		IncludeWarrantyFields bool `json:"includeWarrantyFields"`
		IncludePurchaseFields bool `json:"includePurchaseFields"`
		IncludeSoldFields     bool `json:"includeSoldFields"`
	}

	EntityTemplateUpdate struct {
		// Default values for entities
		DefaultQuantity        *float64     `json:"defaultQuantity,omitempty"        extensions:"x-nullable"`
		DefaultName            *string      `json:"defaultName,omitempty"            validate:"omitempty,max=255"      extensions:"x-nullable"`
		DefaultDescription     *string      `json:"defaultDescription,omitempty"     validate:"omitempty,max=1000"     extensions:"x-nullable"`
		DefaultManufacturer    *string      `json:"defaultManufacturer,omitempty"    validate:"omitempty,max=255"      extensions:"x-nullable"`
		DefaultModelNumber     *string      `json:"defaultModelNumber,omitempty"     validate:"omitempty,max=255"      extensions:"x-nullable"`
		DefaultWarrantyDetails *string      `json:"defaultWarrantyDetails,omitempty" validate:"omitempty,max=1000"     extensions:"x-nullable"`
		DefaultTagIDs          *[]uuid.UUID `json:"defaultTagIds,omitempty"          extensions:"x-nullable"`
		Name                   string       `json:"name"                             validate:"required,min=1,max=255"`
		Description            string       `json:"description"                      validate:"max=1000"`
		Notes                  string       `json:"notes"                            validate:"max=1000"`
		// Custom fields
		Fields []TemplateField `json:"fields"`
		ID     uuid.UUID       `json:"id"`
		// Default location and tags
		DefaultLocationID       uuid.UUID `json:"defaultLocationId,omitempty" extensions:"x-nullable"`
		DefaultInsured          bool      `json:"defaultInsured"`
		DefaultLifetimeWarranty bool      `json:"defaultLifetimeWarranty"`
		// Metadata flags
		IncludeWarrantyFields bool `json:"includeWarrantyFields"`
		IncludePurchaseFields bool `json:"includePurchaseFields"`
		IncludeSoldFields     bool `json:"includeSoldFields"`
	}

	EntityTemplateSummary struct {
		ID          uuid.UUID `json:"id"`
		Name        string    `json:"name"`
		Description string    `json:"description"`
		CreatedAt   time.Time `json:"createdAt"`
		UpdatedAt   time.Time `json:"updatedAt"`
	}

	EntityTemplateOut struct {
		CreatedAt time.Time `json:"createdAt"`
		UpdatedAt time.Time `json:"updatedAt"`
		// Default location and tags
		DefaultLocation        *TemplateLocationSummary `json:"defaultLocation"`
		Name                   string                   `json:"name"`
		Description            string                   `json:"description"`
		Notes                  string                   `json:"notes"`
		DefaultName            string                   `json:"defaultName"`
		DefaultDescription     string                   `json:"defaultDescription"`
		DefaultManufacturer    string                   `json:"defaultManufacturer"`
		DefaultModelNumber     string                   `json:"defaultModelNumber"`
		DefaultWarrantyDetails string                   `json:"defaultWarrantyDetails"`
		DefaultTags            []TemplateTagSummary     `json:"defaultTags"`
		// Custom fields
		Fields []TemplateField `json:"fields"`
		// Default values for entities
		DefaultQuantity         float64   `json:"defaultQuantity"`
		ID                      uuid.UUID `json:"id"`
		DefaultInsured          bool      `json:"defaultInsured"`
		DefaultLifetimeWarranty bool      `json:"defaultLifetimeWarranty"`
		// Metadata flags
		IncludeWarrantyFields bool `json:"includeWarrantyFields"`
		IncludePurchaseFields bool `json:"includePurchaseFields"`
		IncludeSoldFields     bool `json:"includeSoldFields"`
	}
)

func mapTemplateField(field *ent.TemplateField) TemplateField {
	return TemplateField{
		ID:           lo.ToPtr(field.ID),
		Type:         string(field.Type),
		Name:         field.Name,
		TextValue:    field.TextValue,
		NumberValue:  field.NumberValue,
		BooleanValue: field.BooleanValue,
		TimeValue:    field.TimeValue,
	}
}

func mapTemplateFieldSlice(fields []*ent.TemplateField) []TemplateField {
	return lo.Map(fields, func(field *ent.TemplateField, _ int) TemplateField {
		return mapTemplateField(field)
	})
}

func mapEntityTemplateSummary(template *ent.EntityTemplate) EntityTemplateSummary {
	return EntityTemplateSummary{
		ID:          template.ID,
		Name:        template.Name,
		Description: template.Description,
		CreatedAt:   template.CreatedAt,
		UpdatedAt:   template.UpdatedAt,
	}
}

func (r *EntityTemplatesRepository) mapTemplateOut(ctx context.Context, gid uuid.UUID, template *ent.EntityTemplate) EntityTemplateOut {
	fields := make([]TemplateField, 0)
	if template.Edges.Fields != nil {
		fields = mapTemplateFieldSlice(template.Edges.Fields)
	}

	// Map location if present
	var location *TemplateLocationSummary
	if template.Edges.Location != nil {
		location = &TemplateLocationSummary{
			ID:   template.Edges.Location.ID,
			Name: template.Edges.Location.Name,
		}
	}

	// Fetch tags from database using stored IDs, scoped to the template's
	// group. Existing rows may still carry ids written before the write-time
	// guard existed; they must not leak another group's tag names.
	tags := make([]TemplateTagSummary, 0)
	if len(template.DefaultTagIds) > 0 {
		tagEntities, err := r.db.Tag.Query().
			Where(
				tag.IDIn(template.DefaultTagIds...),
				tag.HasGroupWith(group.ID(gid)),
			).
			All(ctx)
		if err == nil {
			tags = lo.Map(tagEntities, func(l *ent.Tag, _ int) TemplateTagSummary {
				return TemplateTagSummary{
					ID:   l.ID,
					Name: l.Name,
				}
			})
		}
	}

	return EntityTemplateOut{
		ID:                      template.ID,
		Name:                    template.Name,
		Description:             template.Description,
		Notes:                   template.Notes,
		CreatedAt:               template.CreatedAt,
		UpdatedAt:               template.UpdatedAt,
		DefaultQuantity:         template.DefaultQuantity,
		DefaultInsured:          template.DefaultInsured,
		DefaultName:             template.DefaultName,
		DefaultDescription:      template.DefaultDescription,
		DefaultManufacturer:     template.DefaultManufacturer,
		DefaultModelNumber:      template.DefaultModelNumber,
		DefaultLifetimeWarranty: template.DefaultLifetimeWarranty,
		DefaultWarrantyDetails:  template.DefaultWarrantyDetails,
		DefaultLocation:         location,
		DefaultTags:             tags,
		IncludeWarrantyFields:   template.IncludeWarrantyFields,
		IncludePurchaseFields:   template.IncludePurchaseFields,
		IncludeSoldFields:       template.IncludeSoldFields,
		Fields:                  fields,
	}
}

func (r *EntityTemplatesRepository) publishMutationEvent(gid uuid.UUID) {
	if r.bus != nil {
		r.bus.Publish(eventbus.EventEntityMutation, eventbus.GroupMutationEvent{GID: gid})
	}
}

// GetAll returns all templates for a group
func (r *EntityTemplatesRepository) GetAll(ctx context.Context, gid uuid.UUID) ([]EntityTemplateSummary, error) {
	templates, err := r.db.EntityTemplate.Query().
		Where(entitytemplate.HasGroupWith(group.ID(gid))).
		Order(ent.Asc(entitytemplate.FieldName)).
		All(ctx)

	if err != nil {
		return nil, err
	}

	result := lo.Map(templates, func(template *ent.EntityTemplate, _ int) EntityTemplateSummary {
		return mapEntityTemplateSummary(template)
	})

	return result, nil
}

// GetOne returns a single template by ID, verified to belong to the specified group
func (r *EntityTemplatesRepository) GetOne(ctx context.Context, gid uuid.UUID, id uuid.UUID) (EntityTemplateOut, error) {
	template, err := r.db.EntityTemplate.Query().
		Where(
			entitytemplate.ID(id),
			entitytemplate.HasGroupWith(group.ID(gid)),
		).
		WithFields().
		WithLocation(func(q *ent.EntityQuery) {
			q.Where(entity.HasGroupWith(group.ID(gid)))
		}).
		Only(ctx)

	if err != nil {
		return EntityTemplateOut{}, err
	}

	return r.mapTemplateOut(ctx, gid, template), nil
}

// Create creates a new template
func (r *EntityTemplatesRepository) Create(ctx context.Context, gid uuid.UUID, data EntityTemplateCreate) (EntityTemplateOut, error) {
	if err := assertEntityInGroup(ctx, r.db.Entity, gid, data.DefaultLocationID); err != nil {
		return EntityTemplateOut{}, err
	}
	if data.DefaultTagIDs != nil {
		if err := assertTagsInGroup(ctx, r.db.Tag, gid, *data.DefaultTagIDs); err != nil {
			return EntityTemplateOut{}, err
		}
	}

	q := r.db.EntityTemplate.Create().
		SetName(data.Name).
		SetDescription(data.Description).
		SetNotes(data.Notes).
		SetNillableDefaultQuantity(data.DefaultQuantity).
		SetDefaultInsured(data.DefaultInsured).
		SetNillableDefaultName(data.DefaultName).
		SetNillableDefaultDescription(data.DefaultDescription).
		SetNillableDefaultManufacturer(data.DefaultManufacturer).
		SetNillableDefaultModelNumber(data.DefaultModelNumber).
		SetDefaultLifetimeWarranty(data.DefaultLifetimeWarranty).
		SetNillableDefaultWarrantyDetails(data.DefaultWarrantyDetails).
		SetIncludeWarrantyFields(data.IncludeWarrantyFields).
		SetIncludePurchaseFields(data.IncludePurchaseFields).
		SetIncludeSoldFields(data.IncludeSoldFields).
		SetGroupID(gid)

	if data.DefaultLocationID != uuid.Nil {
		q.SetLocationID(data.DefaultLocationID)
	}
	if data.DefaultTagIDs != nil && len(*data.DefaultTagIDs) > 0 {
		q.SetDefaultTagIds(*data.DefaultTagIDs)
	}

	template, err := q.Save(ctx)
	if err != nil {
		return EntityTemplateOut{}, err
	}

	// Create template fields
	for _, field := range data.Fields {
		_, err = r.db.TemplateField.Create().
			SetEntityTemplateID(template.ID).
			SetType(templatefield.Type(field.Type)).
			SetName(field.Name).
			SetTextValue(field.TextValue).
			SetNumberValue(field.NumberValue).
			SetBooleanValue(field.BooleanValue).
			SetTimeValue(field.TimeValue).
			Save(ctx)

		if err != nil {
			log.Error().Str("event", oplog.EventRepo).Str("error_type", oplog.ErrorType(err)).Msg("failed to create template field")
			return EntityTemplateOut{}, err
		}
	}

	r.publishMutationEvent(gid)
	return r.GetOne(ctx, gid, template.ID)
}

// Update updates an existing template
func (r *EntityTemplatesRepository) Update(ctx context.Context, gid uuid.UUID, data EntityTemplateUpdate) (EntityTemplateOut, error) {
	if err := assertEntityInGroup(ctx, r.db.Entity, gid, data.DefaultLocationID); err != nil {
		return EntityTemplateOut{}, err
	}
	if data.DefaultTagIDs != nil {
		if err := assertTagsInGroup(ctx, r.db.Tag, gid, *data.DefaultTagIDs); err != nil {
			return EntityTemplateOut{}, err
		}
	}

	// Verify template belongs to group
	template, err := r.db.EntityTemplate.Query().
		Where(
			entitytemplate.ID(data.ID),
			entitytemplate.HasGroupWith(group.ID(gid)),
		).
		Only(ctx)

	if err != nil {
		return EntityTemplateOut{}, err
	}

	// Update template
	updateQ := template.Update().
		SetName(data.Name).
		SetDescription(data.Description).
		SetNotes(data.Notes).
		SetNillableDefaultQuantity(data.DefaultQuantity).
		SetDefaultInsured(data.DefaultInsured).
		SetNillableDefaultName(data.DefaultName).
		SetNillableDefaultDescription(data.DefaultDescription).
		SetNillableDefaultManufacturer(data.DefaultManufacturer).
		SetNillableDefaultModelNumber(data.DefaultModelNumber).
		SetDefaultLifetimeWarranty(data.DefaultLifetimeWarranty).
		SetNillableDefaultWarrantyDetails(data.DefaultWarrantyDetails).
		SetIncludeWarrantyFields(data.IncludeWarrantyFields).
		SetIncludePurchaseFields(data.IncludePurchaseFields).
		SetIncludeSoldFields(data.IncludeSoldFields)

	// Update location: set when provided (not uuid.Nil), otherwise clear
	if data.DefaultLocationID != uuid.Nil {
		updateQ.SetLocationID(data.DefaultLocationID)
	} else {
		updateQ.ClearLocation()
	}

	// Update default tag IDs (stored as JSON)
	if data.DefaultTagIDs != nil && len(*data.DefaultTagIDs) > 0 {
		updateQ.SetDefaultTagIds(*data.DefaultTagIDs)
	} else {
		updateQ.ClearDefaultTagIds()
	}

	_, err = updateQ.Save(ctx)
	if err != nil {
		return EntityTemplateOut{}, err
	}

	// Get existing fields
	existingFields, err := r.db.TemplateField.Query().
		Where(templatefield.HasEntityTemplateWith(entitytemplate.ID(data.ID))).
		All(ctx)

	if err != nil {
		return EntityTemplateOut{}, err
	}

	// Track which fields are being updated
	updatedFieldIDs := make(map[uuid.UUID]bool)

	// Create or update fields
	for _, field := range data.Fields {
		if field.ID == nil || *field.ID == uuid.Nil {
			// Create new field
			_, err = r.db.TemplateField.Create().
				SetEntityTemplateID(data.ID).
				SetType(templatefield.Type(field.Type)).
				SetName(field.Name).
				SetTextValue(field.TextValue).
				SetNumberValue(field.NumberValue).
				SetBooleanValue(field.BooleanValue).
				SetTimeValue(field.TimeValue).
				Save(ctx)

			if err != nil {
				log.Error().Str("event", oplog.EventRepo).Str("error_type", oplog.ErrorType(err)).Msg("failed to create template field")
				return EntityTemplateOut{}, err
			}
		} else {
			// Update existing field
			updatedFieldIDs[*field.ID] = true
			_, err = r.db.TemplateField.Update().
				Where(
					templatefield.ID(*field.ID),
					templatefield.HasEntityTemplateWith(entitytemplate.ID(data.ID)),
				).
				SetType(templatefield.Type(field.Type)).
				SetName(field.Name).
				SetTextValue(field.TextValue).
				SetNumberValue(field.NumberValue).
				SetBooleanValue(field.BooleanValue).
				SetTimeValue(field.TimeValue).
				Save(ctx)

			if err != nil {
				log.Error().Str("event", oplog.EventRepo).Str("error_type", oplog.ErrorType(err)).Msg("failed to update template field")
				return EntityTemplateOut{}, err
			}
		}
	}

	// Delete fields that are no longer present
	for _, field := range existingFields {
		if !updatedFieldIDs[field.ID] {
			err = r.db.TemplateField.DeleteOne(field).Exec(ctx)
			if err != nil {
				log.Error().Str("event", oplog.EventRepo).Str("error_type", oplog.ErrorType(err)).Msg("failed to delete template field")
			}
		}
	}

	r.publishMutationEvent(gid)
	return r.GetOne(ctx, gid, template.ID)
}

// Delete deletes a template
func (r *EntityTemplatesRepository) Delete(ctx context.Context, gid uuid.UUID, id uuid.UUID) error {
	// Verify template belongs to group
	_, err := r.db.EntityTemplate.Query().
		Where(
			entitytemplate.ID(id),
			entitytemplate.HasGroupWith(group.ID(gid)),
		).
		Only(ctx)

	if err != nil {
		return err
	}

	// Clear default-template references and delete template fields before the
	// template row so schemas without ON DELETE SET NULL/CASCADE behave the same.
	_, err = r.db.EntityType.Update().
		Where(
			entitytype.HasGroupWith(group.ID(gid)),
			entitytype.HasDefaultTemplateWith(entitytemplate.ID(id)),
		).
		ClearDefaultTemplate().
		Save(ctx)
	if err != nil {
		return err
	}
	_, err = r.db.TemplateField.Delete().
		Where(templatefield.HasEntityTemplateWith(entitytemplate.ID(id))).
		Exec(ctx)
	if err != nil {
		return err
	}
	err = r.db.EntityTemplate.DeleteOneID(id).Exec(ctx)
	if err != nil {
		return err
	}

	r.publishMutationEvent(gid)
	return nil
}
