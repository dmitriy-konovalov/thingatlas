package v1

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"gocloud.dev/blob"
	"gocloud.dev/gcerrors"
)

// Stable machine-readable codes of the offline PWA routes.
const (
	OfflineCodeSessionUnverified    = "session_unverified"
	OfflineCodeInvalidRequest       = "invalid_request"
	OfflineCodeCollectionAccessLost = "collection_access_lost"
	OfflineCodeCollectionSuspended  = "collection_suspended"
	OfflineCodeSnapshotUnavailable  = "snapshot_unavailable"
	OfflineCodeFileUnavailable      = "file_unavailable"
)

// OfflineBackupKitSelection is the request body of the ZIP backup kit. The IDs
// must be original blob-backed attachments of the path collection.
type OfflineBackupKitSelection struct {
	AttachmentIDs []string `json:"attachmentIds"`
}

type offlineBackupKitManifest struct {
	ContractVersion int                            `json:"contractVersion"`
	CollectionID    uuid.UUID                      `json:"collectionId"`
	CapturedAt      string                         `json:"capturedAt"`
	CSVFile         string                         `json:"csvFile"`
	Files           []offlineBackupKitManifestFile `json:"files"`
}

type offlineBackupKitManifestFile struct {
	AttachmentID uuid.UUID `json:"attachmentId"`
	EntityID     uuid.UUID `json:"entityId"`
	Title        string    `json:"title"`
	MimeType     string    `json:"mimeType"`
	SizeBytes    int64     `json:"sizeBytes"`
	Path         string    `json:"path"`
}

type offlineBackupKitFile struct {
	attachmentID uuid.UUID
	entityID     uuid.UUID
	title        string
	safeTitle    string
	mimeType     string
	path         string
}

// HandleOfflineCollectionSnapshot godoc
//
//	@Summary		Get one collection's offline snapshot
//	@Description	Returns the metadata snapshot of one explicitly named collection at a single read point. Binary attachments are fetched separately.
//	@Tags			Offline
//	@Produce		json
//	@Param			collectionId	path		string	true	"Collection ID"
//	@Success		200				{object}	repo.OfflineCollectionSnapshot
//	@Failure		400				{object}	validate.ErrorResponse	"Malformed request"
//	@Failure		401				{object}	validate.ErrorResponse	"Session is not verified"
//	@Failure		403				{object}	validate.ErrorResponse	"Collection access is temporarily suspended or finally lost"
//	@Failure		503				{object}	validate.ErrorResponse	"Collection snapshot is unavailable"
//	@Router			/v1/offline/collections/{collectionId}/snapshot [GET]
//	@Security		Bearer
func (ctrl *V1Controller) HandleOfflineCollectionSnapshot() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		if auth.GID == uuid.Nil {
			return validate.NewRequestErrorCode(errors.New("invalid collection ID"), http.StatusBadRequest, OfflineCodeInvalidRequest)
		}

		snapshot, err := ctrl.repo.Entities.OfflineSnapshot(r.Context(), auth.GID)
		if err != nil {
			oplog.Error(r.Context(), oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to read collection snapshot")
			return validate.NewRequestErrorCode(errors.New("collection snapshot is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}

		body, err := json.Marshal(snapshot)
		if err != nil {
			oplog.Error(r.Context(), oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to encode collection snapshot")
			return validate.NewRequestErrorCode(errors.New("collection snapshot is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}

		allowSlowResponse(w, r)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Del("X-ThingAtlas-Offline-Cache")
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(body); err != nil {
			log.Warn().Str("event", oplog.EventHTTPError).Str("error_type", oplog.ErrorType(err)).
				Msg("failed to write collection snapshot response")
		}
		return nil
	}
}

// HandleOfflineBackupKitCSV godoc
//
//	@Summary		Download an independent backup kit CSV
//	@Description	Returns the collection's readable entity CSV as an attachment snapshot at download time. It does not use the owner closure export window exception.
//	@Tags			Offline
//	@Produce		text/csv
//	@Param			collectionId	path		string					true	"Collection ID"
//	@Success		200				{file}		file					"CSV backup kit"
//	@Failure		400				{object}	validate.ErrorResponse	"Malformed request"
//	@Failure		401				{object}	validate.ErrorResponse	"Session is not verified"
//	@Failure		403				{object}	validate.ErrorResponse	"Collection access is temporarily suspended or finally lost"
//	@Failure		503				{object}	validate.ErrorResponse	"Backup kit is unavailable"
//	@Router			/v1/offline/collections/{collectionId}/backup-kit.csv [GET]
//	@Security		Bearer
func (ctrl *V1Controller) HandleOfflineBackupKitCSV() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		if auth.GID == uuid.Nil {
			return validate.NewRequestErrorCode(errors.New("invalid collection ID"), http.StatusBadRequest, OfflineCodeInvalidRequest)
		}

		body, err := ctrl.offlineBackupKitCSV(r.Context(), auth.GID, GetHBURL(r, &ctrl.config.Options, ctrl.url))
		if err != nil {
			oplog.Error(r.Context(), oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to build backup kit CSV")
			return validate.NewRequestErrorCode(errors.New("backup kit is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}

		timestamp := time.Now().UTC().Format("2006-01-02_15-04-05")
		filename := fmt.Sprintf("thingatlas-backup-kit_%s.csv", timestamp)
		allowSlowResponse(w, r)
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(body); err != nil {
			log.Warn().Str("event", oplog.EventHTTPError).Str("error_type", oplog.ErrorType(err)).
				Msg("failed to write backup kit CSV response")
		}
		return nil
	}
}

// HandleOfflineBackupKitZIP godoc
//
//	@Summary		Download an independent backup kit ZIP
//	@Description	Streams a ZIP containing inventory.csv, manifest.json and only the explicitly selected original attachments of the path collection. It creates no server-side archive row or job.
//	@Tags			Offline
//	@Accept			json
//	@Produce		application/zip
//	@Param			collectionId	path		string						true	"Collection ID"
//	@Param			payload			body		OfflineBackupKitSelection	true	"Explicit original attachment selection"
//	@Success		200				{file}		file						"ZIP backup kit"
//	@Failure		400				{object}	validate.ErrorResponse		"Malformed request"
//	@Failure		401				{object}	validate.ErrorResponse		"Session is not verified"
//	@Failure		403				{object}	validate.ErrorResponse		"Collection access is temporarily suspended or finally lost"
//	@Failure		404				{object}	validate.ErrorResponse		"A listed file is unavailable"
//	@Failure		422				{object}	validate.ErrorResponse		"Invalid backup kit selection"
//	@Failure		503				{object}	validate.ErrorResponse		"Backup kit is unavailable"
//	@Router			/v1/offline/collections/{collectionId}/backup-kit.zip [POST]
//	@Security		Bearer
func (ctrl *V1Controller) HandleOfflineBackupKitZIP() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		if auth.GID == uuid.Nil {
			return validate.NewRequestErrorCode(errors.New("invalid collection ID"), http.StatusBadRequest, OfflineCodeInvalidRequest)
		}

		ids, ok := decodeOfflineBackupKitSelection(w, r)
		if !ok {
			return validate.NewRequestErrorCode(errors.New("invalid backup kit selection"), http.StatusUnprocessableEntity, OfflineCodeInvalidRequest)
		}

		files, err := ctrl.resolveOfflineBackupKitFiles(r.Context(), auth.GID, ids)
		if err != nil {
			return err
		}

		if ctrl.config.Cloud.Enabled && ctrl.svc.Restore != nil {
			allowed, err := ctrl.svc.Restore.FilesAllowed(r.Context(), auth.GID)
			if err != nil {
				oplog.Error(r.Context(), oplog.EventHTTPError).
					Str("error_type", oplog.ErrorType(err)).
					Msg("failed to verify restore file gate for backup kit")
				return validate.NewRequestErrorCode(errors.New("backup kit is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
			}
			if !allowed {
				return validate.NewRequestErrorCode(errors.New("backup kit file is unavailable"), http.StatusNotFound, OfflineCodeFileUnavailable)
			}
		}

		csvBody, err := ctrl.offlineBackupKitCSV(r.Context(), auth.GID, GetHBURL(r, &ctrl.config.Options, ctrl.url))
		if err != nil {
			oplog.Error(r.Context(), oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to build backup kit CSV")
			return validate.NewRequestErrorCode(errors.New("backup kit is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}

		capturedAtTime := time.Now().UTC()
		capturedAt := capturedAtTime.Format(time.RFC3339)
		allowSlowResponse(w, r)
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf(
			`attachment; filename="thingatlas-backup-kit_%s.zip"`,
			capturedAtTime.Format("2006-01-02_15-04-05"),
		))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)

		out := io.Writer(&offlineBackupKitGuardWriter{
			w:        w,
			interval: AttachmentAccessCheckInterval,
			check: func() (time.Time, error) {
				return ctrl.offlineBackupKitStreamAccess(r, auth.GID)
			},
		})
		if err := writeOfflineBackupKitZip(r.Context(), out, ctrl.repo, capturedAtTime, capturedAt, auth.GID, csvBody, files); err != nil {
			oplog.Warn(r.Context(), oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("backup kit transfer stopped before completion")
			// The response has already started. Aborting the handler closes the
			// connection without a clean end of stream, so a browser never
			// presents the incomplete ZIP as a completed download.
			panic(http.ErrAbortHandler)
		}
		return nil
	}
}

func decodeOfflineBackupKitSelection(w http.ResponseWriter, r *http.Request) ([]uuid.UUID, bool) {
	var payload OfflineBackupKitSelection
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return nil, false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, false
	}
	if len(payload.AttachmentIDs) == 0 {
		return nil, false
	}

	ids := make([]uuid.UUID, 0, len(payload.AttachmentIDs))
	seen := make(map[uuid.UUID]struct{}, len(payload.AttachmentIDs))
	for _, raw := range payload.AttachmentIDs {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil {
			return nil, false
		}
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, true
}

func (ctrl *V1Controller) resolveOfflineBackupKitFiles(ctx context.Context, gid uuid.UUID, ids []uuid.UUID) ([]offlineBackupKitFile, error) {
	collectionPrefix := gid.String() + "/documents/"
	files := make([]offlineBackupKitFile, 0, len(ids))
	for _, id := range ids {
		att, err := ctrl.repo.Attachments.Get(ctx, gid, id)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, validate.NewRequestErrorCode(errors.New("invalid backup kit selection"), http.StatusUnprocessableEntity, OfflineCodeInvalidRequest)
			}
			oplog.Error(ctx, oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to read backup kit attachment")
			return nil, validate.NewRequestErrorCode(errors.New("backup kit is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}
		if att.Type == attachment.TypeThumbnail || att.MimeType == repo.MimeTypeLinkURL {
			return nil, validate.NewRequestErrorCode(errors.New("invalid backup kit selection"), http.StatusUnprocessableEntity, OfflineCodeInvalidRequest)
		}
		if att.Edges.Entity == nil || att.Path == "" || !strings.HasPrefix(att.Path, collectionPrefix) {
			return nil, validate.NewRequestErrorCode(errors.New("invalid backup kit selection"), http.StatusUnprocessableEntity, OfflineCodeInvalidRequest)
		}
		files = append(files, offlineBackupKitFile{
			attachmentID: att.ID,
			entityID:     att.Edges.Entity.ID,
			title:        att.Title,
			safeTitle:    offlineBackupKitSafeTitle(att.Title),
			mimeType:     att.MimeType,
			path:         att.Path,
		})
	}

	bucket, err := blob.OpenBucket(ctx, ctrl.repo.Attachments.GetConnString())
	if err != nil {
		oplog.Error(ctx, oplog.EventHTTPError).
			Str("error_type", oplog.ErrorType(err)).
			Msg("failed to open attachment bucket for backup kit")
		return nil, validate.NewRequestErrorCode(errors.New("backup kit is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
	}
	defer func() { _ = bucket.Close() }()

	for _, file := range files {
		reader, err := bucket.NewReader(ctx, ctrl.repo.Attachments.GetFullPath(file.path), nil)
		if err != nil {
			if gcerrors.Code(err) == gcerrors.NotFound {
				return nil, validate.NewRequestErrorCode(errors.New("backup kit file is unavailable"), http.StatusNotFound, OfflineCodeFileUnavailable)
			}
			oplog.Error(ctx, oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to open backup kit attachment")
			return nil, validate.NewRequestErrorCode(errors.New("backup kit is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}
		if err := reader.Close(); err != nil {
			oplog.Error(ctx, oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to close backup kit attachment")
			return nil, validate.NewRequestErrorCode(errors.New("backup kit is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}
	}
	return files, nil
}

func (ctrl *V1Controller) offlineBackupKitCSV(ctx context.Context, gid uuid.UUID, hbURL string) ([]byte, error) {
	rows, err := ctrl.svc.Entities.ExportCSV(ctx, gid, hbURL)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	if err := writer.WriteAll(rows); err != nil {
		return nil, err
	}
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (ctrl *V1Controller) offlineBackupKitStreamAccess(r *http.Request, gid uuid.UUID) (time.Time, error) {
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), attachmentAccessCheckTimeout)
	defer cancel()
	check := services.NewContext(r.Context())
	check.Context = checkCtx
	check.GID = gid
	if err := ctrl.svc.Group.OfflineCollectionAccess(check, gid, ctrl.config.Cloud.Enabled); err != nil {
		return time.Time{}, err
	}
	return ctrl.streamAccessErrorFor(r, gid, repo.AppKeyAccessRead)
}

type offlineBackupKitGuardWriter struct {
	w        http.ResponseWriter
	check    func() (time.Time, error)
	interval time.Duration
	last     time.Time
	next     time.Time
}

func (g *offlineBackupKitGuardWriter) Write(p []byte) (int, error) {
	now := time.Now()
	if g.last.IsZero() || now.Sub(g.last) >= g.interval || (!g.next.IsZero() && !now.Before(g.next)) {
		next, err := g.check()
		if err != nil {
			return 0, err
		}
		g.next = next
		g.last = now
	}
	return g.w.Write(p)
}

func writeOfflineBackupKitZip(
	ctx context.Context,
	out io.Writer,
	repos *repo.AllRepos,
	capturedAtTime time.Time,
	capturedAt string,
	gid uuid.UUID,
	csvBody []byte,
	files []offlineBackupKitFile,
) error {
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	if err != nil {
		return err
	}
	defer func() { _ = bucket.Close() }()

	zw := zip.NewWriter(out)
	createEntry := func(name string) (io.Writer, error) {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.Modified = capturedAtTime
		return zw.CreateHeader(header)
	}

	csvEntry, err := createEntry("inventory.csv")
	if err != nil {
		return err
	}
	if _, err := csvEntry.Write(csvBody); err != nil {
		return err
	}

	manifestFiles := make([]offlineBackupKitManifestFile, 0, len(files))
	for _, file := range files {
		entryPath := "attachments/" + file.attachmentID.String() + "/" + file.safeTitle
		entry, err := createEntry(entryPath)
		if err != nil {
			return err
		}
		reader, err := bucket.NewReader(ctx, repos.Attachments.GetFullPath(file.path), nil)
		if err != nil {
			return err
		}
		written, copyErr := io.Copy(entry, reader)
		closeErr := reader.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		manifestFiles = append(manifestFiles, offlineBackupKitManifestFile{
			AttachmentID: file.attachmentID,
			EntityID:     file.entityID,
			Title:        file.title,
			MimeType:     file.mimeType,
			SizeBytes:    written,
			Path:         entryPath,
		})
	}

	manifestBody, err := json.Marshal(offlineBackupKitManifest{
		ContractVersion: 1,
		CollectionID:    gid,
		CapturedAt:      capturedAt,
		CSVFile:         "inventory.csv",
		Files:           manifestFiles,
	})
	if err != nil {
		return err
	}
	manifestEntry, err := createEntry("manifest.json")
	if err != nil {
		return err
	}
	if _, err := manifestEntry.Write(manifestBody); err != nil {
		return err
	}
	return zw.Close()
}

// offlineBackupKitSafeTitle turns an attachment title into one safe UTF-8 path
// component. It keeps readable Unicode names, removes separators and control
// characters, and eliminates ".." so a title can never traverse the ZIP tree.
func offlineBackupKitSafeTitle(title string) string {
	title = strings.ToValidUTF8(title, "_")
	title = strings.ReplaceAll(title, "\\", "/")
	if index := strings.LastIndex(title, "/"); index >= 0 {
		title = title[index+1:]
	}
	var b strings.Builder
	for _, r := range title {
		switch {
		case r == 0 || unicode.IsControl(r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	name := b.String()
	for strings.Contains(name, "..") {
		name = strings.ReplaceAll(name, "..", ".")
	}
	name = strings.Trim(name, " .")
	if len(name) > 180 {
		runes := []rune(name)
		for len(string(runes)) > 180 {
			runes = runes[:len(runes)-1]
		}
		name = strings.Trim(string(runes), " .")
	}
	if name == "" || name == "." || name == ".." {
		return "attachment"
	}
	return name
}
