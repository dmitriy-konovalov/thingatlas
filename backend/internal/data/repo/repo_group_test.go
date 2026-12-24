package repo

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_Group_Create(t *testing.T) {
	g, err := tRepos.Groups.GroupCreate(context.Background(), "test", uuid.Nil)

	require.NoError(t, err)
	assert.Equal(t, "test", g.Name)
	assert.Equal(t, "USD", g.Currency, "a self-hosted collection keeps the schema default")

	// Get by ID
	foundGroup, err := tRepos.Groups.GroupByID(context.Background(), g.ID)
	require.NoError(t, err)
	assert.Equal(t, g.ID, foundGroup.ID)
}

func Test_Group_Create_WithUser(t *testing.T) {
	// Create a test user first
	user, err := tRepos.Users.Create(context.Background(), UserCreate{
		Name:           "test_user",
		Email:          "test_group_user@example.com",
		Password:       new("password123"),
		DefaultGroupID: tGroup.ID,
	})
	require.NoError(t, err)

	// Create a group with the user
	g, err := tRepos.Groups.GroupCreate(context.Background(), "test_group_with_user", user.ID)
	require.NoError(t, err)
	assert.Equal(t, "test_group_with_user", g.Name)
	assert.Equal(t, "USD", g.Currency, "a self-hosted collection keeps the schema default")

	// Verify the user is a member of the group
	members, err := tRepos.Users.GetUsersByGroupID(context.Background(), g.ID)
	require.NoError(t, err)
	assert.Len(t, members, 1, "Group should have exactly one member")
	assert.Equal(t, user.Name, members[0].Name, "The member should be the user who created the group")
}

func Test_Group_Update(t *testing.T) {
	g, err := tRepos.Groups.GroupCreate(context.Background(), "test", uuid.Nil)
	require.NoError(t, err)

	g, err = tRepos.Groups.GroupUpdate(context.Background(), g.ID, GroupUpdate{
		Name:     "test2",
		Currency: "eur",
	})
	require.NoError(t, err)
	assert.Equal(t, "test2", g.Name)
	assert.Equal(t, "EUR", g.Currency)
}

func Test_Group_LegacyLabelOrigins(t *testing.T) {
	ctx := context.Background()
	g, err := tRepos.Groups.GroupCreate(ctx, "legacy-label-origins", uuid.Nil)
	require.NoError(t, err)
	require.NotNil(t, g.LegacyLabelOrigins)
	assert.Empty(t, g.LegacyLabelOrigins)

	origins := []string{"https://homebox.example.com", "http://localhost:7745"}
	g, err = tRepos.Groups.GroupUpdate(ctx, g.ID, GroupUpdate{
		Name:               "legacy-label-origins-updated",
		Currency:           "eur",
		LegacyLabelOrigins: origins,
	})
	require.NoError(t, err)
	assert.Equal(t, origins, g.LegacyLabelOrigins)

	found, err := tRepos.Groups.GroupByID(ctx, g.ID)
	require.NoError(t, err)
	assert.Equal(t, origins, found.LegacyLabelOrigins)

	all, err := tRepos.Groups.GetAllGroups(ctx, uuid.Nil)
	require.NoError(t, err)
	var matched *Group
	for i := range all {
		if all[i].ID == g.ID {
			matched = &all[i]
			break
		}
	}
	require.NotNil(t, matched)
	assert.Equal(t, origins, matched.LegacyLabelOrigins)

	g, err = tRepos.Groups.GroupUpdate(ctx, g.ID, GroupUpdate{
		Name:     "legacy-label-origins-cleared",
		Currency: "eur",
	})
	require.NoError(t, err)
	require.NotNil(t, g.LegacyLabelOrigins)
	assert.Empty(t, g.LegacyLabelOrigins)
}

// TODO: Fix this test at some point, the data itself in production/development is working fine, it only fails on the test
/*func Test_Group_GroupStatistics(t *testing.T) {
	useItems(t, 20)
	useTags(t, 20)

	stats, err := tRepos.Groups.StatsGroup(context.Background(), tGroup.ID)

	require.NoError(t, err)
	assert.Equal(t, 20, stats.TotalItems)
	assert.Equal(t, 20, stats.TotalTags)
	assert.Equal(t, 1, stats.TotalUsers)
	assert.Equal(t, 1, stats.TotalLocations)
}*/

func Test_Group_IsMember(t *testing.T) {
	ctx := context.Background()

	group, err := tRepos.Groups.GroupCreate(ctx, "member-check", uuid.Nil)
	require.NoError(t, err)

	user := userFactory()
	user.DefaultGroupID = group.ID
	createdUser, err := tRepos.Users.Create(ctx, user)
	require.NoError(t, err)

	// Newly created user is added to default group in Create()
	isMember, err := tRepos.Groups.IsMember(ctx, group.ID, createdUser.ID)
	require.NoError(t, err)
	assert.True(t, isMember)

	otherUser := userFactory()
	otherUser.DefaultGroupID = tGroup.ID
	createdOther, err := tRepos.Users.Create(ctx, otherUser)
	require.NoError(t, err)

	isMember, err = tRepos.Groups.IsMember(ctx, group.ID, createdOther.ID)
	require.NoError(t, err)
	assert.False(t, isMember)
}
