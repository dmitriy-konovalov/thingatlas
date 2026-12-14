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

// ErrPersonalDataConsentUnavailable means the cabinet could not answer whether
// a hosted identity must repeat personal-data consent. Callers keep working
// access closed: an unverifiable gate must not silently open.
var ErrPersonalDataConsentUnavailable = errors.New("personal data consent status unavailable")

// PersonalDataConsentStatus is the cabinet's answer for one hosted identity.
type PersonalDataConsentStatus struct {
	// Restricted is true until the user explicitly grants the required
	// personal-data consent edition in the cabinet.
	Restricted bool
	// Revision is the edition that must be granted; it is positive when
	// Restricted is true.
	Revision int64
	// EffectiveAt is the moment the required edition took effect, when known.
	EffectiveAt string
}

// PersonalDataConsentSettings configures the cabinet status client. Lease is
// how long one answer may stand before the core asks again; it bounds how long
// an already-open session can outlive a newly effective request. Timeout bounds
// each status call.
type PersonalDataConsentSettings struct {
	StatusURL string
	Token     string
	Lease     time.Duration
	Timeout   time.Duration
	Client    *http.Client
	Now       func() time.Time
}

type personalDataConsentEntry struct {
	status    PersonalDataConsentStatus
	checkedAt time.Time
}

// PersonalDataConsentService asks the cabinet whether a hosted identity may
// keep working. Answers are cached per identity for a short lease so a normal
// request does not wait on the cabinet, while a new request still reaches an
// already-open session within the lease.
type PersonalDataConsentService struct {
	settings PersonalDataConsentSettings
	client   *http.Client
	now      func() time.Time

	mu    sync.Mutex
	cache map[string]personalDataConsentEntry
}

// NewPersonalDataConsentService builds the client. A zero timeout defaults to
// five seconds, and a nil clock uses the wall clock.
func NewPersonalDataConsentService(settings PersonalDataConsentSettings) *PersonalDataConsentService {
	if settings.Timeout <= 0 {
		settings.Timeout = 5 * time.Second
	}
	if settings.Now == nil {
		settings.Now = time.Now
	}
	client := settings.Client
	if client == nil {
		client = &http.Client{Timeout: settings.Timeout}
	}
	return &PersonalDataConsentService{
		settings: settings,
		client:   client,
		now:      settings.Now,
		cache:    make(map[string]personalDataConsentEntry),
	}
}

// Status returns the current answer for one identity. A cached answer is used
// only inside the lease; every other call asks the cabinet. A failed call
// returns ErrPersonalDataConsentUnavailable and is not cached.
func (s *PersonalDataConsentService) Status(ctx context.Context, issuer, subject string) (PersonalDataConsentStatus, error) {
	key := issuer + "\x00" + subject
	if s.settings.Lease > 0 {
		s.mu.Lock()
		entry, ok := s.cache[key]
		s.mu.Unlock()
		if ok && s.now().Sub(entry.checkedAt) < s.settings.Lease {
			return entry.status, nil
		}
	}

	status, err := s.fetch(ctx, issuer, subject)
	if err != nil {
		return PersonalDataConsentStatus{}, err
	}

	if s.settings.Lease > 0 {
		s.store(key, personalDataConsentEntry{status: status, checkedAt: s.now()})
	}
	return status, nil
}

// store keeps the cache bounded on a long-running shared instance: once the
// map grows past a small working set, entries older than two leases are
// dropped before the new answer is added.
func (s *PersonalDataConsentService) store(key string, entry personalDataConsentEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.cache) >= 1024 {
		cutoff := s.now().Add(-2 * s.settings.Lease)
		for cachedKey, cached := range s.cache {
			if cached.checkedAt.Before(cutoff) {
				delete(s.cache, cachedKey)
			}
		}
	}
	if len(s.cache) >= 4096 {
		clear(s.cache)
	}
	s.cache[key] = entry
}

func (s *PersonalDataConsentService) fetch(ctx context.Context, issuer, subject string) (PersonalDataConsentStatus, error) {
	body, err := json.Marshal(map[string]string{"iss": issuer, "sub": subject})
	if err != nil {
		return PersonalDataConsentStatus{}, fmt.Errorf("%w: %w", ErrPersonalDataConsentUnavailable, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.settings.StatusURL, bytes.NewReader(body))
	if err != nil {
		return PersonalDataConsentStatus{}, fmt.Errorf("%w: %w", ErrPersonalDataConsentUnavailable, err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+s.settings.Token)
	// The cabinet is a trusted service hop: forward the request correlation so
	// both sides of one consent check can be joined by request_id.
	if id := oplog.RequestID(ctx); id != "" {
		request.Header.Set(oplog.RequestIDHeader, id)
	}

	response, err := s.client.Do(request)
	if err != nil {
		return PersonalDataConsentStatus{}, fmt.Errorf("%w: %w", ErrPersonalDataConsentUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return PersonalDataConsentStatus{}, fmt.Errorf("%w: HTTP %d", ErrPersonalDataConsentUnavailable, response.StatusCode)
	}

	var payload struct {
		Restricted  *bool   `json:"restricted"`
		Revision    *int64  `json:"revision"`
		EffectiveAt *string `json:"effectiveAt"`
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 64<<10))
	if err := decoder.Decode(&payload); err != nil {
		return PersonalDataConsentStatus{}, fmt.Errorf("%w: invalid response", ErrPersonalDataConsentUnavailable)
	}
	if payload.Restricted == nil {
		return PersonalDataConsentStatus{}, fmt.Errorf("%w: invalid response", ErrPersonalDataConsentUnavailable)
	}
	status := PersonalDataConsentStatus{Restricted: *payload.Restricted}
	if payload.Revision != nil {
		status.Revision = *payload.Revision
	}
	if payload.EffectiveAt != nil {
		status.EffectiveAt = *payload.EffectiveAt
	}
	if status.Restricted && status.Revision <= 0 {
		return PersonalDataConsentStatus{}, fmt.Errorf("%w: invalid response", ErrPersonalDataConsentUnavailable)
	}
	return status, nil
}
