package main

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	v1 "github.com/sysadminsmedia/homebox/backend/app/api/handlers/v1"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
)

const (
	offlineSessionUnverifiedMessage = "session is not verified"
	offlineAccessLostMessage        = "collection access is unavailable"
	offlineSuspendedMessage         = "collection access is temporarily suspended"
	offlineUnavailableMessage       = "collection snapshot is unavailable"
	offlineInvalidRequestMessage    = "invalid offline request"
)

func offlineSessionUnverifiedError() error {
	return validate.NewRequestErrorCode(errors.New(offlineSessionUnverifiedMessage), http.StatusUnauthorized, v1.OfflineCodeSessionUnverified)
}

func offlineAccessLostError() error {
	return validate.NewRequestErrorCode(errors.New(offlineAccessLostMessage), http.StatusForbidden, v1.OfflineCodeCollectionAccessLost)
}

func offlineSuspendedError() error {
	return validate.NewRequestErrorCode(errors.New(offlineSuspendedMessage), http.StatusForbidden, v1.OfflineCodeCollectionSuspended)
}

func offlineUnavailableError() error {
	return validate.NewRequestErrorCode(errors.New(offlineUnavailableMessage), http.StatusServiceUnavailable, v1.OfflineCodeSnapshotUnavailable)
}

func offlineInvalidRequestError() error {
	return validate.NewRequestErrorCode(errors.New(offlineInvalidRequestMessage), http.StatusBadRequest, v1.OfflineCodeInvalidRequest)
}

// mwOfflinePolicy enforces the no-store contract for the offline routes in both
// deployment modes, including responses produced by later error middleware.
func (a *app) mwOfflinePolicy(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Del("X-ThingAtlas-Offline-Cache")
		return next.ServeHTTP(w, r)
	})
}

// mwOfflineOutcomes normalizes every refusal of the offline route into one of
// the typed outcomes of the offline PWA contract. Existing consent refusals
// keep their code and consent URL header.
func (a *app) mwOfflineOutcomes(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		err := next.ServeHTTP(w, r)
		return offlineOutcomeError(err)
	})
}

func offlineOutcomeError(err error) error {
	if err == nil {
		return nil
	}
	var requestError *validate.RequestError
	if errors.As(err, &requestError) {
		switch requestError.Code {
		case v1.OfflineCodeSessionUnverified,
			v1.OfflineCodeInvalidRequest,
			v1.OfflineCodeCollectionAccessLost,
			v1.OfflineCodeCollectionSuspended,
			v1.OfflineCodeSnapshotUnavailable,
			v1.OfflineCodeFileUnavailable,
			v1.OfflineCodeWritePaused,
			personalDataConsentRequiredCode,
			personalDataConsentUnavailableCode:
			return err
		}
		switch {
		case requestError.Status == http.StatusUnauthorized, requestError.Status == http.StatusForbidden:
			return offlineSessionUnverifiedError()
		case requestError.Status >= http.StatusInternalServerError:
			return offlineUnavailableError()
		case requestError.Status >= http.StatusBadRequest:
			return offlineInvalidRequestError()
		}
	}
	if validate.IsUnauthorizedError(err) {
		return offlineSessionUnverifiedError()
	}
	if validate.IsInvalidRouteKeyError(err) || validate.IsFieldError(err) {
		return offlineInvalidRequestError()
	}
	return offlineUnavailableError()
}

// mwOfflineCommandShape validates the fixed request shape and size before
// session or collection checks, then passes the parsed envelope to the handler.
func (a *app) mwOfflineCommandShape(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		pathID, err := uuid.Parse(chi.URLParam(r, "collectionId"))
		if err != nil || pathID == uuid.Nil {
			return offlineInvalidRequestError()
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, repo.OfflineCommandMaxBodyBytes))
		if err != nil || len(raw) == 0 {
			return offlineInvalidRequestError()
		}
		envelope, err := repo.ParseOfflineCommandEnvelope(raw)
		if err != nil || envelope.CollectionID != pathID {
			return offlineInvalidRequestError()
		}
		r = r.WithContext(v1.WithOfflineCommandEnvelope(r.Context(), envelope))
		return next.ServeHTTP(w, r)
	})
}

// mwOfflineAttachmentShape validates the multipart attachment route shape and
// applies the upload body cap before session or collection checks. The command
// and file parts are parsed by the handler after collection access is known.
func (a *app) mwOfflineAttachmentShape(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		pathID, err := uuid.Parse(chi.URLParam(r, "collectionId"))
		if err != nil || pathID == uuid.Nil {
			return offlineInvalidRequestError()
		}
		mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || !strings.EqualFold(mediaType, "multipart/form-data") {
			return offlineInvalidRequestError()
		}
		if limit := v1.OfflineAttachmentMaxBodyBytes(a.conf.Web.MaxUploadSize); limit > 0 {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		return next.ServeHTTP(w, r)
	})
}

// mwOfflineRequestShape accepts only an explicit collection path and
// interactive browser credentials (cookie or bearer session token). Query
// tenant switches and query/WebSocket-protocol credentials are not accepted.
func (a *app) mwOfflineRequestShape(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		if _, ok := r.URL.Query()["tenant"]; ok {
			return offlineInvalidRequestError()
		}
		_, source := extractAuthToken(r)
		if source != "cookie" && source != "bearer" && source != "none" {
			return offlineSessionUnverifiedError()
		}
		return next.ServeHTTP(w, r)
	})
}

// mwOfflineSessionAuth rejects API keys, hosted App keys and MCP-channel
// credentials after token lookup; only interactive session tokens authenticate
// the offline routes.
func (a *app) mwOfflineSessionAuth(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		if services.IsMCPChannel(r.Context()) || services.IsAPIKeyAuth(r.Context()) || services.IsAppKeyAuth(r.Context()) {
			return offlineSessionUnverifiedError()
		}
		return next.ServeHTTP(w, r)
	})
}

// mwOfflineCollection resolves the explicit path collection, checks membership
// and hosted ordinary access inside the revocation journal fence, and sets
// services.Context.GID to that exact collection. It never falls back to the
// user's default collection.
func (a *app) mwOfflineCollection(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		collectionID, err := uuid.Parse(chi.URLParam(r, "collectionId"))
		if err != nil || collectionID == uuid.Nil {
			return offlineInvalidRequestError()
		}

		r = r.WithContext(services.SetTenantCtx(r.Context(), collectionID))
		auth := services.NewContext(r.Context())
		if auth.User == nil || auth.UID == uuid.Nil {
			return offlineSessionUnverifiedError()
		}

		return a.services.Group.ReadVerifiedCollection(auth, collectionID, func() error {
			if err := a.offlineCollectionAccess(auth, collectionID); err != nil {
				return err
			}
			return mid.FlushCollectionResponse(w, next.ServeHTTP(w, r))
		})
	})
}

func (a *app) offlineCollectionAccess(auth services.Context, collectionID uuid.UUID) error {
	err := a.services.Group.OfflineCollectionAccess(auth, collectionID, a.conf.Cloud.Enabled)
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, services.ErrOfflineCollectionAccessLost):
		return offlineAccessLostError()
	case errors.Is(err, services.ErrOfflineCollectionSuspended):
		return offlineSuspendedError()
	default:
		oplog.Warn(auth, oplog.EventHTTPError).Str("error_type", oplog.ErrorType(err)).Msg("offline collection access check failed")
		return offlineUnavailableError()
	}
}
