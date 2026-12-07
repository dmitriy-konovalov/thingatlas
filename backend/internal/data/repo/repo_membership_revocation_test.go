package repo

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

func TestMembershipRevocationRemovesOnlyItsIncarnation(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "revocation-incarnation-"+uuid.NewString(), uuid.Nil)
	require.NoError(t, err)
	user, err := tRepos.Users.Create(ctx, UserCreate{
		Name: fk.Str(8), Email: fk.Email(), DefaultGroupID: group.ID,
	})
	require.NoError(t, err)

	// A membership created before membership_id existed is addressed by the
	// nil incarnation, so replaying that revocation stays safe.
	_, err = tClient.UserGroup.Update().
		Where(usergroup.UserID(user.ID), usergroup.GroupID(group.ID)).
		ClearMembershipID().
		Save(ctx)
	require.NoError(t, err)
	incarnation, err := tRepos.Groups.RevocableMembership(ctx, group.ID, user.ID)
	require.NoError(t, err)
	require.Equal(t, uuid.Nil, incarnation)

	require.NoError(t, tRepos.Groups.ApplyMembershipRevocation(ctx, group.ID, user.ID, uuid.Nil))
	member, err := tRepos.Groups.IsMember(ctx, group.ID, user.ID)
	require.NoError(t, err)
	require.False(t, member)

	reinvited, err := tClient.UserGroup.Create().
		SetUserID(user.ID).
		SetGroupID(group.ID).
		SetRole(usergroup.RoleUser).
		Save(ctx)
	require.NoError(t, err)
	require.NotNil(t, reinvited.MembershipID)
	incarnation, err = tRepos.Groups.RevocableMembership(ctx, group.ID, user.ID)
	require.NoError(t, err)
	require.Equal(t, *reinvited.MembershipID, incarnation)
	require.NotEqual(t, uuid.Nil, incarnation)

	for _, stale := range []uuid.UUID{uuid.Nil, uuid.New()} {
		require.NoError(t, tRepos.Groups.ApplyMembershipRevocation(ctx, group.ID, user.ID, stale))
		member, err = tRepos.Groups.IsMember(ctx, group.ID, user.ID)
		require.NoError(t, err)
		require.True(t, member, "a stale incarnation must not remove the reinvite")
	}

	require.NoError(t, tRepos.Groups.ApplyMembershipRevocation(ctx, group.ID, user.ID, incarnation))
	member, err = tRepos.Groups.IsMember(ctx, group.ID, user.ID)
	require.NoError(t, err)
	require.False(t, member)
}

func TestMembershipRevocationDoesNotTargetOwners(t *testing.T) {
	ctx := context.Background()
	owner, err := tRepos.Users.Create(ctx, UserCreate{Name: fk.Str(8), Email: fk.Email(), DefaultGroupID: tGroup.ID})
	require.NoError(t, err)
	group, err := tRepos.Groups.GroupCreate(ctx, "revocation-owner-"+uuid.NewString(), owner.ID)
	require.NoError(t, err)

	_, err = tRepos.Groups.RevocableMembership(ctx, group.ID, owner.ID)
	require.True(t, ent.IsNotFound(err))
}
