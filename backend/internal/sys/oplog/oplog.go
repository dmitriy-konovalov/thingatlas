// Package oplog defines the stable operational log vocabulary shared by the
// HTTP middleware, handlers and services. Every event carries a stable name in
// the "event" field and, inside a request, the same "request_id" as the final
// HTTP line. Values that identify a person, a credential or an external
// dependency's raw message never belong in an event.
package oplog

import (
	"context"
	"sync"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// Service is the service field emitted by every record in JSON mode.
const Service = "core"

// RequestIDHeader carries the correlation ID on trusted service hops and back
// to the ordinary client.
const RequestIDHeader = "X-Request-ID"

// Event names. Keep them stable: operators filter on these values and the
// JSON writer rejects anything outside this allowlist.
const (
	EventAppLog                     = "app.log"
	EventUnexpected                 = "log.unexpected"
	EventHTTPRequest                = "http.request"
	EventHTTPError                  = "http.error"
	EventHTTPPanic                  = "http.panic"
	EventHTTPServer                 = "http.server"
	EventLocalLogin                 = "auth.local_login"
	EventUserAccount                = "auth.user"
	EventPasswordReset              = "auth.password_reset"
	EventAttachmentAccess           = "attachment.access"
	EventAttachmentLifecycle        = "attachment.lifecycle"
	EventHostedOIDC                 = "hosted.oidc"
	EventHostedInvitation           = "hosted.invitation"
	EventHostedConsent              = "hosted.consent"
	EventCommercialSnap             = "hosted.commercial_snapshot"
	EventCommercialUsage            = "hosted.commercial_usage"
	EventHostedAccountDeletion      = "hosted.account_deletion"
	EventHostedSession              = "hosted.session"
	EventHostedAppKey               = "hosted.app_key"
	EventHostedCollection           = "hosted.collection"
	EventHostedMembershipRevocation = "hosted.membership_revocation"
	EventHostedCollectionClosure    = "hosted.collection_closure"
	EventHostedRestore              = "hosted.restore"
	EventHostedMaintenanceReminder  = "hosted.maintenance_reminder"
	EventBackground                 = "background.job"
	EventBackgroundNotifier         = "background.notifier"
	EventBackgroundExport           = "background.export"
	EventBackgroundImport           = "background.import"
	EventDatabase                   = "database"
	EventDatabaseMigration          = "database.migration"
	EventSearch                     = "search"
	EventStorage                    = "storage"
	EventServiceLifecycle           = "service.lifecycle"
	EventConfig                     = "config"
	EventOTel                       = "otel"
	EventAnalytics                  = "analytics"
	EventTelemetry                  = "telemetry"
	EventProductSearch              = "product_search"
	EventLabelmaker                 = "labelmaker"
	EventCurrencies                 = "currencies"
	EventDemo                       = "demo"
	EventRepo                       = "repo"
	EventNotifierConfig             = "notifier"
)

type contextKey struct{}

// Holder keeps the request ID mutable for the request's lifetime so a
// trusted service hop can adopt the caller's ID after authentication.
type Holder struct {
	mu sync.RWMutex
	id string
}

func (h *Holder) ID() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.id
}

// Adopt replaces the ID with a validated inbound value.
func (h *Holder) Adopt(id string) bool {
	if !ValidRequestID(id) {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.id = id
	return true
}

// NewContext stores a fresh server-assigned request ID in ctx.
func NewContext(ctx context.Context) (context.Context, *Holder) {
	holder := &Holder{id: uuid.NewString()}
	return context.WithValue(ctx, contextKey{}, holder), holder
}

// FromContext returns the request ID holder, or nil outside a request.
func FromContext(ctx context.Context) *Holder {
	holder, _ := ctx.Value(contextKey{}).(*Holder)
	return holder
}

// RequestID returns the current request ID, or an empty string.
func RequestID(ctx context.Context) string {
	if holder := FromContext(ctx); holder != nil {
		return holder.ID()
	}
	return ""
}

// ValidRequestID accepts exactly one opaque token: 1 to 64 ASCII letters,
// digits, dots, dashes or underscores. Everything else is replaced with a
// server-assigned ID so a caller cannot inject log syntax or unbounded data.
func ValidRequestID(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// Attach adds the request ID, when present, to an event.
func Attach(event *zerolog.Event, ctx context.Context) *zerolog.Event {
	if id := RequestID(ctx); id != "" {
		return event.Str("request_id", id)
	}
	return event
}

// Info starts an informational event with the shared request ID.
func Info(ctx context.Context, event string) *zerolog.Event {
	return Attach(log.Info().Str("event", event), ctx) //nolint:zerologlint // the caller dispatches the event
}

// Warn starts a warning event with the shared request ID.
func Warn(ctx context.Context, event string) *zerolog.Event {
	return Attach(log.Warn().Str("event", event), ctx) //nolint:zerologlint // the caller dispatches the event
}

// Error starts an error event with the shared request ID.
func Error(ctx context.Context, event string) *zerolog.Event {
	return Attach(log.Error().Str("event", event), ctx) //nolint:zerologlint // the caller dispatches the event
}

// Debug starts a debug event with the shared request ID.
func Debug(ctx context.Context, event string) *zerolog.Event {
	return Attach(log.Debug().Str("event", event), ctx) //nolint:zerologlint // the caller dispatches the event
}
