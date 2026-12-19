package services

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

const hostedTestIssuer = "https://identity.example.test"

// hostedOwner creates one hosted profile with no collection and returns the
// service context that acts as that owner.
func hostedOwner(t *testing.T) (repo.UserOut, Context) {
	t.Helper()
	ctx := NewContext(context.Background())
	subject := uuid.NewString()
	user, err := tRepos.Users.CreateHostedProfile(ctx, "Hosted Owner", uuid.NewString()+"@example.test", hostedTestIssuer, subject)
	require.NoError(t, err)
	userCtx := Context{Context: context.Background(), UID: user.ID, User: &user}
	return user, userCtx
}

func recordSnapshot(t *testing.T, user repo.UserOut, revision, slots int64, issuedAt, expiresAt time.Time, owned repo.CommercialScopeOutcome) {
	t.Helper()
	require.NotNil(t, user.OidcSubject)
	_, _, err := tRepos.Commercial.RecordCommercialSnapshot(context.Background(), repo.CommercialSnapshot{
		InstanceID:           "c303d421-421b-4c4a-964a-586ffb0ddb9a",
		Issuer:               hostedTestIssuer,
		Subject:              *user.OidcSubject,
		Version:              1,
		Revision:             revision,
		IssuedAt:             issuedAt,
		ExpiresAt:            expiresAt,
		ReceivedAt:           time.Now(),
		OwnedStatus:          owned,
		PersonalStatus:       repo.CommercialEnabled,
		PersonalFeatures:     []string{"mcp"},
		CollectionSlots:      slots,
		ItemsLimit:           1000,
		AttachmentBytesLimit: 1 << 30,
		CanonicalContent:     uuid.NewString(),
	})
	require.NoError(t, err)
}

func TestHostedCollectionCreationRequiresFreshSnapshotAndSlot(t *testing.T) {
	owner, ownerCtx := hostedOwner(t)
	now := time.Now()

	_, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Hosted household")
	require.ErrorIs(t, err, repo.ErrCollectionUnavailable, "no snapshot must close hosted creation")

	recordSnapshot(t, owner, 1, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	created, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Hosted household")
	require.NoError(t, err)
	require.True(t, created.Hosted)
	require.Equal(t, repo.CommercialStatusActive, created.CommercialStatus)

	_, err = tSvc.Group.CreateHostedCollection(ownerCtx, "Second household")
	require.ErrorIs(t, err, repo.ErrCollectionSlotUnavailable, "the only place is occupied")

	// A later revision with an expired interval is recorded but grants no new
	// collection place.
	recordSnapshot(t, owner, 2, 2, now.Add(-2*time.Hour), now.Add(-time.Hour), repo.CommercialEnabled)
	_, err = tSvc.Group.CreateHostedCollection(ownerCtx, "Second household")
	require.ErrorIs(t, err, repo.ErrCollectionUnavailable)

	// A disabled owned scope grants nothing even while fresh.
	recordSnapshot(t, owner, 3, 2, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialDisabled)
	_, err = tSvc.Group.CreateHostedCollection(ownerCtx, "Second household")
	require.ErrorIs(t, err, repo.ErrCollectionUnavailable)

	status, err := tRepos.Groups.GroupByID(context.Background(), created.ID)
	require.NoError(t, err)
	require.Equal(t, repo.CommercialStatusInactive, status.CommercialStatus)
}

func TestHostedCollectionCreationStartsInRubAndPreservesOwnerChoice(t *testing.T) {
	owner, ownerCtx := hostedOwner(t)
	now := time.Now()
	recordSnapshot(t, owner, 1, 2, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)

	created, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Ruble household")
	require.NoError(t, err)
	require.Equal(t, "RUB", created.Currency, "a new hosted collection starts in RUB")

	updated, err := tRepos.Groups.GroupUpdate(context.Background(), created.ID, repo.GroupUpdate{
		Name:     created.Name,
		Currency: "eur",
	})
	require.NoError(t, err)
	require.Equal(t, "EUR", updated.Currency)

	_, err = tSvc.Group.CreateHostedCollection(ownerCtx, "Second household")
	require.NoError(t, err)

	preserved, err := tRepos.Groups.GroupByID(context.Background(), created.ID)
	require.NoError(t, err)
	require.Equal(t, "EUR", preserved.Currency, "creating another collection must not rewrite an existing choice")
}

func TestHostedCollectionCreationConcurrentLastPlace(t *testing.T) {
	owner, ownerCtx := hostedOwner(t)
	now := time.Now()
	recordSnapshot(t, owner, 1, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Racing household")
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	successes, rejections := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, repo.ErrCollectionSlotUnavailable):
			rejections++
		default:
			require.NoError(t, err)
		}
	}
	require.Equal(t, 1, successes, "exactly one request may take the last place")
	require.Equal(t, 1, rejections)

	owned, err := tRepos.Groups.GetAllGroups(context.Background(), owner.ID)
	require.NoError(t, err)
	require.Len(t, owned, 1, "a rejected request must not leave a partial collection")
}

func TestHostedOrdinaryAccessUsesOwnerSnapshot(t *testing.T) {
	owner, ownerCtx := hostedOwner(t)
	now := time.Now()
	recordSnapshot(t, owner, 1, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	collection, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Shared household")
	require.NoError(t, err)

	ownerCtx.GID = collection.ID
	require.True(t, tSvc.Group.CanReceiveHostedCollectionEvents(ownerCtx))

	member, err := tRepos.Users.CreateHostedProfile(context.Background(), "Hosted Member", uuid.NewString()+"@example.test", hostedTestIssuer, uuid.NewString())
	require.NoError(t, err)
	_, err = tClient.UserGroup.Create().
		SetUserID(member.ID).SetGroupID(collection.ID).SetRole(usergroup.RoleUser).Save(context.Background())
	require.NoError(t, err)
	memberCtx := Context{Context: context.Background(), UID: member.ID, GID: collection.ID}
	require.True(t, tSvc.Group.CanReceiveHostedCollectionEvents(memberCtx), "a guest uses the owner's snapshot")

	// Expiry closes ordinary access for the owner and every member, and does
	// not revive it on a retry of the same revision.
	recordSnapshot(t, owner, 2, 1, now.Add(-2*time.Hour), now.Add(-time.Hour), repo.CommercialEnabled)
	require.False(t, tSvc.Group.CanReceiveHostedCollectionEvents(ownerCtx))
	require.False(t, tSvc.Group.CanReceiveHostedCollectionEvents(memberCtx))

	// A different owner's rights are independent.
	other, otherCtx := hostedOwner(t)
	recordSnapshot(t, other, 1, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	otherCollection, err := tSvc.Group.CreateHostedCollection(otherCtx, "Other household")
	require.NoError(t, err)
	otherCtx.GID = otherCollection.ID
	require.True(t, tSvc.Group.CanReceiveHostedCollectionEvents(otherCtx))
}

func TestHostedInvitationCreationFollowsSnapshot(t *testing.T) {
	owner, ownerCtx := hostedOwner(t)
	now := time.Now()
	recordSnapshot(t, owner, 1, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	collection, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Inviting household")
	require.NoError(t, err)
	ownerCtx.GID = collection.ID

	invitation, _, err := tSvc.Group.NewInvitation(ownerCtx, 1, time.Now().Add(time.Hour))
	require.NoError(t, err)

	recordSnapshot(t, owner, 2, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialDisabled)
	var requestErr *validate.RequestError
	_, _, err = tSvc.Group.NewInvitation(ownerCtx, 1, time.Now().Add(time.Hour))
	require.ErrorAs(t, err, &requestErr)
	require.Equal(t, http.StatusForbidden, requestErr.Status)
	require.NoError(t, tSvc.Group.DeleteInvitation(ownerCtx, invitation.ID),
		"the owner must still be able to revoke an invitation while access is closed")
}

func TestHostedCollectionClosureWindow(t *testing.T) {
	owner, ownerCtx := hostedOwner(t)
	now := time.Now()
	recordSnapshot(t, owner, 1, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	collection, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Closing household")
	require.NoError(t, err)
	ownerCtx.GID = collection.ID

	usable := func() bool {
		ok, err := tRepos.Groups.HostedCollectionUsable(context.Background(), collection.ID)
		require.NoError(t, err)
		return ok
	}
	exportOpen := func() bool {
		ok, err := tRepos.Groups.ExportWindowOpen(context.Background(), collection.ID, time.Now())
		require.NoError(t, err)
		return ok
	}
	require.True(t, usable())
	require.True(t, tSvc.Group.CanReceiveHostedCollectionEvents(ownerCtx))

	notified := time.Now().UTC().Truncate(time.Second)
	closure, err := tRepos.Groups.SetHostedClosure(context.Background(), collection.ID, 1, notified)
	require.NoError(t, err)
	require.Equal(t, repo.ClosureOpen, closure.State)
	require.NotNil(t, closure.DeadlineAt)
	require.True(t, closure.DeadlineAt.Equal(notified.AddDate(0, 0, repo.CollectionClosureWindowDays)),
		"deadline must be thirty calendar days after notification")
	require.False(t, usable())
	require.False(t, tSvc.Group.CanReceiveHostedCollectionEvents(ownerCtx))
	require.True(t, exportOpen(), "the owner keeps the export window after ordinary access stops")

	// A later commercial revision does not cancel an explicit closure.
	recordSnapshot(t, owner, 2, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	require.False(t, usable())

	// Repeating the same notification is safe; changing it conflicts.
	repeated, err := tRepos.Groups.SetHostedClosure(context.Background(), collection.ID, 1, notified)
	require.NoError(t, err)
	require.Equal(t, closure.RequestedAt, repeated.RequestedAt)
	_, err = tRepos.Groups.SetHostedClosure(context.Background(), collection.ID, 1, notified.Add(time.Hour))
	require.ErrorIs(t, err, repo.ErrClosureConflict)

	_, err = tRepos.Groups.CancelHostedClosure(context.Background(), collection.ID, 1)
	require.ErrorIs(t, err, repo.ErrClosureConflict, "the same revision cannot switch from close to cancel")
	cancelled, err := tRepos.Groups.CancelHostedClosure(context.Background(), collection.ID, 2)
	require.NoError(t, err)
	require.Equal(t, repo.ClosureCancelled, cancelled.State)
	require.True(t, usable(), "cancellation reopens ordinary access under a fresh scope")
	require.True(t, tSvc.Group.CanReceiveHostedCollectionEvents(ownerCtx))

	stale, err := tRepos.Groups.SetHostedClosure(context.Background(), collection.ID, 1, notified)
	require.NoError(t, err)
	require.Equal(t, repo.ClosureCancelled, stale.State,
		"a delayed close retry must not reopen a cancelled collection")

	expiredNotification := time.Now().UTC().AddDate(0, 0, -(repo.CollectionClosureWindowDays + 1)).Truncate(time.Second)
	expired, err := tRepos.Groups.SetHostedClosure(context.Background(), collection.ID, 3, expiredNotification)
	require.NoError(t, err)
	require.Equal(t, repo.ClosureExpired, expired.State)
	require.False(t, usable())
	require.False(t, exportOpen(), "an ended window refuses new exports and downloads")
	_, err = tRepos.Groups.SetHostedClosure(context.Background(), collection.ID, 4, time.Now().UTC())
	require.ErrorIs(t, err, repo.ErrClosureWindowEnded,
		"an ended window cannot be reopened by a new close")
	_, err = tRepos.Groups.CancelHostedClosure(context.Background(), collection.ID, 4)
	require.ErrorIs(t, err, repo.ErrClosureWindowEnded)
}

func TestSelfHostedCollectionKeepsAutonomousCreation(t *testing.T) {
	ctx := tCtx
	name := "Self-hosted " + uuid.NewString()
	group, err := tSvc.Group.CreateGroup(ctx, name)
	require.NoError(t, err)
	require.False(t, group.Hosted)
	require.Empty(t, group.CommercialStatus,
		"self-hosted collections never consult commercial snapshots")
	allowed, err := tRepos.Groups.InvitationCreationAllowed(context.Background(), group.ID)
	require.NoError(t, err)
	require.True(t, allowed)
}

func TestDeleteHostedAccountRequiresClosingOwnedCollections(t *testing.T) {
	owner, ownerCtx := hostedOwner(t)
	now := time.Now()
	recordSnapshot(t, owner, 1, 1, now.Add(-time.Minute), now.Add(time.Hour), repo.CommercialEnabled)
	_, err := tSvc.Group.CreateHostedCollection(ownerCtx, "Owned household")
	require.NoError(t, err)
	require.ErrorIs(t, tSvc.User.DeleteHostedAccount(ownerCtx), ErrOwnsCollections)
}
