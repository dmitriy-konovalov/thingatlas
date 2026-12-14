package mid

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
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

func newObservabilityRouter(logger zerolog.Logger) *chi.Mux {
	router := chi.NewMux()
	router.Use(RequestID)
	router.Use(Logger(logger))
	router.Use(Recoverer(logger))
	return router
}

func readRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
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

func TestRequestIDAssignsServerIDAndIgnoresOrdinaryClientValue(t *testing.T) {
	var buf bytes.Buffer
	router := newObservabilityRouter(zerolog.New(&buf))
	router.Get("/things", func(w http.ResponseWriter, r *http.Request) {
		assert.True(t, oplog.ValidRequestID(oplog.RequestID(r.Context())))
		assert.NotEqual(t, "caller-supplied", oplog.RequestID(r.Context()))
		w.WriteHeader(http.StatusNoContent)
	})

	request := httptest.NewRequest(http.MethodGet, "/things", nil)
	request.Header.Set(oplog.RequestIDHeader, "caller-supplied")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusNoContent, response.Code)
	generated := response.Header().Get(oplog.RequestIDHeader)
	require.True(t, oplog.ValidRequestID(generated))
	assert.NotEqual(t, "caller-supplied", generated)

	records := readRecords(t, &buf)
	require.Len(t, records, 1)
	assert.Equal(t, generated, records[0]["request_id"])
}

func TestLoggerEmitsOneFinalLineWithRouteTemplate(t *testing.T) {
	var buf bytes.Buffer
	router := newObservabilityRouter(zerolog.New(&buf))
	router.Get("/api/v1/entities/{id}", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Millisecond)
		w.WriteHeader(http.StatusCreated)
	})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/entities/7a1d5f8e-0000-4000-8000-000000000000", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	records := readRecords(t, &buf)
	require.Len(t, records, 1, "exactly one HTTP line per request")
	record := records[0]
	assert.Equal(t, oplog.EventHTTPRequest, record["event"])
	assert.Equal(t, http.MethodGet, record["method"])
	assert.Equal(t, "/api/v1/entities/{id}", record["route"])
	assert.EqualValues(t, http.StatusCreated, record["status"])
	assert.GreaterOrEqual(t, record["duration_ms"], float64(1))
	assert.NotContains(t, record["route"], "7a1d5f8e")
}

func TestLoggerUsesFixedLabelForUnmatchedRoute(t *testing.T) {
	var buf bytes.Buffer
	router := newObservabilityRouter(zerolog.New(&buf))
	router.Get("/known", func(w http.ResponseWriter, r *http.Request) {})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/groups/invitations/SECRETTOKEN", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	records := readRecords(t, &buf)
	require.Len(t, records, 1)
	assert.Equal(t, "unmatched", records[0]["route"])
	assert.NotContains(t, buf.String(), "SECRETTOKEN")
}

func TestLoggerUsesRouteTemplateForInvitationCredential(t *testing.T) {
	var buf bytes.Buffer
	router := newObservabilityRouter(zerolog.New(&buf))
	router.Get("/api/v1/groups/invitations/{id}", func(w http.ResponseWriter, r *http.Request) {})

	const token = "AYQ4W4K5MT4CZOPB2PZRCZ4PTY"
	request := httptest.NewRequest(http.MethodGet, "/api/v1/groups/invitations/"+token, nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	records := readRecords(t, &buf)
	require.Len(t, records, 1)
	assert.Equal(t, "/api/v1/groups/invitations/{id}", records[0]["route"])
	assert.NotContains(t, buf.String(), token)
}

func TestErrorAndAccessLinesShareRequestID(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	chain := errchain.New(Errors(logger))

	router := newObservabilityRouter(logger)
	router.Get("/things", chain.ToHandlerFunc(func(w http.ResponseWriter, r *http.Request) error {
		return validate.NewRequestErrorCode(errors.New("boom"), http.StatusForbidden, "thing_forbidden")
	}))

	request := httptest.NewRequest(http.MethodGet, "/things", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusForbidden, response.Code)
	records := readRecords(t, &buf)
	require.Len(t, records, 2)

	byEvent := map[string]map[string]any{}
	for _, record := range records {
		byEvent[record["event"].(string)] = record
	}
	require.Contains(t, byEvent, oplog.EventHTTPError)
	require.Contains(t, byEvent, oplog.EventHTTPRequest)
	assert.Equal(t, byEvent[oplog.EventHTTPRequest]["request_id"], byEvent[oplog.EventHTTPError]["request_id"])
	assert.Equal(t, "thing_forbidden", byEvent[oplog.EventHTTPError]["code"])
	assert.EqualValues(t, http.StatusForbidden, byEvent[oplog.EventHTTPError]["status"])
	assert.NotContains(t, byEvent[oplog.EventHTTPError], "error", "raw error text is not a log field")
	assert.NotContains(t, buf.String(), "boom")
}

func TestPanicIsStructuredAndDoesNotDumpTheValue(t *testing.T) {
	var buf bytes.Buffer
	router := newObservabilityRouter(zerolog.New(&buf))
	router.Get("/panic", func(w http.ResponseWriter, r *http.Request) {
		panic("token-in-panic-value")
	})

	request := httptest.NewRequest(http.MethodGet, "/panic", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.True(t, oplog.ValidRequestID(response.Header().Get(oplog.RequestIDHeader)))
	assert.NotContains(t, buf.String(), "token-in-panic-value")
	assert.NotContains(t, buf.String(), "goroutine")

	records := readRecords(t, &buf)
	require.Len(t, records, 2)
	byEvent := map[string]map[string]any{}
	for _, record := range records {
		byEvent[record["event"].(string)] = record
	}
	require.Contains(t, byEvent, oplog.EventHTTPPanic)
	assert.Equal(t, oplog.EventHTTPPanic, records[0]["event"])
	assert.Equal(t, "string", records[0]["panic_type"])
	assert.Equal(t, response.Header().Get(oplog.RequestIDHeader), records[0]["request_id"])
	assert.EqualValues(t, http.StatusInternalServerError, byEvent[oplog.EventHTTPRequest]["status"])
}

func TestAdoptServiceRequestIDOnlyOnTrustedHop(t *testing.T) {
	tests := map[string]struct {
		header  []string
		adopted bool
	}{
		"valid":             {header: []string{"cabinet.trace-1"}, adopted: true},
		"multiple values":   {header: []string{"one", "two"}, adopted: false},
		"comma separated":   {header: []string{"one,two"}, adopted: false},
		"invalid charset":   {header: []string{"bad value"}, adopted: false},
		"too long":          {header: []string{strings.Repeat("a", 65)}, adopted: false},
		"empty":             {header: []string{""}, adopted: false},
		"missing":           {header: nil, adopted: false},
		"second is invalid": {header: []string{"one", "bad value"}, adopted: false},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := zerolog.New(&buf)
			router := newObservabilityRouter(logger)
			router.Get("/service", func(w http.ResponseWriter, r *http.Request) {
				r = AdoptServiceRequestID(w, r)
				w.Header().Set("Seen-ID", oplog.RequestID(r.Context()))
				w.WriteHeader(http.StatusOK)
			})

			request := httptest.NewRequest(http.MethodGet, "/service", nil)
			for _, value := range test.header {
				request.Header.Add(oplog.RequestIDHeader, value)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			seen := response.Header().Get("Seen-ID")
			if test.adopted {
				assert.Equal(t, test.header[0], seen)
				assert.Equal(t, test.header[0], response.Header().Get(oplog.RequestIDHeader))
			} else {
				assert.NotEqual(t, test.header, seen)
				assert.True(t, oplog.ValidRequestID(seen))
			}
		})
	}
}
