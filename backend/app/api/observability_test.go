package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
)

// observedRouter mounts the production middleware order around the real routes
// and returns the JSON log stream so a test can observe the operator contract.
func observedRouter(t *testing.T, a *app, buf *bytes.Buffer) *chi.Mux {
	t.Helper()
	logger := zerolog.New(buf)
	previous := log.Logger
	log.Logger = logger
	t.Cleanup(func() { log.Logger = previous })

	router := chi.NewRouter()
	router.Use(mid.RequestID)
	router.Use(mid.Logger(logger))
	router.Use(mid.Recoverer(logger))
	a.mountRoutes(router, errchain.New(mid.Errors(logger)), a.repos)
	return router
}

func readLogRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var records []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(buf.Bytes()))
	for {
		var record map[string]any
		err := decoder.Decode(&record)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		records = append(records, record)
	}
	return records
}

func recordByEvent(records []map[string]any, event string) map[string]any {
	for _, record := range records {
		if record["event"] == event {
			return record
		}
	}
	return nil
}

func TestCommercialSnapshotAdoptsTrustedServiceRequestID(t *testing.T) {
	a, _, _ := newCloudTestApp(t)
	profile, subject := newHostedProfile(t, a)
	require.NotNil(t, profile.OidcSubject)

	now := time.Now().UTC().Truncate(time.Second)
	body := snapshotBody(testCloudInstanceID, subject, 1, 1, now.Add(-time.Minute), now.Add(30*time.Minute))

	var buf bytes.Buffer
	router := observedRouter(t, a, &buf)

	request := httptest.NewRequest(http.MethodPut, "https://pilot.example.test/api/service/v1/commercial-snapshots", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+testCloudCommercialToken)
	request.Header.Set(oplog.RequestIDHeader, "cabinet.delivery.1")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, "cabinet.delivery.1", response.Header().Get(oplog.RequestIDHeader))

	records := readLogRecords(t, &buf)
	snapshot := recordByEvent(records, oplog.EventCommercialSnap)
	require.NotNil(t, snapshot)
	assert.Equal(t, "accepted", snapshot["code"])
	assert.Equal(t, "cabinet.delivery.1", snapshot["request_id"])

	access := recordByEvent(records, oplog.EventHTTPRequest)
	require.NotNil(t, access)
	assert.Equal(t, "cabinet.delivery.1", access["request_id"])

	// The snapshot body carries an external identity; it must not reach the
	// log stream even in a successful delivery.
	assert.NotContains(t, buf.String(), subject)
	assert.NotContains(t, buf.String(), testCloudCommercialToken)
}

func TestCommercialSnapshotRejectsUntrustedOrMalformedRequestID(t *testing.T) {
	for name, header := range map[string]string{
		"malformed":       "bad value",
		"comma separated": "one,two",
	} {
		t.Run(name, func(t *testing.T) {
			a, _, _ := newCloudTestApp(t)
			_, subject := newHostedProfile(t, a)
			now := time.Now().UTC().Truncate(time.Second)
			body := snapshotBody(testCloudInstanceID, subject, 1, 1, now.Add(-time.Minute), now.Add(30*time.Minute))

			var buf bytes.Buffer
			router := observedRouter(t, a, &buf)
			request := httptest.NewRequest(http.MethodPut, "https://pilot.example.test/api/service/v1/commercial-snapshots", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+testCloudCommercialToken)
			request.Header.Set(oplog.RequestIDHeader, header)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			assigned := response.Header().Get(oplog.RequestIDHeader)
			assert.True(t, oplog.ValidRequestID(assigned))
			assert.NotEqual(t, header, assigned)
		})
	}
}

func TestCommercialSnapshotIsNotAdoptedWithoutServiceAuth(t *testing.T) {
	a, _, _ := newCloudTestApp(t)
	_, subject := newHostedProfile(t, a)
	now := time.Now().UTC().Truncate(time.Second)
	body := snapshotBody(testCloudInstanceID, subject, 1, 1, now.Add(-time.Minute), now.Add(30*time.Minute))

	var buf bytes.Buffer
	router := observedRouter(t, a, &buf)
	request := httptest.NewRequest(http.MethodPut, "https://pilot.example.test/api/service/v1/commercial-snapshots", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+testCloudServiceToken)
	request.Header.Set(oplog.RequestIDHeader, "untrusted.caller")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusUnauthorized, response.Code)
	assert.NotEqual(t, "untrusted.caller", response.Header().Get(oplog.RequestIDHeader))
	assert.True(t, oplog.ValidRequestID(response.Header().Get(oplog.RequestIDHeader)))
}

func TestRejectedSnapshotLogsStableCodeWithoutPayload(t *testing.T) {
	const secret = "control-secret-7f3a"
	a, _, _ := newCloudTestApp(t)
	var buf bytes.Buffer
	router := observedRouter(t, a, &buf)

	request := httptest.NewRequest(http.MethodPut, "https://pilot.example.test/api/service/v1/commercial-snapshots",
		strings.NewReader(`{"version":1,"customerKey":{"email":"`+secret+`@example.test"}}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+testCloudCommercialToken)
	request.Header.Set(oplog.RequestIDHeader, "cabinet.delivery.2")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusBadRequest, response.Code)
	assert.NotContains(t, buf.String(), secret)
	assert.NotContains(t, buf.String(), "@example.test")

	records := readLogRecords(t, &buf)
	snapshot := recordByEvent(records, oplog.EventCommercialSnap)
	require.NotNil(t, snapshot)
	assert.Equal(t, "invalid_snapshot", snapshot["code"])
	assert.Equal(t, "cabinet.delivery.2", snapshot["request_id"])
}

func TestHostedConsentRefusalLogsStableCode(t *testing.T) {
	a, _, _ := newCloudTestApp(t)
	user, _ := newHostedProfile(t, a)
	token := loginHosted(t, a, user)
	server := consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`)
	consentGateFor(t, a, server.URL)

	var buf bytes.Buffer
	router := observedRouter(t, a, &buf)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/entities", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusForbidden, response.Code)
	records := readLogRecords(t, &buf)
	consent := recordByEvent(records, oplog.EventHostedConsent)
	require.NotNil(t, consent)
	assert.Equal(t, "required", consent["code"])
	assert.Equal(t, response.Header().Get(oplog.RequestIDHeader), consent["request_id"])
}

func TestDeniedAttachmentAccessLogsStableCode(t *testing.T) {
	a, session := newAuthTestApp(t)
	var buf bytes.Buffer
	router := observedRouter(t, a, &buf)

	request := httptest.NewRequest(http.MethodGet,
		"/api/v1/entities/"+uuid.NewString()+"/attachments/"+uuid.NewString(), nil)
	request.Header.Set("Authorization", "Bearer "+session.AttachmentToken)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusNotFound, response.Code)
	records := readLogRecords(t, &buf)
	access := recordByEvent(records, oplog.EventAttachmentAccess)
	require.NotNil(t, access)
	assert.Equal(t, "not_found", access["code"])
	assert.Equal(t, response.Header().Get(oplog.RequestIDHeader), access["request_id"])
}

func TestLocalLoginLogsStableOutcomeWithoutCredentials(t *testing.T) {
	a, _ := newAuthTestApp(t)
	a.conf.Options.AllowLocalLogin = true
	const email, password = "leak-local@example.test", "leak-password-123"
	var buf bytes.Buffer
	router := observedRouter(t, a, &buf)

	request := httptest.NewRequest(http.MethodPost, "/api/v1/users/login",
		strings.NewReader(`{"username":"`+email+`","password":"`+password+`"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusUnauthorized, response.Code)
	assert.NotContains(t, buf.String(), email)
	assert.NotContains(t, buf.String(), password)

	records := readLogRecords(t, &buf)
	login := recordByEvent(records, oplog.EventLocalLogin)
	require.NotNil(t, login)
	assert.Equal(t, "invalid_credentials", login["code"])
	assert.Equal(t, response.Header().Get(oplog.RequestIDHeader), login["request_id"])

	access := recordByEvent(records, oplog.EventHTTPRequest)
	require.NotNil(t, access)
	assert.Equal(t, "/api/v1/users/login", access["route"])
}
