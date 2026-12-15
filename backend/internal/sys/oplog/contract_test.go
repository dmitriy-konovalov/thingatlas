package oplog

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSafeLogger(buf *bytes.Buffer) zerolog.Logger {
	return zerolog.New(&SafeWriter{Out: buf, Now: func() time.Time {
		return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	}}).With().Timestamp().Logger()
}

func decodeLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	records := make([]map[string]any, 0, len(lines))
	for _, line := range lines {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records = append(records, record)
	}
	return records
}

func TestSafeWriterKeepsAllowedFieldsAndBusinessIDs(t *testing.T) {
	var buf bytes.Buffer
	logger := newSafeLogger(&buf)
	logger.Info().
		Str("event", EventHostedOIDC).
		Str("request_id", "cabinet.delivery.1").
		Str("collection_id", "7a1d5f8e-0000-4000-8000-000000000000").
		Str("entity_id", "7a1d5f8e-0000-4000-8000-000000000001").
		Str("code", "success").
		Int("count", 3).
		Bool("hosted", true).
		Msg("user@example.test secret-url https://example.test/?token=abc")

	records := decodeLines(t, &buf)
	require.Len(t, records, 1)
	record := records[0]
	assert.Equal(t, Service, record["service"])
	assert.Equal(t, EventHostedOIDC, record["event"])
	assert.Equal(t, "cabinet.delivery.1", record["request_id"])
	assert.Equal(t, "7a1d5f8e-0000-4000-8000-000000000000", record["collection_id"])
	assert.Equal(t, "7a1d5f8e-0000-4000-8000-000000000001", record["entity_id"])
	assert.Equal(t, "success", record["code"])
	assert.EqualValues(t, 3, record["count"])
	assert.Equal(t, true, record["hosted"])
	assert.NotContains(t, record, "message")
	assert.NotContains(t, buf.String(), "user@example.test")
	assert.NotContains(t, buf.String(), "secret-url")
}

func TestSafeWriterDropsRawErrorsStacksInterfacesAndUnknownFields(t *testing.T) {
	const secret = "control-secret-7f3a"
	var buf bytes.Buffer
	logger := newSafeLogger(&buf)
	logger.Error().
		Str("event", EventDatabase).
		Err(errors.New("dsn="+secret+" email=user@example.test")).
		Interface("data", map[string]string{"email": secret + "@example.test"}).
		Str("path", "/srv/"+secret).
		Str("url", "https://example.test/?token="+secret).
		Str("notifier_name", secret).
		Msgf("failed with %s", secret)

	records := decodeLines(t, &buf)
	require.Len(t, records, 1)
	record := records[0]
	assert.NotContains(t, record, "error")
	assert.NotContains(t, record, "stack")
	assert.NotContains(t, record, "message")
	assert.NotContains(t, record, "data")
	assert.NotContains(t, record, "path")
	assert.NotContains(t, record, "url")
	assert.NotContains(t, record, "notifier_name")
	assert.NotContains(t, buf.String(), secret)
	assert.NotContains(t, buf.String(), "user@example.test")
}

func TestSafeWriterValidatesFieldShapesAndEvents(t *testing.T) {
	var buf bytes.Buffer
	logger := newSafeLogger(&buf)
	logger.Info().
		Str("event", "rogue.event "+strings.Repeat("x", 200)).
		Str("code", "bad code\nwith newline").
		Str("request_id", "a/b").
		Interface("count", map[string]int{"n": 1}).
		Int("status", 201).
		Msg("ignored")

	logger.Info().Msg("no event")
	logger.Info().Str("event", EventHTTPRequest).Str("route", "/api/v1/entities/{id}").Msg("ok")

	records := decodeLines(t, &buf)
	require.Len(t, records, 3)
	assert.Equal(t, EventUnexpected, records[0]["event"])
	assert.NotContains(t, records[0], "code")
	assert.NotContains(t, records[0], "request_id")
	assert.NotContains(t, records[0], "count")
	assert.EqualValues(t, 201, records[0]["status"])
	assert.Equal(t, EventAppLog, records[1]["event"])
	assert.Equal(t, EventHTTPRequest, records[2]["event"])
	assert.Equal(t, "/api/v1/entities/{id}", records[2]["route"])
}

func TestSafeWriterKeepsOneJSONObjectPerLineAndReplacesNonJSON(t *testing.T) {
	var buf bytes.Buffer
	writer := &SafeWriter{Out: &buf}
	payload := "rogue text user@example.test\n" +
		`{"time":"2026-12-15T12:00:00Z","level":"info","service":"core","event":"http.request","message":"ok"}` + "\n" +
		`{"level":"debug"}` + "\n"
	_, err := writer.Write([]byte(payload))
	require.NoError(t, err)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 3)
	for _, line := range lines {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		assert.Contains(t, record, "time")
		assert.Contains(t, record, "level")
		assert.Equal(t, Service, record["service"])
		assert.Contains(t, record, "event")
		assert.NotContains(t, record, "message")
	}
	assert.NotContains(t, buf.String(), "user@example.test")
}

func TestErrorTypeDoesNotIncludeMessage(t *testing.T) {
	err := errors.New("postgres://user:secret@example.test/db?sslmode=require")
	got := ErrorType(err)
	assert.Equal(t, "*errors.errorString", got)
	assert.NotContains(t, got, "secret")
	assert.NotContains(t, got, "postgres")
}

func TestSafeWriterDropsControlValuesFromCsvPanicNamesIpAndExternalIdentity(t *testing.T) {
	const (
		csvCell  = "=cmd|'/C calc'!A0"
		name     = "Private Display Name"
		ip       = "203.0.113.42"
		issuer   = "https://issuer.example.test/realms/user"
		subject  = "external-subject-001"
		panicVal = "panic-secret-value"
	)
	var buf bytes.Buffer
	logger := newSafeLogger(&buf)
	logger.Error().
		Str("event", EventHTTPPanic).
		Str("panic_type", TypeName(panicVal)).
		Str("csv", csvCell).
		Str("name", name).
		Str("ip", ip).
		Str("iss", issuer).
		Str("sub", subject).
		Str("collection_id", "7a1d5f8e-0000-4000-8000-000000000000").
		Msg("panic with " + panicVal)

	records := decodeLines(t, &buf)
	require.Len(t, records, 1)
	assert.Equal(t, EventHTTPPanic, records[0]["event"])
	assert.Equal(t, "string", records[0]["panic_type"])
	assert.Equal(t, "7a1d5f8e-0000-4000-8000-000000000000", records[0]["collection_id"])
	for _, control := range []string{csvCell, name, ip, issuer, subject, panicVal} {
		assert.NotContains(t, buf.String(), control)
	}
}
