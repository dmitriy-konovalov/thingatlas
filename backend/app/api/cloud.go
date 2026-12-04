package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/mail"
	"net/textproto"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/pkgs/mailer"
)

func (a *app) mountCloudRoutes(r chi.Router, chain *errchain.ErrChain) {
	r.Route("/api/service/v1", func(r chi.Router) {
		r.NotFound(http.NotFound)
		if !a.conf.Cloud.Enabled {
			return
		}
		r.Post("/collections", chain.ToHandlerFunc(a.prepareHostedCollection, a.mwCloudServiceAuth))
		r.Put("/collections/{id}/activity", chain.ToHandlerFunc(a.setHostedActivity, a.mwCloudServiceAuth))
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
	active := a.mwActiveCollection(next)
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		owner, err := a.repos.Groups.IsOwnerOf(auth, auth.UID, auth.GID)
		if err != nil {
			return err
		}
		if owner {
			return next.ServeHTTP(w, r)
		}
		return active.ServeHTTP(w, r)
	})
}

func (a *app) mwCloudServiceAuth(next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		proxyHTTPS := a.conf.Options.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https"
		if r.TLS == nil && !proxyHTTPS {
			return validate.NewRequestError(errors.New("HTTPS required"), http.StatusForbidden)
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		got, expected := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(a.conf.Cloud.ServiceToken))
		if !ok || a.conf.Cloud.ServiceToken == "" || subtle.ConstantTimeCompare(got[:], expected[:]) != 1 {
			return validate.NewUnauthorizedError()
		}
		w.Header().Set("Cache-Control", "no-store")
		return next.ServeHTTP(w, r)
	})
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

func (a *app) prepareHostedCollection(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		OperationID string `json:"operationId"`
		Name        string `json:"name"`
		OwnerEmail  string `json:"ownerEmail"`
	}
	if err := decodeCloudRequest(w, r, &body); err != nil {
		return err
	}
	body.OperationID = strings.TrimSpace(body.OperationID)
	body.Name = strings.TrimSpace(body.Name)
	body.OwnerEmail = strings.ToLower(strings.TrimSpace(body.OwnerEmail))
	addr, err := mail.ParseAddress(body.OwnerEmail)
	if body.OperationID == "" || len(body.OperationID) > 128 ||
		body.Name == "" || utf8.RuneCountInString(body.Name) > 255 ||
		len(body.OwnerEmail) > 255 || err != nil || addr.Address != body.OwnerEmail ||
		strings.ContainsRune(body.OperationID+body.Name, '\x00') {
		return validate.NewRequestError(errors.New("valid operationId, name, and ownerEmail are required"), http.StatusBadRequest)
	}

	prepared, err := a.services.Group.PrepareHostedCollection(services.NewContext(r.Context()), body.OperationID, body.Name, body.OwnerEmail)
	if errors.Is(err, services.ErrProvisionConflict) {
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if err != nil {
		return err
	}

	if prepared.InvitationToken != "" {
		deliver := a.deliverOwnerInvitation
		if deliver == nil {
			deliver = a.sendOwnerInvitation
		}
		if err := deliver(body.OwnerEmail, prepared.InvitationToken); err != nil {
			event := log.Warn().Str("collection_id", prepared.ID.String()).Type("error_type", err)
			var smtpErr *textproto.Error
			if errors.As(err, &smtpErr) {
				event = event.Int("smtp_status", smtpErr.Code)
			}
			event.Msg("owner invitation delivery failed")
			return validate.NewRequestError(errors.New("owner invitation delivery failed; retry preparation"), http.StatusServiceUnavailable)
		}
		if err := a.repos.Groups.MarkOwnerInvitationSent(r.Context(), prepared.ID, prepared.InvitationToken); err != nil {
			return err
		}
	}

	log.Info().Str("collection_id", prepared.ID.String()).Msg("hosted collection preparation acknowledged")
	return server.JSON(w, http.StatusOK, struct {
		CollectionID uuid.UUID `json:"collectionId"`
	}{CollectionID: prepared.ID})
}

func (a *app) sendOwnerInvitation(email, token string) error {
	// A URL fragment keeps the one-time credential out of HTTP paths,
	// reverse-proxy logs, and Referer headers.
	link := strings.TrimRight(a.conf.Options.Hostname, "/") + "/#owner-invitation=" + url.QueryEscape(token)
	message := mailer.NewMessageBuilder().
		SetFrom("ThingAtlas", a.mailer.From).
		SetTo("", email).
		SetSubject("Confirm your ThingAtlas collection").
		SetBody(`<p>You have been invited to own a ThingAtlas collection.</p><p><a href="` +
			html.EscapeString(link) + `">Confirm the invitation</a> within seven days.</p>`).
		Build()
	return a.mailer.Send(message)
}

func (a *app) setHostedActivity(w http.ResponseWriter, r *http.Request) error {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		return validate.NewRequestError(errors.New("valid collection UUID required"), http.StatusBadRequest)
	}
	var body struct {
		Revision int64 `json:"revision"`
		Active   *bool `json:"active"`
	}
	if err := decodeCloudRequest(w, r, &body); err != nil {
		return err
	}
	if body.Revision < 1 || body.Active == nil {
		return validate.NewRequestError(errors.New("positive revision and explicit active flag required"), http.StatusBadRequest)
	}
	confirmed, err := a.repos.Groups.SetHostedActivity(r.Context(), id, repo.ConfirmedActivity{
		Revision: body.Revision, Active: *body.Active,
	})
	if errors.Is(err, repo.ErrActivityConflict) {
		log.Warn().Str("collection_id", id.String()).Int64("revision", body.Revision).Msg("hosted collection activity conflict")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if err != nil {
		return err
	}
	log.Info().Str("collection_id", id.String()).Int64("requested_revision", body.Revision).
		Int64("confirmed_revision", confirmed.Revision).Bool("active", confirmed.Active).
		Msg("hosted collection activity acknowledged")
	return server.JSON(w, http.StatusOK, confirmed)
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
