package services

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoginHostedIdentityCreatesOneEmptyProfile(t *testing.T) {
	ctx := context.Background()
	issuer := "https://identity.example.test"
	subject := "hosted-user-" + uuid.NewString()
	email := "hosted-" + uuid.NewString() + "@example.test"

	first, err := tSvc.User.LoginHostedIdentity(ctx, issuer, subject, email, "Hosted User")
	require.NoError(t, err)
	require.NotEmpty(t, first.Raw)

	profile, err := tRepos.Users.GetOneOIDC(ctx, issuer, subject)
	require.NoError(t, err)
	assert.Equal(t, uuid.Nil, profile.DefaultGroupID, "a hosted profile starts without a collection")
	assert.Empty(t, profile.GroupIDs, "a hosted profile starts without a collection")
	assert.Equal(t, email, profile.Email)

	second, err := tSvc.User.LoginHostedIdentity(ctx, issuer, subject, email, "Hosted User")
	require.NoError(t, err)
	require.NotEmpty(t, second.Raw)

	repeated, err := tRepos.Users.GetOneOIDC(ctx, issuer, subject)
	require.NoError(t, err)
	assert.Equal(t, profile.ID, repeated.ID, "repeat sign-in keeps the local UUID")
}

func TestLoginHostedIdentityKeepsUUIDAfterVerifiedEmailChange(t *testing.T) {
	ctx := context.Background()
	issuer := "https://identity.example.test"
	subject := "hosted-email-change-" + uuid.NewString()
	originalEmail := "before-" + uuid.NewString() + "@example.test"
	newEmail := "after-" + uuid.NewString() + "@example.test"

	_, err := tSvc.User.LoginHostedIdentity(ctx, issuer, subject, originalEmail, "Hosted User")
	require.NoError(t, err)
	profile, err := tRepos.Users.GetOneOIDC(ctx, issuer, subject)
	require.NoError(t, err)

	_, err = tSvc.User.LoginHostedIdentity(ctx, issuer, subject, newEmail, "Hosted User")
	require.NoError(t, err)

	afterChange, err := tRepos.Users.GetOneOIDC(ctx, issuer, subject)
	require.NoError(t, err)
	assert.Equal(t, profile.ID, afterChange.ID, "a verified email change keeps the local UUID")
	assert.Equal(t, newEmail, afterChange.Email, "the local profile reflects the newly verified address")

	_, err = tSvc.User.LoginHostedIdentity(ctx, issuer, subject, newEmail, "Hosted User")
	require.NoError(t, err)
	afterRecovery, err := tRepos.Users.GetOneOIDC(ctx, issuer, subject)
	require.NoError(t, err)
	assert.Equal(t, profile.ID, afterRecovery.ID, "recovery for the same key keeps the local UUID")
}

func TestLoginHostedIdentityDoesNotLinkProfilesByEmail(t *testing.T) {
	ctx := context.Background()
	issuer := "https://identity.example.test"
	firstSubject := "hosted-first-" + uuid.NewString()
	secondSubject := "hosted-second-" + uuid.NewString()
	email := "shared-" + uuid.NewString() + "@example.test"

	_, err := tSvc.User.LoginHostedIdentity(ctx, issuer, firstSubject, email, "First Hosted User")
	require.NoError(t, err)
	first, err := tRepos.Users.GetOneOIDC(ctx, issuer, firstSubject)
	require.NoError(t, err)

	_, err = tSvc.User.LoginHostedIdentity(ctx, issuer, secondSubject, email, "Second Hosted User")
	require.ErrorIs(t, err, ErrorInvalidLogin, "an email conflict must deny the second identity")

	_, err = tRepos.Users.GetOneOIDC(ctx, issuer, secondSubject)
	require.Error(t, err, "the second identity must not receive a profile")

	unchanged, err := tRepos.Users.GetOneOIDC(ctx, issuer, firstSubject)
	require.NoError(t, err)
	assert.Equal(t, first.ID, unchanged.ID)
}

func TestLoginHostedIdentityRejectsEmailChangeConflict(t *testing.T) {
	ctx := context.Background()
	issuer := "https://identity.example.test"
	firstSubject := "hosted-email-first-" + uuid.NewString()
	secondSubject := "hosted-email-second-" + uuid.NewString()
	firstEmail := "first-" + uuid.NewString() + "@example.test"
	secondEmail := "second-" + uuid.NewString() + "@example.test"

	_, err := tSvc.User.LoginHostedIdentity(ctx, issuer, firstSubject, firstEmail, "First Hosted User")
	require.NoError(t, err)
	_, err = tSvc.User.LoginHostedIdentity(ctx, issuer, secondSubject, secondEmail, "Second Hosted User")
	require.NoError(t, err)

	_, err = tSvc.User.LoginHostedIdentity(ctx, issuer, secondSubject, firstEmail, "Second Hosted User")
	require.ErrorIs(t, err, ErrorInvalidLogin, "a conflicting verified email must not start a session")

	first, err := tRepos.Users.GetOneOIDC(ctx, issuer, firstSubject)
	require.NoError(t, err)
	assert.Equal(t, firstEmail, first.Email, "the first profile keeps its address")
	second, err := tRepos.Users.GetOneOIDC(ctx, issuer, secondSubject)
	require.NoError(t, err)
	assert.Equal(t, secondEmail, second.Email, "the second profile keeps its previous address")
}

func TestLoginHostedIdentityConcurrentFirstSignInCreatesOneProfile(t *testing.T) {
	ctx := context.Background()
	issuer := "https://identity.example.test"
	subject := "hosted-concurrent-" + uuid.NewString()
	email := "concurrent-" + uuid.NewString() + "@example.test"

	const attempts = 2
	var wg sync.WaitGroup
	errs := make([]error, attempts)
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, errs[index] = tSvc.User.LoginHostedIdentity(ctx, issuer, subject, email, "Hosted User")
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		require.NoError(t, err, "sign-in %d should resolve the same profile", i)
	}

	profile, err := tRepos.Users.GetOneOIDC(ctx, issuer, subject)
	require.NoError(t, err)
	all, err := tRepos.Users.GetAll(ctx)
	require.NoError(t, err)
	matching := 0
	for _, candidate := range all {
		if candidate.OidcIssuer != nil && *candidate.OidcIssuer == issuer &&
			candidate.OidcSubject != nil && *candidate.OidcSubject == subject {
			matching++
		}
	}
	assert.Equal(t, 1, matching, "concurrent first sign-ins must create one profile")
	assert.NotEqual(t, uuid.Nil, profile.ID)
}
