package oplog

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidRequestID(t *testing.T) {
	for name, id := range map[string]string{
		"uuid":           "7a1d5f8e-0000-4000-8000-000000000000",
		"dots":           "host.core.123",
		"underscore":     "trace_01",
		"one character":  "a",
		"maximum length": "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ-_",
	} {
		t.Run("accepts "+name, func(t *testing.T) {
			assert.True(t, ValidRequestID(id))
		})
	}

	for name, id := range map[string]string{
		"empty":             "",
		"too long":          "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ-_a",
		"space":             "trace 01",
		"newline":           "trace\n01",
		"comma":             "one,two",
		"slash":             "one/two",
		"non-ascii":         "идентификатор",
		"control character": "trace\x00",
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			assert.False(t, ValidRequestID(id))
		})
	}
}

func TestRequestIDContext(t *testing.T) {
	ctx, holder := NewContext(context.Background())
	require.NotNil(t, holder)
	assert.NotEmpty(t, holder.ID())
	assert.Equal(t, holder.ID(), RequestID(ctx))

	require.True(t, holder.Adopt("incoming.id-1"))
	assert.Equal(t, "incoming.id-1", RequestID(ctx))
	assert.False(t, holder.Adopt("bad value"))
	assert.Equal(t, "incoming.id-1", RequestID(ctx))
}

func TestEventCarriesRequestID(t *testing.T) {
	var buf bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = previous })

	ctx, holder := NewContext(context.Background())
	Info(ctx, EventHTTPRequest).Str("code", "accepted").Msg("event")

	var record map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &record))
	assert.Equal(t, EventHTTPRequest, record["event"])
	assert.Equal(t, holder.ID(), record["request_id"])
	assert.Equal(t, "accepted", record["code"])
}
