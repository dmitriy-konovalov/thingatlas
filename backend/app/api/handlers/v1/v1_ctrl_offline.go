package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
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
	OfflineCodeWritePaused          = "write_paused"

	offlineCodePersonalDataConsentRequired    = "personal_data_consent_required"
	offlineCodePersonalDataConsentUnavailable = "personal_data_consent_unavailable"
)

// OfflineBackupKitSelection is the request body of the ZIP backup kit. The IDs
// must be original blob-backed attachments of the path collection.
type OfflineBackupKitSelection struct {
	AttachmentIDs []string `json:"attachmentIds"`
}

type offlineCommandEnvelopeContextKey struct{}

// WithOfflineCommandEnvelope stores the shape-validated command envelope for
// the command handler. The API middleware validates the raw request once so a
// malformed body is refused before session or collection checks.
func WithOfflineCommandEnvelope(ctx context.Context, envelope repo.OfflineCommandEnvelope) context.Context {
	return context.WithValue(ctx, offlineCommandEnvelopeContextKey{}, envelope)
}

// OfflineCommandEnvelopeFromContext returns the validated command envelope.
func OfflineCommandEnvelopeFromContext(ctx context.Context) (repo.OfflineCommandEnvelope, bool) {
	envelope, ok := ctx.Value(offlineCommandEnvelopeContextKey{}).(repo.OfflineCommandEnvelope)
	return envelope, ok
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

		snapshot, err := ctrl.svc.Group.OfflineSnapshot(auth, ctrl.config.Cloud.Enabled)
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

// HandleOfflineCollectionCommand godoc
//
//	@Summary		Submit one offline collection command
//	@Description	Applies one durable v1 domain command atomically with its replay receipt. The same command ID and canonical content returns the recorded result; different content is refused.
//	@Tags			Offline
//	@Accept			json
//	@Produce		json
//	@Param			collectionId	path		string						true	"Collection ID"
//	@Param			payload			body		repo.OfflineCommandEnvelope	true	"Command envelope"
//	@Success		200				{object}	repo.OfflineCommandResult
//	@Failure		400				{object}	validate.ErrorResponse		"Malformed command"
//	@Failure		401				{object}	validate.ErrorResponse		"Session is not verified"
//	@Failure		403				{object}	validate.ErrorResponse		"Collection access is temporarily suspended or finally lost"
//	@Failure		409				{object}	repo.OfflineCommandResult	"Conflict, rejection, unknown outcome or changed membership"
//	@Failure		503				{object}	validate.ErrorResponse		"Collection writes are closed during restore, or snapshot is unavailable"
//	@Router			/v1/offline/collections/{collectionId}/commands [POST]
//	@Security		Bearer
func (ctrl *V1Controller) HandleOfflineCollectionCommand() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		if auth.GID == uuid.Nil {
			return validate.NewRequestErrorCode(errors.New("invalid collection ID"), http.StatusBadRequest, OfflineCodeInvalidRequest)
		}
		envelope, ok := OfflineCommandEnvelopeFromContext(r.Context())
		if !ok || envelope.CollectionID != auth.GID {
			return validate.NewRequestErrorCode(errors.New("invalid offline request"), http.StatusBadRequest, OfflineCodeInvalidRequest)
		}

		response, err := ctrl.svc.Group.OfflineCommand(auth, ctrl.config.Cloud.Enabled, envelope)
		return ctrl.respondOfflineCommand(w, r, envelope, response, err)
	}
}

// HandleOfflineCollectionAttachmentCommand godoc
//
//	@Summary		Submit one offline attachment upload command
//	@Description	Accepts one attachment.createFile command as multipart/form-data with a command envelope part and exact file bytes. The file is staged and verified before the attachment row and replay receipt commit atomically.
//	@Tags			Offline
//	@Accept			multipart/form-data
//	@Produce		json
//	@Param			collectionId	path		string	true	"Collection ID"
//	@Param			command			formData	file	true	"Command envelope JSON part"
//	@Param			file			formData	file	true	"Exact attachment file bytes"
//	@Success		200				{object}	repo.OfflineCommandResult
//	@Failure		400				{object}	validate.ErrorResponse		"Malformed request"
//	@Failure		401				{object}	validate.ErrorResponse		"Session is not verified"
//	@Failure		403				{object}	validate.ErrorResponse		"Collection access is temporarily suspended or finally lost"
//	@Failure		409				{object}	repo.OfflineCommandResult	"Conflict, rejection, unknown outcome or changed membership"
//	@Failure		413				{object}	validate.ErrorResponse		"Upload exceeds the configured size limit"
//	@Failure		503				{object}	validate.ErrorResponse		"Collection writes are closed during restore, or snapshot is unavailable"
//	@Router			/v1/offline/collections/{collectionId}/attachments [POST]
//	@Security		Bearer
func (ctrl *V1Controller) HandleOfflineCollectionAttachmentCommand() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		allowSlowUpload(w, r)
		auth := services.NewContext(r.Context())
		if auth.GID == uuid.Nil {
			return validate.NewRequestErrorCode(errors.New("invalid collection ID"), http.StatusBadRequest, OfflineCodeInvalidRequest)
		}
		maxFileBytes := offlineAttachmentMaxFileBytes(ctrl.maxUploadSize)
		if maxUploadBytes := OfflineAttachmentMaxBodyBytes(ctrl.maxUploadSize); maxUploadBytes > 0 {
			r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
		}

		invalidRequest := func() error {
			return validate.NewRequestErrorCode(
				errors.New("invalid offline attachment request"),
				http.StatusBadRequest,
				OfflineCodeInvalidRequest,
			)
		}
		tooLarge := func() error {
			return validate.NewRequestErrorCode(
				errors.New("uploaded file exceeds the size limit"),
				http.StatusRequestEntityTooLarge,
				OfflineCodeInvalidRequest,
			)
		}
		parseCommand := func(part *multipart.Part) (repo.OfflineCommandEnvelope, error) {
			raw, readErr := io.ReadAll(io.LimitReader(part, repo.OfflineCommandMaxBodyBytes+1))
			_ = part.Close()
			if readErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(readErr, &maxBytesErr) {
					return repo.OfflineCommandEnvelope{}, tooLarge()
				}
				return repo.OfflineCommandEnvelope{}, invalidRequest()
			}
			if len(raw) == 0 || len(raw) > repo.OfflineCommandMaxBodyBytes {
				return repo.OfflineCommandEnvelope{}, invalidRequest()
			}
			envelope, parseErr := repo.ParseOfflineCommandEnvelope(raw)
			if parseErr != nil || envelope.CollectionID != auth.GID || envelope.Type != "attachment.createFile" {
				return repo.OfflineCommandEnvelope{}, invalidRequest()
			}
			return envelope, nil
		}
		runUpload := func(envelope repo.OfflineCommandEnvelope, content io.Reader) error {
			response, uploadErr := ctrl.svc.Group.OfflineAttachmentUpload(
				auth, ctrl.config.Cloud.Enabled, envelope, content, maxFileBytes,
			)
			if uploadErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.Is(uploadErr, repo.ErrOfflineUploadTooLarge) || errors.As(uploadErr, &maxBytesErr) {
					return tooLarge()
				}
				if errors.Is(uploadErr, repo.ErrOfflineUploadIncomplete) {
					return invalidRequest()
				}
			}
			return ctrl.respondOfflineCommand(w, r, envelope, response, uploadErr)
		}

		multipartReader, err := r.MultipartReader()
		if err != nil {
			return invalidRequest()
		}
		firstPart, err := multipartReader.NextPart()
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				return tooLarge()
			}
			return invalidRequest()
		}

		if firstPart.FormName() == "command" {
			envelope, parseErr := parseCommand(firstPart)
			if parseErr != nil {
				return parseErr
			}
			filePart, nextErr := multipartReader.NextPart()
			if errors.Is(nextErr, io.EOF) {
				// Receipt replay can return the recorded result without the
				// file part; a new command without a file is rejected by the
				// service after the receipt lookup, without staging anything.
				return runUpload(envelope, nil)
			}
			if nextErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(nextErr, &maxBytesErr) {
					return tooLarge()
				}
				return invalidRequest()
			}
			if filePart.FormName() != "file" {
				_ = filePart.Close()
				return invalidRequest()
			}
			defer func() { _ = filePart.Close() }()
			content := &offlineMultipartFileReader{part: filePart, reader: multipartReader}
			return runUpload(envelope, content)
		}
		if firstPart.FormName() != "file" {
			_ = firstPart.Close()
			return invalidRequest()
		}

		// A file part before the command part is buffered to a private request
		// temporary file while the command part is found; gate and receipt
		// checks still happen in the service before staging.
		tempFile, tempErr := os.CreateTemp("", "thingatlas-offline-upload-*")
		if tempErr != nil {
			_ = firstPart.Close()
			return validate.NewRequestError(errors.New("upload temporary storage is unavailable"), http.StatusInternalServerError)
		}
		tempPath := tempFile.Name()
		defer func() {
			_ = tempFile.Close()
			_ = os.Remove(tempPath)
		}()
		var copySource io.Reader = firstPart
		if maxFileBytes > 0 {
			copySource = io.LimitReader(firstPart, maxFileBytes+1)
		}
		written, copyErr := io.Copy(tempFile, copySource)
		_ = firstPart.Close()
		if copyErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(copyErr, &maxBytesErr) {
				return tooLarge()
			}
			return invalidRequest()
		}
		if maxFileBytes > 0 && written > maxFileBytes {
			return tooLarge()
		}
		commandPart, nextErr := multipartReader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			return invalidRequest()
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				return tooLarge()
			}
			return invalidRequest()
		}
		if commandPart.FormName() != "command" {
			_ = commandPart.Close()
			return invalidRequest()
		}
		envelope, parseErr := parseCommand(commandPart)
		if parseErr != nil {
			return parseErr
		}
		if extraPart, extraErr := multipartReader.NextPart(); !errors.Is(extraErr, io.EOF) {
			if extraPart != nil {
				_ = extraPart.Close()
			}
			if extraErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(extraErr, &maxBytesErr) {
					return tooLarge()
				}
			}
			return invalidRequest()
		}
		if _, seekErr := tempFile.Seek(0, io.SeekStart); seekErr != nil {
			return validate.NewRequestError(errors.New("upload temporary storage is unavailable"), http.StatusInternalServerError)
		}
		return runUpload(envelope, tempFile)
	}
}

// offlineMultipartFileReader streams the file part and verifies that no extra
// multipart parts follow it before the command transaction can begin.
type offlineMultipartFileReader struct {
	part    *multipart.Part
	reader  *multipart.Reader
	checked bool
}

func (r *offlineMultipartFileReader) Read(p []byte) (int, error) {
	n, err := r.part.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, err
	}
	if n > 0 {
		return n, nil
	}
	if r.checked {
		return 0, io.EOF
	}
	r.checked = true
	next, nextErr := r.reader.NextPart()
	if errors.Is(nextErr, io.EOF) {
		return 0, io.EOF
	}
	if nextErr != nil {
		return 0, nextErr
	}
	_ = next.Close()
	return 0, errors.New("unexpected multipart part")
}

// OfflineAttachmentMaxBodyBytes is the multipart body cap for the offline
// attachment route, including its overhead allowance.
func OfflineAttachmentMaxBodyBytes(maxUploadSizeMB int64) int64 {
	if maxUploadSizeMB <= 0 {
		return 0
	}
	return (maxUploadSizeMB + 1) << 20
}

func offlineAttachmentMaxFileBytes(maxUploadSizeMB int64) int64 {
	if maxUploadSizeMB <= 0 {
		return 0
	}
	return maxUploadSizeMB << 20
}

func offlineAttachmentTooLargeError() error {
	return validate.NewRequestErrorCode(
		errors.New("uploaded file exceeds the size limit"),
		http.StatusRequestEntityTooLarge,
		OfflineCodeInvalidRequest,
	)
}

func (ctrl *V1Controller) respondOfflineCommand(
	w http.ResponseWriter,
	r *http.Request,
	envelope repo.OfflineCommandEnvelope,
	response repo.OfflineCommandResponse,
	err error,
) error {
	status := "outcome_unknown"
	var body []byte
	switch {
	case err == nil:
		status = response.Status
		body = response.Body
	case errors.Is(err, services.ErrOfflineEpochClosed):
		var marshalErr error
		body, marshalErr = json.Marshal(repo.OfflineCommandEpochClosedResult(envelope))
		if marshalErr != nil {
			return validate.NewRequestErrorCode(
				errors.New("collection snapshot is unavailable"),
				http.StatusServiceUnavailable,
				OfflineCodeSnapshotUnavailable,
			)
		}
	case errors.Is(err, services.ErrOfflineWritePaused):
		return validate.NewRequestErrorCode(
			errors.New("collection writes are closed until restore reconciliation"),
			http.StatusServiceUnavailable,
			OfflineCodeWritePaused,
		)
	case errors.Is(err, repo.ErrOfflineCollectionAccessLost), errors.Is(err, services.ErrOfflineCollectionAccessLost):
		return validate.NewRequestErrorCode(
			errors.New("collection access is unavailable"),
			http.StatusForbidden,
			OfflineCodeCollectionAccessLost,
		)
	case errors.Is(err, services.ErrOfflineCollectionSuspended):
		return validate.NewRequestErrorCode(
			errors.New("collection access is temporarily suspended"),
			http.StatusForbidden,
			OfflineCodeCollectionSuspended,
		)
	case errors.Is(err, services.ErrOfflineSessionUnverified):
		return validate.NewRequestErrorCode(
			errors.New("session is not verified"),
			http.StatusUnauthorized,
			OfflineCodeSessionUnverified,
		)
	case errors.Is(err, services.ErrOfflinePersonalDataConsentRequired):
		w.Header().Set("X-ThingAtlas-Consent-URL", ctrl.config.Cloud.PersonalDataConsentURL)
		return validate.NewRequestErrorCode(
			errors.New("repeat personal-data consent is required"),
			http.StatusForbidden,
			offlineCodePersonalDataConsentRequired,
		)
	case errors.Is(err, services.ErrOfflinePersonalDataConsentUnavailable):
		w.Header().Set("X-ThingAtlas-Consent-URL", ctrl.config.Cloud.PersonalDataConsentURL)
		return validate.NewRequestErrorCode(
			errors.New("personal-data consent status is unavailable"),
			http.StatusForbidden,
			offlineCodePersonalDataConsentUnavailable,
		)
	default:
		oplog.Error(r.Context(), oplog.EventHTTPError).
			Str("error_type", oplog.ErrorType(err)).
			Msg("failed to apply offline collection command")
		return validate.NewRequestErrorCode(
			errors.New("collection snapshot is unavailable"),
			http.StatusServiceUnavailable,
			OfflineCodeSnapshotUnavailable,
		)
	}

	httpStatus := http.StatusConflict
	if status == "applied" || status == "unchanged" {
		httpStatus = http.StatusOK
	}
	allowSlowResponse(w, r)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Del("X-ThingAtlas-Offline-Cache")
	w.WriteHeader(httpStatus)
	if _, writeErr := w.Write(body); writeErr != nil {
		log.Warn().Str("event", oplog.EventHTTPError).Str("error_type", oplog.ErrorType(writeErr)).
			Msg("failed to write offline command response")
	}
	return nil
}

// HandleOfflineCollectionFile godoc
//
//	@Summary		Download one offline collection file
//	@Description	Streams the exact bytes of one original attachment or derived thumbnail listed in the collection snapshot metadata. External links are never redirected or fetched.
//	@Tags			Offline
//	@Produce		*/*
//	@Param			collectionId	path		string	true	"Collection ID"
//	@Param			fileId			path		string	true	"Attachment or thumbnail ID"
//	@Success		200				{file}		file
//	@Failure		400				{object}	validate.ErrorResponse	"Malformed request"
//	@Failure		401				{object}	validate.ErrorResponse	"Session is not verified"
//	@Failure		403				{object}	validate.ErrorResponse	"Collection access is temporarily suspended or finally lost"
//	@Failure		404				{object}	validate.ErrorResponse	"File is unavailable"
//	@Failure		503				{object}	validate.ErrorResponse	"File storage is unavailable"
//	@Router			/v1/offline/collections/{collectionId}/files/{fileId} [GET]
//	@Security		Bearer
func (ctrl *V1Controller) HandleOfflineCollectionFile() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		if auth.GID == uuid.Nil {
			return validate.NewRequestErrorCode(errors.New("invalid collection ID"), http.StatusBadRequest, OfflineCodeInvalidRequest)
		}
		fileID, err := ctrl.routeUUID(r, "fileId")
		if err != nil {
			return err
		}

		doc, err := ctrl.svc.Entities.OfflineFile(r.Context(), auth.GID, fileID)
		if err != nil {
			if errors.Is(err, services.ErrOfflineFileUnavailable) {
				return validate.NewRequestErrorCode(errors.New("file is unavailable"), http.StatusNotFound, OfflineCodeFileUnavailable)
			}
			oplog.Error(r.Context(), oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to resolve offline collection file")
			return validate.NewRequestErrorCode(errors.New("collection snapshot is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}

		if ctrl.config.Cloud.Enabled && ctrl.svc.Restore != nil {
			allowed, err := ctrl.svc.Restore.FilesAllowed(r.Context(), auth.GID)
			if err != nil {
				oplog.Error(r.Context(), oplog.EventHTTPError).
					Str("error_type", oplog.ErrorType(err)).
					Msg("failed to verify restore file gate for offline file")
				return validate.NewRequestErrorCode(errors.New("collection snapshot is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
			}
			if !allowed {
				return validate.NewRequestErrorCode(errors.New("file is unavailable"), http.StatusNotFound, OfflineCodeFileUnavailable)
			}
		}

		ctx := r.Context()
		bucket, err := blob.OpenBucket(ctx, ctrl.repo.Attachments.GetConnString())
		if err != nil {
			oplog.Error(ctx, oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to open attachment storage for offline file")
			return validate.NewRequestErrorCode(errors.New("collection snapshot is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}
		defer func() { _ = bucket.Close() }()

		fullPath := ctrl.repo.Attachments.GetFullPath(doc.Path)
		attrs, err := bucket.Attributes(ctx, fullPath)
		if err != nil {
			if gcerrors.Code(err) == gcerrors.NotFound {
				return validate.NewRequestErrorCode(errors.New("file is unavailable"), http.StatusNotFound, OfflineCodeFileUnavailable)
			}
			oplog.Error(ctx, oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to read offline file attributes")
			return validate.NewRequestErrorCode(errors.New("collection snapshot is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}
		file, err := bucket.NewReader(ctx, fullPath, nil)
		if err != nil {
			if gcerrors.Code(err) == gcerrors.NotFound {
				return validate.NewRequestErrorCode(errors.New("file is unavailable"), http.StatusNotFound, OfflineCodeFileUnavailable)
			}
			oplog.Error(ctx, oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to open offline file")
			return validate.NewRequestErrorCode(errors.New("collection snapshot is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}
		defer func() { _ = file.Close() }()

		allowSlowResponse(w, r)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Del("X-ThingAtlas-Offline-Cache")
		w.Header().Set("Content-Type", doc.MimeType)
		w.Header().Set("Content-Length", strconv.FormatInt(attrs.Size, 10))
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.QueryEscape(doc.Title))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)

		reader := &guardedReader{
			reader:   file,
			interval: AttachmentAccessCheckInterval,
			check: func() (time.Time, error) {
				return ctrl.offlineFileStreamAccess(r, auth.GID)
			},
		}
		written, copyErr := io.Copy(w, reader)
		if copyErr != nil || written != attrs.Size {
			oplog.Warn(ctx, oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(copyErr)).
				Msg("offline file transfer stopped before completion")
			panic(http.ErrAbortHandler)
		}
		return nil
	}
}

func (ctrl *V1Controller) offlineFileStreamAccess(r *http.Request, gid uuid.UUID) (time.Time, error) {
	return ctrl.offlineCollectionStreamAccess(r, gid, services.ErrOfflineFileUnavailable)
}

func (ctrl *V1Controller) offlineCollectionStreamAccess(
	r *http.Request,
	gid uuid.UUID,
	restoreFileUnavailable error,
) (time.Time, error) {
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), attachmentAccessCheckTimeout)
	defer cancel()
	check := services.NewContext(r.Context())
	check.Context = checkCtx
	check.GID = gid
	if err := ctrl.svc.Group.OfflineCollectionAccess(check, gid, ctrl.config.Cloud.Enabled); err != nil {
		return time.Time{}, err
	}
	if ctrl.config.Cloud.Enabled && ctrl.svc.Restore != nil {
		allowed, err := ctrl.svc.Restore.FilesAllowed(checkCtx, gid)
		if err != nil {
			return time.Time{}, err
		}
		if !allowed {
			return time.Time{}, restoreFileUnavailable
		}
	}
	return ctrl.streamAccessErrorFor(r, gid, repo.AppKeyAccessRead)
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

		body, err := ctrl.svc.Entities.OfflineBackupKitCSV(r.Context(), auth.GID, GetHBURL(r, &ctrl.config.Options, ctrl.url))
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

		files, err := ctrl.svc.Entities.ResolveOfflineBackupKitFiles(r.Context(), auth.GID, ids)
		if err != nil {
			switch {
			case errors.Is(err, services.ErrOfflineBackupKitInvalidSelection):
				return validate.NewRequestErrorCode(errors.New("invalid backup kit selection"), http.StatusUnprocessableEntity, OfflineCodeInvalidRequest)
			case errors.Is(err, services.ErrOfflineBackupKitFileUnavailable):
				return validate.NewRequestErrorCode(errors.New("backup kit file is unavailable"), http.StatusNotFound, OfflineCodeFileUnavailable)
			default:
				oplog.Error(r.Context(), oplog.EventHTTPError).
					Str("error_type", oplog.ErrorType(err)).
					Msg("failed to resolve backup kit attachments")
				return validate.NewRequestErrorCode(errors.New("backup kit is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
			}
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

		csvBody, err := ctrl.svc.Entities.OfflineBackupKitCSV(r.Context(), auth.GID, GetHBURL(r, &ctrl.config.Options, ctrl.url))
		if err != nil {
			oplog.Error(r.Context(), oplog.EventHTTPError).
				Str("error_type", oplog.ErrorType(err)).
				Msg("failed to build backup kit CSV")
			return validate.NewRequestErrorCode(errors.New("backup kit is unavailable"), http.StatusServiceUnavailable, OfflineCodeSnapshotUnavailable)
		}

		capturedAt := time.Now().UTC()
		allowSlowResponse(w, r)
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf(
			`attachment; filename="thingatlas-backup-kit_%s.zip"`,
			capturedAt.Format("2006-01-02_15-04-05"),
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
		if err := ctrl.svc.Entities.WriteOfflineBackupKitZip(r.Context(), out, auth.GID, capturedAt, csvBody, files); err != nil {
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

func (ctrl *V1Controller) offlineBackupKitStreamAccess(r *http.Request, gid uuid.UUID) (time.Time, error) {
	return ctrl.offlineCollectionStreamAccess(r, gid, services.ErrOfflineBackupKitFileUnavailable)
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
