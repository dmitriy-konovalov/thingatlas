package repo

import (
	"context"
	stdsql "database/sql"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityfield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/maintenanceentry"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/templatefield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

// OfflineLegacyMembershipID is the stable non-empty token used for active
// memberships created before membership_id existed (NULL or nil-UUID rows).
const OfflineLegacyMembershipID = "legacy"

// OfflineCollectionSnapshot is the complete metadata snapshot of one
// collection at a single database read point. It carries no attachment bytes
// and no server-side storage paths.
type OfflineCollectionSnapshot struct {
	ContractVersion    int                               `json:"contractVersion"`
	SnapshotVersion    string                            `json:"snapshotVersion"`
	CollectionID       uuid.UUID                         `json:"collectionId"`
	CapturedAt         string                            `json:"capturedAt"`
	Write              *OfflineSnapshotWrite             `json:"write,omitempty"`
	Collection         OfflineSnapshotCollection         `json:"collection"`
	Tags               []OfflineSnapshotTag              `json:"tags"`
	EntityTypes        []OfflineSnapshotEntityType       `json:"entityTypes"`
	Entities           []OfflineSnapshotEntity           `json:"entities"`
	Templates          []OfflineSnapshotTemplate         `json:"templates"`
	MaintenanceEntries []OfflineSnapshotMaintenanceEntry `json:"maintenanceEntries"`
	History            []OfflineHistoryEvent             `json:"history"`
	HistoryWindow      OfflineHistoryWindow              `json:"historyWindow"`
}

// OfflineSnapshotWrite is the write basis attached only when this actor,
// collection, restore state and replay epoch currently permit offline writes.
type OfflineSnapshotWrite struct {
	ContractVersion int    `json:"contractVersion"`
	StateRevision   int64  `json:"stateRevision"`
	InstanceEpoch   string `json:"instanceEpoch"`
	MembershipID    string `json:"membershipId"`
}

type OfflineSnapshotCollection struct {
	ID                 uuid.UUID     `json:"id"`
	Name               string        `json:"name"`
	Currency           string        `json:"currency"`
	LegacyLabelOrigins []string      `json:"legacyLabelOrigins"`
	LabelSettings      LabelSettings `json:"labelSettings"`
}

type OfflineSnapshotTag struct {
	ID          uuid.UUID `json:"id"`
	Version     string    `json:"version"`
	ParentID    uuid.UUID `json:"parentId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Color       string    `json:"color"`
	Icon        string    `json:"icon"`
}

type OfflineSnapshotEntityType struct {
	ID                uuid.UUID  `json:"id"`
	Version           string     `json:"version"`
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	IsLocation        bool       `json:"isLocation"`
	Icon              string     `json:"icon"`
	DefaultTemplateID *uuid.UUID `json:"defaultTemplateId" extensions:"x-nullable"`
}

type OfflineSnapshotEntity struct {
	ID                       uuid.UUID                   `json:"id"`
	Version                  string                      `json:"version"`
	AssetID                  string                      `json:"assetId"`
	Name                     string                      `json:"name"`
	Description              string                      `json:"description"`
	Notes                    string                      `json:"notes"`
	Quantity                 float64                     `json:"quantity"`
	Insured                  bool                        `json:"insured"`
	Archived                 bool                        `json:"archived"`
	CreatedAt                string                      `json:"createdAt"`
	UpdatedAt                string                      `json:"updatedAt"`
	SyncChildEntityLocations bool                        `json:"syncChildEntityLocations"`
	ParentID                 *uuid.UUID                  `json:"parentId"                 extensions:"x-nullable"`
	LocationID               *uuid.UUID                  `json:"locationId"               extensions:"x-nullable"`
	EntityTypeID             *uuid.UUID                  `json:"entityTypeId"             extensions:"x-nullable"`
	TagIDs                   []uuid.UUID                 `json:"tagIds"`
	SerialNumber             string                      `json:"serialNumber"`
	ModelNumber              string                      `json:"modelNumber"`
	Manufacturer             string                      `json:"manufacturer"`
	PurchaseDate             *string                     `json:"purchaseDate"             extensions:"x-nullable"`
	PurchaseFrom             string                      `json:"purchaseFrom"`
	PurchasePrice            float64                     `json:"purchasePrice"`
	SoldDate                 *string                     `json:"soldDate"                 extensions:"x-nullable"`
	SoldTo                   string                      `json:"soldTo"`
	SoldPrice                float64                     `json:"soldPrice"`
	SoldNotes                string                      `json:"soldNotes"`
	LifetimeWarranty         bool                        `json:"lifetimeWarranty"`
	WarrantyExpires          *string                     `json:"warrantyExpires"          extensions:"x-nullable"`
	WarrantyDetails          string                      `json:"warrantyDetails"`
	Fields                   []OfflineSnapshotField      `json:"fields"`
	Attachments              []OfflineSnapshotAttachment `json:"attachments"`
}

type OfflineSnapshotField struct {
	ID           uuid.UUID `json:"id"`
	Type         string    `json:"type"`
	Name         string    `json:"name"`
	TextValue    string    `json:"textValue"`
	NumberValue  int       `json:"numberValue"`
	BooleanValue bool      `json:"booleanValue"`
	TimeValue    *string   `json:"timeValue"    extensions:"x-nullable"`
}

type OfflineSnapshotAttachment struct {
	ID                 uuid.UUID  `json:"id"`
	Version            string     `json:"version"`
	Kind               string     `json:"kind"`
	ParentAttachmentID *uuid.UUID `json:"parentAttachmentId,omitempty" extensions:"x-nullable"`
	Type               string     `json:"type"`
	Primary            bool       `json:"primary"`
	Title              string     `json:"title"`
	MimeType           string     `json:"mimeType"`
	SizeBytes          int64      `json:"sizeBytes"`
	ExternalLink       bool       `json:"externalLink"`
	URL                *string    `json:"url"                          extensions:"x-nullable"`
	ThumbnailID        *uuid.UUID `json:"thumbnailId,omitempty"        extensions:"x-nullable"`
}

type OfflineSnapshotTemplate struct {
	ID                      uuid.UUID              `json:"id"`
	Version                 string                 `json:"version"`
	Name                    string                 `json:"name"`
	Description             string                 `json:"description"`
	Notes                   string                 `json:"notes"`
	DefaultQuantity         float64                `json:"defaultQuantity"`
	DefaultInsured          bool                   `json:"defaultInsured"`
	DefaultName             string                 `json:"defaultName"`
	DefaultDescription      string                 `json:"defaultDescription"`
	DefaultManufacturer     string                 `json:"defaultManufacturer"`
	DefaultModelNumber      string                 `json:"defaultModelNumber"`
	DefaultLifetimeWarranty bool                   `json:"defaultLifetimeWarranty"`
	DefaultWarrantyDetails  string                 `json:"defaultWarrantyDetails"`
	DefaultLocationID       *uuid.UUID             `json:"defaultLocationId"       extensions:"x-nullable"`
	DefaultTagIDs           []uuid.UUID            `json:"defaultTagIds"`
	IncludeWarrantyFields   bool                   `json:"includeWarrantyFields"`
	IncludePurchaseFields   bool                   `json:"includePurchaseFields"`
	IncludeSoldFields       bool                   `json:"includeSoldFields"`
	Fields                  []OfflineSnapshotField `json:"fields"`
}

type OfflineSnapshotMaintenanceEntry struct {
	ID            uuid.UUID `json:"id"`
	Version       string    `json:"version"`
	EntityID      uuid.UUID `json:"entityId"`
	CompletedDate *string   `json:"completedDate" extensions:"x-nullable"`
	ScheduledDate *string   `json:"scheduledDate" extensions:"x-nullable"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Cost          string    `json:"cost"`
}

// offlineSnapshotHookKey is an unexported test seam used to pause between
// batch reads inside the snapshot transaction.
type offlineSnapshotHookKey struct{}

// OfflineSnapshot reads every collection-owned table in one read transaction
// and returns a read-only snapshot (no write basis). SQLite starts one deferred
// transaction (one snapshot) and PostgreSQL uses REPEATABLE READ, so
// concurrently committed writes are either fully visible or fully absent.
func (r *EntityRepository) OfflineSnapshot(ctx context.Context, gid uuid.UUID) (OfflineCollectionSnapshot, error) {
	return r.offlineSnapshot(ctx, gid, uuid.Nil, "", false)
}

// OfflineSnapshotWithWrite reads the same snapshot plus the write basis for one
// actor when the caller has already established that offline writes are open.
// Membership incarnation is read in the snapshot transaction; if it cannot be
// proven, the snapshot is returned without a write object.
func (r *EntityRepository) OfflineSnapshotWithWrite(
	ctx context.Context,
	gid, actorID uuid.UUID,
	instanceEpoch string,
) (OfflineCollectionSnapshot, error) {
	return r.offlineSnapshot(ctx, gid, actorID, instanceEpoch, true)
}

func (r *EntityRepository) offlineSnapshot(
	ctx context.Context,
	gid, actorID uuid.UUID,
	instanceEpoch string,
	writeRequested bool,
) (OfflineCollectionSnapshot, error) {
	tx, err := r.db.BeginTx(ctx, &stdsql.TxOptions{
		Isolation: stdsql.LevelRepeatableRead,
		ReadOnly:  true,
	})
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("begin offline snapshot read: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	snapshot, err := offlineSnapshotWithClient(ctx, tx.Client(), gid, actorID, instanceEpoch, writeRequested)
	if err != nil {
		return OfflineCollectionSnapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("commit offline snapshot read: %w", err)
	}
	return snapshot, nil
}

// OfflineSnapshotTx reads the same authoritative records and versions inside
// a caller-owned write transaction. The offline command path uses it to check
// preconditions against the rows it is about to change, so an online REST,
// MCP or import transaction committed before the current transaction is visible
// under the same transactional path as an offline command.
func (r *EntityRepository) OfflineSnapshotTx(
	ctx context.Context,
	tx *ent.Tx,
	gid, actorID uuid.UUID,
	instanceEpoch string,
) (OfflineCollectionSnapshot, error) {
	return offlineSnapshotWithClient(ctx, tx.Client(), gid, actorID, instanceEpoch, true)
}

//nolint:gocyclo // one projection intentionally maps every contract section from one read point.
func offlineSnapshotWithClient(
	ctx context.Context,
	client *ent.Client,
	gid, actorID uuid.UUID,
	instanceEpoch string,
	writeRequested bool,
) (OfflineCollectionSnapshot, error) {
	capturedAt := time.Now().UTC().Truncate(time.Second)

	groupRow, err := client.Group.Query().Where(group.ID(gid)).Only(ctx)
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("read collection: %w", err)
	}

	tagRows, err := client.Tag.Query().
		Where(tag.HasGroupWith(group.ID(gid))).
		WithParent().
		Order(ent.Asc(tag.FieldName), ent.Asc(tag.FieldID)).
		All(ctx)
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("read tags: %w", err)
	}

	entityTypeRows, err := client.EntityType.Query().
		Where(entitytype.HasGroupWith(group.ID(gid))).
		WithDefaultTemplate(func(q *ent.EntityTemplateQuery) {
			q.Where(entitytemplate.HasGroupWith(group.ID(gid)))
		}).
		Order(ent.Asc(entitytype.FieldName), ent.Asc(entitytype.FieldID)).
		All(ctx)
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("read entity types: %w", err)
	}

	if hook, _ := ctx.Value(offlineSnapshotHookKey{}).(func(context.Context)); hook != nil {
		hook(ctx)
	}

	templateRows, err := client.EntityTemplate.Query().
		Where(entitytemplate.HasGroupWith(group.ID(gid))).
		WithFields(func(q *ent.TemplateFieldQuery) {
			q.Order(ent.Asc(templatefield.FieldName), ent.Asc(templatefield.FieldID))
		}).
		WithLocation(func(q *ent.EntityQuery) {
			q.Where(entity.HasGroupWith(group.ID(gid)))
		}).
		Order(ent.Asc(entitytemplate.FieldName), ent.Asc(entitytemplate.FieldID)).
		All(ctx)
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("read templates: %w", err)
	}

	entityRows, err := client.Entity.Query().
		Where(entity.HasGroupWith(group.ID(gid))).
		WithTag().
		WithParent().
		WithLocation().
		WithEntityType().
		WithFields(func(q *ent.EntityFieldQuery) {
			q.Order(ent.Asc(entityfield.FieldName), ent.Asc(entityfield.FieldID))
		}).
		WithAttachments(func(q *ent.AttachmentQuery) {
			q.Order(ent.Asc(attachment.FieldCreatedAt), ent.Asc(attachment.FieldID)).
				WithThumbnail()
		}).
		Order(ent.Asc(entity.FieldName), ent.Asc(entity.FieldCreatedAt), ent.Asc(entity.FieldID)).
		All(ctx)
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("read entities: %w", err)
	}

	maintenanceRows, err := client.MaintenanceEntry.Query().
		Where(maintenanceentry.HasEntityWith(entity.HasGroupWith(group.ID(gid)))).
		Order(
			ent.Asc(maintenanceentry.FieldEntityID),
			ent.Asc(maintenanceentry.FieldName),
			ent.Asc(maintenanceentry.FieldID),
		).
		All(ctx)
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("read maintenance entries: %w", err)
	}

	history, historyWindow, err := readOfflineSnapshotHistory(ctx, client, gid, capturedAt)
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("read entity history: %w", err)
	}

	membershipID := ""
	writeEligible := writeRequested && actorID != uuid.Nil && strings.TrimSpace(instanceEpoch) != ""
	if writeEligible {
		membership, err := client.UserGroup.Query().
			Where(usergroup.UserID(actorID), usergroup.GroupID(gid)).
			Only(ctx)
		switch {
		case err == nil:
			if membership.MembershipID == nil || *membership.MembershipID == uuid.Nil {
				membershipID = OfflineLegacyMembershipID
			} else {
				membershipID = membership.MembershipID.String()
			}
		case ent.IsNotFound(err):
			writeEligible = false
		default:
			return OfflineCollectionSnapshot{}, fmt.Errorf("read membership incarnation: %w", err)
		}
	}

	tags := make([]OfflineSnapshotTag, 0, len(tagRows))
	groupTagIDs := make(map[uuid.UUID]struct{}, len(tagRows))
	tagChildren := make(map[uuid.UUID][]uuid.UUID, len(tagRows))
	for _, row := range tagRows {
		groupTagIDs[row.ID] = struct{}{}
	}
	for _, row := range tagRows {
		if row.Edges.Parent != nil {
			if _, ok := groupTagIDs[row.Edges.Parent.ID]; ok {
				tagChildren[row.Edges.Parent.ID] = append(tagChildren[row.Edges.Parent.ID], row.ID)
			}
		}
	}
	for _, row := range tagRows {
		parentID := uuid.Nil
		if row.Edges.Parent != nil {
			if _, ok := groupTagIDs[row.Edges.Parent.ID]; ok {
				parentID = row.Edges.Parent.ID
			}
		}
		item := OfflineSnapshotTag{
			ID:          row.ID,
			ParentID:    parentID,
			Name:        row.Name,
			Description: row.Description,
			Color:       row.Color,
			Icon:        row.Icon,
		}
		item.Version = offlineTagVersion(item, tagChildren[row.ID])
		tags = append(tags, item)
	}

	templateIDs := make(map[uuid.UUID]struct{}, len(templateRows))
	for _, row := range templateRows {
		templateIDs[row.ID] = struct{}{}
	}

	templates := make([]OfflineSnapshotTemplate, 0, len(templateRows))
	for _, row := range templateRows {
		var defaultLocationID *uuid.UUID
		if row.Edges.Location != nil {
			id := row.Edges.Location.ID
			defaultLocationID = &id
		}
		defaultTagIDs := make([]uuid.UUID, 0, len(row.DefaultTagIds))
		for _, tagID := range row.DefaultTagIds {
			if _, ok := groupTagIDs[tagID]; ok {
				defaultTagIDs = append(defaultTagIDs, tagID)
			}
		}
		fields := make([]OfflineSnapshotField, 0, len(row.Edges.Fields))
		for _, field := range row.Edges.Fields {
			var timeValue *string
			if field.Type == templatefield.TypeTime {
				timeValue = snapshotTime(field.TimeValue)
			}
			fields = append(fields, OfflineSnapshotField{
				ID:           field.ID,
				Type:         field.Type.String(),
				Name:         field.Name,
				TextValue:    field.TextValue,
				NumberValue:  field.NumberValue,
				BooleanValue: field.BooleanValue,
				TimeValue:    timeValue,
			})
		}
		item := OfflineSnapshotTemplate{
			ID:                      row.ID,
			Name:                    row.Name,
			Description:             row.Description,
			Notes:                   row.Notes,
			DefaultQuantity:         row.DefaultQuantity,
			DefaultInsured:          row.DefaultInsured,
			DefaultName:             row.DefaultName,
			DefaultDescription:      row.DefaultDescription,
			DefaultManufacturer:     row.DefaultManufacturer,
			DefaultModelNumber:      row.DefaultModelNumber,
			DefaultLifetimeWarranty: row.DefaultLifetimeWarranty,
			DefaultWarrantyDetails:  row.DefaultWarrantyDetails,
			DefaultLocationID:       defaultLocationID,
			DefaultTagIDs:           defaultTagIDs,
			IncludeWarrantyFields:   row.IncludeWarrantyFields,
			IncludePurchaseFields:   row.IncludePurchaseFields,
			IncludeSoldFields:       row.IncludeSoldFields,
			Fields:                  fields,
		}
		item.Version = offlineTemplateVersion(item)
		templates = append(templates, item)
	}

	entityTypes := make([]OfflineSnapshotEntityType, 0, len(entityTypeRows))
	entityTypeIDs := make(map[uuid.UUID]struct{}, len(entityTypeRows))
	for _, row := range entityTypeRows {
		entityTypeIDs[row.ID] = struct{}{}
		var defaultTemplateID *uuid.UUID
		if row.Edges.DefaultTemplate != nil {
			if _, ok := templateIDs[row.Edges.DefaultTemplate.ID]; ok {
				id := row.Edges.DefaultTemplate.ID
				defaultTemplateID = &id
			}
		}
		item := OfflineSnapshotEntityType{
			ID:                row.ID,
			Name:              row.Name,
			Description:       row.Description,
			IsLocation:        row.IsLocation,
			Icon:              row.Icon,
			DefaultTemplateID: defaultTemplateID,
		}
		item.Version = offlineEntityTypeVersion(item)
		entityTypes = append(entityTypes, item)
	}

	entityIDs := make(map[uuid.UUID]struct{}, len(entityRows))
	entityChildren := make(map[uuid.UUID][]uuid.UUID, len(entityRows))
	for _, row := range entityRows {
		entityIDs[row.ID] = struct{}{}
	}
	for _, row := range entityRows {
		if row.Edges.Parent != nil {
			if _, ok := entityIDs[row.Edges.Parent.ID]; ok {
				entityChildren[row.Edges.Parent.ID] = append(entityChildren[row.Edges.Parent.ID], row.ID)
			}
		}
	}

	maintenanceEntries := make([]OfflineSnapshotMaintenanceEntry, 0, len(maintenanceRows))
	maintenanceByEntity := make(map[uuid.UUID][]offlineMaintenanceVersion, len(entityRows))
	for _, row := range maintenanceRows {
		entry := offlineMaintenanceSnapshot(row, "")
		entry.Version = offlineMaintenanceVersionFor(entry)
		maintenanceEntries = append(maintenanceEntries, entry)
		maintenanceByEntity[row.EntityID] = append(maintenanceByEntity[row.EntityID], offlineMaintenanceVersion{
			ID:            entry.ID,
			EntityID:      entry.EntityID,
			CompletedDate: entry.CompletedDate,
			ScheduledDate: entry.ScheduledDate,
			Name:          entry.Name,
			Description:   entry.Description,
			Cost:          entry.Cost,
		})
	}

	entities := make([]OfflineSnapshotEntity, 0, len(entityRows))
	for _, row := range entityRows {
		var parentID *uuid.UUID
		if row.Edges.Parent != nil {
			if _, ok := entityIDs[row.Edges.Parent.ID]; ok {
				id := row.Edges.Parent.ID
				parentID = &id
			}
		}
		var locationID *uuid.UUID
		if row.Edges.Location != nil {
			if _, ok := entityIDs[row.Edges.Location.ID]; ok {
				id := row.Edges.Location.ID
				locationID = &id
			}
		}
		var entityTypeID *uuid.UUID
		if row.Edges.EntityType != nil {
			if _, ok := entityTypeIDs[row.Edges.EntityType.ID]; ok {
				id := row.Edges.EntityType.ID
				entityTypeID = &id
			}
		}
		entityTagIDs := make([]uuid.UUID, 0, len(row.Edges.Tag))
		for _, rowTag := range row.Edges.Tag {
			if _, ok := groupTagIDs[rowTag.ID]; ok {
				entityTagIDs = append(entityTagIDs, rowTag.ID)
			}
		}
		entityTagIDs = normalizedUUIDs(entityTagIDs)

		fields := make([]OfflineSnapshotField, 0, len(row.Edges.Fields))
		for _, field := range row.Edges.Fields {
			var timeValue *string
			if field.Type == entityfield.TypeTime {
				timeValue = snapshotTime(field.TimeValue)
			}
			fields = append(fields, OfflineSnapshotField{
				ID:           field.ID,
				Type:         field.Type.String(),
				Name:         field.Name,
				TextValue:    field.TextValue,
				NumberValue:  field.NumberValue,
				BooleanValue: field.BooleanValue,
				TimeValue:    timeValue,
			})
		}

		attachments, attachmentVersions := snapshotAttachments(gid, row.ID, row.Edges.Attachments)
		item := OfflineSnapshotEntity{
			ID:                       row.ID,
			AssetID:                  AssetID(row.AssetID).String(),
			Name:                     row.Name,
			Description:              row.Description,
			Notes:                    row.Notes,
			Quantity:                 row.Quantity,
			Insured:                  row.Insured,
			Archived:                 row.Archived,
			CreatedAt:                row.CreatedAt.UTC().Format(time.RFC3339Nano),
			UpdatedAt:                row.UpdatedAt.UTC().Format(time.RFC3339Nano),
			SyncChildEntityLocations: row.SyncChildEntityLocations,
			ParentID:                 parentID,
			LocationID:               locationID,
			EntityTypeID:             entityTypeID,
			TagIDs:                   entityTagIDs,
			SerialNumber:             row.SerialNumber,
			ModelNumber:              row.ModelNumber,
			Manufacturer:             row.Manufacturer,
			PurchaseDate:             snapshotDate(row.PurchaseDate),
			PurchaseFrom:             row.PurchaseFrom,
			PurchasePrice:            row.PurchasePrice,
			SoldDate:                 snapshotDate(row.SoldDate),
			SoldTo:                   row.SoldTo,
			SoldPrice:                row.SoldPrice,
			SoldNotes:                row.SoldNotes,
			LifetimeWarranty:         row.LifetimeWarranty,
			WarrantyExpires:          snapshotDate(row.WarrantyExpires),
			WarrantyDetails:          row.WarrantyDetails,
			Fields:                   fields,
			Attachments:              attachments,
		}
		item.Version = offlineEntityVersion(row, item, attachmentVersions, maintenanceByEntity[row.ID], entityChildren[row.ID])
		entities = append(entities, item)
	}

	legacyLabelOrigins := make([]string, len(groupRow.LegacyLabelOrigins))
	copy(legacyLabelOrigins, groupRow.LegacyLabelOrigins)

	var write *OfflineSnapshotWrite
	if writeEligible && membershipID != "" {
		write = &OfflineSnapshotWrite{
			ContractVersion: 1,
			StateRevision:   groupRow.StateRevision,
			InstanceEpoch:   instanceEpoch,
			MembershipID:    membershipID,
		}
	}

	return OfflineCollectionSnapshot{
		ContractVersion: 1,
		SnapshotVersion: newOfflineSnapshotVersion(),
		CollectionID:    gid,
		CapturedAt:      capturedAt.Format(time.RFC3339),
		Write:           write,
		Collection: OfflineSnapshotCollection{
			ID:                 groupRow.ID,
			Name:               groupRow.Name,
			Currency:           strings.ToUpper(groupRow.Currency),
			LegacyLabelOrigins: legacyLabelOrigins,
			LabelSettings: LabelSettings{
				ShowDescription: groupRow.LabelShowDescription,
				ShowTags:        groupRow.LabelShowTags,
				ShowLocation:    groupRow.LabelShowLocation,
			},
		},
		Tags:               tags,
		EntityTypes:        entityTypes,
		Entities:           entities,
		Templates:          templates,
		MaintenanceEntries: maintenanceEntries,
		History:            history,
		HistoryWindow:      historyWindow,
	}, nil
}

func snapshotTime(value time.Time) *string {
	if value.IsZero() {
		return nil
	}
	formatted := value.UTC().Format(time.RFC3339Nano)
	return &formatted
}

func snapshotDate(value time.Time) *string {
	date := types.DateFromDBTime(value)
	if date.Time().IsZero() {
		return nil
	}
	formatted := date.String()
	return &formatted
}

func snapshotAttachments(gid, entityID uuid.UUID, attachments []*ent.Attachment) ([]OfflineSnapshotAttachment, []offlineAttachmentVersion) {
	out := make([]OfflineSnapshotAttachment, 0, len(attachments))
	versions := make([]offlineAttachmentVersion, 0, len(attachments))
	appendEntry := func(entry OfflineSnapshotAttachment) {
		entry.Version = offlineAttachmentVersionID(entityID, entry)
		out = append(out, entry)
		versions = append(versions, offlineAttachmentVersionFor(entityID, entry))
	}
	for _, item := range attachments {
		if isExternalLink(item.MimeType) {
			var safeURL *string
			if parsed, ok := safeExternalAttachmentURL(item.Path); ok {
				safeURL = &parsed
			}
			kind := offlineAttachmentKindOriginal
			if item.Type == attachment.TypeThumbnail {
				kind = "thumbnail"
			}
			appendEntry(OfflineSnapshotAttachment{
				ID:           item.ID,
				Kind:         kind,
				Type:         item.Type.String(),
				Primary:      item.Primary,
				Title:        item.Title,
				MimeType:     item.MimeType,
				SizeBytes:    item.SizeBytes,
				ExternalLink: true,
				URL:          safeURL,
			})
			continue
		}

		var thumbnailID *uuid.UUID
		thumbnail := item.Edges.Thumbnail
		if thumbnail != nil && thumbnailBelongsToCollection(gid, thumbnail) {
			id := thumbnail.ID
			thumbnailID = &id
		}
		kind := offlineAttachmentKindOriginal
		if item.Type == attachment.TypeThumbnail {
			kind = "thumbnail"
		}
		appendEntry(OfflineSnapshotAttachment{
			ID:           item.ID,
			Kind:         kind,
			Type:         item.Type.String(),
			Primary:      item.Primary,
			Title:        item.Title,
			MimeType:     item.MimeType,
			SizeBytes:    item.SizeBytes,
			ExternalLink: false,
			URL:          nil,
			ThumbnailID:  thumbnailID,
		})

		if thumbnailID != nil {
			parentID := item.ID
			appendEntry(OfflineSnapshotAttachment{
				ID:                 thumbnail.ID,
				Kind:               "thumbnail",
				ParentAttachmentID: &parentID,
				Type:               thumbnail.Type.String(),
				Primary:            false,
				Title:              thumbnail.Title,
				MimeType:           thumbnail.MimeType,
				SizeBytes:          thumbnail.SizeBytes,
				ExternalLink:       false,
				URL:                nil,
			})
		}
	}
	return out, versions
}

func safeExternalAttachmentURL(raw string) (string, bool) {
	parsed, err := url.ParseRequestURI(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
		return "", false
	}
	if parsed.Host == "" || parsed.User != nil {
		return "", false
	}
	return parsed.String(), true
}

func newOfflineSnapshotVersion() string {
	return "snap_" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", ""))
}
