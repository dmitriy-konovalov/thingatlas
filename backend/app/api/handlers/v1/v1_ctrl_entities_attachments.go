package v1

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"go.opentelemetry.io/otel/attribute"

	"gocloud.dev/blob"
	_ "gocloud.dev/blob/azureblob"
	_ "gocloud.dev/blob/fileblob"
	_ "gocloud.dev/blob/gcsblob"
	_ "gocloud.dev/blob/memblob"
	_ "gocloud.dev/blob/s3blob"
)

// AttachmentAccessCheckInterval bounds how long an in-flight hosted attachment
// transfer may keep delivering after ordinary access closes. The route checks
// access before the transfer starts; this periodic recheck closes a transfer
// that is already under way. Tests shorten it to observe the stop without a
// long stream.
var AttachmentAccessCheckInterval = time.Second

// attachmentAccessCheckTimeout bounds one recheck so a slow database cannot
// stall a transfer indefinitely.
const attachmentAccessCheckTimeout = 2 * time.Second

// guardedReadSeeker rechecks access between reads and stops the transfer with
// an error once the right is gone. http.ServeContent copies from it, so a
// denied read ends the response instead of delivering the remaining bytes.
type guardedReadSeeker struct {
	file     io.ReadSeeker
	check    func() (time.Time, error)
	interval time.Duration
	last     time.Time
	next     time.Time
}

func (g *guardedReadSeeker) Read(p []byte) (int, error) {
	now := time.Now()
	if g.last.IsZero() || now.Sub(g.last) >= g.interval || (!g.next.IsZero() && !now.Before(g.next)) {
		next, err := g.check()
		if err != nil {
			return 0, err
		}
		g.next = next
		g.last = now
	}
	return g.file.Read(p)
}

func (g *guardedReadSeeker) Seek(offset int64, whence int) (int64, error) {
	return g.file.Seek(offset, whence)
}

// guardedReader rechecks access between reads of a streamed archive so a
// revoked App key, ended session or closed collection stops delivery even
// after the response has started.
type guardedReader struct {
	reader   io.Reader
	check    func() (time.Time, error)
	interval time.Duration
	last     time.Time
	next     time.Time
}

func (g *guardedReader) Read(p []byte) (int, error) {
	now := time.Now()
	if g.last.IsZero() || now.Sub(g.last) >= g.interval || (!g.next.IsZero() && !now.Before(g.next)) {
		next, err := g.check()
		if err != nil {
			return 0, err
		}
		g.next = next
		g.last = now
	}
	return g.reader.Read(p)
}

// streamAccessError rechecks read access for an attachment or archive
// transfer already being delivered.
func (ctrl *V1Controller) streamAccessError(r *http.Request, gid uuid.UUID) (time.Time, error) {
	return ctrl.streamAccessErrorFor(r, gid, repo.AppKeyAccessRead)
}

// streamAccessErrorFor repeats the effective transfer checks for a file or
// archive already being delivered. App-key revocation, expiry, membership or
// account loss and collection closure all stop the transfer; session-backed
// transfers also recheck the hosted session. MCP-origin work additionally
// rechecks the acting user's personal mcp capability. The returned time is the
// account status lease deadline, so the transfer rechecks there instead of
// serving protected data past the lease boundary.
func (ctrl *V1Controller) streamAccessErrorFor(r *http.Request, gid uuid.UUID, required repo.AppKeyAccess) (time.Time, error) {
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), attachmentAccessCheckTimeout)
	defer cancel()
	check := services.NewContext(r.Context())
	check.Context = checkCtx
	check.GID = gid
	if appKey := services.UseAppKeyCtx(check.Context); appKey != nil {
		if ctrl.svc.AppKeys == nil {
			return time.Time{}, services.ErrAppKeyUnavailable
		}
		key, err := ctrl.svc.AppKeys.AuthorizeActive(checkCtx, appKey.ID, &gid, required, true)
		if err != nil {
			return time.Time{}, err
		}
		if services.IsMCPChannel(check.Context) {
			if err := ctrl.svc.AppKeys.CheckMCP(checkCtx, key.Issuer, key.Subject); err != nil {
				return time.Time{}, err
			}
		}
		if ctrl.svc.AppKeys.AccountStatus != nil {
			return ctrl.svc.AppKeys.AccountStatus.ValidUntil(key.Issuer, key.Subject), nil
		}
		return time.Time{}, nil
	}
	if services.IsMCPChannel(check.Context) {
		return time.Time{}, services.ErrAppKeyForbidden
	}
	if check.HostedSessionID != uuid.Nil && ctrl.svc.HostedSessions != nil {
		if err := ctrl.svc.HostedSessions.Authorize(checkCtx, check.HostedSessionID); err != nil {
			return time.Time{}, err
		}
	}
	if ctrl.config.Cloud.Enabled && !ctrl.svc.Group.CanReceiveHostedCollectionEvents(check) {
		return time.Time{}, repo.ErrCollectionUnavailable
	}
	return time.Time{}, nil
}

// attachmentWriteAccessError maps a failed pre-save upload recheck to the same
// status and stable codes the request-time App-key/MCP admission uses.
func attachmentWriteAccessError(r *http.Request, err error) error {
	mcp := services.IsMCPChannel(r.Context())
	switch {
	case errors.Is(err, services.ErrAppKeyUnavailable):
		return validate.NewRequestErrorCode(errors.New("app key authentication is unavailable"), http.StatusServiceUnavailable, "app_key_unavailable")
	case errors.Is(err, services.ErrAppKeyInvalid), errors.Is(err, services.ErrAppKeyRevoked), errors.Is(err, services.ErrAppKeyExpired):
		if mcp {
			return validate.NewRequestErrorCode(errors.New("valid authorization token is required"), http.StatusUnauthorized, "invalid_app_key")
		}
		return validate.NewRequestError(errors.New("valid authorization token is required"), http.StatusUnauthorized)
	case errors.Is(err, services.ErrMCPNotEnabled):
		return validate.NewRequestErrorCode(errors.New("MCP is not enabled for this account"), http.StatusForbidden, "mcp_not_enabled")
	case errors.Is(err, services.ErrMCPEntitlementUnavailable):
		return validate.NewRequestErrorCode(errors.New("MCP entitlement is unavailable"), http.StatusServiceUnavailable, "mcp_entitlement_unavailable")
	case errors.Is(err, services.ErrAppKeyForbidden):
		return validate.NewRequestErrorCode(errors.New("app key is not allowed for this route or collection"), http.StatusForbidden, "app_key_forbidden")
	case errors.Is(err, services.ErrAppKeyAccountDenied):
		return validate.NewRequestErrorCode(errors.New("hosted account is not allowed"), http.StatusForbidden, "app_key_account_denied")
	case errors.Is(err, services.ErrHostedAccountStatusUnavailable):
		return validate.NewRequestErrorCode(errors.New("hosted account status is unavailable"), http.StatusServiceUnavailable, "app_key_account_unavailable")
	case errors.Is(err, repo.ErrCollectionUnavailable):
		return validate.NewRequestError(repo.ErrCollectionUnavailable, http.StatusForbidden)
	case errors.Is(err, services.ErrRestoreWritesClosed):
		return validate.NewRequestError(services.ErrRestoreWritesClosed, http.StatusServiceUnavailable)
	default:
		return validate.NewRequestError(errors.New("access is unavailable"), http.StatusServiceUnavailable)
	}
}

func sanitizeAttachmentName(name string) string {
	name = filepath.Base(name)
	name = strings.ReplaceAll(name, "..", "")
	name = strings.ReplaceAll(name, "/", "")
	name = strings.ReplaceAll(name, "\\", "")
	return name
}

// HandleEntityAttachmentCreate godoc
//
//	@Summary	Create Entity Attachment
//	@Tags		Entities Attachments
//	@Accept		multipart/form-data
//	@Produce	json
//	@Param		id		path		string	true	"Entity ID"
//	@Param		file	formData	file	true	"File attachment"
//	@Param		type	formData	string	false	"Type of file"
//	@Param		primary	formData	bool	false	"Is this the primary attachment"
//	@Param		name	formData	string	true	"name of the file including extension"
//	@Success	201		{object}	repo.EntityOut
//	@Failure	403		{object}	validate.ErrorResponse	"Owner usage limit reached or collection unavailable"
//	@Failure	422		{object}	validate.ErrorResponse
//	@Failure	507		{object}	validate.ErrorResponse	"Collection attachment storage is full"
//	@Router		/v1/entities/{id}/attachments [POST]
//	@Security	Bearer
func (ctrl *V1Controller) HandleEntityAttachmentCreate() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.HandleEntityAttachmentCreate")
		defer span.End()

		_, parseSpan := startEntityCtrlSpan(spanCtx, "controller.V1.HandleEntityAttachmentCreate.parseForm")
		err := r.ParseMultipartForm(ctrl.maxUploadSize << 20)
		if err != nil {
			recordCtrlSpanError(parseSpan, err)
			parseSpan.End()
			recordCtrlSpanError(span, err)
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to parse multipart form")
			return multipartFormError(err)
		}
		// The request is not necessarily served through net/http's server
		// wrapper (tests and embedded callers can invoke the router directly),
		// so always remove spooled form files, including on a later refusal.
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()

		errs := validate.NewFieldErrors()

		file, _, err := r.FormFile("file")
		if err != nil {
			switch {
			case errors.Is(err, http.ErrMissingFile):
				log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("file for attachment is missing")
				errs = errs.Append("file", "file is required")
			default:
				recordCtrlSpanError(parseSpan, err)
				parseSpan.End()
				recordCtrlSpanError(span, err)
				log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to get file from form")
				return validate.NewRequestError(err, http.StatusInternalServerError)
			}
		}
		if file != nil {
			defer func() { _ = file.Close() }()
		}

		attachmentName := r.FormValue("name")
		if attachmentName == "" {
			log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("failed to get name from form")
			errs = errs.Append("name", "name is required")
		}
		parseSpan.End()

		if !errs.Nil() {
			span.SetAttributes(attribute.String("response.status", "validation_error"))
			return server.JSON(w, http.StatusUnprocessableEntity, errs)
		}

		attachmentName = sanitizeAttachmentName(attachmentName)

		attachmentType := r.FormValue("type")
		if attachmentType == "" {
			ext := filepath.Ext(attachmentName)

			switch strings.ToLower(ext) {
			case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp", ".tiff", ".avif", ".ico", ".heic", ".jxl":
				attachmentType = attachment.TypePhoto.String()
			default:
				attachmentType = attachment.TypeAttachment.String()
			}
		}
		// Previews are derived from originals by the server. A client-supplied
		// thumbnail row would be an uncounted original, so reserve the type.
		if attachmentType == attachment.TypeThumbnail.String() {
			errs = validate.NewFieldErrors().Append("type", "thumbnail is reserved for derived previews")
			return server.JSON(w, http.StatusUnprocessableEntity, errs)
		}

		primary, err := strconv.ParseBool(r.FormValue("primary"))
		if err != nil {
			log.Debug().Str("event", oplog.EventAttachmentLifecycle).Msg("failed to parse primary from form")
			primary = false
		}

		id, err := ctrl.routeID(r)
		if err != nil {
			recordCtrlSpanError(span, err)
			return err
		}

		span.SetAttributes(
			attribute.String("entity.id", id.String()),
			attribute.String("attachment.type", attachmentType),
			attribute.Bool("attachment.primary", primary),
		)

		ctx := services.NewContext(spanCtx)
		span.SetAttributes(attribute.String("group.id", ctx.GID.String()))

		// Recheck access after the body has been received and validated, right
		// before any attachment row or blob is saved. An upload must not keep
		// data when the key, membership, collection or MCP grant closed while
		// the bytes were arriving.
		if ctrl.config.Cloud.Enabled {
			if ctrl.svc.Restore != nil && !ctrl.svc.Restore.WritesOpen() {
				return validate.NewRequestError(services.ErrRestoreWritesClosed, http.StatusServiceUnavailable)
			}
			if _, accessErr := ctrl.streamAccessErrorFor(r, ctx.GID, repo.AppKeyAccessWrite); accessErr != nil {
				oplog.Warn(r.Context(), oplog.EventAttachmentAccess).Str("code", "upload_refused").
					Str("error_type", oplog.ErrorType(accessErr)).
					Msg("attachment upload refused after access closed")
				return attachmentWriteAccessError(r, accessErr)
			}
		}

		item, err := ctrl.svc.Entities.AttachmentAdd(
			ctx,
			id,
			attachmentName,
			attachment.Type(attachmentType),
			primary,
			file,
		)
		if err != nil {
			recordCtrlSpanError(span, err)
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to add attachment")
			switch {
			case errors.Is(err, repo.ErrAttachmentQuotaExceeded):
				return validate.NewRequestError(err, http.StatusInsufficientStorage)
			case isGrowthError(err):
				return mapGrowthError(err)
			default:
				return validate.NewRequestError(err, http.StatusInternalServerError)
			}
		}

		return server.JSON(w, http.StatusCreated, item)
	}
}

// HandleEntityAttachmentGet godoc
//
//	@Summary	Get Entity Attachment
//	@Tags		Entities Attachments
//	@Produce	application/octet-stream
//	@Param		id				path		string	true	"Entity ID"
//	@Param		attachment_id	path		string	true	"Attachment ID"
//	@Success	200				{file}		file
//	@Failure	404				{object}	validate.ErrorResponse
//	@Router		/v1/entities/{id}/attachments/{attachment_id} [GET]
//	@Security	Bearer
func (ctrl *V1Controller) HandleEntityAttachmentGet() errchain.HandlerFunc {
	return ctrl.handleEntityAttachmentsHandler
}

// HandleEntityAttachmentDelete godoc
//
//	@Summary	Delete Entity Attachment
//	@Tags		Entities Attachments
//	@Param		id				path	string	true	"Entity ID"
//	@Param		attachment_id	path	string	true	"Attachment ID"
//	@Success	204
//	@Failure	404	{object}	validate.ErrorResponse
//	@Router		/v1/entities/{id}/attachments/{attachment_id} [DELETE]
//	@Security	Bearer
func (ctrl *V1Controller) HandleEntityAttachmentDelete() errchain.HandlerFunc {
	return ctrl.handleEntityAttachmentsHandler
}

// HandleEntityAttachmentUpdate godoc
//
//	@Summary	Update Entity Attachment
//	@Tags		Entities Attachments
//	@Param		id				path		string						true	"Entity ID"
//	@Param		attachment_id	path		string						true	"Attachment ID"
//	@Param		payload			body		repo.ItemAttachmentUpdate	true	"Attachment Update"
//	@Success	200				{object}	repo.EntityOut
//	@Failure	404				{object}	validate.ErrorResponse
//	@Failure	422				{object}	validate.ErrorResponse	"Thumbnail is reserved for derived previews"
//	@Router		/v1/entities/{id}/attachments/{attachment_id} [PUT]
//	@Security	Bearer
func (ctrl *V1Controller) HandleEntityAttachmentUpdate() errchain.HandlerFunc {
	return ctrl.handleEntityAttachmentsHandler
}

func (ctrl *V1Controller) handleEntityAttachmentsHandler(w http.ResponseWriter, r *http.Request) error {
	spanCtx, span := startEntityCtrlSpan(r.Context(), "controller.V1.handleEntityAttachmentsHandler",
		attribute.String("http.method", r.Method))
	defer span.End()

	ID, err := ctrl.routeID(r)
	if err != nil {
		recordCtrlSpanError(span, err)
		return err
	}

	attachmentID, err := ctrl.routeUUID(r, "attachment_id")
	if err != nil {
		recordCtrlSpanError(span, err)
		return err
	}

	span.SetAttributes(
		attribute.String("entity.id", ID.String()),
		attribute.String("attachment.id", attachmentID.String()),
	)

	ctx := services.NewContext(spanCtx)
	span.SetAttributes(attribute.String("group.id", ctx.GID.String()))

	doc, err := ctrl.svc.Entities.AttachmentPath(spanCtx, ctx.GID, ID, attachmentID)
	if err != nil {
		code := "lookup_failed"
		if ent.IsNotFound(err) {
			code = "not_found"
		}
		oplog.Warn(r.Context(), oplog.EventAttachmentAccess).Str("code", code).
			Msg("attachment access refused")
		recordCtrlSpanError(span, err)
		return err
	}

	if r.Method == http.MethodGet {
		oplog.Info(r.Context(), oplog.EventAttachmentAccess).Str("code", "allowed").
			Msg("attachment access authorized")
	}

	switch r.Method {
	case http.MethodGet:
		getCtx, getSpan := startEntityCtrlSpan(spanCtx, "controller.V1.handleEntityAttachmentsHandler.get")
		defer getSpan.End()

		getSpan.SetAttributes(
			attribute.String("attachment.mime_type", doc.MimeType),
		)

		if doc.MimeType == repo.MimeTypeLinkURL {
			parsed, ok := parseExternalHTTPURL(doc.Path)
			if !ok {
				err = errors.New("invalid external URL attachment")
				recordCtrlSpanError(getSpan, err)
				recordCtrlSpanError(span, err)
				return validate.NewRequestError(err, http.StatusUnprocessableEntity)
			}

			http.Redirect(w, r, parsed.String(), http.StatusFound)
			return nil
		}

		bucketCtx, bucketSpan := startEntityCtrlSpan(getCtx, "controller.V1.handleEntityAttachmentsHandler.openBucket")
		bucket, err := blob.OpenBucket(bucketCtx, ctrl.repo.Attachments.GetConnString())
		if err != nil {
			recordCtrlSpanError(bucketSpan, err)
			bucketSpan.End()
			recordCtrlSpanError(getSpan, err)
			recordCtrlSpanError(span, err)
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to open bucket")
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		bucketSpan.End()

		readerCtx, readerSpan := startEntityCtrlSpan(getCtx, "controller.V1.handleEntityAttachmentsHandler.openReader")
		file, err := bucket.NewReader(readerCtx, ctrl.repo.Attachments.GetFullPath(doc.Path), nil)
		if err != nil {
			recordCtrlSpanError(readerSpan, err)
			readerSpan.End()
			recordCtrlSpanError(getSpan, err)
			recordCtrlSpanError(span, err)
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to open file")
			return validate.NewRequestError(err, http.StatusInternalServerError)
		}
		readerSpan.End()

		defer func(file *blob.Reader) {
			err := file.Close()
			if err != nil {
				log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to close file")
			}
		}(file)
		defer func(bucket *blob.Bucket) {
			err := bucket.Close()
			if err != nil {
				log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to close bucket")
			}
		}(bucket)

		// Attachments are user-supplied and can be arbitrarily large (videos,
		// scanned manuals). Without this the default 10s write timeout truncates
		// them mid-transfer on slow links.
		allowSlowResponse(w, r)

		disposition := "attachment"
		if isSafeInlineType(doc.MimeType) {
			disposition = "inline"
		}
		disposition += "; filename*=UTF-8''" + url.QueryEscape(doc.Title)
		w.Header().Set("Content-Disposition", disposition)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Download-Options", "noopen")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox;")

		_, serveSpan := startEntityCtrlSpan(getCtx, "controller.V1.handleEntityAttachmentsHandler.serveContent",
			attribute.String("attachment.disposition", disposition))
		var content io.ReadSeeker = file
		if ctrl.config.Cloud.Enabled {
			content = &guardedReadSeeker{
				file:     file,
				interval: AttachmentAccessCheckInterval,
				check: func() (time.Time, error) {
					next, err := ctrl.streamAccessError(r, ctx.GID)
					if err != nil {
						oplog.Warn(r.Context(), oplog.EventAttachmentAccess).Str("code", "transfer_stopped").
							Str("error_type", oplog.ErrorType(err)).
							Msg("attachment transfer stopped after access closed")
						return time.Time{}, err
					}
					return next, nil
				},
			}
		}
		http.ServeContent(w, r, doc.Title, doc.CreatedAt, content)
		serveSpan.End()
		return nil

	case http.MethodDelete:
		err = ctrl.svc.Entities.AttachmentDelete(spanCtx, ctx.GID, attachmentID)
		if err != nil {
			recordCtrlSpanError(span, err)
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to delete attachment")
			return err
		}

		return server.JSON(w, http.StatusNoContent, nil)

	case http.MethodPut:
		if doc.Type == attachment.TypeThumbnail {
			return server.JSON(w, http.StatusUnprocessableEntity,
				validate.NewFieldErrors().Append("type", "derived previews cannot be updated"))
		}
		var update repo.ItemAttachmentUpdate
		err = server.Decode(r, &update)
		if err != nil {
			recordCtrlSpanError(span, err)
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to decode attachment")
			return validate.NewRequestError(err, http.StatusBadRequest)
		}
		if update.Type == attachment.TypeThumbnail.String() {
			return server.JSON(w, http.StatusUnprocessableEntity,
				validate.NewFieldErrors().Append("type", "thumbnail is reserved for derived previews"))
		}

		update.ID = attachmentID
		span.SetAttributes(
			attribute.String("attachment.type", update.Type),
			attribute.Bool("attachment.primary", update.Primary),
		)

		val, err := ctrl.svc.Entities.AttachmentUpdate(ctx, ctx.GID, ID, &update)
		if err != nil {
			recordCtrlSpanError(span, err)
			log.Error().Str("event", oplog.EventAttachmentLifecycle).Str("error_type", oplog.ErrorType(err)).Msg("failed to update attachment")
			return err
		}

		return server.JSON(w, http.StatusOK, val)
	}

	return nil
}

// isSafeInlineType returns true if the MIME type is safe to display inline
func isSafeInlineType(mimeType string) bool {
	safeMimeTypes := map[string]bool{
		"image/jpeg":      true,
		"image/jpg":       true,
		"image/png":       true,
		"image/gif":       true,
		"image/webp":      true,
		"image/bmp":       true,
		"image/tiff":      true,
		"image/avif":      true,
		"image/ico":       true,
		"image/x-icon":    true,
		"application/pdf": true, // PDFs are generally safe with proper CSP
	}

	// Check exact match
	if safeMimeTypes[strings.ToLower(mimeType)] {
		return true
	}

	// Block any text/html, application/javascript, image/svg+xml explicitly
	dangerousTypes := []string{
		"text/html",
		"text/xml",
		"application/xhtml",
		"application/xml",
		"application/javascript",
		"text/javascript",
		"image/svg+xml",
		"image/svg",
	}

	lowerMime := strings.ToLower(mimeType)
	for _, dangerous := range dangerousTypes {
		if strings.Contains(lowerMime, dangerous) {
			return false
		}
	}

	return false
}
