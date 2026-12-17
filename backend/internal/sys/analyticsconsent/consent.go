// Package analyticsconsent implements the hosted core's side of the shared
// visitor analytics consent contract. The landing is the only writer of the
// signed cookie and the legal registry; the core only verifies the signature
// and the current published revision and injects the fail-closed state into
// the SPA shell.
package analyticsconsent

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// CookieBaseName is the shared choice cookie name on HTTP. On HTTPS the
	// __Secure- prefix is required because the cookie carries a parent Domain.
	CookieBaseName   = "analytics-consent"
	CookieSecureName = "__Secure-" + CookieBaseName

	// SecretMinLength is the agreed minimum shared HMAC secret length.
	SecretMinLength = 32

	formatVersion = "v1"
)

var (
	uuidPattern           = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	counterPattern        = regexp.MustCompile(`^[1-9][0-9]*$`)
	cookieDomainPattern   = regexp.MustCompile(`^\.?[a-z0-9-]+(?:\.[a-z0-9-]+)*$`)
	analyticsCookiePrefix = regexp.MustCompile(`(?i)(?:^|;\s*)(?:__secure-)?analytics-consent=`)
	metrikaCookieInHeader = regexp.MustCompile(`(?i)_ym_`)
)

// Decision is an explicit visitor choice for the current analytics consent
// revision. Both answers are equally valid.
type Decision string

const (
	DecisionGranted  Decision = "granted"
	DecisionDeclined Decision = "declined"
)

// Revision is the landing's current published analytics-consent revision.
type Revision struct {
	RevisionID        string `json:"revisionId"`
	Revision          int64  `json:"revision"`
	PublishedAt       string `json:"publishedAt"`
	LegalRevisionPath string `json:"legalRevisionPath"`
}

// StoredChoice is the payload carried by the shared signed cookie.
type StoredChoice struct {
	VisitorID  string   `json:"visitorId"`
	Decision   Decision `json:"decision"`
	RevisionID string   `json:"revisionId"`
}

type cookiePayload struct {
	V          int    `json:"v"`
	VisitorID  string `json:"visitorId"`
	Decision   string `json:"decision"`
	RevisionID string `json:"revisionId"`
}

// IsIdentifier reports whether value is a canonical UUID shape used for
// visitor and revision identifiers.
func IsIdentifier(value string) bool {
	return uuidPattern.MatchString(value)
}

// IsDecision reports whether value is an explicit analytics decision.
func IsDecision(value string) bool {
	return Decision(value) == DecisionGranted || Decision(value) == DecisionDeclined
}

// CookieName returns the shared cookie name for the request transport.
func CookieName(secure bool) string {
	if secure {
		return CookieSecureName
	}
	return CookieBaseName
}

// NormalizeCookieDomain validates a deployment cookie Domain and returns it
// trimmed, or an empty string when unusable.
func NormalizeCookieDomain(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 253 || !cookieDomainPattern.MatchString(value) {
		return ""
	}
	return value
}

// NormalizeLandingURL validates the landing base URL and returns its origin,
// or an empty string when unusable.
func NormalizeLandingURL(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsAny(value, " \t\r\n") {
		return ""
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// ParseCounterID validates the one shared Yandex Metrika counter id. It fails
// closed to zero for non-positive, non-numeric or unsafe values.
func ParseCounterID(value string) int64 {
	value = strings.TrimSpace(value)
	if !counterPattern.MatchString(value) {
		return 0
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed <= 0 || parsed > 9_007_199_254_740_991 {
		return 0
	}
	return parsed
}

type normalizedSettings struct {
	counterID    int64
	secret       string
	cookieDomain string
	landingURL   string
}

func normalizeSettings(counterID, secret, cookieDomain, landingURL string) (normalizedSettings, bool) {
	counter := ParseCounterID(counterID)
	secretValue := secret
	if utf8.RuneCountInString(secretValue) < SecretMinLength {
		secretValue = ""
	}
	domain := NormalizeCookieDomain(cookieDomain)
	landing := NormalizeLandingURL(landingURL)
	valid := counter > 0 && secretValue != "" && domain != "" && landing != ""
	return normalizedSettings{
		counterID:    counter,
		secret:       secretValue,
		cookieDomain: domain,
		landingURL:   landing,
	}, valid
}

// SignChoice signs one explicit choice using the shared HMAC-SHA256 secret.
func SignChoice(secret string, choice StoredChoice) (string, error) {
	if utf8.RuneCountInString(secret) < SecretMinLength {
		return "", errors.New("analytics consent cookie secret is too short")
	}
	if !IsIdentifier(choice.VisitorID) || !IsDecision(string(choice.Decision)) || !IsIdentifier(choice.RevisionID) {
		return "", errors.New("invalid analytics consent choice")
	}
	payload, err := json.Marshal(cookiePayload{
		V:          1,
		VisitorID:  choice.VisitorID,
		Decision:   string(choice.Decision),
		RevisionID: choice.RevisionID,
	})
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	signed := formatVersion + "." + encoded
	return signed + "." + signature(secret, signed), nil
}

func signature(secret, value string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(value))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// VerifyChoice verifies the signature and payload shape. Any malformed,
// edited, truncated or foreign value is treated as no choice.
func VerifyChoice(secret, value string) (StoredChoice, bool) {
	if utf8.RuneCountInString(secret) < SecretMinLength {
		return StoredChoice{}, false
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return StoredChoice{}, false
	}
	version, payload, provided := parts[0], parts[1], parts[2]
	if version != formatVersion || payload == "" || provided == "" {
		return StoredChoice{}, false
	}
	signed := version + "." + payload
	expected := signature(secret, signed)
	if len(expected) != len(provided) || subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) != 1 {
		return StoredChoice{}, false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return StoredChoice{}, false
	}
	var parsed struct {
		V          int    `json:"v"`
		VisitorID  string `json:"visitorId"`
		Decision   string `json:"decision"`
		RevisionID string `json:"revisionId"`
	}
	if err := json.Unmarshal(decoded, &parsed); err != nil {
		return StoredChoice{}, false
	}
	if parsed.V != 1 || !IsIdentifier(parsed.VisitorID) || !IsDecision(parsed.Decision) || !IsIdentifier(parsed.RevisionID) {
		return StoredChoice{}, false
	}
	return StoredChoice{
		VisitorID:  parsed.VisitorID,
		Decision:   Decision(parsed.Decision),
		RevisionID: parsed.RevisionID,
	}, true
}

// ReadChoiceFromCookieHeader reads the shared cookie from a raw Cookie header.
func ReadChoiceFromCookieHeader(header, secret string, secure bool) (StoredChoice, bool) {
	if header == "" {
		return StoredChoice{}, false
	}
	name := CookieName(secure)
	for _, part := range strings.Split(header, ";") {
		separator := strings.Index(part, "=")
		if separator == -1 {
			continue
		}
		if strings.TrimSpace(part[:separator]) != name {
			continue
		}
		raw := strings.TrimSpace(part[separator+1:])
		value, err := url.PathUnescape(raw)
		if err != nil {
			return StoredChoice{}, false
		}
		return VerifyChoice(secret, value)
	}
	return StoredChoice{}, false
}

// CookieMayNeedCleanup reports whether the request may carry an old shared
// choice or Metrika cookies that a refused/stale page should remove.
func CookieMayNeedCleanup(header string) bool {
	return analyticsCookiePrefix.MatchString(header) || metrikaCookieInHeader.MatchString(header)
}
