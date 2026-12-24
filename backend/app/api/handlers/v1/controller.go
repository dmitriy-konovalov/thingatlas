// Package v1 provides the API handlers for version 1 of the API.
package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/hay-kot/httpkit/server"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/app/api/providers"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"

	"github.com/olahol/melody"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

// multipartFormError translates a ParseMultipartForm failure into a
// RequestError. A body that tripped the MaxBytesReader cap installed by the
// body-size middleware surfaces as 413 with an explicit message instead of a
// misleading 400 "failed to parse multipart form" (#1538).
func multipartFormError(err error) error {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return validate.NewRequestError(
			fmt.Errorf("uploaded file exceeds the size limit of %d bytes", maxBytesErr.Limit),
			http.StatusRequestEntityTooLarge)
	}
	return validate.NewRequestError(errors.New("failed to parse multipart form"), http.StatusBadRequest)
}

type Results[T any] struct {
	Items []T `json:"items"`
}

func WrapResults[T any](items []T) Results[T] {
	return Results[T]{Items: items}
}

type Wrapped struct {
	Item interface{} `json:"item"`
}

func Wrap(v any) Wrapped {
	return Wrapped{Item: v}
}

func WithMaxUploadSize(maxUploadSize int64) func(*V1Controller) {
	return func(ctrl *V1Controller) {
		ctrl.maxUploadSize = maxUploadSize
	}
}

func WithMaxImportSize(maxImportSize int64) func(*V1Controller) {
	return func(ctrl *V1Controller) {
		ctrl.maxImportSize = maxImportSize
	}
}

// WithMaxParseMemory retains the configured multipart memory threshold. The
// streaming collection ZIP import uses MultipartReader and does not call
// ParseMultipartForm; this option stays wired for multipart form handlers.
func WithMaxParseMemory(maxParseMemory int64) func(*V1Controller) {
	return func(ctrl *V1Controller) {
		ctrl.maxParseMemory = maxParseMemory
	}
}

func WithDemoStatus(demoStatus bool) func(*V1Controller) {
	return func(ctrl *V1Controller) {
		ctrl.isDemo = demoStatus
	}
}

func WithRegistration(allowRegistration bool) func(*V1Controller) {
	return func(ctrl *V1Controller) {
		ctrl.allowRegistration = allowRegistration
	}
}

func WithSecureCookies(secure bool) func(*V1Controller) {
	return func(ctrl *V1Controller) {
		ctrl.cookieSecure = secure
	}
}

func WithURL(url string) func(*V1Controller) {
	return func(ctrl *V1Controller) {
		ctrl.url = url
	}
}

type V1Controller struct {
	repo              *repo.AllRepos
	svc               *services.AllServices
	bus               *eventbus.EventBus
	config            *config.Config
	oidcProvider      *providers.OIDCProvider
	url               string
	maxUploadSize     int64
	maxImportSize     int64
	maxParseMemory    int64
	cookieSecure      bool
	isDemo            bool
	allowRegistration bool
}

type (
	ReadyFunc func() bool

	Build struct {
		Version   string `json:"version"`
		Commit    string `json:"commit"`
		BuildTime string `json:"buildTime"`
	}

	// CorrespondingSource repeats the build identity so the public offer can
	// be checked against the running build without a second request.
	CorrespondingSource struct {
		URL     string `json:"url"`
		Version string `json:"version"`
		Commit  string `json:"commit"`
	}

	APISummary struct {
		Healthy           bool            `json:"health"`
		Versions          []string        `json:"versions"`
		Title             string          `json:"title"`
		Message           string          `json:"message"`
		Build             Build           `json:"build"`
		Latest            services.Latest `json:"latest"`
		Demo              bool            `json:"demo"`
		AllowRegistration bool            `json:"allowRegistration"`
		Cloud             bool            `json:"cloud,omitempty"`
		// PersonalDataConsent reports that the hosted repeat-consent gate is on,
		// so the release check can tell a core that applies it from an older
		// image. It is omitted in self-hosted mode and when the gate is off.
		PersonalDataConsent bool `json:"personalDataConsent,omitempty"`
		// Cabinet carries the hosted account screens so a signed-in user can open
		// personal settings instead of the core's local profile forms. It is
		// absent in self-hosted mode.
		Cabinet *CabinetStatus `json:"cabinet,omitempty"`
		// Docs carries the deployment's own help site so the client links to
		// the configured documentation instead of the upstream HomeBox site.
		// It is absent when no address is configured or in self-hosted mode.
		Docs *DocsStatus `json:"docs,omitempty"`

		CorrespondingSource *CorrespondingSource `json:"correspondingSource,omitempty"`
		LabelPrinting       bool                 `json:"labelPrinting"`
		OIDC                OIDCStatus           `json:"oidc"`
		Telemetry           TelemetryStatus      `json:"telemetry"`
	}

	// CabinetStatus repeats the configured cabinet entry points so the client
	// follows the deployment configuration instead of hardcoding them.
	CabinetStatus struct {
		HomeURL     string `json:"homeUrl"`
		PasswordURL string `json:"passwordUrl"`
	}

	// DocsStatus is the base address of the deployment's help site. The client
	// builds the help links it covers from this address.
	DocsStatus struct {
		URL string `json:"url"`
	}

	OIDCStatus struct {
		ButtonText   string `json:"buttonText,omitempty"`
		Enabled      bool   `json:"enabled"`
		AutoRedirect bool   `json:"autoRedirect,omitempty"`
		AllowLocal   bool   `json:"allowLocal"`
	}

	TelemetryStatus struct {
		Enabled bool `json:"enabled"`
	}
)

func NewControllerV1(svc *services.AllServices, repos *repo.AllRepos, bus *eventbus.EventBus, config *config.Config, options ...func(*V1Controller)) *V1Controller {
	ctrl := &V1Controller{
		repo:              repos,
		svc:               svc,
		allowRegistration: true,
		bus:               bus,
		config:            config,
	}

	for _, opt := range options {
		opt(ctrl)
	}

	ctrl.initOIDCProvider()

	return ctrl
}

func (ctrl *V1Controller) initOIDCProvider() {
	if !ctrl.config.OIDC.Enabled {
		return
	}
	oidcProvider, err := providers.NewOIDCProvider(
		ctrl.svc.User,
		ctrl.svc.HostedSessions,
		&ctrl.config.OIDC,
		&ctrl.config.Options,
		ctrl.cookieSecure,
		ctrl.config.Cloud.Enabled,
	)
	if err != nil {
		log.Error().Str("event", oplog.EventHostedOIDC).Str("error_type", oplog.ErrorType(err)).Msg("failed to initialize OIDC provider at startup")
	} else {
		ctrl.oidcProvider = oidcProvider
		log.Info().Str("event", oplog.EventHostedOIDC).Bool("hosted", ctrl.config.Cloud.Enabled).Msg("OIDC provider initialized successfully at startup")
	}
}

// HandleBase godoc
//
//	@Summary	Application Info
//	@Tags		Base
//	@Produce	json
//	@Success	200	{object}	APISummary
//	@Router		/v1/status [GET]
func (ctrl *V1Controller) HandleBase(ready ReadyFunc, build Build) errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		summary := APISummary{
			Healthy:             ready(),
			Title:               "Homebox",
			Message:             "Track, Manage, and Organize your Things",
			Build:               build,
			Latest:              ctrl.svc.BackgroundService.GetLatestVersion(),
			Demo:                ctrl.isDemo,
			AllowRegistration:   ctrl.allowRegistration,
			Cloud:               ctrl.config.Cloud.Enabled,
			PersonalDataConsent: ctrl.config.Cloud.PersonalDataConsentEnabled(),
			LabelPrinting:       ctrl.config.LabelMaker.PrintCommand != nil,
			OIDC: OIDCStatus{
				Enabled:      ctrl.oidcProvider != nil,
				ButtonText:   ctrl.config.OIDC.ButtonText,
				AutoRedirect: ctrl.config.OIDC.AutoRedirect,
				AllowLocal:   ctrl.config.Options.AllowLocalLogin,
			},
			Telemetry: TelemetryStatus{
				Enabled: ctrl.config.Otel.Enabled,
			},
		}

		// Hosted account settings live in the cabinet. The client uses these
		// configured addresses for the sidebar account link and the password
		// action; self-hosted installations keep their local profile.
		if ctrl.config.Cloud.Enabled {
			summary.Cabinet = &CabinetStatus{
				HomeURL:     ctrl.config.Cloud.CabinetHomeURL,
				PasswordURL: ctrl.config.Cloud.CabinetPasswordURL,
			}
			// The help address is optional; without it the client keeps the
			// upstream HomeBox documentation links.
			if docsURL := ctrl.config.Cloud.DocsURL; docsURL != "" {
				summary.Docs = &DocsStatus{URL: docsURL}
			}
		}

		// The AGPLv3 section 13 offer is part of the public status so it is
		// available before sign-in and does not depend on collection activity.
		if ctrl.config.Cloud.Enabled && build.Commit != "" {
			if sourceURL := ctrl.config.Cloud.CorrespondingSourceURLFor(build.Version, build.Commit); sourceURL != "" {
				summary.CorrespondingSource = &CorrespondingSource{
					URL:     sourceURL,
					Version: build.Version,
					Commit:  build.Commit,
				}
			}
		}

		return server.JSON(w, http.StatusOK, summary)
	}
}

// HandleCurrency godoc
//
//	@Summary	Currency
//	@Tags		Base
//	@Produce	json
//	@Success	200	{object}	currencies.Currency
//	@Router		/v1/currencies [GET]
func (ctrl *V1Controller) HandleCurrency() errchain.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		// Set Cache for 10 Minutes
		w.Header().Set("Cache-Control", "max-age=600")

		return server.JSON(w, http.StatusOK, ctrl.svc.Currencies.Slice())
	}
}

// HostedStreamInterval controls how often an open stream rechecks hosted
// access. Production uses ten seconds; tests shorten it to observe revocation
// without waiting for a real 300-second lease.
var HostedStreamInterval = 10 * time.Second

// hostedStreamAuthorized reports whether an open stream may keep delivering
// protected events. A revoked session, an expired lease, or an unavailable
// status check all deny delivery.
func (ctrl *V1Controller) hostedStreamAuthorized(ctx context.Context) bool {
	id := services.UseHostedSessionCtx(ctx)
	if id == uuid.Nil {
		return true
	}
	if ctrl.svc.HostedSessions == nil {
		return false
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return ctrl.svc.HostedSessions.Authorize(checkCtx, id) == nil
}

func (ctrl *V1Controller) HandleCacheWS() errchain.HandlerFunc {
	if ctrl.svc.Group.HasMembershipJournal() {
		return ctrl.handleJournaledCacheWS()
	}

	m := melody.New()
	m.Upgrader.Subprotocols = []string{"hb-auth"}

	m.HandleConnect(func(s *melody.Session) {
		auth := services.NewContext(s.Request.Context())
		s.Set("gid", auth.GID)
	})

	canReceive := func(s *melody.Session) bool {
		if !ctrl.config.Cloud.Enabled {
			return true
		}
		auth := services.NewContext(s.Request.Context())
		ctx, cancel := context.WithTimeout(auth.Context, 2*time.Second)
		defer cancel()
		auth.Context = ctx
		return ctrl.svc.Group.CanReceiveHostedCollectionEvents(auth) && ctrl.hostedStreamAuthorized(auth.Context)
	}

	ctrl.subscribeCacheEvents(func(gid uuid.UUID, message []byte) {
		_ = m.BroadcastFilter(message, func(s *melody.Session) bool {
			sessionGroup, ok := s.Get("gid")
			return ok && sessionGroup == gid && canReceive(s)
		})
	})

	interval := HostedStreamInterval
	go func() {
		ping := time.NewTicker(interval)
		defer ping.Stop()
		for range ping.C {
			_ = m.BroadcastFilter(cachePing, canReceive)
			// Closing the connection, not merely skipping a frame, makes an
			// already-open stream stop protected delivery when the session
			// ends without a new browser request.
			sessions, err := m.Sessions()
			if err != nil {
				continue
			}
			for _, s := range sessions {
				if !canReceive(s) {
					_ = s.Close()
				}
			}
		}
	}()

	return func(w http.ResponseWriter, r *http.Request) error {
		return m.HandleRequest(w, r)
	}
}

type cacheEvent struct {
	Event string `json:"event"`
}

var cachePing = []byte(`{"event":"ping"}`)

func (ctrl *V1Controller) subscribeCacheEvents(send func(uuid.UUID, []byte)) {
	factory := func(e string) func(data any) {
		// The payload depends only on the event name, so marshal it once at
		// subscription time instead of on every dispatch.
		jsonBytes, err := json.Marshal(cacheEvent{Event: e})
		if err != nil {
			log.Error().Str("event", oplog.EventBackground).Str("code", "event_marshal_failed").Str("error_type", oplog.ErrorType(err)).Msg("error marshaling cache event")
			return func(any) {}
		}

		return func(data any) {
			eventData, ok := data.(eventbus.GroupMutationEvent)
			if !ok {
				log.Warn().Str("event", oplog.EventBackground).Str("code", "invalid_event_data").Msg("invalid cache event data")
				return
			}

			send(eventData.GID, jsonBytes)
		}
	}

	ctrl.bus.Subscribe(eventbus.EventTagMutation, factory("tag.mutation"))
	ctrl.bus.Subscribe(eventbus.EventEntityMutation, factory("entity.mutation"))
	ctrl.bus.Subscribe(eventbus.EventUserMutation, factory("user.mutation"))
	ctrl.bus.Subscribe(eventbus.EventExportMutation, factory("export.mutation"))
	ctrl.bus.Subscribe(eventbus.EventImportMutation, factory("import.mutation"))
}
