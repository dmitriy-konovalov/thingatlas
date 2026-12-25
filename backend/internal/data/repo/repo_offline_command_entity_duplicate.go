package repo

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entityfield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/maintenanceentry"
)

type offlineEntityDuplicatePayload struct {
	SourceID         uuid.UUID `json:"sourceId"`
	ExpectedVersion  string    `json:"expectedVersion"`
	NewEntityID      uuid.UUID `json:"newEntityId"`
	CopyPrefix       string    `json:"copyPrefix,omitempty"`
	CopyAttachments  bool      `json:"copyAttachments,omitempty"`
	CopyMaintenance  bool      `json:"copyMaintenance,omitempty"`
	CopyCustomFields bool      `json:"copyCustomFields,omitempty"`
}

type offlineDuplicateCopyOp struct {
	SourcePath  string
	DestPath    string
	ContentType string
}

func offlineAttachmentLimitFailure(err error) (offlineCommandApplyResult, bool) {
	if errors.Is(err, ErrAttachmentQuotaExceeded) {
		return offlineRejected("attachment_storage_full", "attachment_storage_full"), true
	}
	return offlineLimitFailure(err)
}

//nolint:gocyclo // duplicate validation, row copy, file copy and quota reservation are one atomic command
func handleOfflineEntityDuplicate(
	c *offlineCommandTxContext,
	envelope OfflineCommandEnvelope,
) (offlineCommandApplyResult, error) {
	var payload offlineEntityDuplicatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return offlineRejected("invalid_request", "invalid_payload"), nil
	}
	if err := validateOfflinePreconditions(envelope.Preconditions, map[string]bool{
		"sourceExists":      true,
		"newEntityIdAbsent": true,
	}); err != nil {
		return offlineRejected("invalid_request", "invalid_preconditions"), nil
	}
	if payload.SourceID == uuid.Nil || payload.NewEntityID == uuid.Nil ||
		strings.TrimSpace(payload.ExpectedVersion) == "" {
		return offlineRejected("invalid_request", "invalid_duplicate_payload"), nil
	}

	snapshot, err := c.snapshot()
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	source := findOfflineSnapshotEntity(snapshot, payload.SourceID)
	if source == nil {
		return offlineConflict(
			"record_missing",
			"record_missing",
			[]OfflineCommandConflict{{
				RecordType:     offlineEntityRecordType,
				RecordID:       payload.SourceID,
				Field:          offlineConflictFieldExists,
				Expected:       true,
				Current:        false,
				CurrentVersion: nil,
			}},
			offlineRecordSelection{},
		), nil
	}
	sourceSelection := offlineRecordSelection{EntityIDs: []uuid.UUID{payload.SourceID}}
	if source.Version != payload.ExpectedVersion {
		version := source.Version
		return offlineConflict(
			"precondition_conflict",
			"version_mismatch",
			[]OfflineCommandConflict{{
				RecordType:     offlineEntityRecordType,
				RecordID:       payload.SourceID,
				Field:          "version",
				Expected:       payload.ExpectedVersion,
				Current:        source.Version,
				CurrentVersion: &version,
			}},
			sourceSelection,
		), nil
	}
	if existing := findOfflineSnapshotEntity(snapshot, payload.NewEntityID); existing != nil {
		version := existing.Version
		return offlineRecordIDConflict(offlineEntityRecordType, payload.NewEntityID, payload.NewEntityID, &version), nil
	}
	if source.EntityTypeID == nil {
		return offlineRejected("rule_violation", "invalid_entity_type"), nil
	}
	sourceType := findOfflineSnapshotEntityType(snapshot, source.EntityTypeID)
	if sourceType == nil {
		return offlineRejected("rule_violation", "invalid_entity_type"), nil
	}
	if !sourceType.IsLocation {
		if growthErr := ensureCommercialItemGrowth(c.ctx, c.tx, c.gid); growthErr != nil {
			if result, ok := offlineLimitFailure(growthErr); ok {
				return result, nil
			}
			return offlineCommandApplyResult{}, growthErr
		}
	}

	copyPrefix := payload.CopyPrefix
	if copyPrefix == "" {
		copyPrefix = "Copy of "
	}
	copyName := copyPrefix + source.Name
	if !validateOfflineName(copyName) {
		return offlineRejected("invalid_request", "invalid_copy_prefix"), nil
	}
	nextAssetID, err := c.repo.GetHighestAssetIDTx(c.ctx, c.tx, c.gid)
	if err != nil {
		return offlineCommandApplyResult{}, err
	}
	nextAssetID++

	entityBuilder := c.tx.Entity.Create().
		SetID(payload.NewEntityID).
		SetName(copyName).
		SetDescription(source.Description).
		SetNotes(source.Notes).
		SetQuantity(source.Quantity).
		SetInsured(source.Insured).
		SetArchived(source.Archived).
		SetSerialNumber(source.SerialNumber).
		SetModelNumber(source.ModelNumber).
		SetManufacturer(source.Manufacturer).
		SetPurchaseFrom(source.PurchaseFrom).
		SetPurchasePrice(source.PurchasePrice).
		SetSoldTo(source.SoldTo).
		SetSoldPrice(source.SoldPrice).
		SetSoldNotes(source.SoldNotes).
		SetLifetimeWarranty(source.LifetimeWarranty).
		SetWarrantyDetails(source.WarrantyDetails).
		SetSyncChildEntityLocations(source.SyncChildEntityLocations).
		SetGroupID(c.gid).
		SetEntityTypeID(*source.EntityTypeID).
		SetAssetID(int64(nextAssetID))
	purchaseDate, _ := parseOfflineDate(source.PurchaseDate)
	soldDate, _ := parseOfflineDate(source.SoldDate)
	warrantyExpires, _ := parseOfflineDate(source.WarrantyExpires)
	if !purchaseDate.Time().IsZero() {
		entityBuilder.SetPurchaseDate(purchaseDate.Time())
	}
	if !soldDate.Time().IsZero() {
		entityBuilder.SetSoldDate(soldDate.Time())
	}
	if !warrantyExpires.Time().IsZero() {
		entityBuilder.SetWarrantyExpires(warrantyExpires.Time())
	}
	if source.ParentID != nil {
		entityBuilder.SetParentID(*source.ParentID)
	}
	if source.LocationID != nil {
		entityBuilder.SetLocationID(*source.LocationID)
	}
	if len(source.TagIDs) > 0 {
		entityBuilder.AddTagIDs(source.TagIDs...)
	}

	const createSavepoint = "offline_command_duplicate_entity"
	if _, err := c.tx.ExecContext(c.ctx, "SAVEPOINT "+createSavepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}
	if _, err := entityBuilder.Save(c.ctx); err != nil {
		if ent.IsConstraintError(err) {
			if _, rbErr := c.tx.ExecContext(c.ctx, "ROLLBACK TO SAVEPOINT "+createSavepoint); rbErr != nil {
				return offlineCommandApplyResult{}, rbErr
			}
			if _, relErr := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+createSavepoint); relErr != nil {
				return offlineCommandApplyResult{}, relErr
			}
			return offlineRecordIDConflict(offlineEntityRecordType, payload.NewEntityID, uuid.Nil, nil), nil
		}
		return offlineCommandApplyResult{}, err
	}
	if _, err := c.tx.ExecContext(c.ctx, "RELEASE SAVEPOINT "+createSavepoint); err != nil {
		return offlineCommandApplyResult{}, err
	}

	if payload.CopyCustomFields {
		for _, field := range source.Fields {
			fieldCreate := c.tx.EntityField.Create().
				SetID(uuid.New()).
				SetEntityID(payload.NewEntityID).
				SetType(entityfield.Type(field.Type)).
				SetName(field.Name)
			switch field.Type {
			case fieldTypeText:
				fieldCreate.SetTextValue(field.TextValue)
			case fieldTypeNumber:
				fieldCreate.SetNumberValue(field.NumberValue)
			case fieldTypeBoolean:
				fieldCreate.SetBooleanValue(field.BooleanValue)
			case fieldTypeTime:
				var timeValue time.Time
				if field.TimeValue != nil {
					parsed, parseErr := time.Parse(time.RFC3339Nano, *field.TimeValue)
					if parseErr != nil {
						return offlineCommandApplyResult{}, parseErr
					}
					timeValue = parsed.UTC()
				}
				fieldCreate.SetTimeValue(timeValue)
			default:
				return offlineCommandApplyResult{}, errors.New("unsupported custom field type")
			}
			if _, err := fieldCreate.Save(c.ctx); err != nil {
				return offlineCommandApplyResult{}, err
			}
		}
	}

	newMaintenanceIDs := make([]uuid.UUID, 0)
	if payload.CopyMaintenance {
		maintenanceRows, maintErr := c.tx.MaintenanceEntry.Query().
			Where(
				maintenanceentry.HasEntityWith(entity.ID(payload.SourceID), entity.HasGroupWith(group.ID(c.gid))),
			).
			Order(ent.Asc(maintenanceentry.FieldID)).
			All(c.ctx)
		if maintErr != nil {
			return offlineCommandApplyResult{}, maintErr
		}
		for _, entry := range maintenanceRows {
			newID := uuid.New()
			if _, err := c.tx.MaintenanceEntry.Create().
				SetID(newID).
				SetEntityID(payload.NewEntityID).
				SetDate(entry.Date).
				SetScheduledDate(entry.ScheduledDate).
				SetName(entry.Name).
				SetDescription(entry.Description).
				SetCost(entry.Cost).
				Save(c.ctx); err != nil {
				return offlineCommandApplyResult{}, err
			}
			newMaintenanceIDs = append(newMaintenanceIDs, newID)
		}
	}

	if payload.CopyAttachments {
		sourceRows, loadErr := c.repo.loadOfflineDuplicateSourceAttachments(c.ctx, c.tx.Client(), c.gid, payload.SourceID)
		if loadErr != nil {
			return offlineCommandApplyResult{}, loadErr
		}
		specs, specErr := buildOfflineDuplicateAttachmentSpecs(
			c.repo.attachments, c.gid, envelope.CommandID, c.principalID, sourceRows,
		)
		if specErr != nil {
			if errors.Is(specErr, errOfflineAttachmentPathInvalid) {
				return offlineRejected("invalid_request", "attachment_path_invalid"), nil
			}
			return offlineCommandApplyResult{}, specErr
		}
		copyOps := make([]offlineDuplicateCopyOp, 0, len(specs)*2)
		for _, spec := range specs {
			row := spec.SourceOriginal
			if isExternalLink(row.MimeType) {
				if _, err := c.tx.Attachment.Create().
					SetID(spec.NewOriginalID).
					SetEntityID(payload.NewEntityID).
					SetType(row.Type).
					SetTitle(row.Title).
					SetPath(row.Path).
					SetMimeType(row.MimeType).
					SetSizeBytes(row.SizeBytes).
					SetPrimary(row.Primary).
					Save(c.ctx); err != nil {
					if ent.IsConstraintError(err) {
						return offlineRecordIDConflict("attachment", spec.NewOriginalID, uuid.Nil, nil), nil
					}
					return offlineCommandApplyResult{}, err
				}
				continue
			}

			var thumbnailRowBytes int64
			if spec.SourceThumbnail != nil {
				thumb := spec.SourceThumbnail
				var reserveErr error
				thumbnailRowBytes, _, reserveErr = c.repo.attachments.reserveBytes(
					c.ctx, c.tx, c.gid, spec.ThumbnailDestPath, thumb.SizeBytes,
				)
				if reserveErr != nil {
					if result, ok := offlineAttachmentLimitFailure(reserveErr); ok {
						return result, nil
					}
					return offlineCommandApplyResult{}, reserveErr
				}
				if _, err := c.tx.Attachment.Create().
					SetID(spec.NewThumbnailID).
					SetType(attachment.TypeThumbnail).
					SetTitle(thumb.Title).
					SetPath(spec.ThumbnailDestPath).
					SetMimeType(thumb.MimeType).
					SetSizeBytes(thumbnailRowBytes).
					SetPrimary(false).
					Save(c.ctx); err != nil {
					if ent.IsConstraintError(err) {
						return offlineRecordIDConflict("attachment", spec.NewThumbnailID, uuid.Nil, nil), nil
					}
					return offlineCommandApplyResult{}, err
				}
				copyOps = append(copyOps, offlineDuplicateCopyOp{
					SourcePath:  spec.ThumbnailSourcePath,
					DestPath:    spec.ThumbnailDestPath,
					ContentType: thumb.MimeType,
				})
			}

			if growthErr := ensureCommercialAttachmentGrowth(
				c.ctx, c.tx, c.gid, spec.OriginalDestPath, row.SizeBytes,
			); growthErr != nil {
				if result, ok := offlineAttachmentLimitFailure(growthErr); ok {
					return result, nil
				}
				return offlineCommandApplyResult{}, growthErr
			}
			originalRowBytes, _, reserveErr := c.repo.attachments.reserveBytes(
				c.ctx, c.tx, c.gid, spec.OriginalDestPath, row.SizeBytes,
			)
			if reserveErr != nil {
				if result, ok := offlineAttachmentLimitFailure(reserveErr); ok {
					return result, nil
				}
				return offlineCommandApplyResult{}, reserveErr
			}
			createOriginal := c.tx.Attachment.Create().
				SetID(spec.NewOriginalID).
				SetEntityID(payload.NewEntityID).
				SetType(row.Type).
				SetTitle(row.Title).
				SetPath(spec.OriginalDestPath).
				SetMimeType(row.MimeType).
				SetSizeBytes(originalRowBytes).
				SetPrimary(row.Primary)
			if spec.SourceThumbnail != nil {
				createOriginal.SetThumbnailID(spec.NewThumbnailID)
			}
			if _, err := createOriginal.Save(c.ctx); err != nil {
				if ent.IsConstraintError(err) {
					return offlineRecordIDConflict("attachment", spec.NewOriginalID, uuid.Nil, nil), nil
				}
				return offlineCommandApplyResult{}, err
			}
			copyOps = append(copyOps, offlineDuplicateCopyOp{
				SourcePath:  spec.OriginalSourcePath,
				DestPath:    spec.OriginalDestPath,
				ContentType: row.MimeType,
			})
		}
		for _, op := range copyOps {
			if copyErr := c.repo.attachments.copyCollectionBlob(
				c.ctx, c.gid, op.SourcePath, op.DestPath, op.ContentType,
			); copyErr != nil {
				return offlineRejected("file_storage_unavailable", "file_copy_failed"), nil
			}
		}
	}

	recordEntityIDs := []uuid.UUID{payload.NewEntityID}
	if source.ParentID != nil {
		recordEntityIDs = append(recordEntityIDs, *source.ParentID)
	}
	selection := offlineRecordSelection{
		EntityIDs:           uniqueUUIDs(recordEntityIDs),
		MaintenanceEntryIDs: newMaintenanceIDs,
	}
	return offlineCommandApplyResult{
		Status:          offlineCommandStatusApplied,
		Changed:         true,
		RecordSelection: selection,
	}, nil
}
