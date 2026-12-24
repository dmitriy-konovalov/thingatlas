package v1

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"gocloud.dev/blob"
	"gocloud.dev/gcerrors"

	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/adapters"
)

// exportQueueRetryAfterSeconds tells clients how long to wait before retrying
// a request that found the export queue full.
const exportQueueRetryAfterSeconds = "60"

// importCleanupTimeout bounds the best-effort removal of a staged import blob
// after a failed upload. A fresh context keeps cleanup working when the client
// disconnected and canceled the request context.
const importCleanupTimeout = 30 * time.Second

// importFilePart returns the multipart "file" part from a streaming multipart
// reader, skipping any other fields. It returns (nil, nil) when the field is
// absent.
func importFilePart(mr *multipart.Reader) (*multipart.Part, error) {
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if part.FormName() == "file" {
			return part, nil
		}
		_ = part.Close()
	}
}

// uploadWriteError marks a failure from the staging blob writer so the import
// handler can keep storage failures as 500 instead of reporting them as a
// malformed multipart body.
type uploadWriteError struct {
	err error
}

func (e *uploadWriteError) Error() string { return e.err.Error() }

func (e *uploadWriteError) Unwrap() error { return e.err }

// uploadWriter forwards writes to the blob writer and labels write failures
// with uploadWriteError. It deliberately does not implement io.ReaderFrom so
// io.Copy keeps the source and destination errors distinguishable.
type uploadWriter struct {
	w io.Writer
}

func (u *uploadWriter) Write(p []byte) (int, error) {
	n, err := u.w.Write(p)
	if err != nil {
		return n, &uploadWriteError{err: err}
	}
	if n != len(p) {
		return n, &uploadWriteError{err: io.ErrShortWrite}
	}
	return n, nil
}

// HandleExportsList godoc
//
//	@Summary		List Collection Exports
//	@Description	Returns export job rows for the caller's group, newest first.
//	@Tags			Group
//	@Produce		json
//	@Success		200	{object}	Results[repo.ExportOut]
//	@Router			/v1/group/exports [GET]
//	@Security		Bearer
func (ctrl *V1Controller) HandleExportsList() errchain.HandlerFunc {
	fn := func(r *http.Request) (Results[repo.ExportOut], error) {
		ctx := services.NewContext(r.Context())
		rows, err := ctrl.repo.Exports.ListByGroup(ctx, ctx.GID)
		if err != nil {
			return Results[repo.ExportOut]{}, err
		}
		return WrapResults(rows), nil
	}

	return adapters.Command(fn, http.StatusOK)
}

// HandleExportsCreate godoc
//
//	@Summary		Start a Collection Export
//	@Description	Creates a pending export row and enqueues the build job. Poll the listing endpoint or watch the WebSocket for completion.
//	@Tags			Group
//	@Produce		json
//	@Success		202	{object}	repo.ExportOut
//	@Failure		409	{object}	validate.ErrorResponse	"An export is already pending or running for this collection"
//	@Failure		410	{object}	validate.ErrorResponse	"The collection closure export window has ended"
//	@Failure		429	{object}	validate.ErrorResponse	"The export queue is full; retry after existing jobs finish"
//	@Header			429	{string}	Retry-After				"60"
//	@Router			/v1/group/exports [POST]
//	@Security		Bearer
func (ctrl *V1Controller) HandleExportsCreate() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := services.NewContext(r.Context())
		out, err := ctrl.svc.Exports.Enqueue(ctx, ctx.GID)
		if err != nil {
			switch {
			case errors.Is(err, services.ErrExportInProgress):
				return validate.NewRequestError(err, http.StatusConflict)
			case errors.Is(err, services.ErrExportQueueFull):
				w.Header().Set("Retry-After", exportQueueRetryAfterSeconds)
				return validate.NewRequestError(err, http.StatusTooManyRequests)
			case errors.Is(err, services.ErrExportWindowEnded):
				return validate.NewRequestError(err, http.StatusGone)
			case errors.Is(err, services.ErrRestoreWritesClosed):
				return validate.NewRequestError(err, http.StatusServiceUnavailable)
			default:
				log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("failed to enqueue export")
				return validate.NewRequestError(err, http.StatusInternalServerError)
			}
		}
		return server.JSON(w, http.StatusAccepted, out)
	}
}

// HandleExportGet godoc
//
//	@Summary	Get an Export
//	@Tags		Group
//	@Produce	json
//	@Param		id	path		string	true	"Export ID"
//	@Success	200	{object}	repo.ExportOut
//	@Router		/v1/group/exports/{id} [GET]
//	@Security	Bearer
func (ctrl *V1Controller) HandleExportGet() errchain.HandlerFunc {
	fn := func(r *http.Request, id uuid.UUID) (repo.ExportOut, error) {
		ctx := services.NewContext(r.Context())
		return ctrl.repo.Exports.Get(ctx, ctx.GID, id)
	}

	return adapters.CommandID("id", fn, http.StatusOK)
}

// HandleExportDownload godoc
//
//	@Summary	Download an Export Artifact
//	@Tags		Group
//	@Produce	application/zip,application/json
//	@Param		id	path		string	true	"Export ID"
//	@Success	200	{file}		file
//	@Failure	410	{object}	validate.ErrorResponse
//	@Router		/v1/group/exports/{id}/download [GET]
//	@Security	Bearer
func (ctrl *V1Controller) HandleExportDownload() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := services.NewContext(r.Context())
		id, err := ctrl.routeID(r)
		if err != nil {
			return err
		}
		out, err := ctrl.repo.Exports.Get(ctx, ctx.GID, id)
		if err != nil {
			if ent.IsNotFound(err) {
				return validate.NewRequestError(err, http.StatusNotFound)
			}
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		open, err := ctrl.svc.Exports.ExportWindowOpen(ctx, ctx.GID)
		if err != nil {
			return err
		}
		if !open {
			return validate.NewRequestError(services.ErrExportWindowEnded, http.StatusGone)
		}
		if out.Status != "completed" || out.ArtifactPath == "" {
			return validate.NewRequestError(errors.New("export not ready"), http.StatusConflict)
		}
		// Cleanup runs periodically; enforce the retention window on the
		// download path too so an archive is never served after it expires.
		if exportArtifactExpired(out.CreatedAt) {
			return validate.NewRequestError(errors.New("export has expired"), http.StatusGone)
		}
		// Defence in depth: refuse to stream anything that doesn't live under the
		// caller's group prefix. The repo Get above already enforces ownership;
		// this catches a stale row whose artifact_path was tampered with.
		expectedPrefix := ctx.GID.String() + "/exports/"
		if !strings.HasPrefix(out.ArtifactPath, expectedPrefix) {
			return validate.NewRequestError(errors.New("artifact outside group prefix"), http.StatusForbidden)
		}

		bucket, err := blob.OpenBucket(r.Context(), ctrl.repo.Attachments.GetConnString())
		if err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("export download: open bucket")
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		defer func() { _ = bucket.Close() }()

		reader, err := bucket.NewReader(r.Context(), ctrl.repo.Attachments.GetFullPath(out.ArtifactPath), nil)
		if err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("export download: open reader")
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		defer func() { _ = reader.Close() }()

		// Backups routinely run to hundreds of megabytes and take far longer than
		// the default 10s write timeout to stream. Content-Length is set from the
		// recorded artifact size, so a deadline cut mid-copy leaves the browser
		// with a short read it reports as a failed download.
		allowSlowResponse(w, r)

		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition",
			fmt.Sprintf(`attachment; filename="homebox-export-%s.zip"`, out.ID.String()))
		w.Header().Set("Content-Length", fmt.Sprintf("%d", out.SizeBytes))
		w.WriteHeader(http.StatusOK)
		var content io.Reader = reader
		if ctrl.config.Cloud.Enabled {
			content = &guardedReader{
				reader:   reader,
				interval: AttachmentAccessCheckInterval,
				check: func() (time.Time, error) {
					next, err := ctrl.streamAccessError(r, ctx.GID)
					if err != nil {
						oplog.Warn(r.Context(), oplog.EventBackgroundExport).Str("code", "download_stopped").
							Str("error_type", oplog.ErrorType(err)).Stringer("export_id", out.ID).
							Msg("export download stopped after access closed")
						return time.Time{}, err
					}
					return next, nil
				},
			}
		}
		_, err = io.Copy(w, content)
		return err
	}
}

// exportArtifactExpired reports whether an archive has reached the end of the
// collection export retention window.
func exportArtifactExpired(createdAt time.Time) bool {
	return !time.Now().Before(createdAt.Add(services.CollectionExportRetention))
}

// HandleExportDelete godoc
//
//	@Summary		Delete an Export
//	@Description	Deletes the export row and its blob artifact.
//	@Tags			Group
//	@Param			id	path	string	true	"Export ID"
//	@Success		204
//	@Router			/v1/group/exports/{id} [DELETE]
//	@Security		Bearer
func (ctrl *V1Controller) HandleExportDelete() errchain.HandlerFunc {
	fn := func(r *http.Request, id uuid.UUID) (any, error) {
		ctx := services.NewContext(r.Context())
		out, err := ctrl.repo.Exports.Get(ctx, ctx.GID, id)
		if err != nil {
			// Idempotent: a missing row is already in the desired state.
			// Swallow here so the adapter writes 204 instead of letting the
			// error middleware translate ent.IsNotFound into a 404.
			if ent.IsNotFound(err) {
				return nil, nil
			}
			return nil, err
		}
		if out.ArtifactPath != "" {
			// Defence in depth: only touch blobs that live under the caller's
			// group prefix. The repo Get above already enforces ownership; this
			// catches a stale row whose artifact_path was tampered with, and
			// path.Clean collapses any traversal segments before the prefix
			// check so "<gid>/exports/../../other" can't slip through.
			cleanPath := path.Clean(out.ArtifactPath)
			expectedPrefix := ctx.GID.String() + "/exports/"
			if strings.HasPrefix(cleanPath, expectedPrefix) {
				bucket, err := blob.OpenBucket(r.Context(), ctrl.repo.Attachments.GetConnString())
				if err == nil {
					_ = bucket.Delete(r.Context(), ctrl.repo.Attachments.GetFullPath(cleanPath))
					_ = bucket.Close()
				}
			}
		}
		if _, err := ctrl.repo.Exports.Delete(ctx, ctx.GID, id); err != nil {
			return nil, err
		}
		return nil, nil
	}

	return adapters.CommandID("id", fn, http.StatusNoContent)
}

// collectionImportQuery holds the optional query parameters for an archive
// import. DecodeQuery validates bool syntax so a typo cannot silently fall
// back to the default ID-regenerating mode.
type collectionImportQuery struct {
	PreserveIDs bool `schema:"preserveIds"`
}

// HandleCollectionImport godoc
//
//	@Summary		Import a Collection Zip
//	@Description	Uploads a collection-export zip and enqueues the import job. The destination group must be empty. Returns the tracked import row so clients can poll for progress.
//	@Tags			Group
//	@Accept			multipart/form-data
//	@Produce		json
//	@Param			file		formData	file	true	"Export zip"
//	@Param			preserveIds	query		bool	false	"Preserve original record IDs from the archive"
//	@Success		202			{object}	repo.ExportOut
//	@Router			/v1/group/import [POST]
//	@Security		Bearer
func (ctrl *V1Controller) HandleCollectionImport() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		allowSlowUpload(w, r)

		if ctrl.isDemo {
			return validate.NewRequestError(errors.New("import is not allowed in demo mode"), http.StatusForbidden)
		}

		query, err := adapters.DecodeQuery[collectionImportQuery](r)
		if err != nil {
			return validate.NewRequestError(err, http.StatusBadRequest)
		}
		preserveIDs := query.PreserveIDs
		ctx := services.NewContext(r.Context())

		isOwner, err := ctrl.repo.Groups.IsOwnerOf(ctx, ctx.UID, ctx.GID)
		if err != nil {
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		if !isOwner {
			return validate.NewRequestError(errors.New("only group owners can import"), http.StatusForbidden)
		}

		// Precondition: no items yet. Default seeded locations/tags are fine —
		// the worker wipes them as part of the restore. Front-loading the
		// check here gives instant 409 feedback for clearly-bad attempts.
		ready, err := ctrl.svc.Exports.IsGroupReadyForImport(r.Context(), ctx.GID)
		if err != nil {
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		if !ready {
			return validate.NewRequestError(
				errors.New("import requires a collection with no user-created items, tags, templates, notifiers, or custom types"),
				http.StatusConflict)
		}

		// Stream the file part directly into the staging blob. The
		// path-aware body middleware already caps the request at
		// Web.MaxImportSize + 1 MiB, and avoiding ParseMultipartForm keeps the
		// archive from being copied to a temporary file first. A
		// MaxBytesError surfaces as 413 from multipartFormError.
		mr, err := r.MultipartReader()
		if err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("import: open multipart reader")
			return multipartFormError(err)
		}
		file, err := importFilePart(mr)
		if err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("import: read multipart file")
			return multipartFormError(err)
		}
		if file == nil {
			return validate.NewRequestError(errors.New("missing file part"), http.StatusBadRequest)
		}
		defer func() { _ = file.Close() }()

		// Stage to {gid}/imports/{uuid}.zip in blob storage. Using the gid
		// prefix makes it impossible for one tenant's uploads to collide with
		// another's, and the worker enforces the same prefix as a safety net.
		uploadID := uuid.New()
		uploadKey := fmt.Sprintf("%s/imports/%s.zip", ctx.GID.String(), uploadID.String())
		fullKey := ctrl.repo.Attachments.GetFullPath(uploadKey)

		bucket, err := blob.OpenBucket(r.Context(), ctrl.repo.Attachments.GetConnString())
		if err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("import: open bucket")
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		defer func() { _ = bucket.Close() }()

		writeCtx, cancelWrite := context.WithCancel(r.Context())
		defer cancelWrite()

		bw, err := bucket.NewWriter(writeCtx, fullKey,
			&blob.WriterOptions{ContentType: "application/zip"})
		if err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("import: open writer")
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}

		writerClosed := false
		staged := false
		defer func() {
			if staged {
				return
			}
			// Cancel before aborting/removing the archive so a failed Close or
			// an in-flight driver write cannot race the cleanup delete.
			cancelWrite()
			if !writerClosed {
				writerClosed = true
				// Canceled context makes drivers abort the temporary write
				// instead of committing a partial archive.
				_ = bw.Close()
			}
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), importCleanupTimeout)
			defer cancel()
			if err := bucket.Delete(cleanupCtx, fullKey); err != nil && gcerrors.Code(err) != gcerrors.NotFound {
				log.Warn().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("import: failed to remove staged upload")
			}
		}()

		// io.Copy returns the staged byte count; we record it on the import
		// row so the UI can render "X MB queued" before the worker starts.
		uploadSize, err := io.Copy(&uploadWriter{w: bw}, file)
		if err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("import: stream upload")
			var writeErr *uploadWriteError
			if errors.As(err, &writeErr) {
				return validate.NewRequestError(writeErr.Unwrap(), http.StatusInternalServerError)
			}
			return multipartFormError(err)
		}
		writerClosed = true
		if err := bw.Close(); err != nil {
			log.Error().Str("event", oplog.EventBackgroundExport).Str("error_type", oplog.ErrorType(err)).Msg("import: close writer")
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}

		row, err := ctrl.svc.Exports.EnqueueImport(r.Context(), ctx.GID, ctx.UID, uploadKey, uploadSize, preserveIDs)
		if err != nil {
			// The deferred cleanup removes the staged upload if enqueue fails.
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		staged = true

		return server.JSON(w, http.StatusAccepted, row)
	}
}
