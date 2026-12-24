package services

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

const (
	testHomeboxOrigin   = "https://homebox.example.com"
	testLocalhostOrigin = "http://localhost:7745"
)

func TestGroupService_UpdateGroup_NormalizesLegacyLabelOrigins(t *testing.T) {
	f := newOwnershipFixture(t)

	updated, err := tSvc.Group.UpdateGroup(f.ownerCtx, repo.GroupUpdate{
		Name:     "owner-origins",
		Currency: "eur",
		LegacyLabelOrigins: []string{
			"homebox.example.com",
			testLocalhostOrigin,
			"http://[::1]:7745",
			testHomeboxOrigin + "/",
			"https://HomeBox.Example.COM",
			"homebox.example.com",
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{
		testHomeboxOrigin,
		testLocalhostOrigin,
		"http://[::1]:7745",
	}, updated.LegacyLabelOrigins)

	reloaded, err := tRepos.Groups.GroupByID(f.ownerCtx, f.group.ID)
	require.NoError(t, err)
	assert.Equal(t, updated.LegacyLabelOrigins, reloaded.LegacyLabelOrigins)

	groups, err := tSvc.Group.GetAllGroups(f.ownerCtx)
	require.NoError(t, err)
	var listed *repo.Group
	for i := range groups {
		if groups[i].ID == f.group.ID {
			listed = &groups[i]
			break
		}
	}
	require.NotNil(t, listed)
	assert.Equal(t, updated.LegacyLabelOrigins, listed.LegacyLabelOrigins)
}

func TestGroupService_UpdateGroup_PreservesOrClearsLegacyLabelOrigins(t *testing.T) {
	f := newOwnershipFixture(t)

	updated, err := tSvc.Group.UpdateGroup(f.ownerCtx, repo.GroupUpdate{
		Name:               "with-origins",
		Currency:           "eur",
		LegacyLabelOrigins: []string{"homebox.example.com"},
	})
	require.NoError(t, err)
	require.Equal(t, []string{testHomeboxOrigin}, updated.LegacyLabelOrigins)

	// A legacy client that omits the property must not wipe configured origins.
	updated, err = tSvc.Group.UpdateGroup(f.ownerCtx, repo.GroupUpdate{
		Name:     "renamed",
		Currency: "eur",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{testHomeboxOrigin}, updated.LegacyLabelOrigins)

	// An explicit empty array clears the list.
	updated, err = tSvc.Group.UpdateGroup(f.ownerCtx, repo.GroupUpdate{
		Name:               "cleared",
		Currency:           "eur",
		LegacyLabelOrigins: []string{},
	})
	require.NoError(t, err)
	require.NotNil(t, updated.LegacyLabelOrigins)
	assert.Empty(t, updated.LegacyLabelOrigins)
}

func TestGroupService_UpdateGroup_RejectsInvalidLegacyLabelOrigins(t *testing.T) {
	f := newOwnershipFixture(t)

	invalid := []string{
		"https://homebox.example.com/path",
		"https://homebox.example.com?query=1",
		"https://homebox.example.com#fragment",
		"https://user:pass@homebox.example.com",
		"https://user@homebox.example.com",
		"ftp://homebox.example.com",
		"javascript:alert(1)",
		"http://localhost:7745/items",
		"https://homebox.example.com:99999",
		"https://homebox.example.com//path",
		"https://bad!host",
		"https://-bad-.example.com",
		"https://example..com",
		"https://.",
		"",
	}
	for _, origin := range invalid {
		t.Run(origin, func(t *testing.T) {
			_, err := tSvc.Group.UpdateGroup(f.ownerCtx, repo.GroupUpdate{
				Name:               "invalid-origin",
				Currency:           "eur",
				LegacyLabelOrigins: []string{origin},
			})
			var fieldErrs validate.FieldErrors
			require.ErrorAs(t, err, &fieldErrs)
			require.Len(t, fieldErrs, 1)
			assert.Equal(t, legacyLabelOriginsField, fieldErrs[0].Field)

			after, err := tRepos.Groups.GroupByID(f.ownerCtx, f.group.ID)
			require.NoError(t, err)
			assert.Empty(t, after.LegacyLabelOrigins)
			assert.Equal(t, f.group.Name, after.Name)
		})
	}
}

func TestGroupService_UpdateGroup_EnforcesLegacyLabelOriginsLimits(t *testing.T) {
	f := newOwnershipFixture(t)

	tooMany := make([]string, 0, maxLegacyLabelOrigins+1)
	for i := 0; i <= maxLegacyLabelOrigins; i++ {
		tooMany = append(tooMany, fmt.Sprintf("https://host-%d.example.com", i))
	}
	_, err := tSvc.Group.UpdateGroup(f.ownerCtx, repo.GroupUpdate{
		Name:               "too-many-origins",
		Currency:           "eur",
		LegacyLabelOrigins: tooMany,
	})
	var fieldErrs validate.FieldErrors
	require.ErrorAs(t, err, &fieldErrs)
	assert.Equal(t, legacyLabelOriginsField, fieldErrs[0].Field)

	_, err = tSvc.Group.UpdateGroup(f.ownerCtx, repo.GroupUpdate{
		Name:               "too-long-origin",
		Currency:           "eur",
		LegacyLabelOrigins: []string{"https://" + strings.Repeat("a", maxLegacyLabelOriginLength) + ".example.com"},
	})
	fieldErrs = nil
	require.ErrorAs(t, err, &fieldErrs)
	assert.Equal(t, legacyLabelOriginsField, fieldErrs[0].Field)
}

func TestGroupService_UpdateGroup_MemberCannotChangeLegacyLabelOrigins(t *testing.T) {
	f := newOwnershipFixture(t)

	_, err := tSvc.Group.UpdateGroup(f.ownerCtx, repo.GroupUpdate{
		Name:               "owner-origins",
		Currency:           "eur",
		LegacyLabelOrigins: []string{"homebox.example.com"},
	})
	require.NoError(t, err)

	_, err = tSvc.Group.UpdateGroup(f.memberCtx, repo.GroupUpdate{
		Name:               "member-origins",
		Currency:           "eur",
		LegacyLabelOrigins: []string{"evil.example.com"},
	})
	assertForbidden(t, err)

	after, err := tRepos.Groups.GroupByID(f.memberCtx, f.group.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{testHomeboxOrigin}, after.LegacyLabelOrigins)
}
