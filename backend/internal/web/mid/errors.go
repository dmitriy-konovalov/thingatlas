package mid

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

type ErrorResponse struct {
	Error  string            `json:"error"`
	Code   string            `json:"code,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

// mcpErrorCode supplies the stable error.code expected on the internal MCP
// interface when a handler or middleware returned a legacy code-less refusal.
// The public REST path never calls this helper, so its envelope is unchanged.
func mcpErrorCode(r *http.Request, err error, status int) string {
	switch {
	case errors.Is(err, services.ErrRestoreWritesClosed):
		return "restore_writes_closed"
	case errors.Is(err, services.ErrRestoreFilesUnavailable):
		return "restore_files_unavailable"
	case errors.Is(err, services.ErrExportInProgress):
		return "export_in_progress"
	case errors.Is(err, services.ErrExportQueueFull):
		return "export_queue_full"
	case errors.Is(err, services.ErrExportWindowEnded):
		return "export_window_ended"
	case errors.Is(err, repo.ErrAttachmentQuotaExceeded):
		return "attachmentStorageFull"
	case errors.Is(err, repo.ErrCollectionUnavailable):
		return "collectionUnavailable"
	}
	path := r.URL.Path
	download := r.Method == http.MethodGet && strings.HasSuffix(path, "/download")
	createExport := r.Method == http.MethodPost && strings.HasSuffix(path, "/group/exports")
	switch {
	case status == http.StatusConflict && download:
		return "export_not_ready"
	case status == http.StatusGone && download:
		return "export_expired"
	case status == http.StatusGone && createExport:
		return "export_window_ended"
	case status == http.StatusTooManyRequests && createExport:
		return "export_queue_full"
	case status == http.StatusRequestEntityTooLarge:
		return "payload_too_large"
	case status == http.StatusUnprocessableEntity:
		return "validation_failed"
	}
	switch status {
	case http.StatusBadRequest:
		return "invalid_params"
	case http.StatusUnauthorized:
		return "invalid_app_key"
	case http.StatusForbidden:
		return "app_key_forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusServiceUnavailable:
		return "mcp_unavailable"
	}
	return ""
}

func Errors(log zerolog.Logger) errchain.ErrorHandler {
	return func(h errchain.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			err := h.ServeHTTP(w, r)
			if err != nil {
				var resp ErrorResponse
				var code int
				var eventCode string
				mcp := services.IsMCPChannel(r.Context())

				switch {
				case validate.IsUnauthorizedError(err):
					code = http.StatusUnauthorized
					eventCode = "unauthorized"
					resp = ErrorResponse{
						Error: "unauthorized",
					}
					if mcp {
						resp.Code = "invalid_app_key"
					}
				case validate.IsInvalidRouteKeyError(err):
					code = http.StatusBadRequest
					eventCode = "invalid_route_key"
					resp = ErrorResponse{
						Error: err.Error(),
					}
					if mcp {
						resp.Code = "invalid_params"
					}
				case validate.IsFieldError(err):
					code = http.StatusUnprocessableEntity
					eventCode = "validation"

					var fieldErrors validate.FieldErrors
					errors.As(err, &fieldErrors) // nolint
					resp.Error = "Validation Error"
					resp.Fields = map[string]string{}
					if mcp {
						resp.Code = "validation_failed"
					}

					for _, fieldError := range fieldErrors {
						resp.Fields[fieldError.Field] = fieldError.Error
					}
				case validate.IsRequestError(err):
					var requestError *validate.RequestError
					errors.As(err, &requestError) // nolint
					resp.Error = requestError.Error()
					resp.Code = requestError.Code
					eventCode = requestError.Code
					if eventCode == "" {
						eventCode = "request_error"
					}

					if requestError.Status == 0 {
						code = http.StatusBadRequest
					} else {
						code = requestError.Status
					}
					if mcp && resp.Code == "" {
						resp.Code = mcpErrorCode(r, requestError.Err, code)
					}
				case ent.IsNotFound(err):
					resp.Error = "Not Found"
					code = http.StatusNotFound
					eventCode = "not_found"
					if mcp {
						resp.Code = "not_found"
					}
				default:
					var maxBytesErr *http.MaxBytesError
					if mcp && errors.As(err, &maxBytesErr) {
						resp.Error = "Request Entity Too Large"
						resp.Code = "payload_too_large"
						code = http.StatusRequestEntityTooLarge
						eventCode = "payload_too_large"
						break
					}
					resp.Error = "Unknown Error"
					code = http.StatusInternalServerError
					eventCode = "internal"
					if mcp {
						resp.Code = "internal_error"
					}
				}

				// The request and its outcome share one request_id with the
				// final HTTP line. Client-facing request errors carry their own
				// safe message; anything unexpected is identified by type only,
				// so a dependency's raw message cannot leak request data.
				event := oplog.Attach(log.Warn().Str("event", oplog.EventHTTPError), r.Context())
				if code >= http.StatusInternalServerError {
					event = oplog.Attach(log.Error().Str("event", oplog.EventHTTPError), r.Context())
				}
				event = event.Int("status", code).Str("code", eventCode)
				if code >= http.StatusInternalServerError {
					event = event.Str("error_type", fmt.Sprintf("%T", err))
				}
				event.Msg("request failed")

				if err := server.JSON(w, code, resp); err != nil {
					oplog.Attach(log.Error().Str("event", oplog.EventHTTPError), r.Context()).
						Str("code", "response_write_failed").
						Msg("failed to write response")
				}
			}
		})
	}
}
