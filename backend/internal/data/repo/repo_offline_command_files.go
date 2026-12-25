package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/offlinecommandreceipt"
)

const (
	offlineFileTaskKindVerifyDuplicate  = "verify_duplicate"
	offlineFileTaskKindCleanupDuplicate = "cleanup_duplicate"
	offlineFileTaskKindCleanupDelete    = "cleanup_delete"
)

var errOfflineAttachmentPathInvalid = errors.New("attachment path is outside the collection")

type offlineFileTaskRow struct {
	ID          uuid.UUID
	PrincipalID uuid.UUID
	CommandID   uuid.UUID
	Kind        string
	Paths       []string
}

// ensureOfflineDuplicateFileTask records the destination paths a duplicate
// command may write before its database transaction starts. If the transaction
// rolls back or the process stops, the durable task cleans those paths; if the
// receipt committed, the task keeps the files and is removed.
func (r *EntityRepository) ensureOfflineDuplicateFileTask(
	ctx context.Context,
	gid, principalID uuid.UUID,
	envelope OfflineCommandEnvelope,
) error {
	var payload offlineEntityDuplicatePayload
	if err := decodeOfflineStrictJSON(envelope.Payload, &payload); err != nil {
		return nil
	}
	if !payload.CopyAttachments || payload.SourceID == uuid.Nil || payload.NewEntityID == uuid.Nil {
		return nil
	}
	sourceRows, err := r.loadOfflineDuplicateSourceAttachments(ctx, r.db, gid, payload.SourceID)
	if err != nil {
		return err
	}
	if len(sourceRows) == 0 {
		return nil
	}
	specs, err := buildOfflineDuplicateAttachmentSpecs(r.attachments, gid, envelope.CommandID, principalID, sourceRows)
	if err != nil {
		if errors.Is(err, errOfflineAttachmentPathInvalid) {
			return nil
		}
		return err
	}
	paths := make([]string, 0, len(specs)*2)
	for _, spec := range specs {
		if spec.OriginalDestPath != "" {
			paths = append(paths, spec.OriginalDestPath)
		}
		if spec.ThumbnailDestPath != "" {
			paths = append(paths, spec.ThumbnailDestPath)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	sort.Strings(paths)
	paths = dedupeSortedStrings(paths)
	exists, err := offlineFileTaskExists(ctx, r.db, gid, principalID, envelope.CommandID, offlineFileTaskKindVerifyDuplicate)
	if err != nil || exists {
		return err
	}
	if err := insertOfflineFileTask(
		ctx, r.db, gid, principalID, envelope.CommandID, offlineFileTaskKindVerifyDuplicate, paths,
	); err != nil {
		// A concurrent retry with the same command ID may have inserted the
		// task between the check and the insert.
		existsAfter, lookupErr := offlineFileTaskExists(ctx, r.db, gid, principalID, envelope.CommandID, offlineFileTaskKindVerifyDuplicate)
		if lookupErr == nil && existsAfter {
			return nil
		}
		return err
	}
	return nil
}

func offlineFileTaskExists(
	ctx context.Context,
	client *ent.Client,
	gid, principalID, commandID uuid.UUID,
	kind string,
) (bool, error) {
	count, err := offlineQueryInt(ctx, client,
		`SELECT count(*) FROM offline_file_tasks
		 WHERE group_id = $1 AND principal_id = $2 AND command_id = $3 AND kind = $4`,
		gid, principalID, commandID, kind,
	)
	return count > 0, err
}

func offlineQueryInt(ctx context.Context, client *ent.Client, query string, args ...any) (int, error) {
	rows, err := client.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, err
		}
		return 0, errors.New("offline file task query returned no rows")
	}
	var value int
	if err := rows.Scan(&value); err != nil {
		return 0, err
	}
	return value, rows.Err()
}

func insertOfflineFileTask(
	ctx context.Context,
	execer interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
	},
	gid, principalID, commandID uuid.UUID,
	kind string,
	paths []string,
) error {
	pathsJSON, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = execer.ExecContext(ctx,
		`INSERT INTO offline_file_tasks
		 (id, created_at, updated_at, group_id, principal_id, command_id, kind, paths)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		uuid.New(), now, now, gid, principalID, commandID, kind, string(pathsJSON),
	)
	return err
}

// ReconcileOfflineFileTasks finishes durable file side effects left by an
// earlier process or failed cleanup. At startup no command is active, so even
// prepared duplicate tasks without a receipt can safely delete their staged
// destination paths.
func (r *EntityRepository) ReconcileOfflineFileTasks(ctx context.Context) error {
	groupIDs, err := loadOfflineFileTaskGroupIDs(ctx, r.db)
	if err != nil {
		return err
	}
	for _, gid := range groupIDs {
		if err := r.processOfflineFileTasks(ctx, gid, uuid.Nil, uuid.Nil, true); err != nil {
			return err
		}
	}
	return nil
}

func loadOfflineFileTaskGroupIDs(ctx context.Context, client *ent.Client) ([]uuid.UUID, error) {
	rows, err := client.QueryContext(ctx, `SELECT DISTINCT group_id FROM offline_file_tasks`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	groupIDs := make([]uuid.UUID, 0)
	for rows.Next() {
		var gid uuid.UUID
		if scanErr := rows.Scan(&gid); scanErr != nil {
			return nil, scanErr
		}
		groupIDs = append(groupIDs, gid)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return groupIDs, nil
}

func (r *EntityRepository) processOfflineFileTasksForCommand(
	ctx context.Context,
	gid, principalID, commandID uuid.UUID,
) error {
	return r.processOfflineFileTasks(ctx, gid, principalID, commandID, false)
}

// processOfflineFileTasks handles pending file tasks for one collection under
// the collection row lock. Delete cleanup and abandoned duplicate cleanup are
// always safe to finish. A prepared duplicate task without a receipt is only
// finished for the command that just returned or during startup reconciliation,
// so a concurrent duplicate still copying its files cannot have its staging
// files removed.
//
//nolint:gocyclo // task kinds and receipt checks stay together in one locked transaction
func (r *EntityRepository) processOfflineFileTasks(
	ctx context.Context,
	gid, currentPrincipalID, currentCommandID uuid.UUID,
	allowPrepared bool,
) error {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	locked, err := tx.ExecContext(ctx, `UPDATE groups SET state_revision = state_revision WHERE id = $1`, gid)
	if err != nil {
		return err
	}
	if affected, rowsErr := locked.RowsAffected(); rowsErr == nil && affected == 0 {
		return tx.Commit()
	}

	tasks, err := loadOfflineFileTasksTx(ctx, tx, gid)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		isCurrent := currentCommandID != uuid.Nil &&
			task.PrincipalID == currentPrincipalID &&
			task.CommandID == currentCommandID
		deletePaths := false
		switch task.Kind {
		case offlineFileTaskKindCleanupDelete:
			deletePaths = true
		case offlineFileTaskKindCleanupDuplicate:
			receiptExists, receiptErr := offlineReceiptExistsTx(ctx, tx, gid, task.PrincipalID, task.CommandID)
			if receiptErr != nil {
				return receiptErr
			}
			deletePaths = !receiptExists
		case offlineFileTaskKindVerifyDuplicate:
			receiptExists, receiptErr := offlineReceiptExistsTx(ctx, tx, gid, task.PrincipalID, task.CommandID)
			if receiptErr != nil {
				return receiptErr
			}
			switch {
			case receiptExists:
				deletePaths = false
			case isCurrent || allowPrepared:
				deletePaths = true
			default:
				continue
			}
		default:
			return errors.New("unsupported offline file task kind")
		}
		if deletePaths {
			for _, path := range task.Paths {
				if deleteErr := r.attachments.deleteCollectionBlob(ctx, gid, path); deleteErr != nil {
					return deleteErr
				}
			}
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM offline_file_tasks WHERE id = $1 AND group_id = $2`, task.ID, gid,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func loadOfflineFileTasksTx(ctx context.Context, tx *ent.Tx, gid uuid.UUID) ([]offlineFileTaskRow, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT id, principal_id, command_id, kind, paths
		 FROM offline_file_tasks
		 WHERE group_id = $1
		 ORDER BY created_at, id`,
		gid,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	tasks := make([]offlineFileTaskRow, 0)
	for rows.Next() {
		var task offlineFileTaskRow
		var pathsRaw []byte
		if scanErr := rows.Scan(&task.ID, &task.PrincipalID, &task.CommandID, &task.Kind, &pathsRaw); scanErr != nil {
			return nil, scanErr
		}
		if len(pathsRaw) > 0 {
			if jsonErr := json.Unmarshal(pathsRaw, &task.Paths); jsonErr != nil {
				return nil, jsonErr
			}
		}
		if task.Paths == nil {
			task.Paths = []string{}
		}
		tasks = append(tasks, task)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return tasks, nil
}

func offlineReceiptExistsTx(ctx context.Context, tx *ent.Tx, gid, principalID, commandID uuid.UUID) (bool, error) {
	return tx.OfflineCommandReceipt.Query().
		Where(
			offlinecommandreceipt.GroupIDEQ(gid),
			offlinecommandreceipt.PrincipalIDEQ(principalID),
			offlinecommandreceipt.CommandIDEQ(commandID),
		).
		Exist(ctx)
}

// abandonOfflineVerifyFileTask turns a duplicate staging task whose cleanup
// failed into a duplicate cleanup task. It never touches a task that already
// has a receipt, because those destination files belong to the committed
// duplicate.
func (r *EntityRepository) abandonOfflineVerifyFileTask(
	ctx context.Context,
	gid, principalID, commandID uuid.UUID,
) error {
	tx, err := r.db.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE groups SET state_revision = state_revision WHERE id = $1`, gid); err != nil {
		return err
	}
	receiptExists, err := offlineReceiptExistsTx(ctx, tx, gid, principalID, commandID)
	if err != nil || receiptExists {
		return err
	}
	verifyExists, err := offlineFileTaskKindExistsTx(ctx, tx, gid, principalID, commandID, offlineFileTaskKindVerifyDuplicate)
	if err != nil || !verifyExists {
		return err
	}
	cleanupExists, err := offlineFileTaskKindExistsTx(ctx, tx, gid, principalID, commandID, offlineFileTaskKindCleanupDuplicate)
	if err != nil {
		return err
	}
	if cleanupExists {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM offline_file_tasks
			 WHERE group_id = $1 AND principal_id = $2 AND command_id = $3 AND kind = $4`,
			gid, principalID, commandID, offlineFileTaskKindVerifyDuplicate,
		); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`UPDATE offline_file_tasks
			 SET kind = $1, updated_at = $2
			 WHERE group_id = $3 AND principal_id = $4 AND command_id = $5 AND kind = $6`,
			offlineFileTaskKindCleanupDuplicate, time.Now().UTC().Format(time.RFC3339Nano),
			gid, principalID, commandID, offlineFileTaskKindVerifyDuplicate,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func offlineFileTaskKindExistsTx(
	ctx context.Context,
	tx *ent.Tx,
	gid, principalID, commandID uuid.UUID,
	kind string,
) (bool, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT count(*) FROM offline_file_tasks
		 WHERE group_id = $1 AND principal_id = $2 AND command_id = $3 AND kind = $4`,
		gid, principalID, commandID, kind,
	)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return false, err
		}
		return false, nil
	}
	var count int
	if err := rows.Scan(&count); err != nil {
		return false, err
	}
	return count > 0, rows.Err()
}

func (r *EntityRepository) loadOfflineDuplicateSourceAttachments(
	ctx context.Context,
	client *ent.Client,
	gid, sourceID uuid.UUID,
) ([]*ent.Attachment, error) {
	return client.Attachment.Query().
		Where(
			attachment.HasEntityWith(entity.ID(sourceID), entity.HasGroupWith(group.ID(gid))),
		).
		WithThumbnail().
		Order(ent.Asc(attachment.FieldCreatedAt), ent.Asc(attachment.FieldID)).
		All(ctx)
}

type offlineDuplicateAttachmentSpec struct {
	SourceOriginal      *ent.Attachment
	NewOriginalID       uuid.UUID
	OriginalSourcePath  string
	OriginalDestPath    string
	SourceThumbnail     *ent.Attachment
	NewThumbnailID      uuid.UUID
	ThumbnailSourcePath string
	ThumbnailDestPath   string
}

func offlineDuplicateAttachmentID(commandID, principalID, sourceID uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(commandID, []byte("offline-duplicate:"+principalID.String()+":"+sourceID.String()))
}

func offlineDuplicateBlobPath(repo *AttachmentRepo, gid, attachmentID uuid.UUID) string {
	return repo.path(gid, "copy-"+attachmentID.String())
}

func buildOfflineDuplicateAttachmentSpecs(
	repo *AttachmentRepo,
	gid, commandID, principalID uuid.UUID,
	rows []*ent.Attachment,
) ([]offlineDuplicateAttachmentSpec, error) {
	specs := make([]offlineDuplicateAttachmentSpec, 0, len(rows))
	for _, row := range rows {
		spec := offlineDuplicateAttachmentSpec{
			SourceOriginal: row,
			NewOriginalID:  offlineDuplicateAttachmentID(commandID, principalID, row.ID),
		}
		if !isExternalLink(row.MimeType) {
			canonical, ok := canonicalCollectionPath(gid, row.Path)
			if !ok {
				return nil, errOfflineAttachmentPathInvalid
			}
			spec.OriginalSourcePath = canonical
			spec.OriginalDestPath = offlineDuplicateBlobPath(repo, gid, spec.NewOriginalID)
			if thumb := row.Edges.Thumbnail; thumb != nil && thumbnailBelongsToCollection(gid, thumb) {
				canonical, ok = canonicalCollectionPath(gid, thumb.Path)
				if !ok {
					return nil, errOfflineAttachmentPathInvalid
				}
				spec.SourceThumbnail = thumb
				spec.NewThumbnailID = offlineDuplicateAttachmentID(commandID, principalID, thumb.ID)
				spec.ThumbnailSourcePath = canonical
				spec.ThumbnailDestPath = offlineDuplicateBlobPath(repo, gid, spec.NewThumbnailID)
			}
		}
		specs = append(specs, spec)
	}
	return specs, nil
}

func offlineRecordMissingConflict(
	recordType string,
	recordID uuid.UUID,
	selection offlineRecordSelection,
) offlineCommandApplyResult {
	return offlineConflict(
		"record_missing",
		"record_missing",
		[]OfflineCommandConflict{{
			RecordType:     recordType,
			RecordID:       recordID,
			Field:          offlineConflictFieldExists,
			Expected:       true,
			Current:        false,
			CurrentVersion: nil,
		}},
		selection,
	)
}

func offlineVersionMismatchConflict(
	recordID uuid.UUID,
	expected, current string,
	selection offlineRecordSelection,
) offlineCommandApplyResult {
	version := current
	return offlineConflict(
		"precondition_conflict",
		"version_mismatch",
		[]OfflineCommandConflict{{
			RecordType:     offlineEntityRecordType,
			RecordID:       recordID,
			Field:          offlineConflictFieldVersion,
			Expected:       expected,
			Current:        current,
			CurrentVersion: &version,
		}},
		selection,
	)
}

func dedupeSortedStrings(values []string) []string {
	if len(values) < 2 {
		return values
	}
	out := values[:1]
	for _, value := range values[1:] {
		if value != out[len(out)-1] {
			out = append(out, value)
		}
	}
	return out
}
