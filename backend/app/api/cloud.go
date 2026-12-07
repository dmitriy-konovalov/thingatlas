package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

func (a *app) mountCloudRoutes(r chi.Router, chain *errchain.ErrChain) {
	r.Route("/api/service/v1", func(r chi.Router) {
		r.NotFound(http.NotFound)
		if !a.conf.Cloud.Enabled {
			return
		}
		r.Put("/commercial-snapshots", chain.ToHandlerFunc(a.putCommercialSnapshot, a.mwCloudCommercialAuth))
		r.Put("/collections/{id}/closure", chain.ToHandlerFunc(a.setHostedClosure, a.mwCloudServiceAuth))
		r.Delete("/collections/{id}/closure", chain.ToHandlerFunc(a.cancelHostedClosure, a.mwCloudServiceAuth))
	})
}

func (a *app) mwActiveCollection(next errchain.Handler) errchain.Handler {
	if !a.conf.Cloud.Enabled {
		return next
	}
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		ok, err := a.repos.Groups.HostedCollectionUsable(auth, auth.GID)
		if err != nil {
			return err
		}
		if !ok {
			return validate.NewRequestError(repo.ErrCollectionUnavailable, http.StatusForbidden)
		}
		return next.ServeHTTP(w, r)
	})
}

func (a *app) mwActiveCollectionOrOwner(next errchain.Handler) errchain.Handler {
	if !a.conf.Cloud.Enabled {
		return next
	}
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		ok, err := a.repos.Groups.HostedOwnerOrUsable(auth, auth.UID, auth.GID)
		if err != nil {
			return err
		}
		if !ok {
			return validate.NewRequestError(repo.ErrCollectionUnavailable, http.StatusForbidden)
		}
		return next.ServeHTTP(w, r)
	})
}

func (a *app) requireHTTPS(w http.ResponseWriter, r *http.Request) error {
	proxyHTTPS := a.conf.Options.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https"
	if r.TLS == nil && !proxyHTTPS {
		return validate.NewRequestError(errors.New("HTTPS required"), http.StatusForbidden)
	}
	w.Header().Set("Cache-Control", "no-store")
	return nil
}

func (a *app) mwCloudServiceAuth(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		if err := a.requireHTTPS(w, r); err != nil {
			return err
		}
		if !a.matchesCloudToken(r, a.conf.Cloud.ServiceToken) {
			return validate.NewUnauthorizedError()
		}
		return next.ServeHTTP(w, r)
	})
}

// mwCloudCommercialAuth accepts only the dedicated commercial credential. It
// cannot authorize closure or preparation, and the operator service token
// cannot deliver snapshots.
func (a *app) mwCloudCommercialAuth(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		proxyHTTPS := a.conf.Options.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https"
		if r.TLS == nil && !proxyHTTPS {
			return server.JSON(w, http.StatusForbidden, cloudErrorResponse{Code: "forbidden"})
		}
		w.Header().Set("Cache-Control", "no-store")
		if !a.matchesCloudToken(r, a.conf.Cloud.CommercialToken) {
			return server.JSON(w, http.StatusUnauthorized, cloudErrorResponse{Code: "invalidCredential"})
		}
		return next.ServeHTTP(w, r)
	})
}

func (a *app) matchesCloudToken(r *http.Request, expected string) bool {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	got, want := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(expected))
	return ok && expected != "" && subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

func decodeCloudRequest(w http.ResponseWriter, r *http.Request, body any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	var trailing any
	if err := d.Decode(body); err != nil || d.Decode(&trailing) != io.EOF {
		return validate.NewRequestError(errors.New("invalid service request"), http.StatusBadRequest)
	}
	return nil
}

type cloudErrorResponse struct {
	Code string `json:"code"`
}

// putCommercialSnapshot records one commercial snapshot for this instance. The
// success body always describes the recorded snapshot, which may be older than
// the submitted one when the delivery is stale.
func (a *app) putCommercialSnapshot(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		return server.JSON(w, http.StatusBadRequest, cloudErrorResponse{Code: "invalidSnapshot"})
	}
	ack, err := a.services.Commercial.DeliverCommercialSnapshot(
		r.Context(), a.conf.Cloud.InstanceID, body, time.Now(),
	)
	switch {
	case err == nil:
		log.Info().
			Str("instance_id", ack.InstanceID).
			Int64("revision", ack.Revision).
			Str("delivery", ack.Delivery).
			Str("owned_scope", ack.Scopes.OwnedCollections).
			Str("personal_scope", ack.Scopes.PersonalCapabilities).
			Msg("commercial snapshot acknowledged")
		return server.JSON(w, http.StatusOK, ack)
	case errors.Is(err, services.ErrCommercialInvalidSnapshot):
		return server.JSON(w, http.StatusBadRequest, cloudErrorResponse{Code: "invalidSnapshot"})
	case errors.Is(err, services.ErrCommercialUnsupportedVersion):
		return server.JSON(w, http.StatusUnprocessableEntity, cloudErrorResponse{Code: "unsupportedVersion"})
	case errors.Is(err, services.ErrCommercialForbidden):
		log.Warn().Str("instance_id", a.conf.Cloud.InstanceID).Msg("commercial snapshot rejected for another instance")
		return server.JSON(w, http.StatusForbidden, cloudErrorResponse{Code: "forbidden"})
	case errors.Is(err, repo.ErrCommercialRevisionConflict):
		return server.JSON(w, http.StatusConflict, cloudErrorResponse{Code: "revisionConflict"})
	default:
		log.Warn().Err(err).Msg("commercial snapshot could not be recorded")
		return server.JSON(w, http.StatusServiceUnavailable, cloudErrorResponse{Code: "unavailable"})
	}
}

type hostedClosureResponse struct {
	CollectionID uuid.UUID          `json:"collectionId"`
	Closure      *repo.GroupClosure `json:"closure"`
}

// setHostedClosure records an operator-confirmed closure and the notification
// that starts the owner's export window. The request is idempotent for the
// same notification time and cannot silently shorten or extend an active
// window.
func (a *app) setHostedClosure(w http.ResponseWriter, r *http.Request) error {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		log.Warn().Str("action", "close").Str("outcome", "invalid_collection_id").
			Str("collection_id", chi.URLParam(r, "id")).Msg("hosted collection closure rejected")
		return validate.NewRequestError(errors.New("valid collection UUID required"), http.StatusBadRequest)
	}
	var body struct {
		Revision   int64  `json:"revision"`
		NotifiedAt string `json:"notifiedAt"`
	}
	if err := decodeCloudRequest(w, r, &body); err != nil {
		log.Warn().Str("collection_id", id.String()).Str("action", "close").
			Str("outcome", "invalid_request").Msg("hosted collection closure rejected")
		return err
	}
	if body.Revision < 1 {
		log.Warn().Str("collection_id", id.String()).Str("action", "close").
			Str("outcome", "invalid_revision").Int64("revision", body.Revision).
			Msg("hosted collection closure rejected")
		return validate.NewRequestError(errors.New("positive revision required"), http.StatusBadRequest)
	}
	notifiedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(body.NotifiedAt))
	if err != nil {
		log.Warn().Str("collection_id", id.String()).Str("action", "close").
			Int64("revision", body.Revision).Str("outcome", "invalid_notified_at").
			Msg("hosted collection closure rejected")
		return validate.NewRequestError(errors.New("notifiedAt must be an RFC 3339 timestamp"), http.StatusBadRequest)
	}
	if notifiedAt.After(time.Now().Add(time.Minute)) {
		log.Warn().Str("collection_id", id.String()).Str("action", "close").
			Int64("revision", body.Revision).Time("notified_at", notifiedAt).
			Str("outcome", "future_notified_at").Msg("hosted collection closure rejected")
		return validate.NewRequestError(errors.New("notifiedAt must not be in the future"), http.StatusBadRequest)
	}
	closure, err := a.repos.Groups.SetHostedClosure(r.Context(), id, body.Revision, notifiedAt)
	if errors.Is(err, repo.ErrClosureWindowEnded) {
		log.Warn().Str("collection_id", id.String()).Str("action", "close").
			Int64("revision", body.Revision).Msg("hosted collection closure refused after export window")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if errors.Is(err, repo.ErrClosureConflict) {
		log.Warn().Str("collection_id", id.String()).Str("action", "close").
			Int64("revision", body.Revision).Time("notified_at", notifiedAt).
			Msg("hosted collection closure conflict")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if err != nil {
		return err
	}
	event := log.Info().Str("collection_id", id.String()).Str("action", "close").
		Int64("revision", body.Revision).Time("notified_at", notifiedAt)
	if closure.DeadlineAt != nil {
		event = event.Time("deadline_at", *closure.DeadlineAt)
	}
	event.Msg("hosted collection closure acknowledged")
	return server.JSON(w, http.StatusOK, hostedClosureResponse{CollectionID: id, Closure: closure})
}

// cancelHostedClosure withdraws an active closure before its export window
// ends. A repeated cancellation is safe; cancelling an ended window is not.
func (a *app) cancelHostedClosure(w http.ResponseWriter, r *http.Request) error {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		log.Warn().Str("action", "cancel").Str("outcome", "invalid_collection_id").
			Str("collection_id", chi.URLParam(r, "id")).Msg("hosted collection cancellation rejected")
		return validate.NewRequestError(errors.New("valid collection UUID required"), http.StatusBadRequest)
	}
	var body struct {
		Revision int64 `json:"revision"`
	}
	if err := decodeCloudRequest(w, r, &body); err != nil {
		log.Warn().Str("collection_id", id.String()).Str("action", "cancel").
			Str("outcome", "invalid_request").Msg("hosted collection cancellation rejected")
		return err
	}
	if body.Revision < 1 {
		log.Warn().Str("collection_id", id.String()).Str("action", "cancel").
			Str("outcome", "invalid_revision").Int64("revision", body.Revision).
			Msg("hosted collection cancellation rejected")
		return validate.NewRequestError(errors.New("positive revision required"), http.StatusBadRequest)
	}
	closure, err := a.repos.Groups.CancelHostedClosure(r.Context(), id, body.Revision)
	if errors.Is(err, repo.ErrClosureWindowEnded) {
		log.Warn().Str("collection_id", id.String()).Str("action", "cancel").
			Int64("revision", body.Revision).Msg("hosted collection cancellation refused after export window")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if errors.Is(err, repo.ErrClosureConflict) {
		log.Warn().Str("collection_id", id.String()).Str("action", "cancel").
			Int64("revision", body.Revision).Msg("hosted collection cancellation conflict")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if err != nil {
		return err
	}
	event := log.Info().Str("collection_id", id.String()).Str("action", "cancel").
		Int64("revision", body.Revision)
	if closure != nil {
		event = event.Str("state", string(closure.State))
	}
	event.Msg("hosted collection closure cancellation acknowledged")
	return server.JSON(w, http.StatusOK, hostedClosureResponse{CollectionID: id, Closure: closure})
}
