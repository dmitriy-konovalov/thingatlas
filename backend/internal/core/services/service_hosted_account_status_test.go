package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

const accountStatusTestToken = "account-status-token"

type statusTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *statusTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *statusTestClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func TestHostedAccountStatusRequestsExactIdentityAndSharesPositiveAnswer(t *testing.T) {
	var calls atomic.Int64
	var gotMethod, gotPath, gotContentType, gotAuth, gotIss, gotSub string
	var gotRequestID string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotContentType = r.Header.Get("Content-Type")
		gotAuth = r.Header.Get("Authorization")
		gotRequestID = r.Header.Get(oplog.RequestIDHeader)
		var body struct {
			Iss string `json:"iss"`
			Sub string `json:"sub"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		gotIss, gotSub = body.Iss, body.Sub
		_, _ = w.Write([]byte(`{"allowed":true}`))
	}))
	t.Cleanup(server.Close)

	clock := &statusTestClock{now: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)}
	service := NewHostedAccountStatusService(HostedAccountStatusSettings{
		StatusURL: server.URL + "/api/service/v1/hosted-account/status",
		Token:     accountStatusTestToken,
		Lease:     60 * time.Second,
		Now:       clock.Now,
	})
	ctx, _ := oplog.NewContext(context.Background())

	allowed, err := service.Status(ctx, "https://identity.example.test/realms/user", "user-1")
	require.NoError(t, err)
	assert.True(t, allowed)
	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/api/service/v1/hosted-account/status", gotPath)
	assert.Equal(t, "application/json", gotContentType)
	assert.Equal(t, "Bearer "+accountStatusTestToken, gotAuth)
	assert.Equal(t, "https://identity.example.test/realms/user", gotIss)
	assert.Equal(t, "user-1", gotSub)
	assert.Equal(t, oplog.RequestID(ctx), gotRequestID)

	// Both a different key of the same identity and the same key reuse the
	// positive answer inside the lease.
	allowed, err = service.Status(ctx, "https://identity.example.test/realms/user", "user-1")
	require.NoError(t, err)
	assert.True(t, allowed)
	assert.Equal(t, int64(1), calls.Load())
	assert.Equal(t, clock.Now().Add(60*time.Second), service.ValidUntil("https://identity.example.test/realms/user", "user-1"),
		"long-lived transfers recheck at the exact lease deadline")
	assert.True(t, service.ValidUntil("https://identity.example.test/realms/user", "missing").IsZero())

	// Another identity is checked separately.
	allowed, err = service.Status(ctx, "https://identity.example.test/realms/user", "user-2")
	require.NoError(t, err)
	assert.True(t, allowed)
	assert.Equal(t, int64(2), calls.Load())

	// At the exclusive lease boundary a fresh check is required.
	clock.Advance(60 * time.Second)
	assert.True(t, service.ValidUntil("https://identity.example.test/realms/user", "user-1").IsZero(),
		"an expired positive answer has no usable deadline")
	allowed, err = service.Status(ctx, "https://identity.example.test/realms/user", "user-1")
	require.NoError(t, err)
	assert.True(t, allowed)
	assert.Equal(t, int64(3), calls.Load())
}

func TestHostedAccountStatusDenialReplacesPositiveAndIsNotCached(t *testing.T) {
	var calls atomic.Int64
	var mode atomic.Int32 // 0 allowed, 1 denied, 2 unavailable
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		switch mode.Load() {
		case 1:
			_, _ = w.Write([]byte(`{"allowed":false}`))
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"account_status_unavailable"}`))
		default:
			_, _ = w.Write([]byte(`{"allowed":true}`))
		}
	}))
	t.Cleanup(server.Close)

	clock := &statusTestClock{now: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)}
	service := NewHostedAccountStatusService(HostedAccountStatusSettings{
		StatusURL: server.URL,
		Token:     accountStatusTestToken,
		Lease:     60 * time.Second,
		Now:       clock.Now,
	})

	allowed, err := service.Status(context.Background(), "https://identity.example.test", "user-1")
	require.NoError(t, err)
	require.True(t, allowed)

	// A confirmed denial after the lease closes access and erases any old
	// allowance; the next request checks again instead of using a stale yes.
	mode.Store(1)
	clock.Advance(61 * time.Second)
	allowed, err = service.Status(context.Background(), "https://identity.example.test", "user-1")
	require.NoError(t, err)
	assert.False(t, allowed)
	assert.Equal(t, int64(2), calls.Load())

	allowed, err = service.Status(context.Background(), "https://identity.example.test", "user-1")
	require.NoError(t, err)
	assert.False(t, allowed)
	assert.Equal(t, int64(3), calls.Load(), "a denial is not cached as a positive answer")

	mode.Store(0)
	allowed, err = service.Status(context.Background(), "https://identity.example.test", "user-1")
	require.NoError(t, err)
	assert.True(t, allowed)
	assert.Equal(t, int64(4), calls.Load())

	// A dependency outage after the lease denies without extending the old
	// positive answer, and recovery needs a fresh positive check.
	mode.Store(2)
	clock.Advance(61 * time.Second)
	_, err = service.Status(context.Background(), "https://identity.example.test", "user-1")
	require.ErrorIs(t, err, ErrHostedAccountStatusUnavailable)
	assert.Equal(t, int64(5), calls.Load())
	_, err = service.Status(context.Background(), "https://identity.example.test", "user-1")
	require.ErrorIs(t, err, ErrHostedAccountStatusUnavailable)
	assert.Equal(t, int64(6), calls.Load(), "an error is never cached")

	mode.Store(0)
	allowed, err = service.Status(context.Background(), "https://identity.example.test", "user-1")
	require.NoError(t, err)
	assert.True(t, allowed)
	assert.Equal(t, int64(7), calls.Load())
}

func TestHostedAccountStatusLateAndMalformedAnswersFailClosed(t *testing.T) {
	var calls atomic.Int64
	var late atomic.Bool
	clock := &statusTestClock{now: time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		switch calls.Load() {
		case 1:
			_, _ = w.Write([]byte(`{`))
		case 2:
			_, _ = w.Write([]byte(`{}`))
		default:
			if late.Load() {
				clock.Advance(2 * time.Second)
			}
			_, _ = w.Write([]byte(`{"allowed":true}`))
		}
	}))
	t.Cleanup(server.Close)

	service := NewHostedAccountStatusService(HostedAccountStatusSettings{
		StatusURL: server.URL,
		Token:     accountStatusTestToken,
		Lease:     time.Second,
		Now:       clock.Now,
	})
	ctx := context.Background()

	_, err := service.Status(ctx, "https://identity.example.test", "user-1")
	require.ErrorIs(t, err, ErrHostedAccountStatusUnavailable)
	_, err = service.Status(ctx, "https://identity.example.test", "user-1")
	require.ErrorIs(t, err, ErrHostedAccountStatusUnavailable)
	assert.Equal(t, int64(2), calls.Load())

	// A positive answer that arrives after its lease elapsed cannot grant
	// access or seed the cache.
	late.Store(true)
	_, err = service.Status(ctx, "https://identity.example.test", "user-1")
	require.ErrorIs(t, err, ErrHostedAccountStatusUnavailable)
	assert.Equal(t, int64(3), calls.Load())

	// The next request must check again and can then use a timely answer.
	late.Store(false)
	allowed, err := service.Status(ctx, "https://identity.example.test", "user-1")
	require.NoError(t, err)
	assert.True(t, allowed)
	assert.Equal(t, int64(4), calls.Load())

	// CheckFresh bypasses the positive cache for issuance.
	allowed, err = service.CheckFresh(ctx, "https://identity.example.test", "user-1")
	require.NoError(t, err)
	assert.True(t, allowed)
	assert.Equal(t, int64(5), calls.Load())
}
