package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

const MaxHostedAccountStatusLease = 60 * time.Second

// ErrHostedAccountStatusUnavailable means the cabinet could not establish an
// authoritative admission answer for the hosted identity. Callers must keep
// access closed without revoking the App key.
var ErrHostedAccountStatusUnavailable = errors.New("hosted account status unavailable")

// HostedAccountStatusSettings configures the cabinet's read-only account
// admission client. Lease bounds how long a positive answer may be shared; the
// contract caps it at 60 seconds from the start of the check.
type HostedAccountStatusSettings struct {
	StatusURL string
	Token     string
	Lease     time.Duration
	Timeout   time.Duration
	Client    *http.Client
	Now       func() time.Time
}

type hostedAccountStatusEntry struct {
	checkedAt time.Time
}

// HostedAccountStatusService asks the cabinet whether one exact hosted
// identity still has an enabled, verified account with registration_complete.
// Positive answers are shared between keys of the same identity only inside
// the contract lease. A confirmed denial replaces any earlier positive answer
// immediately; failures are never cached and never extend an answer.
type HostedAccountStatusService struct {
	settings HostedAccountStatusSettings
	client   *http.Client
	now      func() time.Time

	mu       sync.Mutex
	cache    map[string]hostedAccountStatusEntry
	deniedAt map[string]time.Time
}

func NewHostedAccountStatusService(settings HostedAccountStatusSettings) *HostedAccountStatusService {
	if settings.Timeout <= 0 {
		settings.Timeout = 5 * time.Second
	}
	if settings.Now == nil {
		settings.Now = time.Now
	}
	if settings.Lease <= 0 || settings.Lease > MaxHostedAccountStatusLease {
		settings.Lease = MaxHostedAccountStatusLease
	}
	client := settings.Client
	if client == nil {
		client = &http.Client{Timeout: settings.Timeout}
	}
	return &HostedAccountStatusService{
		settings: settings,
		client:   client,
		now:      settings.Now,
		cache:    make(map[string]hostedAccountStatusEntry),
		deniedAt: make(map[string]time.Time),
	}
}

func hostedAccountStatusKey(issuer, subject string) string {
	return issuer + "\x00" + subject
}

// ValidUntil returns the instant at which the current positive answer for the
// identity stops being usable. The zero time means there is no valid cached
// answer. Long-lived transfers use it to recheck before the lease boundary
// instead of waiting for the next periodic interval after it.
func (s *HostedAccountStatusService) ValidUntil(issuer, subject string) time.Time {
	if issuer == "" || subject == "" {
		return time.Time{}
	}
	key := hostedAccountStatusKey(issuer, subject)
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.cache[key]
	if !ok {
		return time.Time{}
	}
	if denied := s.deniedAt[key]; !denied.IsZero() && denied.After(entry.checkedAt) {
		return time.Time{}
	}
	deadline := entry.checkedAt.Add(s.settings.Lease)
	if !s.now().Before(deadline) {
		return time.Time{}
	}
	return deadline
}

// Status returns the current admission decision. A cached positive answer is
// used only while it remains inside the lease measured from the start of the
// check that produced it. Only a 200 {"allowed":true} answer is positive; a
// confirmed denial is returned as (false,nil); every failure is an error.
func (s *HostedAccountStatusService) Status(ctx context.Context, issuer, subject string) (bool, error) {
	return s.check(ctx, issuer, subject, false)
}

// CheckFresh always asks the cabinet, bypassing a cached positive answer. It is
// used before issuing a new App key so an account disabled inside the lease
// window cannot receive a new credential.
func (s *HostedAccountStatusService) CheckFresh(ctx context.Context, issuer, subject string) (bool, error) {
	return s.check(ctx, issuer, subject, true)
}

func (s *HostedAccountStatusService) check(ctx context.Context, issuer, subject string, fresh bool) (bool, error) {
	if issuer == "" || subject == "" {
		return false, ErrHostedAccountStatusUnavailable
	}
	key := hostedAccountStatusKey(issuer, subject)
	if !fresh {
		s.mu.Lock()
		entry, ok := s.cache[key]
		denied := s.deniedAt[key]
		start := s.now()
		valid := ok && start.Sub(entry.checkedAt) < s.settings.Lease && (denied.IsZero() || !denied.After(entry.checkedAt))
		s.mu.Unlock()
		if valid {
			return true, nil
		}
	}

	startedAt := s.now()
	allowed, err := s.fetch(ctx, issuer, subject)
	if err != nil {
		return false, err
	}
	finishedAt := s.now()

	if !allowed {
		s.mu.Lock()
		delete(s.cache, key)
		s.deniedAt[key] = finishedAt
		s.mu.Unlock()
		return false, nil
	}

	s.mu.Lock()
	deniedAt := s.deniedAt[key]
	superseded := !deniedAt.IsZero() && deniedAt.After(startedAt)
	expired := finishedAt.Sub(startedAt) >= s.settings.Lease
	if !superseded && !expired {
		if len(s.cache) >= 1024 || len(s.deniedAt) >= 1024 {
			cutoff := s.now().Add(-2 * s.settings.Lease)
			for cachedKey, cached := range s.cache {
				if cached.checkedAt.Before(cutoff) {
					delete(s.cache, cachedKey)
				}
			}
			for deniedKey, at := range s.deniedAt {
				if at.Before(cutoff) {
					delete(s.deniedAt, deniedKey)
				}
			}
		}
		if len(s.cache) >= 4096 {
			clear(s.cache)
			clear(s.deniedAt)
		}
		current, ok := s.cache[key]
		if !ok || !current.checkedAt.After(startedAt) {
			s.cache[key] = hostedAccountStatusEntry{checkedAt: startedAt}
		}
		s.mu.Unlock()
		return true, nil
	}
	s.mu.Unlock()
	if superseded {
		return false, nil
	}
	return false, ErrHostedAccountStatusUnavailable
}

func (s *HostedAccountStatusService) fetch(ctx context.Context, issuer, subject string) (bool, error) {
	body, err := json.Marshal(map[string]string{"iss": issuer, "sub": subject})
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrHostedAccountStatusUnavailable, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.settings.StatusURL, bytes.NewReader(body))
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrHostedAccountStatusUnavailable, err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Cache-Control", "no-store")
	request.Header.Set("Authorization", "Bearer "+s.settings.Token)
	if id := oplog.RequestID(ctx); id != "" {
		request.Header.Set(oplog.RequestIDHeader, id)
	}

	response, err := s.client.Do(request)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrHostedAccountStatusUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return false, fmt.Errorf("%w: HTTP %d", ErrHostedAccountStatusUnavailable, response.StatusCode)
	}
	var payload struct {
		Allowed *bool `json:"allowed"`
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 64<<10))
	if err := decoder.Decode(&payload); err != nil || payload.Allowed == nil {
		return false, fmt.Errorf("%w: invalid response", ErrHostedAccountStatusUnavailable)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("%w: invalid response", ErrHostedAccountStatusUnavailable)
	}
	return *payload.Allowed, nil
}
