package analyticsconsent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Options configures the hosted core's analytics consent resolver. Missing or
// invalid analytics settings never stop the instance; they only leave the
// feature off (fail closed). Standalone mode ignores every analytics setting.
type Options struct {
	CloudEnabled  bool
	CounterID     string
	ConsentSecret string
	CookieDomain  string
	LandingURL    string
	TrustProxy    bool
	Hostname      string
	Timeout       time.Duration
	HTTPClient    *http.Client
}

// ShellState is the consent state the backend passes to the SPA shell. It is
// emitted only in hosted mode; standalone mode leaves the document untouched.
type ShellState struct {
	Kind         string    `json:"kind"`
	Revision     *Revision `json:"revision,omitempty"`
	ReturnTo     string    `json:"returnTo,omitempty"`
	LandingURL   string    `json:"landingUrl,omitempty"`
	CookieDomain string    `json:"cookieDomain,omitempty"`
	Cleanup      bool      `json:"cleanup"`
	CounterID    int64     `json:"counterId,omitempty"`
	Sensitive    bool      `json:"sensitive"`
	Granted      bool      `json:"granted"`
	PagePath     string    `json:"pagePath,omitempty"`
}

// Resolution is the per-document analytics outcome.
type Resolution struct {
	State        *ShellState
	ClearCookies []string
	NoStore      bool
}

// Handler resolves the shared analytics consent for hosted SPA documents.
type Handler struct {
	cloudEnabled bool
	configured   bool
	settings     normalizedSettings
	landingURL   string
	cookieDomain string
	trustProxy   bool
	hostname     string
	client       *http.Client
}

// NewHandler builds a resolver from the deployment configuration.
func NewHandler(options Options) *Handler {
	h := &Handler{
		cloudEnabled: options.CloudEnabled,
		landingURL:   NormalizeLandingURL(options.LandingURL),
		cookieDomain: NormalizeCookieDomain(options.CookieDomain),
		trustProxy:   options.TrustProxy,
		hostname:     strings.TrimRight(strings.TrimSpace(options.Hostname), "/"),
		client:       options.HTTPClient,
	}
	if h.client == nil {
		timeout := options.Timeout
		if timeout <= 0 {
			timeout = defaultLandingTimeout
		}
		h.client = &http.Client{Timeout: timeout}
	}
	settings, valid := normalizeSettings(options.CounterID, options.ConsentSecret,
		options.CookieDomain, options.LandingURL)
	if valid {
		h.configured = true
		h.settings = settings
		h.landingURL = settings.landingURL
		h.cookieDomain = settings.cookieDomain
	}
	return h
}

// Configured reports whether the whole analytics group is valid.
func (h *Handler) Configured() bool {
	return h != nil && h.configured
}

// RequestSecure reports whether the browser reached this request over HTTPS,
// directly or through the trusted reverse proxy boundary.
func RequestSecure(r *http.Request, trustProxy bool) bool {
	if r.TLS != nil {
		return true
	}
	if !trustProxy {
		return false
	}
	forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if comma := strings.IndexByte(forwarded, ','); comma >= 0 {
		forwarded = strings.TrimSpace(forwarded[:comma])
	}
	return strings.EqualFold(forwarded, "https")
}

// hasSensitiveInvitationQuery treats an SPA page carrying an invitation or
// preparation continuation marker as sensitive even when its path is an
// ordinary inventory page.
func hasSensitiveInvitationQuery(r *http.Request) bool {
	query := r.URL.Query()
	for _, key := range []string{"token", "preparation", "invitation"} {
		if query.Get(key) != "" {
			return true
		}
	}
	return false
}

func (h *Handler) returnTo(r *http.Request) string {
	origin := h.hostname
	if origin == "" {
		scheme := "http"
		if RequestSecure(r, h.trustProxy) {
			scheme = "https"
		}
		origin = scheme + "://" + r.Host
	}
	pathname := r.URL.EscapedPath()
	if pathname == "" {
		pathname = "/"
	}
	query := r.URL.Query()
	query.Del("analytics")
	result := origin + pathname
	if encoded := query.Encode(); encoded != "" {
		result += "?" + encoded
	}
	return result
}

// Resolve computes the shell state and any Metrika cookie cleanup headers for
// one SPA document request.
func (h *Handler) Resolve(r *http.Request) Resolution {
	if h == nil || !h.cloudEnabled || h.landingURL == "" {
		return Resolution{}
	}
	pathname := r.URL.Path
	sensitive := IsSensitiveRoute(pathname) || hasSensitiveInvitationQuery(r)
	pagePath := NormalizePath(pathname)
	returnTo := h.returnTo(r)
	cookieHeader := r.Header.Get("Cookie")
	secure := RequestSecure(r, h.trustProxy)

	if !h.configured {
		cleanup := CookieMayNeedCleanup(cookieHeader)
		state := &ShellState{
			Kind:         "unconfigured",
			ReturnTo:     returnTo,
			LandingURL:   h.landingURL,
			CookieDomain: h.cookieDomain,
			Cleanup:      cleanup,
			Sensitive:    sensitive,
			PagePath:     pagePath,
		}
		result := Resolution{State: state, NoStore: true}
		if cleanup {
			result.ClearCookies = ClearMetrikaCookies(cookieHeader, secure, h.cookieDomain, true)
		}
		return result
	}

	choice, hasChoice := ReadChoiceFromCookieHeader(cookieHeader, h.settings.secret, secure)
	revision := FetchCurrentRevision(r.Context(), h.client, h.settings.landingURL)

	state := &ShellState{
		ReturnTo:     returnTo,
		LandingURL:   h.settings.landingURL,
		CookieDomain: h.settings.cookieDomain,
		Sensitive:    sensitive,
		PagePath:     pagePath,
	}
	switch {
	case revision == nil:
		state.Kind = "unavailable"
	case !hasChoice || choice.RevisionID != revision.RevisionID:
		state.Kind = "undecided"
		state.Revision = revision
	case choice.Decision == DecisionGranted:
		state.Kind = "granted"
		state.Revision = revision
	default:
		state.Kind = "declined"
		state.Revision = revision
	}
	state.Granted = state.Kind == "granted"
	if state.Granted && !sensitive {
		state.CounterID = h.settings.counterID
	}
	state.Cleanup = !state.Granted

	result := Resolution{State: state, NoStore: true}
	if state.Cleanup {
		result.ClearCookies = ClearMetrikaCookies(cookieHeader, secure, h.settings.cookieDomain, true)
	}
	return result
}

// ShellStateScript renders the assignment the SPA reads on startup. The JSON
// encoder escapes HTML-sensitive characters, so the state cannot break out of
// the script element.
func ShellStateScript(state *ShellState) string {
	if state == nil {
		return ""
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return ""
	}
	return "<script>window.__thingatlasAnalyticsConsent=" + string(payload) + ";</script>"
}

// InjectDocument inserts the consent state and, only for a confirmed grant of
// the current revision on a non-sensitive route, the Metrika tag script into
// the SPA document. A nil state leaves the document byte-for-byte unchanged,
// which is the standalone and unconfigured deployment contract.
func InjectDocument(document []byte, resolution Resolution) []byte {
	if resolution.State == nil {
		return document
	}
	var snippet strings.Builder
	snippet.WriteString(ShellStateScript(resolution.State))
	state := resolution.State
	if state.Granted && !state.Sensitive && state.CounterID > 0 && state.Revision != nil &&
		IsIdentifier(state.Revision.RevisionID) {
		script := MetrikaInitScript(state.CounterID, state.Revision.RevisionID, state.PagePath)
		if script != "" {
			fmt.Fprintf(&snippet,
				`<script data-analytics-revision-id="%s" data-yandex-metrika-counter="%d">%s</script>`,
				state.Revision.RevisionID, state.CounterID, script)
		}
	}
	return insertBeforeHeadClose(document, snippet.String())
}

func insertBeforeHeadClose(document []byte, snippet string) []byte {
	if snippet == "" {
		return document
	}
	lower := bytes.ToLower(document)
	if index := bytes.Index(lower, []byte("</head>")); index >= 0 {
		result := make([]byte, 0, len(document)+len(snippet))
		result = append(result, document[:index]...)
		result = append(result, snippet...)
		result = append(result, document[index:]...)
		return result
	}
	result := make([]byte, 0, len(document)+len(snippet))
	result = append(result, snippet...)
	result = append(result, document...)
	return result
}
