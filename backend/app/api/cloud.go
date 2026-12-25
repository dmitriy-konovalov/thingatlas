package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
)

func (a *app) mountCloudRoutes(r chi.Router, chain *errchain.ErrChain) {
	// The public listener never serves the private MCP interface. The
	// dedicated adapter reaches it only on the private listener.
	r.HandleFunc("/api/internal/*", http.NotFound)
	r.Route("/api/service/v1", func(r chi.Router) {
		r.NotFound(http.NotFound)
		if !a.conf.Cloud.Enabled {
			return
		}
		r.Put("/commercial-snapshots", chain.ToHandlerFunc(a.putCommercialSnapshot, a.mwCloudCommercialAuth))
		r.Post("/commercial-usage", chain.ToHandlerFunc(a.getCommercialUsage, a.mwCloudUsageAuth))
		r.Post("/collections", chain.ToHandlerFunc(a.prepareHostedCollection, a.mwCloudServiceAuth))
		r.Post("/collections/{id}/preparation-invitation", chain.ToHandlerFunc(a.reissuePreparationInvitation, a.mwCloudServiceAuth))
		r.Delete("/collections/{id}/preparation", chain.ToHandlerFunc(a.cancelHostedPreparation, a.mwCloudServiceAuth))
		r.Put("/collections/{id}/closure", chain.ToHandlerFunc(a.setHostedClosure, a.mwCloudServiceAuth))
		r.Delete("/collections/{id}/closure", chain.ToHandlerFunc(a.cancelHostedClosure, a.mwCloudServiceAuth))
		r.Put("/collections/{id}/deletion", chain.ToHandlerFunc(a.deleteHostedCollection, a.mwCloudServiceAuth))
		r.Put("/accounts/deletion", chain.ToHandlerFunc(a.deleteHostedAccount, a.mwCloudServiceAuth))
		r.Get("/restore", chain.ToHandlerFunc(a.getRestoreState, a.mwCloudServiceAuth))
		r.Post("/restore/reconcile", chain.ToHandlerFunc(a.reconcileRestore, a.mwCloudServiceAuth))
		r.Post("/offline/epoch/rotate", chain.ToHandlerFunc(a.rotateOfflineReplayEpoch, a.mwCloudServiceAuth))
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
		var (
			ok  bool
			err error
		)
		if services.IsAppKeyAuth(r.Context()) {
			// App keys never inherit the owner's closed-collection exception:
			// they use only collections open for ordinary use.
			ok, err = a.repos.Groups.HostedMemberCanUseCollection(auth, auth.UID, auth.GID)
		} else {
			ok, err = a.repos.Groups.HostedOwnerOrUsable(auth, auth.UID, auth.GID)
		}
		if err != nil {
			return err
		}
		if !ok {
			return validate.NewRequestError(repo.ErrCollectionUnavailable, http.StatusForbidden)
		}
		return next.ServeHTTP(w, r)
	})
}

// mwRestoreWrites closes ordinary collection writes while a restored working
// copy waits for its shared reconciliation. Reads keep their verified-collection
// path; the commercial snapshot floor still closes ordinary access until the
// producer redelivers it. Authentication, account management and the service
// API are outside this gate so the operator can finish the recovery.
func (a *app) mwRestoreWrites(next errchain.Handler) errchain.Handler {
	if !a.conf.Cloud.Enabled {
		return next
	}
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			return next.ServeHTTP(w, r)
		}
		if !a.services.Restore.WritesOpen() {
			return validate.NewRequestError(services.ErrRestoreWritesClosed, http.StatusServiceUnavailable)
		}
		return next.ServeHTTP(w, r)
	})
}

// mwRestoreFiles closes file delivery for a collection whose restored files
// could not be verified. Record reads stay available; the reason is logged,
// not returned, so a client cannot probe storage paths.
func (a *app) mwRestoreFiles(next errchain.Handler) errchain.Handler {
	if !a.conf.Cloud.Enabled {
		return next
	}
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		allowed, err := a.services.Restore.FilesAllowed(auth, auth.GID)
		if err != nil {
			return err
		}
		if !allowed {
			return validate.NewRequestError(services.ErrRestoreFilesUnavailable, http.StatusServiceUnavailable)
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
		// Only after the service credential is verified may the caller choose
		// its correlation ID. The cabinet forwards it so an operator can join
		// both sides of one hosted operation.
		r = mid.AdoptServiceRequestID(w, r)
		return next.ServeHTTP(w, r)
	})
}

// mwCloudCommercialAuth accepts only the dedicated commercial credential. It
// cannot authorize closure or preparation, and the operator service token
// cannot deliver snapshots.
func (a *app) mwCloudCommercialAuth(next errchain.Handler) errchain.Handler {
	return a.mwCloudCredentialAuth(a.conf.Cloud.CommercialToken, next)
}

// mwCloudUsageAuth accepts only the read-only usage credential. It cannot
// deliver snapshots, prepare or close collections, delete accounts or act as a
// user, and the write credentials cannot read another profile's usage.
func (a *app) mwCloudUsageAuth(next errchain.Handler) errchain.Handler {
	return a.mwCloudCredentialAuth(a.conf.Cloud.UsageToken, next)
}

// mwCloudCredentialAuth admits one credential over HTTPS and answers with the
// commercial contract's JSON codes. The lifecycle service middleware keeps the
// ordinary request error shape.
func (a *app) mwCloudCredentialAuth(expected string, next errchain.Handler) errchain.Handler {
	return errchain.HandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		proxyHTTPS := a.conf.Options.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https"
		if r.TLS == nil && !proxyHTTPS {
			return server.JSON(w, http.StatusForbidden, cloudErrorResponse{Code: "forbidden"})
		}
		w.Header().Set("Cache-Control", "no-store")
		if !a.matchesCloudToken(r, expected) {
			return server.JSON(w, http.StatusUnauthorized, cloudErrorResponse{Code: "invalidCredential"})
		}
		r = mid.AdoptServiceRequestID(w, r)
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

// cloudCodeUnavailable is the shared code for a storage or downstream
// failure, which callers must not mistake for an empty or missing result.
const cloudCodeUnavailable = "unavailable"

// restoreCollectionState shows one collection's file-delivery gate. Record
// reads are governed by the ordinary verified-collection checks and are not
// reported here.
type restoreCollectionState struct {
	CollectionID uuid.UUID `json:"collectionId"`
	Files        string    `json:"files"`
	Reason       string    `json:"reason,omitempty"`
}

type restoreResponse struct {
	BackupID        string                   `json:"backupId,omitempty"`
	ConsistentPoint *time.Time               `json:"consistentPoint,omitempty"`
	StartedAt       *time.Time               `json:"startedAt,omitempty"`
	PreparedAt      *time.Time               `json:"preparedAt,omitempty"`
	ReconciledAt    *time.Time               `json:"reconciledAt,omitempty"`
	Phase           string                   `json:"phase"`
	QueueFailed     int                      `json:"queueFailed"`
	Collections     []restoreCollectionState `json:"collections"`
	Accounting      []map[string]any         `json:"accounting"`
	BlockingReasons []string                 `json:"blockingReasons"`
}

type restoreErrorResponse struct {
	Code    string   `json:"code"`
	Reasons []string `json:"reasons,omitempty"`
}

func restoreStateResponse(run repo.RestoreRunOut, found bool) restoreResponse {
	if !found {
		return restoreResponse{
			Phase:       "none",
			Collections: []restoreCollectionState{},
			Accounting:  []map[string]any{},
		}
	}
	collections := make([]restoreCollectionState, 0, len(run.AttachmentChecks))
	for raw, reason := range run.AttachmentChecks {
		id, err := uuid.Parse(raw)
		if err != nil {
			continue
		}
		state := restoreCollectionState{CollectionID: id, Files: "verified"}
		if reason != "" {
			state.Files = "blocked"
			state.Reason = reason
		}
		collections = append(collections, state)
	}
	slices.SortFunc(collections, func(a, b restoreCollectionState) int {
		return strings.Compare(a.CollectionID.String(), b.CollectionID.String())
	})
	consistentPoint := run.ConsistentPoint
	startedAt := run.StartedAt
	return restoreResponse{
		BackupID:        run.BackupID,
		ConsistentPoint: &consistentPoint,
		StartedAt:       &startedAt,
		PreparedAt:      run.PreparedAt,
		ReconciledAt:    run.ReconciledAt,
		Phase:           run.Phase(),
		QueueFailed:     run.QueueFailed,
		Collections:     collections,
		Accounting:      run.Accounting,
		BlockingReasons: run.BlockingReasons,
	}
}

// getRestoreState reports the current restore marker, the read/write phase and
// per-collection file verification. It is the operator's view of what is open.
func (a *app) getRestoreState(w http.ResponseWriter, r *http.Request) error {
	run, found, err := a.services.Restore.Status(r.Context())
	if err != nil {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("error_type", oplog.ErrorType(err)).Msg("could not read the instance restore state")
		return server.JSON(w, http.StatusServiceUnavailable, cloudErrorResponse{Code: cloudCodeUnavailable})
	}
	return server.JSON(w, http.StatusOK, restoreStateResponse(run, found))
}

// reconcileRestore confirms the shared accounting and queue reconciliation and
// opens collection writes. A blocking discrepancy keeps writes closed and
// returns the findings. An exact retry after success returns the same state.
func (a *app) reconcileRestore(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		BackupID string `json:"backupId,omitempty"`
	}
	if err := decodeCloudRequest(w, r, &body); err != nil {
		return err
	}
	backupID := strings.TrimSpace(body.BackupID)
	if backupID == "" {
		return validate.NewRequestError(errors.New("backupId is required"), http.StatusBadRequest)
	}
	run, err := a.services.Restore.Reconcile(r.Context(), backupID)
	switch {
	case err == nil:
		log.Info().Str("event", oplog.EventHostedCollection).Str("backup_id", run.BackupID).Msg("instance restore reconciliation confirmed")
		return server.JSON(w, http.StatusOK, restoreStateResponse(run, true))
	case errors.Is(err, services.ErrRestoreMissing):
		return server.JSON(w, http.StatusNotFound, cloudErrorResponse{Code: "notFound"})
	case errors.Is(err, services.ErrRestoreMismatch):
		return server.JSON(w, http.StatusConflict, cloudErrorResponse{Code: "backupMismatch"})
	case errors.Is(err, services.ErrRestoreBlocked):
		return server.JSON(w, http.StatusConflict, restoreErrorResponse{
			Code:    "reconciliationBlocked",
			Reasons: run.BlockingReasons,
		})
	case errors.Is(err, repo.ErrRestoreNotPrepared):
		return server.JSON(w, http.StatusConflict, cloudErrorResponse{Code: "notPrepared"})
	default:
		log.Warn().Str("event", oplog.EventHostedCollection).Str("error_type", oplog.ErrorType(err)).Msg("instance restore reconciliation failed")
		return server.JSON(w, http.StatusServiceUnavailable, cloudErrorResponse{Code: cloudCodeUnavailable})
	}
}

// putCommercialSnapshot records one commercial snapshot for this instance. The
// success body always describes the recorded snapshot, which may be older than
// the submitted one when the delivery is stale.
func (a *app) putCommercialSnapshot(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		oplog.Warn(r.Context(), oplog.EventCommercialSnap).Str("code", "invalid_snapshot").
			Msg("commercial snapshot body rejected")
		return server.JSON(w, http.StatusBadRequest, cloudErrorResponse{Code: "invalidSnapshot"})
	}
	ack, err := a.services.Commercial.DeliverCommercialSnapshot(
		r.Context(), a.conf.Cloud.InstanceID, body, time.Now(),
	)
	switch {
	case err == nil:
		oplog.Info(r.Context(), oplog.EventCommercialSnap).
			Str("code", "accepted").
			Str("instance_id", ack.InstanceID).
			Int64("revision", ack.Revision).
			Str("delivery", ack.Delivery).
			Str("owned_scope", ack.Scopes.OwnedCollections).
			Str("personal_scope", ack.Scopes.PersonalCapabilities).
			Msg("commercial snapshot acknowledged")
		return server.JSON(w, http.StatusOK, ack)
	case errors.Is(err, services.ErrCommercialInvalidSnapshot):
		oplog.Warn(r.Context(), oplog.EventCommercialSnap).Str("code", "invalid_snapshot").
			Msg("commercial snapshot rejected")
		return server.JSON(w, http.StatusBadRequest, cloudErrorResponse{Code: "invalidSnapshot"})
	case errors.Is(err, services.ErrCommercialUnsupportedVersion):
		oplog.Warn(r.Context(), oplog.EventCommercialSnap).Str("code", "unsupported_version").
			Msg("commercial snapshot rejected")
		return server.JSON(w, http.StatusUnprocessableEntity, cloudErrorResponse{Code: "unsupportedVersion"})
	case errors.Is(err, services.ErrCommercialForbidden):
		oplog.Warn(r.Context(), oplog.EventCommercialSnap).Str("code", "forbidden").
			Msg("commercial snapshot rejected for another instance")
		return server.JSON(w, http.StatusForbidden, cloudErrorResponse{Code: "forbidden"})
	case errors.Is(err, repo.ErrCommercialRevisionConflict):
		oplog.Warn(r.Context(), oplog.EventCommercialSnap).Str("code", "revision_conflict").
			Msg("commercial snapshot rejected")
		return server.JSON(w, http.StatusConflict, cloudErrorResponse{Code: "revisionConflict"})
	default:
		oplog.Warn(r.Context(), oplog.EventCommercialSnap).Str("code", "unavailable").
			Msg("commercial snapshot could not be recorded")
		return server.JSON(w, http.StatusServiceUnavailable, cloudErrorResponse{Code: cloudCodeUnavailable})
	}
}

// hostedUsageQuery is the exact hosted identity key a trusted hosted client
// reads usage for. Both parts are compared exactly as stored; neither is
// normalized.
type hostedUsageQuery struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
}

// getCommercialUsage returns one profile's owner-wide commercial usage and the
// limits the core currently applies, using the same computation and JSON shape
// as the owner-facing summary. It is a pure read: a profile that has not signed
// in is reported as missing and is never created.
func (a *app) getCommercialUsage(w http.ResponseWriter, r *http.Request) error {
	var body hostedUsageQuery
	if err := decodeCloudRequest(w, r, &body); err != nil {
		return server.JSON(w, http.StatusBadRequest, cloudErrorResponse{Code: "invalidRequest"})
	}
	if body.Issuer == "" || body.Subject == "" {
		return server.JSON(w, http.StatusBadRequest, cloudErrorResponse{Code: "invalidRequest"})
	}
	usage, err := a.repos.Commercial.UsageSummaryForIdentity(r.Context(), body.Issuer, body.Subject)
	switch {
	case err == nil:
		return server.JSON(w, http.StatusOK, usage)
	case ent.IsNotFound(err):
		return server.JSON(w, http.StatusNotFound, cloudErrorResponse{Code: "profile_not_created"})
	default:
		log.Warn().Str("event", oplog.EventHostedCollection).Str("error_type", oplog.ErrorType(err)).Msg("commercial usage could not be read")
		return server.JSON(w, http.StatusServiceUnavailable, cloudErrorResponse{Code: cloudCodeUnavailable})
	}
}

type hostedPreparationIdentity struct {
	Iss string `json:"iss"`
	Sub string `json:"sub"`
}

type hostedPreparationResponse struct {
	CollectionID     uuid.UUID  `json:"collectionId"`
	Name             string     `json:"name,omitempty"`
	InvitationID     uuid.UUID  `json:"invitationId,omitempty"`
	Token            string     `json:"token,omitempty"`
	InvitationExpiry *time.Time `json:"invitationExpiresAt,omitempty"`
	AlreadyPrepared  bool       `json:"alreadyPrepared,omitempty"`
}

// prepareHostedCollection reserves one collection place for a known hosted
// identity and issues the one-time confirmation link. The lifecycle service
// token authorizes the operation; commercial and user credentials do not.
func (a *app) prepareHostedCollection(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		OperationID uuid.UUID                 `json:"operationId"`
		Name        string                    `json:"name"`
		Identity    hostedPreparationIdentity `json:"identity"`
		ExpiresAt   string                    `json:"expiresAt,omitempty"`
	}
	if err := decodeCloudRequest(w, r, &body); err != nil {
		return err
	}
	if body.OperationID == uuid.Nil {
		return validate.NewRequestError(errors.New("operationId is required"), http.StatusBadRequest)
	}
	var expiresAt time.Time
	if strings.TrimSpace(body.ExpiresAt) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(body.ExpiresAt))
		if err != nil {
			return validate.NewRequestError(errors.New("expiresAt must be an RFC 3339 timestamp"), http.StatusBadRequest)
		}
		expiresAt = parsed
	}
	result, err := a.services.Group.PrepareHostedCollection(r.Context(), services.HostedPreparationRequest{
		OperationID: body.OperationID,
		Name:        body.Name,
		Issuer:      body.Identity.Iss,
		Subject:     body.Identity.Sub,
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		return preparationError(err)
	}
	response := hostedPreparationResponse{
		CollectionID:    result.Group.ID,
		Name:            result.Group.Name,
		InvitationID:    result.Invitation.ID,
		Token:           result.Token,
		AlreadyPrepared: !result.Created,
	}
	if !result.Invitation.ExpiresAt.IsZero() {
		expiry := result.Invitation.ExpiresAt
		response.InvitationExpiry = &expiry
	}
	status := http.StatusCreated
	if !result.Created {
		status = http.StatusOK
	}
	return server.JSON(w, status, response)
}

// reissuePreparationInvitation replaces the confirmation link for an
// unconfirmed preparation. The previous link is revoked and journaled.
func (a *app) reissuePreparationInvitation(w http.ResponseWriter, r *http.Request) error {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		return validate.NewRequestError(errors.New("valid collection UUID required"), http.StatusBadRequest)
	}
	invitation, token, err := a.services.Group.ReissuePreparationInvitation(r.Context(), id)
	if err != nil {
		return preparationError(err)
	}
	response := hostedPreparationResponse{
		CollectionID: id,
		InvitationID: invitation.ID,
		Token:        token,
	}
	expiry := invitation.ExpiresAt
	response.InvitationExpiry = &expiry
	return server.JSON(w, http.StatusOK, response)
}

// cancelHostedPreparation cancels an unconfirmed preparation and frees its
// place. This is the only action that releases a preparation's reservation.
func (a *app) cancelHostedPreparation(w http.ResponseWriter, r *http.Request) error {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		return validate.NewRequestError(errors.New("valid collection UUID required"), http.StatusBadRequest)
	}
	if err := a.services.Group.CancelHostedPreparation(r.Context(), id); err != nil {
		return preparationError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func preparationError(err error) error {
	switch {
	case errors.Is(err, repo.ErrPreparationIdentity), errors.Is(err, services.ErrInvitationExpiryInvalid):
		return validate.NewRequestError(err, http.StatusBadRequest)
	case errors.Is(err, repo.ErrPreparationConflict), errors.Is(err, repo.ErrCollectionSlotUnavailable):
		return validate.NewRequestError(err, http.StatusConflict)
	case errors.Is(err, repo.ErrAccountDeletionPending):
		return validate.NewRequestError(err, http.StatusForbidden)
	case errors.Is(err, repo.ErrPreparationNotPending), ent.IsNotFound(err):
		return validate.NewRequestError(err, http.StatusNotFound)
	default:
		return err
	}
}

type hostedClosureResponse struct {
	CollectionID uuid.UUID          `json:"collectionId"`
	Closure      *repo.GroupClosure `json:"closure"`
}

type hostedCollectionDeletionResponse struct {
	CollectionID uuid.UUID                  `json:"collectionId"`
	Deletion     repo.CollectionDeletionOut `json:"deletion"`
}

// deleteHostedCollection confirms the final ban for a collection and runs the
// cleanup. The ban is durable before any success response; cleanup may still be
// pending and is visible as a retryable state.
func (a *app) deleteHostedCollection(w http.ResponseWriter, r *http.Request) error {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		return validate.NewRequestError(errors.New("valid collection UUID required"), http.StatusBadRequest)
	}
	var body struct {
		OperationID uuid.UUID `json:"operationId"`
	}
	if err := decodeCloudRequest(w, r, &body); err != nil {
		return err
	}
	if body.OperationID == uuid.Nil {
		return validate.NewRequestError(errors.New("operationId is required"), http.StatusBadRequest)
	}
	record, err := a.services.Group.FinalizeHostedCollection(r.Context(), id, body.OperationID)
	switch {
	case err == nil:
	case errors.Is(err, services.ErrCollectionCleanupPending):
		log.Warn().Str("event", oplog.EventHostedCollection).Str("error_type", oplog.ErrorType(err)).Str("collection_id", id.String()).
			Str("operation_id", body.OperationID.String()).Msg("hosted collection deletion cleanup is pending")
		return server.JSON(w, http.StatusAccepted, hostedCollectionDeletionResponse{CollectionID: id, Deletion: record})
	case errors.Is(err, services.ErrCollectionDeletionRequest):
		return server.JSON(w, http.StatusBadRequest, cloudErrorResponse{Code: "invalidRequest"})
	case errors.Is(err, repo.ErrCollectionDeletionNotEligible):
		return server.JSON(w, http.StatusConflict, cloudErrorResponse{Code: "notEligible"})
	case errors.Is(err, repo.ErrCollectionDeletionConflict):
		return server.JSON(w, http.StatusConflict, cloudErrorResponse{Code: "operationConflict"})
	case ent.IsNotFound(err):
		return server.JSON(w, http.StatusNotFound, cloudErrorResponse{Code: "notFound"})
	default:
		log.Warn().Str("event", oplog.EventHostedCollection).Str("error_type", oplog.ErrorType(err)).Str("collection_id", id.String()).Msg("hosted collection deletion failed")
		return server.JSON(w, http.StatusServiceUnavailable, cloudErrorResponse{Code: cloudCodeUnavailable})
	}
	status := http.StatusAccepted
	if record.Status == repo.CollectionDeletionCompleted {
		status = http.StatusOK
	}
	log.Info().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("operation_id", body.OperationID.String()).
		Str("reason_code", record.Reason).Str("state", record.Status).
		Msg("hosted collection deletion acknowledged")
	return server.JSON(w, status, hostedCollectionDeletionResponse{CollectionID: id, Deletion: record})
}

type hostedAccountDeletionResponse struct {
	Identity hostedPreparationIdentity `json:"identity"`
	Deletion repo.AccountDeletionOut   `json:"deletion"`
}

// deleteHostedAccount runs the operator account procedure. Without
// identityDeleted it closes the identity's own collections and cancels
// unfinished preparations; the operator repeats the same operation ID after
// removing the external identity to delete the local profile and memberships.
func (a *app) deleteHostedAccount(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		OperationID     uuid.UUID                 `json:"operationId"`
		Identity        hostedPreparationIdentity `json:"identity"`
		IdentityDeleted bool                      `json:"identityDeleted,omitempty"`
	}
	if err := decodeCloudRequest(w, r, &body); err != nil {
		return err
	}
	if body.OperationID == uuid.Nil {
		return validate.NewRequestError(errors.New("operationId is required"), http.StatusBadRequest)
	}
	record, err := a.services.Group.DeleteHostedIdentityAccount(r.Context(), services.HostedAccountDeletionRequest{
		OperationID:     body.OperationID,
		Issuer:          body.Identity.Iss,
		Subject:         body.Identity.Sub,
		IdentityDeleted: body.IdentityDeleted,
	})
	response := hostedAccountDeletionResponse{
		Identity: body.Identity,
		Deletion: record,
	}
	switch {
	case err == nil:
		oplog.Info(r.Context(), oplog.EventHostedAccountDeletion).Str("operation_id", body.OperationID.String()).
			Str("state", record.Status).Msg("hosted account deletion acknowledged")
		return server.JSON(w, http.StatusOK, response)
	case errors.Is(err, repo.ErrPreparationIdentity):
		return server.JSON(w, http.StatusBadRequest, cloudErrorResponse{Code: "invalidIdentity"})
	case errors.Is(err, repo.ErrAccountDeletionConflict):
		return server.JSON(w, http.StatusConflict, cloudErrorResponse{Code: "operationConflict"})
	case errors.Is(err, repo.ErrAccountDeletionOrder):
		return server.JSON(w, http.StatusConflict, cloudErrorResponse{Code: "collectionsPending"})
	default:
		oplog.Warn(r.Context(), oplog.EventHostedAccountDeletion).Str("code", "unavailable").
			Str("operation_id", body.OperationID.String()).
			Msg("hosted account deletion failed")
		return server.JSON(w, http.StatusServiceUnavailable, hostedAccountDeletionResponse{
			Identity: body.Identity,
			Deletion: record,
		})
	}
}

// setHostedClosure records an operator-confirmed closure and the notification
// that starts the owner's export window. The request is idempotent for the
// same notification time and cannot silently shorten or extend an active
// window.
func (a *app) setHostedClosure(w http.ResponseWriter, r *http.Request) error {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("action", "close").Str("outcome", "invalid_collection_id").
			Msg("hosted collection closure rejected")
		return validate.NewRequestError(errors.New("valid collection UUID required"), http.StatusBadRequest)
	}
	var body struct {
		Revision   int64  `json:"revision"`
		NotifiedAt string `json:"notifiedAt"`
	}
	if err := decodeCloudRequest(w, r, &body); err != nil {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "close").
			Str("outcome", "invalid_request").Msg("hosted collection closure rejected")
		return err
	}
	if body.Revision < 1 {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "close").
			Str("outcome", "invalid_revision").Int64("revision", body.Revision).
			Msg("hosted collection closure rejected")
		return validate.NewRequestError(errors.New("positive revision required"), http.StatusBadRequest)
	}
	notifiedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(body.NotifiedAt))
	if err != nil {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "close").
			Int64("revision", body.Revision).Str("outcome", "invalid_notified_at").
			Msg("hosted collection closure rejected")
		return validate.NewRequestError(errors.New("notifiedAt must be an RFC 3339 timestamp"), http.StatusBadRequest)
	}
	if notifiedAt.After(time.Now().Add(time.Minute)) {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "close").
			Int64("revision", body.Revision).
			Str("outcome", "future_notified_at").Msg("hosted collection closure rejected")
		return validate.NewRequestError(errors.New("notifiedAt must not be in the future"), http.StatusBadRequest)
	}
	closure, err := a.services.Group.SetHostedClosure(r.Context(), id, body.Revision, notifiedAt)
	if errors.Is(err, repo.ErrCollectionDeletionNotEligible) {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "close").
			Int64("revision", body.Revision).Msg("hosted collection closure refused during final deletion")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if errors.Is(err, repo.ErrClosureWindowEnded) {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "close").
			Int64("revision", body.Revision).Msg("hosted collection closure refused after export window")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if errors.Is(err, repo.ErrClosureConflict) {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "close").
			Int64("revision", body.Revision).
			Msg("hosted collection closure conflict")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if err != nil {
		return err
	}
	event := log.Info().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "close").
		Int64("revision", body.Revision)
	event.Msg("hosted collection closure acknowledged")
	return server.JSON(w, http.StatusOK, hostedClosureResponse{CollectionID: id, Closure: closure})
}

// cancelHostedClosure withdraws an active closure before its export window
// ends. A repeated cancellation is safe; cancelling an ended window is not.
func (a *app) cancelHostedClosure(w http.ResponseWriter, r *http.Request) error {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil || id == uuid.Nil {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("action", "cancel").Str("outcome", "invalid_collection_id").
			Msg("hosted collection cancellation rejected")
		return validate.NewRequestError(errors.New("valid collection UUID required"), http.StatusBadRequest)
	}
	var body struct {
		Revision int64 `json:"revision"`
	}
	if err := decodeCloudRequest(w, r, &body); err != nil {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "cancel").
			Str("outcome", "invalid_request").Msg("hosted collection cancellation rejected")
		return err
	}
	if body.Revision < 1 {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "cancel").
			Str("outcome", "invalid_revision").Int64("revision", body.Revision).
			Msg("hosted collection cancellation rejected")
		return validate.NewRequestError(errors.New("positive revision required"), http.StatusBadRequest)
	}
	closure, err := a.services.Group.CancelHostedClosure(r.Context(), id, body.Revision)
	if errors.Is(err, repo.ErrCollectionDeletionNotEligible) {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "cancel").
			Int64("revision", body.Revision).Msg("hosted collection cancellation refused during final deletion")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if errors.Is(err, repo.ErrClosureWindowEnded) {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "cancel").
			Int64("revision", body.Revision).Msg("hosted collection cancellation refused after export window")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if errors.Is(err, repo.ErrClosureConflict) {
		log.Warn().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "cancel").
			Int64("revision", body.Revision).Msg("hosted collection cancellation conflict")
		return validate.NewRequestError(err, http.StatusConflict)
	}
	if err != nil {
		return err
	}
	event := log.Info().Str("event", oplog.EventHostedCollection).Str("collection_id", id.String()).Str("action", "cancel").
		Int64("revision", body.Revision)
	if closure != nil {
		event = event.Str("state", string(closure.State))
	}
	event.Msg("hosted collection closure cancellation acknowledged")
	return server.JSON(w, http.StatusOK, hostedClosureResponse{CollectionID: id, Closure: closure})
}
