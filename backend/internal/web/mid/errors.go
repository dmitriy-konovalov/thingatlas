package mid

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

type ErrorResponse struct {
	Error  string            `json:"error"`
	Code   string            `json:"code,omitempty"`
	Fields map[string]string `json:"fields,omitempty"`
}

func Errors(log zerolog.Logger) errchain.ErrorHandler {
	return func(h errchain.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			err := h.ServeHTTP(w, r)
			if err != nil {
				var resp ErrorResponse
				var code int
				var eventCode string

				switch {
				case validate.IsUnauthorizedError(err):
					code = http.StatusUnauthorized
					eventCode = "unauthorized"
					resp = ErrorResponse{
						Error: "unauthorized",
					}
				case validate.IsInvalidRouteKeyError(err):
					code = http.StatusBadRequest
					eventCode = "invalid_route_key"
					resp = ErrorResponse{
						Error: err.Error(),
					}
				case validate.IsFieldError(err):
					code = http.StatusUnprocessableEntity
					eventCode = "validation"

					var fieldErrors validate.FieldErrors
					errors.As(err, &fieldErrors) // nolint
					resp.Error = "Validation Error"
					resp.Fields = map[string]string{}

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
				case ent.IsNotFound(err):
					resp.Error = "Not Found"
					code = http.StatusNotFound
					eventCode = "not_found"
				default:
					resp.Error = "Unknown Error"
					code = http.StatusInternalServerError
					eventCode = "internal"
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
