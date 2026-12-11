package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
)

const testConsentURL = "https://portal.example.test/consent/personal-data"

// consentTestServer answers every status call with the given body and status.
func consentTestServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func consentGateFor(t *testing.T, a *app, statusURL string) {
	t.Helper()
	a.conf.Cloud.PersonalDataConsentURL = testConsentURL
	a.services.PersonalDataConsent = services.NewPersonalDataConsentService(services.PersonalDataConsentSettings{
		StatusURL: statusURL,
		Token:     "consent-service-token",
		Timeout:   time.Second,
	})
}

func consentRequest(t *testing.T, a *app, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	handler := errchain.New(mid.Errors(zerolog.Nop())).ToHandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) error {
			w.WriteHeader(http.StatusNoContent)
			return nil
		},
		a.mwAuthToken,
	)
	request := httptest.NewRequest(method, path, nil)
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func consentRefusal(t *testing.T, response *httptest.ResponseRecorder) (int, string, string) {
	t.Helper()
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return response.Code, body.Code, response.Header().Get(personalDataConsentURLHeader)
}

func TestHostedConsentGateClosesWorkingAPI(t *testing.T) {
	a, _ := newAuthTestApp(t)
	user, _ := newHostedProfile(t, a)
	token := loginHosted(t, a, user)
	server := consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`)
	consentGateFor(t, a, server.URL)

	response := consentRequest(t, a, http.MethodGet, "/api/v1/entities", token)

	status, code, consentURL := consentRefusal(t, response)
	require.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, personalDataConsentRequiredCode, code)
	assert.Equal(t, testConsentURL, consentURL)
	assert.NotEmpty(t, response.Body.String())
}

func TestHostedConsentGateKeepsSignOutAndSessionRenewalOpen(t *testing.T) {
	a, _ := newAuthTestApp(t)
	user, _ := newHostedProfile(t, a)
	token := loginHosted(t, a, user)
	server := consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`)
	consentGateFor(t, a, server.URL)

	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/users/logout"},
		{http.MethodPost, "/api/v1/users/logout/all"},
		{http.MethodGet, "/api/v1/users/refresh"},
	} {
		response := consentRequest(t, a, route.method, route.path, token)
		assert.Equal(t, http.StatusNoContent, response.Code, route.path)
	}
}

func TestHostedConsentGateIgnoresLocalAccounts(t *testing.T) {
	a, session := newAuthTestApp(t)
	server := consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`)
	consentGateFor(t, a, server.URL)

	response := consentRequest(t, a, http.MethodGet, "/api/v1/entities", session.Raw)

	assert.Equal(t, http.StatusNoContent, response.Code)
}

func TestHostedConsentGateStaysOffWithoutConfiguration(t *testing.T) {
	a, _ := newAuthTestApp(t)
	user, _ := newHostedProfile(t, a)
	token := loginHosted(t, a, user)
	// No status client: the deployment has not enabled the gate.
	response := consentRequest(t, a, http.MethodGet, "/api/v1/entities", token)

	assert.Equal(t, http.StatusNoContent, response.Code)
}

func TestHostedConsentGateClosesOnStatusFailure(t *testing.T) {
	a, _ := newAuthTestApp(t)
	user, _ := newHostedProfile(t, a)
	token := loginHosted(t, a, user)
	server := consentTestServer(t, http.StatusServiceUnavailable, `{"error":"consent_unavailable"}`)
	consentGateFor(t, a, server.URL)

	response := consentRequest(t, a, http.MethodGet, "/api/v1/entities", token)

	status, code, _ := consentRefusal(t, response)
	require.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, personalDataConsentUnavailableCode, code)
}

func TestHostedConsentGateOpensAfterAGrant(t *testing.T) {
	a, _ := newAuthTestApp(t)
	user, _ := newHostedProfile(t, a)
	token := loginHosted(t, a, user)

	var restricted atomic.Bool
	restricted.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if restricted.Load() {
			_, _ = w.Write([]byte(`{"restricted":true,"revision":7}`))
			return
		}
		_, _ = w.Write([]byte(`{"restricted":false}`))
	}))
	t.Cleanup(server.Close)
	consentGateFor(t, a, server.URL)

	require.Equal(t, http.StatusForbidden, consentRequest(t, a, http.MethodGet, "/api/v1/entities", token).Code)

	restricted.Store(false)
	assert.Equal(t, http.StatusNoContent, consentRequest(t, a, http.MethodGet, "/api/v1/entities", token).Code)
}
