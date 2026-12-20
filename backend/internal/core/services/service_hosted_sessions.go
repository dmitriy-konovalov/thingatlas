package services

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/oplog"
)

const (
	// MaxHostedSessionLease is the upper bound the hosted identity contract allows
	// between an authoritative status check and the moment access must stop. A
	// deployment may use a shorter lease, never a longer one.
	MaxHostedSessionLease = 300 * time.Second
	// HostedSessionMaxLifetime is the absolute lifetime of a local hosted
	// session from its creation, independent of provider activity or renewals.
	HostedSessionMaxLifetime = 90 * 24 * time.Hour
	// hostedSessionExpiredReason records a session that reached its local
	// absolute deadline rather than a provider or user revocation.
	hostedSessionExpiredReason = "local_session_expired"
)

// HostedSessionDeadline returns the absolute local deadline of a hosted
// session created at createdAt.
func HostedSessionDeadline(createdAt time.Time) time.Time {
	return createdAt.Add(HostedSessionMaxLifetime)
}

var (
	// ErrHostedSessionRevoked ends the local session. It covers a session
	// revoked by logout, a back-channel notification, a negative
	// introspection result, or an expired credential.
	ErrHostedSessionRevoked = errors.New("hosted session is no longer authorized")
	// ErrHostedSessionUnverified denies access when current status cannot be
	// established. It never extends an existing lease.
	ErrHostedSessionUnverified = errors.New("hosted session status is unverified")
	// ErrHostedRefreshRejected reports that the provider definitively refused
	// to refresh the session's credentials, which ends the local session.
	ErrHostedRefreshRejected = errors.New("hosted session refresh rejected")
)

// HostedTokenIntrospector checks a provider-held access token with the
// OpenID Provider. It must return a definitive false for an inactive token and
// an error when the answer is unavailable or indeterminate.
type HostedTokenIntrospector interface {
	IntrospectToken(ctx context.Context, token string) (bool, error)
}

// HostedTokenRefresher renews the provider credentials bound to a hosted
// session. It returns ErrHostedRefreshRejected only when the provider
// definitively refuses (an ended session or a block); transport and server
// failures stay indeterminate.
type HostedTokenRefresher interface {
	RefreshHostedToken(ctx context.Context, refreshToken string) (accessToken, idToken, newRefreshToken string, expiresAt time.Time, err error)
}

// HostedSessionService owns the bounded access lease for hosted sessions. The
// service never trusts a local session signature or a cache hit as proof of
// current status: before a lease starts or renews, it asks the provider about
// the server-held access token bound to that session.
type HostedSessionService struct {
	repos *repo.AllRepos

	introspector HostedTokenIntrospector
	refresher    HostedTokenRefresher
	lease        time.Duration

	// Now is replaceable in tests so the 300-second boundary can be checked
	// without waiting.
	Now func() time.Time

	locksMu sync.Mutex
	locks   map[uuid.UUID]*sync.Mutex
}

func newHostedSessionService(repos *repo.AllRepos) *HostedSessionService {
	return &HostedSessionService{
		repos: repos,
		lease: MaxHostedSessionLease,
		Now:   time.Now,
		locks: make(map[uuid.UUID]*sync.Mutex),
	}
}

// SetIntrospector installs the provider client after OIDC discovery.
func (svc *HostedSessionService) SetIntrospector(introspector HostedTokenIntrospector) {
	svc.introspector = introspector
}

// SetRefresher installs the provider credential refresher.
func (svc *HostedSessionService) SetRefresher(refresher HostedTokenRefresher) {
	svc.refresher = refresher
}

// SetLease sets the deployment lease. Values above the contract ceiling are
// clamped to 300 seconds.
func (svc *HostedSessionService) SetLease(lease time.Duration) {
	if lease <= 0 || lease > MaxHostedSessionLease {
		lease = MaxHostedSessionLease
	}
	svc.lease = lease
}

func (svc *HostedSessionService) Lease() time.Duration {
	if svc.lease <= 0 || svc.lease > MaxHostedSessionLease {
		return MaxHostedSessionLease
	}
	return svc.lease
}

func (svc *HostedSessionService) now() time.Time {
	if svc.Now != nil {
		return svc.Now()
	}
	return time.Now()
}

func (svc *HostedSessionService) sessionLock(id uuid.UUID) *sync.Mutex {
	svc.locksMu.Lock()
	defer svc.locksMu.Unlock()
	if svc.locks == nil {
		svc.locks = make(map[uuid.UUID]*sync.Mutex)
	}
	lock, ok := svc.locks[id]
	if !ok {
		lock = &sync.Mutex{}
		svc.locks[id] = lock
	}
	return lock
}

func (svc *HostedSessionService) hasIntrospector() bool {
	return svc.introspector != nil
}

// Start records a new hosted session. Its first lease is already expired so
// the first protected request obtains an authoritative active result before
// access.
func (svc *HostedSessionService) Start(ctx context.Context, in repo.HostedSessionCreate) (uuid.UUID, error) {
	now := svc.now()
	if in.LeaseCheckedAt.IsZero() {
		in.LeaseCheckedAt = now
	}
	if in.LeaseUntil.IsZero() {
		in.LeaseUntil = now
	}
	created, err := svc.repos.HostedSessions.Create(ctx, in)
	if err != nil {
		return uuid.Nil, err
	}
	return created.ID, nil
}

// deadlinePassed reports whether the session reached its local absolute
// deadline. Reaching it ends the local session and its derived tokens; the
// decision does not depend on the provider access check.
func (svc *HostedSessionService) deadlinePassed(ctx context.Context, session repo.HostedSessionOut, now time.Time) bool {
	if now.Before(HostedSessionDeadline(session.CreatedAt)) {
		return false
	}
	_ = svc.revokeSession(context.WithoutCancel(ctx), session.ID, hostedSessionExpiredReason)
	return true
}

// loadLiveSession returns a session that has not been revoked and has not
// reached its absolute local deadline.
func (svc *HostedSessionService) loadLiveSession(ctx context.Context, sessionID uuid.UUID) (repo.HostedSessionOut, error) {
	session, err := svc.repos.HostedSessions.Get(ctx, sessionID)
	if err != nil {
		if ent.IsNotFound(err) {
			return repo.HostedSessionOut{}, ErrHostedSessionRevoked
		}
		return repo.HostedSessionOut{}, err
	}
	if session.RevokedAt != nil || svc.deadlinePassed(ctx, session, svc.now()) {
		return repo.HostedSessionOut{}, ErrHostedSessionRevoked
	}
	return session, nil
}

// refreshAccessToken renews the server-held provider credentials of an expired
// access token. A definitive refusal ends the session; an outage leaves it
// unverified.
func (svc *HostedSessionService) refreshAccessToken(ctx context.Context, session repo.HostedSessionOut) (repo.HostedSessionOut, error) {
	if svc.refresher == nil {
		log.Warn().Str("event", oplog.EventHostedSession).Msg("hosted session refresher unavailable")
		return repo.HostedSessionOut{}, ErrHostedSessionUnverified
	}
	if session.RefreshToken == "" {
		_ = svc.revokeSession(context.WithoutCancel(ctx), session.ID, "credential_expired")
		return repo.HostedSessionOut{}, ErrHostedSessionRevoked
	}
	access, idToken, refresh, expiresAt, refreshErr := svc.refresher.RefreshHostedToken(ctx, session.RefreshToken)
	if refreshErr != nil {
		if errors.Is(refreshErr, ErrHostedRefreshRejected) {
			_ = svc.revokeSession(context.WithoutCancel(ctx), session.ID, "refresh_rejected")
			return repo.HostedSessionOut{}, ErrHostedSessionRevoked
		}
		log.Warn().Str("event", oplog.EventHostedSession).Str("error_type", oplog.ErrorType(refreshErr)).Msg("hosted session refresh unavailable")
		return repo.HostedSessionOut{}, ErrHostedSessionUnverified
	}
	if idToken == "" {
		// Providers may omit the ID token on refresh. Keep the one bound to
		// the session so RP-initiated logout still carries its hint.
		idToken = session.IDToken
	}
	updated, updateErr := svc.repos.HostedSessions.UpdateTokens(ctx, session.ID, access, idToken, refresh, expiresAt)
	if updateErr != nil {
		return repo.HostedSessionOut{}, ErrHostedSessionUnverified
	}
	if !updated {
		return repo.HostedSessionOut{}, ErrHostedSessionRevoked
	}
	refreshed, err := svc.repos.HostedSessions.Get(ctx, session.ID)
	if err != nil {
		return repo.HostedSessionOut{}, ErrHostedSessionRevoked
	}
	if refreshed.RevokedAt != nil || svc.deadlinePassed(ctx, refreshed, svc.now()) {
		return repo.HostedSessionOut{}, ErrHostedSessionRevoked
	}
	if !svc.now().Before(refreshed.AccessExpiresAt) {
		return repo.HostedSessionOut{}, ErrHostedSessionUnverified
	}
	return refreshed, nil
}

func (svc *HostedSessionService) leaseUntil(checkedAt time.Time, session repo.HostedSessionOut) time.Time {
	until := checkedAt.Add(svc.Lease())
	if until.After(session.AccessExpiresAt) {
		until = session.AccessExpiresAt
	}
	deadline := HostedSessionDeadline(session.CreatedAt)
	if until.After(deadline) {
		until = deadline
	}
	return until
}

func (svc *HostedSessionService) recordLease(ctx context.Context, sessionID uuid.UUID, checkedAt, until time.Time) error {
	updated, err := svc.repos.HostedSessions.SetLease(ctx, sessionID, checkedAt, until)
	if err != nil {
		return ErrHostedSessionUnverified
	}
	if updated {
		return nil
	}
	// A newer check or a revocation won the race. Trust only its state.
	current, getErr := svc.repos.HostedSessions.Get(ctx, sessionID)
	if getErr != nil || current.RevokedAt != nil {
		return ErrHostedSessionRevoked
	}
	if !svc.now().Before(current.LeaseUntil) {
		return ErrHostedSessionUnverified
	}
	return nil
}

// Authorize checks one local session before protected work. It returns nil
// while the lease is valid and performs an authoritative introspection at the
// deadline. An expired access token is renewed with the server-held refresh
// token before introspection. A definitive refusal or a negative result
// revokes the session immediately. An unavailable check denies access without
// extending the deadline.
func (svc *HostedSessionService) Authorize(ctx context.Context, sessionID uuid.UUID) error {
	if sessionID == uuid.Nil {
		return nil
	}

	session, err := svc.loadLiveSession(ctx, sessionID)
	if err != nil {
		return err
	}
	now := svc.now()
	if now.Before(session.LeaseUntil) {
		return nil
	}

	lock := svc.sessionLock(sessionID)
	lock.Lock()
	defer lock.Unlock()

	// Another request may have renewed the lease while this one waited.
	session, err = svc.loadLiveSession(ctx, sessionID)
	if err != nil {
		return err
	}
	now = svc.now()
	if now.Before(session.LeaseUntil) {
		return nil
	}
	if !svc.hasIntrospector() {
		return ErrHostedSessionUnverified
	}

	// An expired access token is not proof that the provider session ended:
	// renew the server-held credentials first. A definitive refusal (ended
	// session or block) revokes immediately; an outage stays indeterminate.
	if !now.Before(session.AccessExpiresAt) {
		session, err = svc.refreshAccessToken(ctx, session)
		if err != nil {
			return err
		}
		now = svc.now()
	}

	// The deadline starts when the check starts, so a slow response cannot
	// stretch the lease beyond the bound.
	checkedAt := now
	active, err := svc.introspector.IntrospectToken(ctx, session.AccessToken)
	if err != nil {
		log.Warn().Str("event", oplog.EventHostedSession).Str("error_type", oplog.ErrorType(err)).Msg("hosted session introspection unavailable")
		return ErrHostedSessionUnverified
	}
	if !active {
		_ = svc.revokeSession(context.WithoutCancel(ctx), session.ID, "introspection_inactive")
		return ErrHostedSessionRevoked
	}
	if svc.deadlinePassed(ctx, session, svc.now()) {
		return ErrHostedSessionRevoked
	}

	return svc.recordLease(ctx, sessionID, checkedAt, svc.leaseUntil(checkedAt, session))
}

// Revoke ends one local session and every credential derived from it.
func (svc *HostedSessionService) Revoke(ctx context.Context, sessionID uuid.UUID, reason string) error {
	if sessionID == uuid.Nil {
		return nil
	}
	return svc.revokeSession(ctx, sessionID, reason)
}

func (svc *HostedSessionService) revokeSession(ctx context.Context, sessionID uuid.UUID, reason string) error {
	changed, err := svc.repos.HostedSessions.Revoke(ctx, sessionID, reason, svc.now())
	if err != nil {
		return err
	}
	if _, err := svc.repos.AuthTokens.DeleteBySession(ctx, sessionID); err != nil {
		return err
	}
	if changed {
		log.Info().Str("event", oplog.EventHostedSession).Str("reason_code", reason).Msg("hosted session revoked")
	}
	return nil
}

// Get returns one local session for logout handling.
func (svc *HostedSessionService) Get(ctx context.Context, sessionID uuid.UUID) (repo.HostedSessionOut, error) {
	return svc.repos.HostedSessions.Get(ctx, sessionID)
}

// RevokeByUser ends every live hosted session for one local profile.
func (svc *HostedSessionService) RevokeByUser(ctx context.Context, userID uuid.UUID, reason string) error {
	ids, err := svc.repos.HostedSessions.RevokeByUser(ctx, userID, reason, svc.now())
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := svc.repos.AuthTokens.DeleteBySession(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// RevokeBySID applies a sid-scoped back-channel logout to every local session
// bound to that provider browser session. Other browsers are untouched.
func (svc *HostedSessionService) RevokeBySID(ctx context.Context, issuer, sid, subject, reason string) (int, error) {
	ids, err := svc.repos.HostedSessions.RevokeBySID(ctx, issuer, sid, subject, reason, svc.now())
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if _, err := svc.repos.AuthTokens.DeleteBySession(ctx, id); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// RevokeBySubject applies a subject-wide logout only to sessions created
// before the notification. A newer provider session is never ended by an
// older notification. Same-second sessions get an expired lease so their next
// access rechecks current status instead of being revoked on ambiguous order.
func (svc *HostedSessionService) RevokeBySubject(ctx context.Context, issuer, subject string, issuedAt time.Time, reason string) (int, error) {
	now := svc.now()
	cutoff := issuedAt.Truncate(time.Second)
	ids, err := svc.repos.HostedSessions.RevokeBySubjectBefore(ctx, issuer, subject, reason, cutoff, now)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if _, err := svc.repos.AuthTokens.DeleteBySession(ctx, id); err != nil {
			return 0, err
		}
	}
	if err := svc.repos.HostedSessions.ShortenLeasesBySubject(
		ctx, issuer, subject, cutoff, cutoff.Add(time.Second), now,
	); err != nil {
		return len(ids), err
	}
	return len(ids), nil
}

// RecordLogoutJTI returns false for a duplicate delivery.
func (svc *HostedSessionService) RecordLogoutJTI(ctx context.Context, issuer, jti string) (bool, error) {
	return svc.repos.HostedSessions.RecordLogoutJTI(ctx, issuer, jti)
}

// SessionForToken returns the hosted session bound to a raw session token.
func (svc *HostedSessionService) SessionForToken(ctx context.Context, rawToken string) (repo.HostedSessionOut, error) {
	return svc.repos.HostedSessions.GetByRawToken(ctx, rawToken)
}
