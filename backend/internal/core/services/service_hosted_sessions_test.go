package services

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

type staticHostedIntrospector struct {
	active bool
}

func (s staticHostedIntrospector) IntrospectToken(context.Context, string) (bool, error) {
	return s.active, nil
}

type funcHostedRefresher func(context.Context, string) (string, string, string, time.Time, error)

func (f funcHostedRefresher) RefreshHostedToken(ctx context.Context, refreshToken string) (string, string, string, time.Time, error) {
	return f(ctx, refreshToken)
}

// startExpiredHostedSession creates a live session whose access token and lease
// have already lapsed, so Authorize must take the refresh path.
func startExpiredHostedSession(t *testing.T, svc *HostedSessionService) uuid.UUID {
	t.Helper()
	now := time.Now()
	id, err := svc.Start(context.Background(), repo.HostedSessionCreate{
		UserID:          tUser.ID,
		Issuer:          hostedTestIssuer,
		Subject:         uuid.NewString(),
		SID:             uuid.NewString(),
		AccessToken:     "expired-access",
		IDToken:         "logout-hint",
		RefreshToken:    "refresh-token",
		AccessExpiresAt: now.Add(-time.Minute),
	})
	require.NoError(t, err)
	return id
}

func TestHostedSessionRefreshCannotReviveRevokedSession(t *testing.T) {
	ctx := context.Background()
	svc := newHostedSessionService(tRepos)
	svc.SetIntrospector(staticHostedIntrospector{active: true})

	var sessionID uuid.UUID
	svc.SetRefresher(funcHostedRefresher(func(ctx context.Context, _ string) (string, string, string, time.Time, error) {
		// A logout lands while the refresh is in flight.
		require.NoError(t, svc.Revoke(ctx, sessionID, "logout"))
		return "new-access", "new-id", "new-refresh", time.Now().Add(time.Hour), nil
	}))

	sessionID = startExpiredHostedSession(t, svc)

	err := svc.Authorize(ctx, sessionID)
	require.ErrorIs(t, err, ErrHostedSessionRevoked)

	out, getErr := svc.Get(ctx, sessionID)
	require.NoError(t, getErr)
	require.NotNil(t, out.RevokedAt)
	assert.Equal(t, "expired-access", out.AccessToken, "a revoked session must not store refreshed credentials")
}

func TestHostedSessionWithoutRefresherDeniesWithoutRevoking(t *testing.T) {
	ctx := context.Background()
	svc := newHostedSessionService(tRepos)
	svc.SetIntrospector(staticHostedIntrospector{active: true})

	sessionID := startExpiredHostedSession(t, svc)

	err := svc.Authorize(ctx, sessionID)
	require.ErrorIs(t, err, ErrHostedSessionUnverified)

	out, getErr := svc.Get(ctx, sessionID)
	require.NoError(t, getErr)
	assert.Nil(t, out.RevokedAt, "a missing refresher is a wiring problem, not a provider refusal")
}
