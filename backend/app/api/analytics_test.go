package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/analyticsconsent"
)

const (
	analyticsTestSecret    = "shared-analytics-consent-test-secret-0123456789"
	analyticsTestVisitorID = "33333333-3333-4333-8333-333333333333"
	analyticsTestRevision  = "11111111-1111-4111-8111-111111111111"
)

func analyticsStaticFS() fstest.MapFS {
	return fstest.MapFS{
		"static/public/index.html": &fstest.MapFile{
			Data: []byte(`<!doctype html><html><head><title>Atlas</title></head><body><div id="__nuxt"></div></body></html>`),
		},
	}
}

func analyticsLandingServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/analytics/consent/current" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

const analyticsRevisionContract = `{"revisionId":"` + analyticsTestRevision +
	`","revision":3,"publishedAt":"2027-01-01T00:00:00.000Z","legalRevisionPath":"/legal/analytics-consent/` + analyticsTestRevision + `/"}`


func analyticsHandlerFor(landingURL, secret, counter string) *analyticsconsent.Handler {
	return analyticsconsent.NewHandler(analyticsconsent.Options{
		CloudEnabled:  true,
		CounterID:     counter,
		ConsentSecret: secret,
		CookieDomain:  ".thingatlas.example",
		LandingURL:    landingURL,
		TrustProxy:    true,
		Hostname:      "https://core.example.test",
		Timeout:       time.Second,
	})
}

func analyticsCookie(t *testing.T, decision analyticsconsent.Decision, revisionID string) string {
	t.Helper()
	value, err := analyticsconsent.SignChoice(analyticsTestSecret, analyticsconsent.StoredChoice{
		VisitorID:  analyticsTestVisitorID,
		Decision:   decision,
		RevisionID: revisionID,
	})
	require.NoError(t, err)
	return "__Secure-analytics-consent=" + value
}

func serveSpaDocument(t *testing.T, handler *analyticsconsent.Handler, path, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "https://core.example.test"+path, nil)
	if cookie != "" {
		request.Header.Set("Cookie", cookie)
	}
	response := httptest.NewRecorder()
	spa := notFoundHandlerWithAnalytics(analyticsStaticFS(), true, handler)
	require.NoError(t, spa(response, request))
	return response
}

func TestSPAHandlerInjectsHostedAnalyticsOnlyAfterGrant(t *testing.T) {
	landing := analyticsLandingServer(t, http.StatusOK, analyticsRevisionContract)
	handler := analyticsHandlerFor(landing.URL, analyticsTestSecret, "12345678")

	before := serveSpaDocument(t, handler, "/home?analytics=saved", "")
	html := before.Body.String()
	assert.Contains(t, html, `__thingatlasAnalyticsConsent`)
	assert.Contains(t, html, `"kind":"undecided"`)
	assert.Contains(t, html, `"revisionId":"`+analyticsTestRevision+`"`)
	assert.NotContains(t, html, "mc.yandex.ru")
	assert.NotContains(t, html, "tag.js")
	assert.NotContains(t, html, "ym(")
	assert.NotContains(t, html, "init")
	assert.NotContains(t, html, "counterId")
	assert.NotContains(t, html, "<noscript>")
	assert.NotContains(t, html, "preconnect")
	assert.NotContains(t, html, "dns-prefetch")
	assert.NotContains(t, html, analyticsTestSecret)
	assert.NotContains(t, html, analyticsTestVisitorID)
	assert.Equal(t, "no-store", before.Header().Get("Cache-Control"))
	cleared := before.Header().Values("Set-Cookie")
	assert.Condition(t, func() bool {
		for _, cookie := range cleared {
			if strings.HasPrefix(cookie, "_ym_uid=;") && strings.Contains(cookie, "Max-Age=0") &&
				strings.Contains(cookie, "Domain=.thingatlas.example") {
				return true
			}
		}
		return false
	}, "missing Metrika cleanup cookie: %v", cleared)

	granted := serveSpaDocument(t, handler, "/home", analyticsCookie(t, analyticsconsent.DecisionGranted, analyticsTestRevision))
	grantedHTML := granted.Body.String()
	assert.Contains(t, grantedHTML, "https://mc.yandex.ru/metrika/tag.js")
	assert.Contains(t, grantedHTML, `data-yandex-metrika-counter="12345678"`)
	assert.Contains(t, grantedHTML, `ym(12345678,"init"`)
	assert.Contains(t, grantedHTML, "webvisor:false")
	assert.Contains(t, grantedHTML, "clickmap:true")
	assert.Contains(t, grantedHTML, "trackLinks:true")
	assert.Contains(t, grantedHTML, "accurateTrackBounce:true")
	assert.Contains(t, grantedHTML, `data-analytics-revision-id="`+analyticsTestRevision+`"`)
	assert.NotContains(t, grantedHTML, "UserID")
	assert.NotContains(t, grantedHTML, "ecommerce")
	assert.NotContains(t, grantedHTML, "<noscript>")
	assert.NotContains(t, grantedHTML, "preconnect")
	assert.NotContains(t, grantedHTML, "dns-prefetch")
	for _, cookie := range granted.Header().Values("Set-Cookie") {
		assert.NotContains(t, cookie, "_ym_")
	}
}

func TestSPAHandlerNeverLoadsTagOnSensitiveRoutesWithGrant(t *testing.T) {
	landing := analyticsLandingServer(t, http.StatusOK, analyticsRevisionContract)
	handler := analyticsHandlerFor(landing.URL, analyticsTestSecret, "12345678")
	cookie := analyticsCookie(t, analyticsconsent.DecisionGranted, analyticsTestRevision)

	for _, path := range []string{
		"/",
		"/forgot-password",
		"/reset-password",
		"/profile",
		"/collection/members",
		"/collection/invites",
		"/consent/personal-data",
		"/api/v1/users/login/oidc",
		"/swagger/index.html",
		"/ws/events",
	} {
		response := serveSpaDocument(t, handler, path, cookie)
		html := response.Body.String()
		assert.NotContains(t, html, "mc.yandex.ru", path)
		assert.NotContains(t, html, "tag.js", path)
		assert.NotContains(t, html, "ym(", path)
		assert.NotContains(t, html, "data-yandex-metrika-counter", path)
		assert.NotContains(t, html, "counterId", path)
	}
}

func TestSPAHandlerStaleAndDeclinedChoicesKeepAnalyticsOff(t *testing.T) {
	landing := analyticsLandingServer(t, http.StatusOK, analyticsRevisionContract)
	handler := analyticsHandlerFor(landing.URL, analyticsTestSecret, "12345678")

	declined := serveSpaDocument(t, handler, "/home",
		analyticsCookie(t, analyticsconsent.DecisionDeclined, analyticsTestRevision)+"; _ym_uid=old")
	html := declined.Body.String()
	assert.Contains(t, html, `"kind":"declined"`)
	assert.NotContains(t, html, "mc.yandex.ru")
	assert.NotContains(t, html, "tag.js")
	cleared := strings.Join(declined.Header().Values("Set-Cookie"), "\n")
	assert.Contains(t, cleared, "_ym_uid=;")
	assert.Contains(t, cleared, "Max-Age=0")
	assert.Contains(t, cleared, "Domain=.thingatlas.example")

	stale := serveSpaDocument(t, handler, "/home",
		analyticsCookie(t, analyticsconsent.DecisionGranted, "22222222-2222-4222-8222-222222222222")+"; _ym_d=old")
	assert.Contains(t, stale.Body.String(), `"kind":"undecided"`)
	assert.NotContains(t, stale.Body.String(), "mc.yandex.ru")
	assert.Contains(t, strings.Join(stale.Header().Values("Set-Cookie"), "\n"), "_ym_d=;")
}

func TestSPAHandlerFailsClosedWhenRevisionContractFails(t *testing.T) {
	landing := analyticsLandingServer(t, http.StatusServiceUnavailable, `{}`)
	handler := analyticsHandlerFor(landing.URL, analyticsTestSecret, "12345678")
	response := serveSpaDocument(t, handler, "/home",
		analyticsCookie(t, analyticsconsent.DecisionGranted, analyticsTestRevision))
	html := response.Body.String()
	assert.Contains(t, html, `"kind":"unavailable"`)
	assert.NotContains(t, html, "revisionId")
	assert.NotContains(t, html, "mc.yandex.ru")
	assert.NotContains(t, html, "tag.js")
	assert.NotContains(t, html, "ym(")
}

func TestSPAHandlerStandaloneAndIncompleteConfigurationStayOff(t *testing.T) {
	landing := analyticsLandingServer(t, http.StatusOK, analyticsRevisionContract)

	standalone := analyticsHandlerFor(landing.URL, analyticsTestSecret, "12345678")
	standalone = analyticsconsent.NewHandler(analyticsconsent.Options{
		CloudEnabled:  false,
		CounterID:     "12345678",
		ConsentSecret: analyticsTestSecret,
		CookieDomain:  ".thingatlas.example",
		LandingURL:    landing.URL,
	})
	response := serveSpaDocument(t, standalone, "/home", analyticsCookie(t, analyticsconsent.DecisionGranted, analyticsTestRevision))
	assert.Equal(t, string(analyticsStaticFS()["static/public/index.html"].Data), response.Body.String())
	assert.NotContains(t, response.Body.String(), "__thingatlasAnalyticsConsent")
	assert.NotContains(t, response.Body.String(), "mc.yandex.ru")

	incomplete := analyticsHandlerFor(landing.URL, "", "12345678")
	response = serveSpaDocument(t, incomplete, "/home", "")
	html := response.Body.String()
	assert.Contains(t, html, `"kind":"unconfigured"`)
	assert.NotContains(t, html, "mc.yandex.ru")
	assert.NotContains(t, html, "tag.js")
	assert.NotContains(t, html, "ym(")
	assert.NotContains(t, html, "counterId")
}

func TestSPAHandlerKeepsMissingRevisionNextAgain(t *testing.T) {
	landing := analyticsLandingServer(t, http.StatusNotFound, `{}`)
	handler := analyticsHandlerFor(landing.URL, analyticsTestSecret, "12345678")
	response := serveSpaDocument(t, handler, "/home", "")
	html := response.Body.String()
	assert.Contains(t, html, `"kind":"unavailable"`)
	assert.NotContains(t, html, "revisionId")
	assert.NotContains(t, html, "mc.yandex.ru")
}
