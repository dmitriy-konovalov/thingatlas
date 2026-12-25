package repo

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
)

// offlineRecordVersion hashes the canonical, normalized projection of the
// fields and relations covered by the offline write contract. Computing it from
// current rows makes REST, MCP, import and offline-command changes all visible
// at the same read point without a second per-channel version bookkeeping path.
func offlineRecordVersion(kind string, payload any) string {
	raw, err := json.Marshal(struct {
		Kind    string `json:"kind"`
		Payload any    `json:"payload"`
	}{Kind: kind, Payload: payload})
	if err != nil {
		// All payloads are plain JSON values; a marshal failure is a
		// programming error, and a stable fallback still avoids leaking data.
		raw = []byte(kind)
	}
	sum := sha256.Sum256(raw)
	return "ver_" + strings.ToUpper(hex.EncodeToString(sum[:16]))
}

type offlineEntityVersionPayload struct {
	AssetID                  string                      `json:"assetId"`
	Name                     string                      `json:"name"`
	Description              string                      `json:"description"`
	Notes                    string                      `json:"notes"`
	Quantity                 float64                     `json:"quantity"`
	Insured                  bool                        `json:"insured"`
	Archived                 bool                        `json:"archived"`
	SyncChildEntityLocations bool                        `json:"syncChildEntityLocations"`
	ParentID                 *uuid.UUID                  `json:"parentId"`
	LocationID               *uuid.UUID                  `json:"locationId"`
	EntityTypeID             *uuid.UUID                  `json:"entityTypeId"`
	TagIDs                   []uuid.UUID                 `json:"tagIds"`
	SerialNumber             string                      `json:"serialNumber"`
	ModelNumber              string                      `json:"modelNumber"`
	Manufacturer             string                      `json:"manufacturer"`
	PurchaseDate             *string                     `json:"purchaseDate"`
	PurchaseFrom             string                      `json:"purchaseFrom"`
	PurchasePrice            float64                     `json:"purchasePrice"`
	SoldDate                 *string                     `json:"soldDate"`
	SoldTo                   string                      `json:"soldTo"`
	SoldPrice                float64                     `json:"soldPrice"`
	SoldNotes                string                      `json:"soldNotes"`
	LifetimeWarranty         bool                        `json:"lifetimeWarranty"`
	WarrantyExpires          *string                     `json:"warrantyExpires"`
	WarrantyDetails          string                      `json:"warrantyDetails"`
	Fields                   []OfflineSnapshotField      `json:"fields"`
	Attachments              []offlineAttachmentVersion  `json:"attachments"`
	MaintenanceEntries       []offlineMaintenanceVersion `json:"maintenanceEntries"`
	ChildEntityIDs           []uuid.UUID                 `json:"childEntityIds"`
}

type offlineTagVersionPayload struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Color       string      `json:"color"`
	Icon        string      `json:"icon"`
	ParentID    uuid.UUID   `json:"parentId"`
	ChildTagIDs []uuid.UUID `json:"childTagIds"`
}

type offlineEntityTypeVersionPayload struct {
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	IsLocation        bool       `json:"isLocation"`
	Icon              string     `json:"icon"`
	DefaultTemplateID *uuid.UUID `json:"defaultTemplateId"`
}

type offlineTemplateVersionPayload struct {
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
	DefaultLocationID       *uuid.UUID             `json:"defaultLocationId"`
	DefaultTagIDs           []uuid.UUID            `json:"defaultTagIds"`
	IncludeWarrantyFields   bool                   `json:"includeWarrantyFields"`
	IncludePurchaseFields   bool                   `json:"includePurchaseFields"`
	IncludeSoldFields       bool                   `json:"includeSoldFields"`
	Fields                  []OfflineSnapshotField `json:"fields"`
}

type offlineMaintenanceVersion struct {
	ID            uuid.UUID `json:"id"`
	EntityID      uuid.UUID `json:"entityId"`
	CompletedDate *string   `json:"completedDate"`
	ScheduledDate *string   `json:"scheduledDate"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Cost          string    `json:"cost"`
}

type offlineMaintenanceVersionPayload struct {
	ID            uuid.UUID `json:"id"`
	EntityID      uuid.UUID `json:"entityId"`
	CompletedDate *string   `json:"completedDate"`
	ScheduledDate *string   `json:"scheduledDate"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Cost          string    `json:"cost"`
}

type offlineAttachmentVersion struct {
	ID                 uuid.UUID  `json:"id"`
	ParentEntityID     uuid.UUID  `json:"parentEntityId"`
	ParentAttachmentID *uuid.UUID `json:"parentAttachmentId"`
	Kind               string     `json:"kind"`
	Type               string     `json:"type"`
	Primary            bool       `json:"primary"`
	Title              string     `json:"title"`
	MimeType           string     `json:"mimeType"`
	SizeBytes          int64      `json:"sizeBytes"`
	ExternalLink       bool       `json:"externalLink"`
	URL                *string    `json:"url"`
	ThumbnailID        *uuid.UUID `json:"thumbnailId"`
	BlobBacked         bool       `json:"blobBacked"`
}

func normalizedUUIDs(ids []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, len(ids))
	copy(out, ids)
	sort.Slice(out, func(i, j int) bool {
		return out[i].String() < out[j].String()
	})
	return out
}

func offlineTagVersion(tag OfflineSnapshotTag, childIDs []uuid.UUID) string {
	return offlineRecordVersion("tag", offlineTagVersionPayload{
		Name:        tag.Name,
		Description: tag.Description,
		Color:       tag.Color,
		Icon:        tag.Icon,
		ParentID:    tag.ParentID,
		ChildTagIDs: normalizedUUIDs(childIDs),
	})
}

func offlineEntityTypeVersion(entityType OfflineSnapshotEntityType) string {
	return offlineRecordVersion("entityType", offlineEntityTypeVersionPayload{
		Name:              entityType.Name,
		Description:       entityType.Description,
		IsLocation:        entityType.IsLocation,
		Icon:              entityType.Icon,
		DefaultTemplateID: entityType.DefaultTemplateID,
	})
}

func offlineTemplateVersion(template OfflineSnapshotTemplate) string {
	fields := make([]OfflineSnapshotField, len(template.Fields))
	copy(fields, template.Fields)
	sort.Slice(fields, func(i, j int) bool {
		return fields[i].ID.String() < fields[j].ID.String()
	})
	tagIDs := make([]uuid.UUID, len(template.DefaultTagIDs))
	copy(tagIDs, template.DefaultTagIDs)
	return offlineRecordVersion("template", offlineTemplateVersionPayload{
		Name:                    template.Name,
		Description:             template.Description,
		Notes:                   template.Notes,
		DefaultQuantity:         template.DefaultQuantity,
		DefaultInsured:          template.DefaultInsured,
		DefaultName:             template.DefaultName,
		DefaultDescription:      template.DefaultDescription,
		DefaultManufacturer:     template.DefaultManufacturer,
		DefaultModelNumber:      template.DefaultModelNumber,
		DefaultLifetimeWarranty: template.DefaultLifetimeWarranty,
		DefaultWarrantyDetails:  template.DefaultWarrantyDetails,
		DefaultLocationID:       template.DefaultLocationID,
		DefaultTagIDs:           tagIDs,
		IncludeWarrantyFields:   template.IncludeWarrantyFields,
		IncludePurchaseFields:   template.IncludePurchaseFields,
		IncludeSoldFields:       template.IncludeSoldFields,
		Fields:                  fields,
	})
}

func offlineMaintenanceSnapshot(entry *ent.MaintenanceEntry, version string) OfflineSnapshotMaintenanceEntry {
	return OfflineSnapshotMaintenanceEntry{
		ID:            entry.ID,
		Version:       version,
		EntityID:      entry.EntityID,
		CompletedDate: snapshotDate(entry.Date),
		ScheduledDate: snapshotDate(entry.ScheduledDate),
		Name:          entry.Name,
		Description:   entry.Description,
		Cost:          strconv.FormatFloat(entry.Cost, 'f', -1, 64),
	}
}

func offlineMaintenanceVersionPayloadFor(entry OfflineSnapshotMaintenanceEntry) offlineMaintenanceVersionPayload {
	return offlineMaintenanceVersionPayload{
		ID:            entry.ID,
		EntityID:      entry.EntityID,
		CompletedDate: entry.CompletedDate,
		ScheduledDate: entry.ScheduledDate,
		Name:          entry.Name,
		Description:   entry.Description,
		Cost:          entry.Cost,
	}
}

func offlineMaintenanceVersionFor(entry OfflineSnapshotMaintenanceEntry) string {
	return offlineRecordVersion("maintenanceEntry", offlineMaintenanceVersionPayloadFor(entry))
}

func offlineAttachmentVersionFor(entityID uuid.UUID, entry OfflineSnapshotAttachment) offlineAttachmentVersion {
	return offlineAttachmentVersion{
		ID:                 entry.ID,
		ParentEntityID:     entityID,
		ParentAttachmentID: entry.ParentAttachmentID,
		Kind:               entry.Kind,
		Type:               entry.Type,
		Primary:            entry.Primary,
		Title:              entry.Title,
		MimeType:           entry.MimeType,
		SizeBytes:          entry.SizeBytes,
		ExternalLink:       entry.ExternalLink,
		URL:                entry.URL,
		ThumbnailID:        entry.ThumbnailID,
		BlobBacked:         !entry.ExternalLink,
	}
}

func offlineAttachmentVersionID(entityID uuid.UUID, entry OfflineSnapshotAttachment) string {
	return offlineRecordVersion("attachment", offlineAttachmentVersionFor(entityID, entry))
}

func offlineEntityVersion(
	row *ent.Entity,
	entity OfflineSnapshotEntity,
	attachments []offlineAttachmentVersion,
	maintenance []offlineMaintenanceVersion,
	childIDs []uuid.UUID,
) string {
	sort.Slice(attachments, func(i, j int) bool {
		return attachments[i].ID.String() < attachments[j].ID.String()
	})
	sort.Slice(maintenance, func(i, j int) bool {
		return maintenance[i].ID.String() < maintenance[j].ID.String()
	})
	fields := make([]OfflineSnapshotField, len(entity.Fields))
	copy(fields, entity.Fields)
	sort.Slice(fields, func(i, j int) bool {
		return fields[i].ID.String() < fields[j].ID.String()
	})
	// Version coverage includes raw placement/type/tag relations even when the
	// snapshot output omits a foreign reference. The hash is opaque and never
	// exposes those identifiers to the client.
	parentID := entity.ParentID
	if row.Edges.Parent != nil {
		id := row.Edges.Parent.ID
		parentID = &id
	}
	locationID := entity.LocationID
	if row.Edges.Location != nil {
		id := row.Edges.Location.ID
		locationID = &id
	}
	entityTypeID := entity.EntityTypeID
	if row.Edges.EntityType != nil {
		id := row.Edges.EntityType.ID
		entityTypeID = &id
	}
	rawTagIDs := make([]uuid.UUID, 0, len(row.Edges.Tag))
	for _, tagRow := range row.Edges.Tag {
		rawTagIDs = append(rawTagIDs, tagRow.ID)
	}
	return offlineRecordVersion("entity", offlineEntityVersionPayload{
		AssetID:                  entity.AssetID,
		Name:                     entity.Name,
		Description:              entity.Description,
		Notes:                    entity.Notes,
		Quantity:                 entity.Quantity,
		Insured:                  entity.Insured,
		Archived:                 entity.Archived,
		SyncChildEntityLocations: row.SyncChildEntityLocations,
		ParentID:                 parentID,
		LocationID:               locationID,
		EntityTypeID:             entityTypeID,
		TagIDs:                   normalizedUUIDs(rawTagIDs),
		SerialNumber:             entity.SerialNumber,
		ModelNumber:              entity.ModelNumber,
		Manufacturer:             entity.Manufacturer,
		PurchaseDate:             entity.PurchaseDate,
		PurchaseFrom:             entity.PurchaseFrom,
		PurchasePrice:            entity.PurchasePrice,
		SoldDate:                 entity.SoldDate,
		SoldTo:                   entity.SoldTo,
		SoldPrice:                entity.SoldPrice,
		SoldNotes:                entity.SoldNotes,
		LifetimeWarranty:         entity.LifetimeWarranty,
		WarrantyExpires:          entity.WarrantyExpires,
		WarrantyDetails:          entity.WarrantyDetails,
		Fields:                   fields,
		Attachments:              attachments,
		MaintenanceEntries:       maintenance,
		ChildEntityIDs:           normalizedUUIDs(childIDs),
	})
}
