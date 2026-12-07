package repo

import (
	"context"
	"os"
	"strings"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

// postgresRevocationClient gives this test its own PostgreSQL database so the
// raw user-row lock and delete path are exercised on the hosted working
// database driver, not only on SQLite.
func postgresRevocationClient(t *testing.T) *ent.Client {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set")
	}
	cfg, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	root := stdlib.OpenDB(*cfg)
	name := "revocation_repo_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	identifier := pgx.Identifier{name}.Sanitize()
	_, err = root.ExecContext(t.Context(), "CREATE DATABASE "+identifier)
	require.NoError(t, err)
	cfg.Database = name
	db := stdlib.OpenDB(*cfg)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	require.NoError(t, client.Schema.Create(t.Context()))
	t.Cleanup(func() {
		_ = client.Close()
		_, _ = root.Exec("DROP DATABASE " + identifier + " WITH (FORCE)")
		_ = root.Close()
	})
	return client
}

func TestApplyMembershipRevocationPostgres(t *testing.T) {
	ctx := context.Background()
	client := postgresRevocationClient(t)
	groups := NewGroupRepository(client, nil)

	revoked := client.Group.Create().SetName("revoked").SaveX(ctx)
	remaining := client.Group.Create().SetName("remaining").SaveX(ctx)
	member := client.User.Create().
		SetName("Member").
		SetEmail("member@example.test").
		SetDefaultGroupID(revoked.ID).
		SaveX(ctx)

	revokedMembership := client.UserGroup.Create().
		SetUserID(member.ID).
		SetGroupID(revoked.ID).
		SetRole(usergroup.RoleUser).
		SaveX(ctx)
	client.UserGroup.Create().
		SetUserID(member.ID).
		SetGroupID(remaining.ID).
		SetRole(usergroup.RoleUser).
		SaveX(ctx)

	require.NotNil(t, revokedMembership.MembershipID)
	require.NoError(t, groups.ApplyMembershipRevocation(ctx, revoked.ID, member.ID, *revokedMembership.MembershipID))

	_, err := client.UserGroup.Query().
		Where(usergroup.UserID(member.ID), usergroup.GroupID(revoked.ID)).
		Only(ctx)
	require.True(t, ent.IsNotFound(err), "the revoked incarnation is removed")

	updated := client.User.GetX(ctx, member.ID)
	require.NotNil(t, updated.DefaultGroupID)
	require.Equal(t, remaining.ID, *updated.DefaultGroupID)

	// Replaying the same operation is a no-op and cannot remove the remaining
	// membership or move the default again.
	require.NoError(t, groups.ApplyMembershipRevocation(ctx, revoked.ID, member.ID, *revokedMembership.MembershipID))
	updated = client.User.GetX(ctx, member.ID)
	require.Equal(t, remaining.ID, *updated.DefaultGroupID)
}

func TestApplyMembershipRevocationPostgresLegacyAndOwner(t *testing.T) {
	ctx := context.Background()
	client := postgresRevocationClient(t)
	groups := NewGroupRepository(client, nil)

	legacyGroup := client.Group.Create().SetName("legacy").SaveX(ctx)
	legacyUser := client.User.Create().
		SetName("Legacy member").
		SetEmail("legacy@example.test").
		SetDefaultGroupID(legacyGroup.ID).
		SaveX(ctx)
	client.UserGroup.Create().
		SetUserID(legacyUser.ID).
		SetGroupID(legacyGroup.ID).
		SetRole(usergroup.RoleUser).
		SaveX(ctx)
	// Ent's creation default fills a fresh UUID; clear it to model a row that
	// predates the membership_id column.
	client.UserGroup.Update().
		Where(usergroup.UserID(legacyUser.ID), usergroup.GroupID(legacyGroup.ID)).
		ClearMembershipID().
		SaveX(ctx)

	require.NoError(t, groups.ApplyMembershipRevocation(ctx, legacyGroup.ID, legacyUser.ID, LegacyMembershipID))
	_, err := client.UserGroup.Query().
		Where(usergroup.UserID(legacyUser.ID), usergroup.GroupID(legacyGroup.ID)).
		Only(ctx)
	require.True(t, ent.IsNotFound(err), "a legacy NULL incarnation is removed")
	updated := client.User.GetX(ctx, legacyUser.ID)
	require.Nil(t, updated.DefaultGroupID)

	ownerGroup := client.Group.Create().SetName("owner").SaveX(ctx)
	owner := client.User.Create().
		SetName("Owner").
		SetEmail("owner@example.test").
		SetDefaultGroupID(ownerGroup.ID).
		SaveX(ctx)
	client.UserGroup.Create().
		SetUserID(owner.ID).
		SetGroupID(ownerGroup.ID).
		SetRole(usergroup.RoleOwner).
		SaveX(ctx)

	_, err = groups.RevocableMembership(ctx, ownerGroup.ID, owner.ID)
	require.True(t, ent.IsNotFound(err), "owners are not revocable through ordinary membership removal")
}
