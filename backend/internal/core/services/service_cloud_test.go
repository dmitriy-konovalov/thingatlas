package services

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

func TestPrepareHostedCollectionRetries(t *testing.T) {
	ctx := NewContext(context.Background())
	operation := uuid.NewString()
	const name, email = "Hosted household", "owner@example.test"

	prepared, err := tSvc.Group.PrepareHostedCollection(ctx, operation, name, email)
	require.NoError(t, err)
	require.NotEmpty(t, prepared.InvitationToken)

	retry, err := tSvc.Group.PrepareHostedCollection(ctx, operation, name, email)
	require.NoError(t, err)
	require.Equal(t, prepared.ID, retry.ID)
	require.Equal(t, prepared.InvitationToken, retry.InvitationToken)
	_, err = tSvc.Group.PrepareHostedCollection(ctx, operation, "Different name", email)
	require.ErrorIs(t, err, ErrProvisionConflict)

	require.NoError(t, tRepos.Groups.MarkOwnerInvitationSent(ctx, prepared.ID, prepared.InvitationToken))
	retry, err = tSvc.Group.PrepareHostedCollection(ctx, operation, name, email)
	require.NoError(t, err)
	require.Empty(t, retry.InvitationToken)

	require.NoError(t, tClient.Group.UpdateOneID(prepared.ID).
		SetOwnerInvitationExpiresAt(time.Now().Add(-time.Minute)).Exec(ctx))
	retry, err = tSvc.Group.PrepareHostedCollection(ctx, operation, name, email)
	require.NoError(t, err)
	require.Equal(t, prepared.ID, retry.ID)
	require.NotEmpty(t, retry.InvitationToken)
	require.NotEqual(t, prepared.InvitationToken, retry.InvitationToken)
}

func TestHostedInvitationCreationFollowsActivity(t *testing.T) {
	ctx := NewContext(context.Background())
	owner, err := tRepos.Users.Create(ctx, repo.UserCreate{
		Name: "Hosted Owner", Email: uuid.NewString() + "@example.test", DefaultGroupID: tGroup.ID,
	})
	require.NoError(t, err)
	prepared, err := tSvc.Group.PrepareHostedCollection(ctx, uuid.NewString(), "Hosted household", owner.Email)
	require.NoError(t, err)

	ownerCtx := NewContext(SetTenantCtx(SetUserCtx(ctx, &owner, ""), prepared.ID))
	_, err = tSvc.User.ConfirmHostedOwner(ownerCtx, prepared.InvitationToken)
	require.NoError(t, err)

	var requestErr *validate.RequestError
	_, _, err = tSvc.Group.NewInvitation(ownerCtx, 1, time.Now().Add(time.Hour))
	require.ErrorAs(t, err, &requestErr, "an unconfirmed collection must not issue invitations")
	require.Equal(t, http.StatusForbidden, requestErr.Status)

	_, err = tRepos.Groups.SetHostedActivity(ctx, prepared.ID, repo.ConfirmedActivity{Revision: 1, Active: true})
	require.NoError(t, err)
	invitation, _, err := tSvc.Group.NewInvitation(ownerCtx, 1, time.Now().Add(time.Hour))
	require.NoError(t, err)

	_, err = tRepos.Groups.SetHostedActivity(ctx, prepared.ID, repo.ConfirmedActivity{Revision: 2, Active: false})
	require.NoError(t, err)
	_, _, err = tSvc.Group.NewInvitation(ownerCtx, 1, time.Now().Add(time.Hour))
	require.ErrorAs(t, err, &requestErr)
	require.Equal(t, http.StatusForbidden, requestErr.Status)

	require.NoError(t, tSvc.Group.DeleteInvitation(ownerCtx, invitation.ID),
		"the owner must still be able to revoke an invitation while inactive")
}

func TestHostedOwnerConfirmationAndEventAccess(t *testing.T) {
	ctx := NewContext(context.Background())
	owner, err := tRepos.Users.Create(ctx, repo.UserCreate{
		Name: "Hosted Owner", Email: uuid.NewString() + "@example.test", DefaultGroupID: tGroup.ID,
	})
	require.NoError(t, err)
	prepared, err := tSvc.Group.PrepareHostedCollection(ctx, uuid.NewString(), "Hosted household", owner.Email)
	require.NoError(t, err)

	wrongAccount := NewContext(SetUserCtx(ctx, &tUser, ""))
	_, err = tSvc.User.ConfirmHostedOwner(wrongAccount, prepared.InvitationToken)
	require.ErrorIs(t, err, repo.ErrOwnerInvitation)
	ownerCtx := NewContext(SetTenantCtx(SetUserCtx(ctx, &owner, ""), prepared.ID))
	_, err = tSvc.User.ConfirmHostedOwner(ownerCtx, prepared.InvitationToken)
	require.NoError(t, err)
	_, err = tSvc.User.ConfirmHostedOwner(ownerCtx, prepared.InvitationToken)
	require.ErrorIs(t, err, repo.ErrOwnerInvitation)

	require.False(t, tSvc.Group.CanReceiveHostedCollectionEvents(ownerCtx))
	_, err = tRepos.Groups.SetHostedActivity(ctx, prepared.ID, repo.ConfirmedActivity{Revision: 1, Active: true})
	require.NoError(t, err)
	require.True(t, tSvc.Group.CanReceiveHostedCollectionEvents(ownerCtx))
	wrongAccount.GID = prepared.ID
	require.False(t, tSvc.Group.CanReceiveHostedCollectionEvents(wrongAccount))
	require.ErrorIs(t, tSvc.User.DeleteHostedAccount(ownerCtx), ErrOwnsCollections)
}
