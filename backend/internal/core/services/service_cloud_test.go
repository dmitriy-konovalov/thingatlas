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

func TestHostedCollectionClosureWindow(t *testing.T) {
	ctx := NewContext(context.Background())
	owner, err := tRepos.Users.Create(ctx, repo.UserCreate{
		Name: "Closure Owner", Email: uuid.NewString() + "@example.test", DefaultGroupID: tGroup.ID,
	})
	require.NoError(t, err)
	prepared, err := tSvc.Group.PrepareHostedCollection(ctx, uuid.NewString(), "Closing household", owner.Email)
	require.NoError(t, err)
	ownerCtx := NewContext(SetTenantCtx(SetUserCtx(ctx, &owner, ""), prepared.ID))
	_, err = tSvc.User.ConfirmHostedOwner(ownerCtx, prepared.InvitationToken)
	require.NoError(t, err)
	_, err = tRepos.Groups.SetHostedActivity(ctx, prepared.ID, repo.ConfirmedActivity{Revision: 1, Active: true})
	require.NoError(t, err)
	usable := func() bool {
		ok, err := tRepos.Groups.HostedCollectionUsable(ctx, prepared.ID)
		require.NoError(t, err)
		return ok
	}
	exportOpen := func() bool {
		ok, err := tRepos.Groups.ExportWindowOpen(ctx, prepared.ID, time.Now())
		require.NoError(t, err)
		return ok
	}
	require.True(t, usable())
	require.True(t, tSvc.Group.CanReceiveHostedCollectionEvents(ownerCtx))

	notified := time.Now().UTC().Truncate(time.Second)
	closure, err := tRepos.Groups.SetHostedClosure(ctx, prepared.ID, 1, notified)
	require.NoError(t, err)
	require.Equal(t, repo.ClosureOpen, closure.State)
	require.NotNil(t, closure.DeadlineAt)
	require.True(t, closure.DeadlineAt.Equal(notified.AddDate(0, 0, repo.CollectionClosureWindowDays)),
		"deadline must be thirty calendar days after notification")
	require.False(t, usable())
	require.False(t, tSvc.Group.CanReceiveHostedCollectionEvents(ownerCtx))
	require.True(t, exportOpen(), "the owner keeps the export window after ordinary access stops")

	// A subscription renewal does not cancel an explicit closure.
	_, err = tRepos.Groups.SetHostedActivity(ctx, prepared.ID, repo.ConfirmedActivity{Revision: 2, Active: true})
	require.NoError(t, err)
	require.False(t, usable())

	// Repeating the same notification is safe; changing it conflicts.
	repeated, err := tRepos.Groups.SetHostedClosure(ctx, prepared.ID, 1, notified)
	require.NoError(t, err)
	require.Equal(t, closure.RequestedAt, repeated.RequestedAt)
	_, err = tRepos.Groups.SetHostedClosure(ctx, prepared.ID, 1, notified.Add(time.Hour))
	require.ErrorIs(t, err, repo.ErrClosureConflict)

	group, err := tRepos.Groups.GroupByID(ctx, prepared.ID)
	require.NoError(t, err)
	require.NotNil(t, group.Closure)
	require.Equal(t, repo.ClosureOpen, group.Closure.State)

	_, err = tRepos.Groups.CancelHostedClosure(ctx, prepared.ID, 1)
	require.ErrorIs(t, err, repo.ErrClosureConflict, "the same revision cannot switch from close to cancel")
	cancelled, err := tRepos.Groups.CancelHostedClosure(ctx, prepared.ID, 2)
	require.NoError(t, err)
	require.Equal(t, repo.ClosureCancelled, cancelled.State)
	require.True(t, usable(), "cancellation reopens ordinary access under active membership")
	require.True(t, tSvc.Group.CanReceiveHostedCollectionEvents(ownerCtx))
	repeatedCancel, err := tRepos.Groups.CancelHostedClosure(ctx, prepared.ID, 2)
	require.NoError(t, err)
	require.Equal(t, cancelled.CancelledAt, repeatedCancel.CancelledAt)
	stale, err := tRepos.Groups.SetHostedClosure(ctx, prepared.ID, 1, notified)
	require.NoError(t, err)
	require.Equal(t, repo.ClosureCancelled, stale.State,
		"a delayed close retry must not reopen a cancelled collection")

	// Subscription inactivity alone keeps the collection open; only an
	// explicit closure changes its state.
	_, err = tRepos.Groups.SetHostedActivity(ctx, prepared.ID, repo.ConfirmedActivity{Revision: 3, Active: false})
	require.NoError(t, err)
	require.False(t, usable())
	group, err = tRepos.Groups.GroupByID(ctx, prepared.ID)
	require.NoError(t, err)
	require.Equal(t, repo.ClosureCancelled, group.Closure.State)
	require.True(t, exportOpen())

	// Closing with an earlier notification simulates an elapsed window.
	expiredNotification := time.Now().UTC().AddDate(0, 0, -(repo.CollectionClosureWindowDays + 1)).Truncate(time.Second)
	expired, err := tRepos.Groups.SetHostedClosure(ctx, prepared.ID, 3, expiredNotification)
	require.NoError(t, err)
	require.Equal(t, repo.ClosureExpired, expired.State)
	require.False(t, usable())
	require.False(t, exportOpen(), "an ended window refuses new exports and downloads")
	_, err = tRepos.Groups.SetHostedClosure(ctx, prepared.ID, 4, time.Now().UTC())
	require.ErrorIs(t, err, repo.ErrClosureWindowEnded,
		"an ended window cannot be reopened by a new close")
	_, err = tRepos.Groups.CancelHostedClosure(ctx, prepared.ID, 4)
	require.ErrorIs(t, err, repo.ErrClosureWindowEnded)

	// Reactivating the subscription after the window cannot restore access.
	_, err = tRepos.Groups.SetHostedActivity(ctx, prepared.ID, repo.ConfirmedActivity{Revision: 4, Active: true})
	require.NoError(t, err)
	require.False(t, usable())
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
