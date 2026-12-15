package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

func TestBuildLoggerJSONWritesOneObjectPerLineWithService(t *testing.T) {
	var buf bytes.Buffer
	logger := buildLogger(config.LogFormatJSON, &buf)

	logger.Info().Str("event", oplog.EventHTTPRequest).Str("request_id", "trace-1").Msg("request finished")

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 1)
	var record map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &record))
	assert.Equal(t, oplog.Service, record["service"])
	assert.Equal(t, oplog.EventHTTPRequest, record["event"])
	assert.Equal(t, "trace-1", record["request_id"])
	assert.Equal(t, "info", record["level"])
	assert.Contains(t, record, "time")
}

func TestBuildLoggerJSONAddsDefaultEventWhenMissing(t *testing.T) {
	var buf bytes.Buffer
	logger := buildLogger(config.LogFormatJSON, &buf)

	logger.Info().Msg("plain record")
	logger.Info().Str("event", oplog.EventHTTPRequest).Str("request_id", "trace-1").Msg("request finished")

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 2)

	var plain map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &plain))
	assert.Equal(t, oplog.EventAppLog, plain["event"], "every JSON record carries a stable event")
	assert.Equal(t, oplog.Service, plain["service"])

	var request map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &request))
	assert.Equal(t, oplog.EventHTTPRequest, request["event"], "a specific event is not overwritten")
}

func TestBuildLoggerTextStaysHumanReadable(t *testing.T) {
	var buf bytes.Buffer
	logger := buildLogger(config.LogFormatText, &buf)

	logger.Info().Str("event", oplog.EventHTTPRequest).Msg("request finished")

	output := buf.String()
	assert.NotEmpty(t, output)
	assert.False(t, strings.HasPrefix(strings.TrimSpace(output), "{"))
	assert.NotContains(t, output, `"service"`)
	assert.Regexp(t, `\d{1,2}:\d{2}(AM|PM)`, output, "text mode keeps the timestamp")
}

func TestBuildLoggerJSONEnforcesSafeContract(t *testing.T) {
	const secret = "control-secret-2b8e"
	var buf bytes.Buffer
	logger := buildLogger(config.LogFormatJSON, &buf)

	logger.Error().
		Str("event", oplog.EventDatabase).
		Err(errors.New("dsn="+secret+" user@example.test")).
		Interface("payload", map[string]string{"email": secret + "@example.test"}).
		Str("path", "/srv/"+secret).
		Str("collection_id", "7a1d5f8e-0000-4000-8000-000000000000").
		Msgf("failed for %s at https://example.test/?token=%s", secret, secret)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 1)
	var record map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &record))
	assert.Equal(t, oplog.EventDatabase, record["event"])
	assert.Equal(t, "7a1d5f8e-0000-4000-8000-000000000000", record["collection_id"])
	assert.NotContains(t, record, "error")
	assert.NotContains(t, record, "stack")
	assert.NotContains(t, record, "message")
	assert.NotContains(t, record, "payload")
	assert.NotContains(t, record, "path")
	assert.NotContains(t, buf.String(), secret)
	assert.NotContains(t, buf.String(), "user@example.test")
}
