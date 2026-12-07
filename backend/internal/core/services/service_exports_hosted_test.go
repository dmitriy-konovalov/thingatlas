package services

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

// TestHostedExportStopsPublishingAfterRevocation verifies the background
// effect rule: a job started by a hosted session must not commit its artifact
// or publish a result after that session ends.
func TestHostedExportStopsPublishingAfterRevocation(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	session, err := tRepos.HostedSessions.Create(ctx, repo.HostedSessionCreate{
		UserID:          tUser.ID,
		Issuer:          "https://identity.example.test",
		Subject:         "background-export-user",
		SID:             "background-browser-a",
		AccessToken:     "server-held-access-token",
		IDToken:         "server-held-id-token",
		RefreshToken:    "server-held-refresh-token",
		AccessExpiresAt: now.Add(time.Hour),
		LeaseUntil:      now.Add(time.Hour),
		LeaseCheckedAt:  now,
	})
	require.NoError(t, err)

	row, err := tRepos.Exports.CreateForSession(ctx, tGroup.ID, &session.ID)
	require.NoError(t, err)
	require.NoError(t, tRepos.Exports.SetRunning(ctx, tGroup.ID, row.ID))

	require.NoError(t, tSvc.HostedSessions.Revoke(ctx, session.ID, "test_revocation"))

	tSvc.Exports.runClaimedExport(ctx, tGroup.ID, row.ID)

	out, err := tRepos.Exports.Get(ctx, tGroup.ID, row.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", out.Status)
	assert.Contains(t, out.Error, "session no longer authorized")
	assert.Empty(t, out.ArtifactPath, "a revoked session must not leave a published artifact")
}
