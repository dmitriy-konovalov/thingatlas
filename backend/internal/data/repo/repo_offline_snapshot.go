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
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

// OfflineCollectionSnapshot is the complete metadata snapshot of one
// collection at a single database read point. It carries no attachment bytes
// and no server-side storage paths.
type OfflineCollectionSnapshot struct {
	ContractVersion int                         `json:"contractVersion"`
	SnapshotVersion string                      `json:"snapshotVersion"`
	CollectionID    uuid.UUID                   `json:"collectionId"`
	CapturedAt      string                      `json:"capturedAt"`
	Collection      OfflineSnapshotCollection   `json:"collection"`
	Tags            []OfflineSnapshotTag        `json:"tags"`
	EntityTypes     []OfflineSnapshotEntityType `json:"entityTypes"`
	Entities        []OfflineSnapshotEntity     `json:"entities"`
}

type OfflineSnapshotCollection struct {
	ID                 uuid.UUID `json:"id"`
	Name               string    `json:"name"`
	Currency           string    `json:"currency"`
	LegacyLabelOrigins []string  `json:"legacyLabelOrigins"`
}

type OfflineSnapshotTag struct {
	ID          uuid.UUID `json:"id"`
	ParentID    uuid.UUID `json:"parentId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Color       string    `json:"color"`
	Icon        string    `json:"icon"`
}

type OfflineSnapshotEntityType struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	IsLocation  bool      `json:"isLocation"`
	Icon        string    `json:"icon"`
}

type OfflineSnapshotEntity struct {
	ID               uuid.UUID                   `json:"id"`
	AssetID          string                      `json:"assetId"`
	Name             string                      `json:"name"`
	Description      string                      `json:"description"`
	Notes            string                      `json:"notes"`
	Quantity         float64                     `json:"quantity"`
	Insured          bool                        `json:"insured"`
	Archived         bool                        `json:"archived"`
	CreatedAt        string                      `json:"createdAt"`
	UpdatedAt        string                      `json:"updatedAt"`
	ParentID         *uuid.UUID                  `json:"parentId"         extensions:"x-nullable"`
	LocationID       *uuid.UUID                  `json:"locationId"       extensions:"x-nullable"`
	EntityTypeID     *uuid.UUID                  `json:"entityTypeId"     extensions:"x-nullable"`
	TagIDs           []uuid.UUID                 `json:"tagIds"`
	SerialNumber     string                      `json:"serialNumber"`
	ModelNumber      string                      `json:"modelNumber"`
	Manufacturer     string                      `json:"manufacturer"`
	PurchaseDate     *string                     `json:"purchaseDate"     extensions:"x-nullable"`
	PurchaseFrom     string                      `json:"purchaseFrom"`
	PurchasePrice    float64                     `json:"purchasePrice"`
	SoldDate         *string                     `json:"soldDate"         extensions:"x-nullable"`
	SoldTo           string                      `json:"soldTo"`
	SoldPrice        float64                     `json:"soldPrice"`
	SoldNotes        string                      `json:"soldNotes"`
	LifetimeWarranty bool                        `json:"lifetimeWarranty"`
	WarrantyExpires  *string                     `json:"warrantyExpires"  extensions:"x-nullable"`
	WarrantyDetails  string                      `json:"warrantyDetails"`
	Fields           []OfflineSnapshotField      `json:"fields"`
	Attachments      []OfflineSnapshotAttachment `json:"attachments"`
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

// offlineSnapshotHookKey is an unexported test seam used to pause between
// batch reads inside the snapshot transaction.
type offlineSnapshotHookKey struct{}

// OfflineSnapshot reads every collection-owned table in one read transaction.
// SQLite starts one deferred transaction (one snapshot) and PostgreSQL uses
// REPEATABLE READ, so concurrently committed writes are either fully visible
// or fully absent from the response.
func (r *EntityRepository) OfflineSnapshot(ctx context.Context, gid uuid.UUID) (OfflineCollectionSnapshot, error) {
	capturedAt := time.Now().UTC()
	tx, err := r.db.BeginTx(ctx, &stdsql.TxOptions{
		Isolation: stdsql.LevelRepeatableRead,
		ReadOnly:  true,
	})
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("begin offline snapshot read: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	groupRow, err := tx.Group.Query().Where(group.ID(gid)).Only(ctx)
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("read collection: %w", err)
	}

	tagRows, err := tx.Tag.Query().
		Where(tag.HasGroupWith(group.ID(gid))).
		WithParent().
		Order(ent.Asc(tag.FieldName), ent.Asc(tag.FieldID)).
		All(ctx)
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("read tags: %w", err)
	}

	entityTypeRows, err := tx.EntityType.Query().
		Where(entitytype.HasGroupWith(group.ID(gid))).
		Order(ent.Asc(entitytype.FieldName), ent.Asc(entitytype.FieldID)).
		All(ctx)
	if err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("read entity types: %w", err)
	}

	if hook, _ := ctx.Value(offlineSnapshotHookKey{}).(func(context.Context)); hook != nil {
		hook(ctx)
	}

	entityRows, err := tx.Entity.Query().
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

	if err := tx.Commit(); err != nil {
		return OfflineCollectionSnapshot{}, fmt.Errorf("commit offline snapshot read: %w", err)
	}

	tags := make([]OfflineSnapshotTag, 0, len(tagRows))
	groupTagIDs := make(map[uuid.UUID]struct{}, len(tagRows))
	for _, row := range tagRows {
		groupTagIDs[row.ID] = struct{}{}
	}
	for _, row := range tagRows {
		parentID := uuid.Nil
		if row.Edges.Parent != nil {
			if _, ok := groupTagIDs[row.Edges.Parent.ID]; ok {
				parentID = row.Edges.Parent.ID
			}
		}
		tags = append(tags, OfflineSnapshotTag{
			ID:          row.ID,
			ParentID:    parentID,
			Name:        row.Name,
			Description: row.Description,
			Color:       row.Color,
			Icon:        row.Icon,
		})
	}

	entityTypes := make([]OfflineSnapshotEntityType, 0, len(entityTypeRows))
	entityTypeIDs := make(map[uuid.UUID]struct{}, len(entityTypeRows))
	for _, row := range entityTypeRows {
		entityTypeIDs[row.ID] = struct{}{}
		entityTypes = append(entityTypes, OfflineSnapshotEntityType{
			ID:          row.ID,
			Name:        row.Name,
			Description: row.Description,
			IsLocation:  row.IsLocation,
			Icon:        row.Icon,
		})
	}

	entityIDs := make(map[uuid.UUID]struct{}, len(entityRows))
	for _, row := range entityRows {
		entityIDs[row.ID] = struct{}{}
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

		fields := make([]OfflineSnapshotField, 0, len(row.Edges.Fields))
		for _, field := range row.Edges.Fields {
			var timeValue *string
			if !field.TimeValue.IsZero() {
				formatted := field.TimeValue.UTC().Format(time.RFC3339)
				timeValue = &formatted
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

		entities = append(entities, OfflineSnapshotEntity{
			ID:               row.ID,
			AssetID:          AssetID(row.AssetID).String(),
			Name:             row.Name,
			Description:      row.Description,
			Notes:            row.Notes,
			Quantity:         row.Quantity,
			Insured:          row.Insured,
			Archived:         row.Archived,
			CreatedAt:        row.CreatedAt.UTC().Format(time.RFC3339Nano),
			UpdatedAt:        row.UpdatedAt.UTC().Format(time.RFC3339Nano),
			ParentID:         parentID,
			LocationID:       locationID,
			EntityTypeID:     entityTypeID,
			TagIDs:           entityTagIDs,
			SerialNumber:     row.SerialNumber,
			ModelNumber:      row.ModelNumber,
			Manufacturer:     row.Manufacturer,
			PurchaseDate:     snapshotDate(row.PurchaseDate),
			PurchaseFrom:     row.PurchaseFrom,
			PurchasePrice:    row.PurchasePrice,
			SoldDate:         snapshotDate(row.SoldDate),
			SoldTo:           row.SoldTo,
			SoldPrice:        row.SoldPrice,
			SoldNotes:        row.SoldNotes,
			LifetimeWarranty: row.LifetimeWarranty,
			WarrantyExpires:  snapshotDate(row.WarrantyExpires),
			WarrantyDetails:  row.WarrantyDetails,
			Fields:           fields,
			Attachments:      snapshotAttachments(gid, row.Edges.Attachments),
		})
	}

	legacyLabelOrigins := make([]string, len(groupRow.LegacyLabelOrigins))
	copy(legacyLabelOrigins, groupRow.LegacyLabelOrigins)

	return OfflineCollectionSnapshot{
		ContractVersion: 1,
		SnapshotVersion: newOfflineSnapshotVersion(),
		CollectionID:    gid,
		CapturedAt:      capturedAt.Format(time.RFC3339),
		Collection: OfflineSnapshotCollection{
			ID:                 groupRow.ID,
			Name:               groupRow.Name,
			Currency:           strings.ToUpper(groupRow.Currency),
			LegacyLabelOrigins: legacyLabelOrigins,
		},
		Tags:        tags,
		EntityTypes: entityTypes,
		Entities:    entities,
	}, nil
}

func snapshotDate(value time.Time) *string {
	date := types.DateFromDBTime(value)
	if date.Time().IsZero() {
		return nil
	}
	formatted := date.String()
	return &formatted
}

func snapshotAttachments(gid uuid.UUID, attachments []*ent.Attachment) []OfflineSnapshotAttachment {
	out := make([]OfflineSnapshotAttachment, 0, len(attachments))
	for _, item := range attachments {
		if isExternalLink(item.MimeType) {
			var safeURL *string
			if parsed, ok := safeExternalAttachmentURL(item.Path); ok {
				safeURL = &parsed
			}
			kind := "original"
			if item.Type == attachment.TypeThumbnail {
				kind = "thumbnail"
			}
			out = append(out, OfflineSnapshotAttachment{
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
		kind := "original"
		if item.Type == attachment.TypeThumbnail {
			kind = "thumbnail"
		}
		out = append(out, OfflineSnapshotAttachment{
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
			out = append(out, OfflineSnapshotAttachment{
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
	return out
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
