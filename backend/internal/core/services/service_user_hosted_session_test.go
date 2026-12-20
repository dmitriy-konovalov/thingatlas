package services

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/authtokens"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

func requireTokenExpiresWithin(t *testing.T, raw string, want time.Time, tolerance time.Duration) {
	t.Helper()
	row, err := tClient.AuthTokens.Query().
		Where(authtokens.Token(hasher.HashToken(raw))).
		Only(context.Background())
	require.NoError(t, err)
	assert.WithinDurationf(t, want, row.ExpiresAt, tolerance, "token %s expiry", row.ID)
}

func TestNonHostedSessionTokensKeepExistingTTLs(t *testing.T) {
	ctx := context.Background()
	usr := newTestUserWithPassword(t, "non-hosted-ttl-pw")

	cases := []struct {
		name     string
		login    func() (UserAuthTokenDetail, error)
		lifetime time.Duration
	}{
		{
			name: "local login",
			login: func() (UserAuthTokenDetail, error) {
				return tSvc.User.Login(ctx, usr.Email, "non-hosted-ttl-pw", false)
			},
			lifetime: oneWeek,
		},
		{
			name: "local extended login",
			login: func() (UserAuthTokenDetail, error) {
				return tSvc.User.Login(ctx, usr.Email, "non-hosted-ttl-pw", true)
			},
			lifetime: oneWeek * 4,
		},
		{
			name: "self-hosted OIDC",
			login: func() (UserAuthTokenDetail, error) {
				return tSvc.User.LoginOIDC(ctx, hostedTestIssuer, "self-hosted-"+uuid.NewString(),
					"self-hosted-"+uuid.NewString()+"@example.test", "Self Hosted")
			},
			lifetime: oneWeek * 4,
		},
		{
			name: "hosted identity without a bound session",
			login: func() (UserAuthTokenDetail, error) {
				return tSvc.User.LoginHostedIdentity(ctx, hostedTestIssuer, "unbound-"+uuid.NewString(),
					"unbound-"+uuid.NewString()+"@example.test", "Unbound")
			},
			lifetime: oneWeek * 4,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := time.Now()
			tokens, err := tc.login()
			after := time.Now()
			require.NoError(t, err)
			assert.Equal(t, uuid.Nil, tokens.HostedSessionID)

			want := before.Add(tc.lifetime)
			assert.False(t, tokens.ExpiresAt.Before(want), "token expiry must not be shorter than the old TTL")
			assert.False(t, tokens.ExpiresAt.After(after.Add(tc.lifetime)), "token expiry must not exceed the old TTL")
			requireTokenExpiresWithin(t, tokens.Raw, want, 2*time.Second)
			requireTokenExpiresWithin(t, tokens.AttachmentToken, want, 2*time.Second)
		})
	}
}

func TestHostedRenewTokenEnforcesAbsoluteDeadline(t *testing.T) {
	ctx := context.Background()
	base := time.Now().UTC()
	now := base

	oldNow := tSvc.HostedSessions.Now
	oldIntrospector := tSvc.HostedSessions.introspector
	oldRefresher := tSvc.HostedSessions.refresher
	t.Cleanup(func() {
		tSvc.HostedSessions.Now = oldNow
		tSvc.HostedSessions.SetIntrospector(oldIntrospector)
		tSvc.HostedSessions.SetRefresher(oldRefresher)
	})
	tSvc.HostedSessions.Now = func() time.Time { return now }
	tSvc.HostedSessions.SetIntrospector(staticHostedIntrospector{active: true})

	start := func(t *testing.T) (UserAuthTokenDetail, uuid.UUID, time.Time) {
		t.Helper()
		tokens, err := tSvc.User.LoginHostedIdentityWithSession(
			ctx,
			hostedTestIssuer,
			"deadline-user-"+uuid.NewString(),
			"deadline-"+uuid.NewString()+"@example.test",
			"Deadline User",
			"sid-"+uuid.NewString(),
			"access-token",
			"refresh-token",
			"id-token",
			base.Add(200*24*time.Hour),
		)
		require.NoError(t, err)
		require.NotEqual(t, uuid.Nil, tokens.HostedSessionID)
		session, err := tRepos.HostedSessions.Get(ctx, tokens.HostedSessionID)
		require.NoError(t, err)
		return tokens, tokens.HostedSessionID, HostedSessionDeadline(session.CreatedAt)
	}

	t.Run("renewal just before the deadline keeps the deadline", func(t *testing.T) {
		now = base
		tokens, sessionID, deadline := start(t)
		now = deadline.Add(-time.Second)

		renewed, err := tSvc.User.RenewToken(ctx, tokens.Raw)
		require.NoError(t, err)
		assert.Equal(t, sessionID, renewed.HostedSessionID)
		assert.WithinDuration(t, deadline, renewed.ExpiresAt, time.Millisecond)
		requireTokenExpiresWithin(t, renewed.Raw, deadline, time.Millisecond)
		requireTokenExpiresWithin(t, renewed.AttachmentToken, deadline, time.Millisecond)
	})

	t.Run("at the deadline access and renewal fail despite an active provider", func(t *testing.T) {
		now = base
		tokens, sessionID, deadline := start(t)
		now = deadline

		require.ErrorIs(t, tSvc.HostedSessions.Authorize(ctx, sessionID), ErrHostedSessionRevoked)
		_, renewErr := tSvc.User.RenewToken(ctx, tokens.Raw)
		require.ErrorIs(t, renewErr, ErrorInvalidToken)

		session, err := tRepos.HostedSessions.Get(ctx, sessionID)
		require.NoError(t, err)
		require.NotNil(t, session.RevokedAt)
		assert.Equal(t, "local_session_expired", session.RevokedReason)
	})
}
