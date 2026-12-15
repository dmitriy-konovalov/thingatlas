package providers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

func captureProviderLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = previous })
	return &buf
}

func providerLogRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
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

// OIDC state and provider error text used to be written verbatim. The
// callback must record only the stable outcome code.
func TestOIDCCallbackDoesNotLogControlValues(t *testing.T) {
	const secret = "control-oidc-secret-9c1"

	t.Run("provider error description", func(t *testing.T) {
		buf := captureProviderLog(t)
		provider := &OIDCProvider{options: &config.Options{}}
		request := httptest.NewRequest(http.MethodGet,
			"/api/v1/users/login/oidc/callback?error=access_denied&error_description="+secret, nil)

		_, err := provider.handleCallback(httptest.NewRecorder(), request)

		require.Error(t, err)
		assert.NotContains(t, buf.String(), secret)
		records := providerLogRecords(t, buf)
		require.Len(t, records, 1)
		assert.Equal(t, oplog.EventHostedOIDC, records[0]["event"])
		assert.Equal(t, "provider_error", records[0]["code"])
		assert.Equal(t, "access_denied", records[0]["provider_code"])
	})

	t.Run("malicious provider code", func(t *testing.T) {
		buf := captureProviderLog(t)
		provider := &OIDCProvider{options: &config.Options{}}
		request := httptest.NewRequest(http.MethodGet,
			"/api/v1/users/login/oidc/callback?error="+secret+"%2Fuser@example.test", nil)

		_, err := provider.handleCallback(httptest.NewRecorder(), request)

		require.Error(t, err)
		assert.NotContains(t, buf.String(), secret)
		assert.NotContains(t, buf.String(), "example.test")
		records := providerLogRecords(t, buf)
		require.Len(t, records, 1)
		assert.Equal(t, "provider_error", records[0]["code"])
		assert.Equal(t, "unknown", records[0]["provider_code"])
	})

	t.Run("state mismatch", func(t *testing.T) {
		buf := captureProviderLog(t)
		provider := &OIDCProvider{options: &config.Options{}}
		request := httptest.NewRequest(http.MethodGet,
			"/api/v1/users/login/oidc/callback?state="+secret, nil)
		request.AddCookie(&http.Cookie{Name: "oidc_state", Value: "expected-but-different"})

		_, err := provider.handleCallback(httptest.NewRecorder(), request)

		require.Error(t, err)
		assert.NotContains(t, buf.String(), secret)
		assert.NotContains(t, buf.String(), "expected-but-different")
		records := providerLogRecords(t, buf)
		require.Len(t, records, 1)
		assert.Equal(t, "state_mismatch", records[0]["code"])
	})
}
