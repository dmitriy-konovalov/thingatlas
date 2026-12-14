package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

const testPersonalDataConsentToken = "consent-service-token"

func TestPersonalDataConsentStatusAsksTheCabinetForOneIdentity(t *testing.T) {
	var calls atomic.Int64
	var method, path, contentType, issuer, subject, authorization string
	var decodeErr error
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		method, path = r.Method, r.URL.Path
		contentType = r.Header.Get("Content-Type")
		authorization = r.Header.Get("Authorization")
		var body struct {
			Iss string `json:"iss"`
			Sub string `json:"sub"`
		}
		decodeErr = json.NewDecoder(r.Body).Decode(&body)
		issuer, subject = body.Iss, body.Sub
		_, _ = w.Write([]byte(`{"restricted":false}`))
	}))
	t.Cleanup(server.Close)

	service := NewPersonalDataConsentService(PersonalDataConsentSettings{
		StatusURL: server.URL + "/api/service/v1/personal-data-consent/status",
		Token:     testPersonalDataConsentToken,
		Lease:     time.Minute,
	})

	status, err := service.Status(context.Background(), "https://identity.example.test/realms/user", "user-1")
	require.NoError(t, err)
	require.NoError(t, decodeErr)
	assert.False(t, status.Restricted)
	assert.Equal(t, int64(1), calls.Load())
	assert.Equal(t, http.MethodPost, method)
	assert.Equal(t, "/api/service/v1/personal-data-consent/status", path)
	assert.Equal(t, "application/json", contentType)
	assert.Equal(t, "https://identity.example.test/realms/user", issuer)
	assert.Equal(t, "user-1", subject)
	assert.Equal(t, "Bearer "+testPersonalDataConsentToken, authorization)
}

func TestPersonalDataConsentForwardsRequestIDToCabinet(t *testing.T) {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get(oplog.RequestIDHeader)
		_, _ = w.Write([]byte(`{"restricted":false}`))
	}))
	t.Cleanup(server.Close)

	service := NewPersonalDataConsentService(PersonalDataConsentSettings{
		StatusURL: server.URL + "/status",
		Token:     testPersonalDataConsentToken,
	})
	ctx, _ := oplog.NewContext(context.Background())

	_, err := service.Status(ctx, "https://identity.example.test/realms/user", "user-1")
	require.NoError(t, err)
	assert.Equal(t, oplog.RequestID(ctx), got)
}

func TestPersonalDataConsentStatusReportsTheRequiredRevision(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"restricted":true,"revision":7,"effectiveAt":"2027-01-15T00:00:00.000Z"}`))
	}))
	t.Cleanup(server.Close)

	service := NewPersonalDataConsentService(PersonalDataConsentSettings{
		StatusURL: server.URL,
		Token:     testPersonalDataConsentToken,
	})

	status, err := service.Status(context.Background(), "https://identity.example.test/realms/user", "user-1")
	require.NoError(t, err)
	assert.Equal(t, PersonalDataConsentStatus{
		Restricted:  true,
		Revision:    7,
		EffectiveAt: "2027-01-15T00:00:00.000Z",
	}, status)
}

func TestPersonalDataConsentStatusHonorsTheLease(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"restricted":false}`))
	}))
	t.Cleanup(server.Close)

	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	service := NewPersonalDataConsentService(PersonalDataConsentSettings{
		StatusURL: server.URL,
		Token:     testPersonalDataConsentToken,
		Lease:     30 * time.Second,
		Now:       func() time.Time { return now },
	})

	_, err := service.Status(context.Background(), "https://identity.example.test/realms/user", "user-1")
	require.NoError(t, err)
	_, err = service.Status(context.Background(), "https://identity.example.test/realms/user", "user-1")
	require.NoError(t, err)
	assert.Equal(t, int64(1), calls.Load(), "a second request inside the lease reuses the answer")

	now = now.Add(31 * time.Second)
	_, err = service.Status(context.Background(), "https://identity.example.test/realms/user", "user-1")
	require.NoError(t, err)
	assert.Equal(t, int64(2), calls.Load(), "the lease expires and the core asks again")
}

func TestPersonalDataConsentStatusKeepsAnotherIdentitySeparate(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"restricted":false}`))
	}))
	t.Cleanup(server.Close)

	service := NewPersonalDataConsentService(PersonalDataConsentSettings{
		StatusURL: server.URL,
		Token:     testPersonalDataConsentToken,
		Lease:     time.Minute,
	})

	_, err := service.Status(context.Background(), "https://identity.example.test/realms/user", "user-1")
	require.NoError(t, err)
	_, err = service.Status(context.Background(), "https://identity.example.test/realms/user", "user-2")
	require.NoError(t, err)
	assert.Equal(t, int64(2), calls.Load())
}

func TestPersonalDataConsentStatusClosesOnAnyFailure(t *testing.T) {
	cases := map[string]func(http.ResponseWriter){
		"registry unavailable": func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"consent_unavailable"}`))
		},
		"invalid json": func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{`))
		},
		"missing answer": func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"revision":7}`))
		},
		"restricted without revision": func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"restricted":true}`))
		},
	}

	for name, respond := range cases {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				respond(w)
			}))
			t.Cleanup(server.Close)

			service := NewPersonalDataConsentService(PersonalDataConsentSettings{
				StatusURL: server.URL,
				Token:     testPersonalDataConsentToken,
				Lease:     time.Minute,
			})

			_, err := service.Status(context.Background(), "https://identity.example.test/realms/user", "user-1")
			require.ErrorIs(t, err, ErrPersonalDataConsentUnavailable)
			_, err = service.Status(context.Background(), "https://identity.example.test/realms/user", "user-1")
			require.ErrorIs(t, err, ErrPersonalDataConsentUnavailable)
			assert.Equal(t, int64(2), calls.Load(), "a failure is never cached as an answer")
		})
	}
}

func TestPersonalDataConsentStatusReportsAnUnreachableCabinet(t *testing.T) {
	service := NewPersonalDataConsentService(PersonalDataConsentSettings{
		StatusURL: "http://127.0.0.1:1/api/service/v1/personal-data-consent/status",
		Token:     testPersonalDataConsentToken,
		Timeout:   100 * time.Millisecond,
	})

	_, err := service.Status(context.Background(), "https://identity.example.test/realms/user", "user-1")
	require.ErrorIs(t, err, ErrPersonalDataConsentUnavailable)
}
