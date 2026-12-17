package analyticsconsent

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testSecret       = "shared-analytics-consent-test-secret-0123456789"
	testVisitorID    = "33333333-3333-4333-8333-333333333333"
	testRevision     = "11111111-1111-4111-8111-111111111111"
	nextRevision     = "22222222-2222-4222-8222-222222222222"
	testCounter      = "12345678"
	testCookieDomain = ".thingatlas.example"
	testLandingURL   = "https://landing.example.test"
)

func testSettings() Options {
	return Options{
		CloudEnabled:  true,
		CounterID:     testCounter,
		ConsentSecret: testSecret,
		CookieDomain:  testCookieDomain,
		LandingURL:    testLandingURL,
		TrustProxy:    true,
		Hostname:      "https://core.example.test",
		Timeout:       time.Second,
	}
}

func signedChoice(t *testing.T, decision Decision, revisionID string) string {
	t.Helper()
	value, err := SignChoice(testSecret, StoredChoice{
		VisitorID:  testVisitorID,
		Decision:   decision,
		RevisionID: revisionID,
	})
	require.NoError(t, err)
	return value
}

func revisionServer(t *testing.T, body string, status int) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/analytics/consent/current" {
			t.Errorf("unexpected contract path %q", r.URL.Path)
		}
		if r.Method != http.MethodGet {
			t.Errorf("unexpected contract method %q", r.Method)
		}
		assert.Equal(t, "no-store", r.Header.Get("Cache-Control"))
		assert.Contains(t, r.Header.Get("Accept"), "application/json")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func revisionBody(revisionID string, revision int) string {
	return `{"revisionId":"` + revisionID + `","revision":` + strconv.Itoa(revision) +
		`,"publishedAt":"2027-01-01T00:00:00.000Z","legalRevisionPath":"/legal/analytics-consent/` + revisionID + `/"}`
}

func TestSharedCookieSignatureAndShape(t *testing.T) {
	for _, decision := range []Decision{DecisionGranted, DecisionDeclined} {
		value := signedChoice(t, decision, testRevision)
		parts := strings.Split(value, ".")
		require.Len(t, parts, 3)
		assert.Equal(t, "v1", parts[0])
		got, ok := VerifyChoice(testSecret, value)
		require.True(t, ok)
		assert.Equal(t, StoredChoice{VisitorID: testVisitorID, Decision: decision, RevisionID: testRevision}, got)
	}

	value := signedChoice(t, DecisionGranted, testRevision)
	parts := strings.Split(value, ".")
	tampered := parts[0] + "." + parts[1] + "." + parts[2][:len(parts[2])-1] + "A"
	_, ok := VerifyChoice(testSecret, tampered)
	assert.False(t, ok)
	_, ok = VerifyChoice("another-shared-analytics-consent-secret-0123456", value)
	assert.False(t, ok)
	_, ok = VerifyChoice("short", value)
	assert.False(t, ok)
	_, err := SignChoice("short", StoredChoice{VisitorID: testVisitorID, Decision: DecisionGranted, RevisionID: testRevision})
	require.Error(t, err)

	// Payload fields are validated after a valid signature.
	badPayload := func(decision, revisionID, visitorID string, version int) string {
		payload := `{"v":` + strconv.Itoa(version) + `,"visitorId":"` + visitorID +
			`","decision":"` + decision + `","revisionId":"` + revisionID + `"}`
		encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
		signed := "v1." + encoded
		return signed + "." + signature(testSecret, signed)
	}
	for _, invalid := range []string{
		badPayload("granted", testRevision, testVisitorID, 2),
		badPayload("granted", testRevision, "not-a-uuid", 1),
		badPayload("maybe", testRevision, testVisitorID, 1),
		badPayload("granted", "bad", testVisitorID, 1),
		"v1..signature",
		"v2." + parts[1] + "." + parts[2],
		"broken",
	} {
		_, ok = VerifyChoice(testSecret, invalid)
		assert.False(t, ok, invalid)
	}
}

func TestCookieNamesAndDecoding(t *testing.T) {
	value := signedChoice(t, DecisionGranted, testRevision)
	secure := "__Secure-analytics-consent=" + value
	got, ok := ReadChoiceFromCookieHeader("other=1; "+secure, testSecret, true)
	require.True(t, ok)
	assert.Equal(t, DecisionGranted, got.Decision)

	http := "analytics-consent=" + url.PathEscape(value)
	got, ok = ReadChoiceFromCookieHeader(http, testSecret, false)
	require.True(t, ok)
	assert.Equal(t, DecisionGranted, got.Decision)

	_, ok = ReadChoiceFromCookieHeader(http, testSecret, true)
	assert.False(t, ok, "HTTPS accepts only the __Secure- name")
	_, ok = ReadChoiceFromCookieHeader(secure, testSecret, false)
	assert.False(t, ok)
	_, ok = ReadChoiceFromCookieHeader("analytics-consent=%ZZ", testSecret, false)
	assert.False(t, ok)
}

func TestNormalizeSettingsFailsClosed(t *testing.T) {
	valid, ok := normalizeSettings(testCounter, testSecret, testCookieDomain, "https://landing.example.test/")
	require.True(t, ok)
	assert.Equal(t, int64(12345678), valid.counterID)
	assert.Equal(t, testLandingURL, valid.landingURL)

	for name, values := range map[string][4]string{
		"missing counter": {"", testSecret, testCookieDomain, testLandingURL},
		"bad counter":     {"abc", testSecret, testCookieDomain, testLandingURL},
		"short secret":    {testCounter, "short", testCookieDomain, testLandingURL},
		"missing domain":  {testCounter, testSecret, "", testLandingURL},
		"bad domain":      {testCounter, testSecret, "bad domain", testLandingURL},
		"bad landing":     {testCounter, testSecret, testCookieDomain, "landing.example.test"},
	} {
		_, ok := normalizeSettings(values[0], values[1], values[2], values[3])
		assert.False(t, ok, name)
	}
}

func TestFetchCurrentRevisionContract(t *testing.T) {
	body := revisionBody(testRevision, 3)
	server := revisionServer(t, body, http.StatusOK)
	client := &http.Client{Timeout: time.Second}
	revision := FetchCurrentRevision(t.Context(), client, server.URL)
	require.NotNil(t, revision)
	assert.Equal(t, testRevision, revision.RevisionID)
	assert.Equal(t, int64(3), revision.Revision)
	assert.Equal(t, "/legal/analytics-consent/"+testRevision+"/", revision.LegalRevisionPath)

	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"404":             {http.StatusNotFound, `{}`},
		"503":             {http.StatusServiceUnavailable, `{}`},
		"malformed json":  {http.StatusOK, `{`},
		"bad revision id": {http.StatusOK, `{"revisionId":"bad","revision":3,"publishedAt":"2027-01-01T00:00:00Z","legalRevisionPath":"/legal/x/"}`},
		"bad revision":    {http.StatusOK, `{"revisionId":"` + testRevision + `","revision":0,"publishedAt":"2027-01-01T00:00:00Z","legalRevisionPath":"/legal/analytics-consent/` + testRevision + `/"}`},
		"bad time":        {http.StatusOK, `{"revisionId":"` + testRevision + `","revision":3,"publishedAt":"tomorrow","legalRevisionPath":"/legal/analytics-consent/` + testRevision + `/"}`},
		"bad legal path":  {http.StatusOK, `{"revisionId":"` + testRevision + `","revision":3,"publishedAt":"2027-01-01T00:00:00Z","legalRevisionPath":"https://evil.example.test/x"}`},
	} {
		t.Run(name, func(t *testing.T) {
			server := revisionServer(t, tc.body, tc.status)
			assert.Nil(t, FetchCurrentRevision(t.Context(), &http.Client{Timeout: time.Second}, server.URL))
		})
	}

	offline := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := offline.URL
	offline.Close()
	assert.Nil(t, FetchCurrentRevision(t.Context(), &http.Client{Timeout: 100 * time.Millisecond}, url))
}

func TestHandlerResolvesConsentStates(t *testing.T) {
	landing := revisionServer(t, revisionBody(testRevision, 3), http.StatusOK)
	options := testSettings()
	options.LandingURL = landing.URL
	handler := NewHandler(options)
	require.True(t, handler.Configured())

	request := func(path, cookie string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "https://core.example.test"+path+"?plan=pro&analytics=changed", nil)
		if cookie != "" {
			r.Header.Set("Cookie", cookie)
		}
		return r
	}

	withoutChoice := handler.Resolve(request("/home", ""))
	require.NotNil(t, withoutChoice.State)
	assert.Equal(t, "undecided", withoutChoice.State.Kind)
	assert.Equal(t, testRevision, withoutChoice.State.Revision.RevisionID)
	assert.Zero(t, withoutChoice.State.CounterID)
	assert.False(t, withoutChoice.State.Granted)
	assert.True(t, withoutChoice.State.Cleanup)
	assert.Equal(t, "https://core.example.test/home?plan=pro", withoutChoice.State.ReturnTo)
	assert.Equal(t, "/home", withoutChoice.State.PagePath)
	assert.True(t, withoutChoice.NoStore)
	assert.NotEmpty(t, withoutChoice.ClearCookies)

	grant := handler.Resolve(request("/home", "__Secure-analytics-consent="+signedChoice(t, DecisionGranted, testRevision)))
	require.NotNil(t, grant.State)
	assert.Equal(t, "granted", grant.State.Kind)
	assert.True(t, grant.State.Granted)
	assert.Equal(t, int64(12345678), grant.State.CounterID)
	assert.False(t, grant.State.Cleanup)
	assert.Empty(t, grant.ClearCookies)

	declined := handler.Resolve(request("/home", "__Secure-analytics-consent="+signedChoice(t, DecisionDeclined, testRevision)))
	require.NotNil(t, declined.State)
	assert.Equal(t, "declined", declined.State.Kind)
	assert.Zero(t, declined.State.CounterID)
	assert.False(t, declined.State.Granted)
	assert.True(t, declined.State.Cleanup)
	assert.NotEmpty(t, declined.ClearCookies)

	stale := handler.Resolve(request("/home", "__Secure-analytics-consent="+signedChoice(t, DecisionGranted, nextRevision)))
	require.NotNil(t, stale.State)
	assert.Equal(t, "undecided", stale.State.Kind)
	assert.Zero(t, stale.State.CounterID)

	sensitive := handler.Resolve(request("/profile", "__Secure-analytics-consent="+signedChoice(t, DecisionGranted, testRevision)))
	require.NotNil(t, sensitive.State)
	assert.True(t, sensitive.State.Sensitive)
	assert.True(t, sensitive.State.Granted)
	assert.Zero(t, sensitive.State.CounterID, "sensitive routes never receive the counter")
	assert.False(t, sensitive.State.Cleanup, "a valid grant is not cleared on a sensitive route")

	// Unauthenticated HTTP uses the base cookie name.
	httpRequest := httptest.NewRequest(http.MethodGet, "http://core.example.test/home", nil)
	httpRequest.Header.Set("Cookie", "analytics-consent="+signedChoice(t, DecisionGranted, testRevision))
	httpGrant := handler.Resolve(httpRequest)
	require.NotNil(t, httpGrant.State)
	assert.Equal(t, "granted", httpGrant.State.Kind)
}

func TestHandlerFailsClosedWhenLandingUnavailable(t *testing.T) {
	landing := revisionServer(t, `{}`, http.StatusServiceUnavailable)
	options := testSettings()
	options.LandingURL = landing.URL
	handler := NewHandler(options)
	request := httptest.NewRequest(http.MethodGet, "https://core.example.test/home", nil)
	request.Header.Set("Cookie", "__Secure-analytics-consent="+signedChoice(t, DecisionGranted, testRevision))
	resolution := handler.Resolve(request)
	require.NotNil(t, resolution.State)
	assert.Equal(t, "unavailable", resolution.State.Kind)
	assert.Nil(t, resolution.State.Revision)
	assert.Zero(t, resolution.State.CounterID)
	assert.True(t, resolution.State.Cleanup)
}

func TestHandlerStandaloneAndIncompleteStayOff(t *testing.T) {
	standalone := testSettings()
	standalone.CloudEnabled = false
	landing := revisionServer(t, revisionBody(testRevision, 3), http.StatusOK)
	standalone.LandingURL = landing.URL
	assert.Empty(t, NewHandler(standalone).Resolve(httptest.NewRequest(http.MethodGet, "https://core.example.test/home", nil)).State)

	incomplete := testSettings()
	incomplete.LandingURL = landing.URL
	incomplete.ConsentSecret = ""
	handler := NewHandler(incomplete)
	require.False(t, handler.Configured())
	resolution := handler.Resolve(httptest.NewRequest(http.MethodGet, "https://core.example.test/home", nil))
	require.NotNil(t, resolution.State)
	assert.Equal(t, "unconfigured", resolution.State.Kind)
	assert.Zero(t, resolution.State.CounterID)
	assert.Nil(t, resolution.State.Revision)

	incomplete.LandingURL = ""
	assert.Nil(t, NewHandler(incomplete).Resolve(httptest.NewRequest(http.MethodGet, "https://core.example.test/home", nil)).State)
}

func TestSensitiveRouteList(t *testing.T) {
	for _, path := range []string{
		"/",
		"/forgot-password",
		"/reset-password",
		"/profile",
		"/profile/security",
		"/collection/members",
		"/collection/invites/abc",
		"/consent/personal-data",
		"/personal-data-consent",
		"/api/v1/entities",
		"/api/v1/users/login/oidc",
		"/api/v1/groups/invitations/continue",
		"/swagger/index.html",
		"/ws/events",
		"/maintenance",
		"/healthz",
		"/readyz",
	} {
		assert.True(t, IsSensitiveRoute(path), path)
	}
	for _, path := range []string{
		"/home",
		"/items",
		"/item/11111111-1111-4111-8111-111111111111",
		"/locations",
		"/tags",
		"/search",
		"/templates",
		"/collection/tools",
		"/collection/settings",
		"/profile-settings",
	} {
		assert.False(t, IsSensitiveRoute(path), path)
	}
}

func TestNormalizePath(t *testing.T) {
	assert.Equal(t, "/collections/:id/items/:id",
		NormalizePath("/collections/5b7d2e01-7a0b-4f38-a3a4-8b6cbf2e5e91/items/42?email=a@b.test#top"))
	assert.Equal(t, "/checkout", NormalizePath("https://core.example.test/checkout?x=1"))
	assert.Equal(t, "/", NormalizePath("/"))
	assert.Equal(t, "/users/:email/", NormalizePath("/users/person%40example.test/"))
}

func TestMetrikaInitScriptAndInjection(t *testing.T) {
	script := MetrikaInitScript(12345678, testRevision, "/collections/5b7d2e01-7a0b-4f38-a3a4-8b6cbf2e5e91?secret=1")
	assert.Contains(t, script, "https://mc.yandex.ru/metrika/tag.js")
	assert.Contains(t, script, `ym(12345678,"init"`)
	assert.Contains(t, script, "clickmap:true")
	assert.Contains(t, script, "trackLinks:true")
	assert.Contains(t, script, "accurateTrackBounce:true")
	assert.Contains(t, script, "webvisor:false")
	assert.Contains(t, script, "defer:true")
	assert.Contains(t, script, `ym(12345678,"hit","/collections/:id"`)
	assert.NotContains(t, script, "UserID")
	assert.NotContains(t, script, "ecommerce")
	assert.NotContains(t, script, "<noscript>")
	assert.NotContains(t, script, "preconnect")
	assert.NotContains(t, script, "dns-prefetch")
	assert.Contains(t, script, testRevision)
	assert.NotContains(t, script, "document.documentElement.setAttribute")
}

func TestInjectDocumentBeforeGrantAndOnSensitiveRoutes(t *testing.T) {
	document := []byte(`<!doctype html><html><head><title>App</title></head><body><div id="__nuxt"></div></body></html>`)
	landing := revisionServer(t, revisionBody(testRevision, 3), http.StatusOK)
	options := testSettings()
	options.LandingURL = landing.URL
	handler := NewHandler(options)

	before := InjectDocument(document, handler.Resolve(httptest.NewRequest(http.MethodGet, "https://core.example.test/home", nil)))
	html := string(before)
	assert.Contains(t, html, "__thingatlasAnalyticsConsent")
	assert.NotContains(t, html, "mc.yandex.ru")
	assert.NotContains(t, html, "tag.js")
	assert.NotContains(t, html, "ym(")
	assert.NotContains(t, html, "init")
	assert.NotContains(t, html, "counterId")
	assert.NotContains(t, html, "<noscript>")
	assert.NotContains(t, html, "preconnect")
	assert.NotContains(t, html, "dns-prefetch")
	assert.NotContains(t, html, testSecret)
	assert.NotContains(t, html, testVisitorID)

	grantRequest := httptest.NewRequest(http.MethodGet, "https://core.example.test/home", nil)
	grantRequest.Header.Set("Cookie", "__Secure-analytics-consent="+signedChoice(t, DecisionGranted, testRevision))
	granted := string(InjectDocument(document, handler.Resolve(grantRequest)))
	assert.Contains(t, granted, "https://mc.yandex.ru/metrika/tag.js")
	assert.Contains(t, granted, `data-yandex-metrika-counter="12345678"`)
	assert.Contains(t, granted, `ym(12345678,"init"`)
	assert.Contains(t, granted, "webvisor:false")
	assert.Contains(t, granted, `data-analytics-revision-id="`+testRevision+`"`)
	assert.NotContains(t, granted, "<noscript>")
	assert.NotContains(t, granted, "preconnect")
	assert.NotContains(t, granted, "dns-prefetch")

	for _, path := range []string{"/", "/profile", "/collection/members", "/api/v1/status"} {
		sensitiveRequest := httptest.NewRequest(http.MethodGet, "https://core.example.test"+path, nil)
		sensitiveRequest.Header.Set("Cookie", "__Secure-analytics-consent="+signedChoice(t, DecisionGranted, testRevision))
		sensitive := string(InjectDocument(document, handler.Resolve(sensitiveRequest)))
		assert.NotContains(t, sensitive, "mc.yandex.ru", path)
		assert.NotContains(t, sensitive, "tag.js", path)
		assert.NotContains(t, sensitive, "ym(", path)
		assert.NotContains(t, sensitive, "data-yandex-metrika-counter", path)
		assert.NotContains(t, sensitive, "counterId", path)
	}
}

func TestClearMetrikaCookiesRemovesHostAndParentDomain(t *testing.T) {
	cookies := ClearMetrikaCookies("_ym_uid=old; _ym_d=123; other=1", true, testCookieDomain, false)
	require.Len(t, cookies, 4)
	assert.Contains(t, cookies, "_ym_uid=; Path=/; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT; SameSite=Lax; Secure")
	assert.Contains(t, cookies, "_ym_uid=; Path=/; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT; SameSite=Lax; Domain=.thingatlas.example; Secure")
	assert.Contains(t, cookies, "_ym_d=; Path=/; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT; SameSite=Lax; Secure")
	assert.Contains(t, cookies, "_ym_d=; Path=/; Max-Age=0; Expires=Thu, 01 Jan 1970 00:00:00 GMT; SameSite=Lax; Domain=.thingatlas.example; Secure")
	for _, cookie := range cookies {
		assert.NotContains(t, cookie, "other=")
	}

	known := ClearMetrikaCookies("", false, testCookieDomain, true)
	assert.Len(t, known, len(KnownMetrikaCookies)*2)
}
