package oplog

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/rs/zerolog"
)

// Field kinds accepted by the JSON writer.
type fieldKind int

const (
	fieldString fieldKind = iota
	fieldNumber
	fieldBool
)

type fieldRule struct {
	kind      fieldKind
	pattern   *regexp.Regexp
	maxLength int
	integer   bool
}

const (
	namePattern    = `^[A-Za-z0-9_.:-]+$`
	routePattern   = `^[A-Za-z0-9_./:{}*-]+$`
	typePattern    = `^[A-Za-z0-9_.*\[\]()-]+$`
	methodPattern  = `^[A-Z]{2,16}$`
	versionPattern = `^[A-Za-z0-9_.:+-]+$`
	integerPattern = `^-?[0-9]+$`
	floatPattern   = `^-?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`
)

var (
	nameExpr    = regexp.MustCompile(namePattern)
	routeExpr   = regexp.MustCompile(routePattern)
	typeExpr    = regexp.MustCompile(typePattern)
	methodExpr  = regexp.MustCompile(methodPattern)
	versionExpr = regexp.MustCompile(versionPattern)
	intExpr     = regexp.MustCompile(integerPattern)
	floatExpr   = regexp.MustCompile(floatPattern)
)

func stringRule(pattern *regexp.Regexp, maxLength int) fieldRule {
	return fieldRule{kind: fieldString, pattern: pattern, maxLength: maxLength}
}

func numberRule() fieldRule {
	return fieldRule{kind: fieldNumber}
}

func integerRule() fieldRule {
	return fieldRule{kind: fieldNumber, integer: true}
}

func boolRule() fieldRule {
	return fieldRule{kind: fieldBool}
}

var identifierRule = stringRule(nameExpr, 64)
var codeRule = stringRule(nameExpr, 80)
var typeRule = stringRule(typeExpr, 100)

// fieldRules is the explicit record contract. Only these names can reach a
// JSON log line, and each value must match its declared shape. Unknown names
// and arbitrary values are dropped even if a call site passes them by mistake.
var fieldRules = map[string]fieldRule{
	// Correlation and internal domain identity. Business IDs are kept so an
	// operator can correlate records without masking.
	"request_id":             identifierRule,
	"run_id":                 identifierRule,
	"operation_id":           identifierRule,
	"customer_id":            identifierRule,
	"order_id":               identifierRule,
	"payment_id":             identifierRule,
	"refund_id":              identifierRule,
	"cancellation_id":        identifierRule,
	"outbox_id":              identifierRule,
	"delivery_id":            identifierRule,
	"reminder_id":            identifierRule,
	"notice_id":              identifierRule,
	"charge_id":              identifierRule,
	"consent_id":             identifierRule,
	"plan_version_id":        identifierRule,
	"collection_id":          identifierRule,
	"group_id":               identifierRule,
	"entity_id":              identifierRule,
	"attachment_id":          identifierRule,
	"thumbnail_id":           identifierRule,
	"original_attachment_id": identifierRule,
	"maintenance_entry_id":   identifierRule,
	"import_id":              identifierRule,
	"export_id":              identifierRule,
	"backup_id":              identifierRule,
	"api_key_id":             identifierRule,
	"app_key_id":             identifierRule,
	"token_id":               identifierRule,
	"job_id":                 identifierRule,
	"notifier_id":            identifierRule,
	"gid":                    identifierRule,
	"instance_id":            identifierRule,
	"delivery":               identifierRule,
	"owned_scope":            identifierRule,
	"personal_scope":         identifierRule,
	"state":                  identifierRule,

	// Stable codes and operation labels.
	"code":          codeRule,
	"error_type":    typeRule,
	"panic_type":    typeRule,
	"provider_code": identifierRule,
	"reason_code":   identifierRule,
	"outcome":       stringRule(nameExpr, 64),
	"operation":     stringRule(nameExpr, 64),
	"task":          stringRule(nameExpr, 64),
	"database":      stringRule(nameExpr, 32),
	"provider":      stringRule(nameExpr, 32),
	"environment":   stringRule(nameExpr, 32),
	"stage":         stringRule(nameExpr, 64),
	"driver":        stringRule(nameExpr, 32),
	"dialect":       stringRule(nameExpr, 32),
	"action":        stringRule(nameExpr, 32),
	"kind":          stringRule(nameExpr, 64),
	"exporter":      stringRule(nameExpr, 32),
	"signal":        stringRule(nameExpr, 16),
	"version":       stringRule(versionExpr, 64),

	// HTTP access.
	"method":      stringRule(methodExpr, 16),
	"route":       stringRule(routeExpr, 200),
	"status":      integerRule(),
	"duration_ms": integerRule(),
	"port":        integerRule(),

	// Numeric outcomes and counters.
	"attempt":         integerRule(),
	"revision":        integerRule(),
	"count":           integerRule(),
	"moved":           integerRule(),
	"skipped":         integerRule(),
	"purged":          integerRule(),
	"candidates":      integerRule(),
	"pct":             integerRule(),
	"rows":            integerRule(),
	"entities":        integerRule(),
	"deleted":         integerRule(),
	"created":         integerRule(),
	"sent":            integerRule(),
	"failed":          integerRule(),
	"retried":         integerRule(),
	"reconciled":      integerRule(),
	"refreshed":       integerRule(),
	"applied":         integerRule(),
	"sample_rate":     numberRule(),
	"position":        integerRule(),
	"userinfo_claims": integerRule(),
	"id_token_claims": integerRule(),
	"merged_claims":   integerRule(),

	// Flags.
	"hosted":          boolRule(),
	"enabled":         boolRule(),
	"retryable":       boolRule(),
	"partial":         boolRule(),
	"configured":      boolRule(),
	"trusted":         boolRule(),
	"paused":          boolRule(),
	"ok":              boolRule(),
	"accepted":        boolRule(),
	"restored":        boolRule(),
	"blocked":         boolRule(),
	"sid_scoped":      boolRule(),
	"has_group_token": boolRule(),
}

var allowedEvents = map[string]struct{}{
	EventAppLog:                     {},
	EventUnexpected:                 {},
	EventHTTPRequest:                {},
	EventHTTPError:                  {},
	EventHTTPPanic:                  {},
	EventHTTPServer:                 {},
	EventLocalLogin:                 {},
	EventUserAccount:                {},
	EventPasswordReset:              {},
	EventAttachmentAccess:           {},
	EventAttachmentLifecycle:        {},
	EventHostedOIDC:                 {},
	EventHostedInvitation:           {},
	EventHostedConsent:              {},
	EventCommercialSnap:             {},
	EventCommercialUsage:            {},
	EventHostedAccountDeletion:      {},
	EventHostedSession:              {},
	EventHostedAppKey:               {},
	EventHostedCollection:           {},
	EventHostedMembershipRevocation: {},
	EventHostedCollectionClosure:    {},
	EventHostedRestore:              {},
	EventHostedMaintenanceReminder:  {},
	EventBackground:                 {},
	EventBackgroundNotifier:         {},
	EventBackgroundExport:           {},
	EventBackgroundImport:           {},
	EventDatabase:                   {},
	EventDatabaseMigration:          {},
	EventSearch:                     {},
	EventStorage:                    {},
	EventServiceLifecycle:           {},
	EventConfig:                     {},
	EventOTel:                       {},
	EventAnalytics:                  {},
	EventTelemetry:                  {},
	EventProductSearch:              {},
	EventLabelmaker:                 {},
	EventCurrencies:                 {},
	EventDemo:                       {},
	EventRepo:                       {},
	EventNotifierConfig:             {},
}

// IsAllowedEvent reports whether event is part of the stable event allowlist.
func IsAllowedEvent(event string) bool {
	_, ok := allowedEvents[event]
	return ok
}

// ErrorType returns a stable, non-quoting error class. It never includes the
// error message, which may quote a URL, an address, a token or user content.
func ErrorType(err error) string {
	if err == nil {
		return ""
	}
	for {
		next := errors.Unwrap(err)
		if next == nil {
			break
		}
		err = next
	}
	name := fmt.Sprintf("%T", err)
	if len(name) > 100 {
		name = name[:100]
	}
	if !typeExpr.MatchString(name) || name == "" {
		return "error"
	}
	return name
}

// TypeName returns a bounded, safe type label for a recovered value.
func TypeName(value any) string {
	name := fmt.Sprintf("%T", value)
	if len(name) > 100 {
		name = name[:100]
	}
	if !typeExpr.MatchString(name) || name == "" {
		return "unknown"
	}
	return name
}

// WithErrorType attaches only the safe error class to an event.
func WithErrorType(event *zerolog.Event, err error) *zerolog.Event {
	if err == nil {
		return event
	}
	return event.Str("error_type", ErrorType(err))
}

// sanitizeFieldValue validates one candidate field and returns its JSON value.
func sanitizeFieldValue(name string, raw json.RawMessage) (json.RawMessage, bool) {
	rule, ok := fieldRules[name]
	if !ok {
		return nil, false
	}
	value := strings.TrimSpace(string(raw))
	if value == "" {
		return nil, false
	}

	switch rule.kind {
	case fieldString:
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return nil, false
		}
		maxLength := rule.maxLength
		if maxLength == 0 {
			maxLength = 64
		}
		if len(text) == 0 || len(text) > maxLength {
			return nil, false
		}
		if rule.pattern != nil && !rule.pattern.MatchString(text) {
			return nil, false
		}
		encoded, err := json.Marshal(text)
		if err != nil {
			return nil, false
		}
		return encoded, true
	case fieldNumber:
		if rule.integer {
			if !intExpr.MatchString(value) {
				return nil, false
			}
		} else if !floatExpr.MatchString(value) {
			return nil, false
		}
		return json.RawMessage(value), true
	case fieldBool:
		if value != "true" && value != "false" {
			return nil, false
		}
		return json.RawMessage(value), true
	default:
		return nil, false
	}
}
