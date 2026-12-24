package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

func TestGroupLegacyLabelOriginsEndpoint(t *testing.T) {
	a, ownerSession := newAuthTestApp(t)
	ctx := context.Background()

	profile, err := a.services.User.GetSelf(ctx, ownerSession.Raw)
	require.NoError(t, err)

	const memberEmail, memberPassword = "legacy-origins-member@example.com", "correct horse battery staple"
	memberHash, err := hasher.HashPassword(memberPassword)
	require.NoError(t, err)
	_, err = a.repos.Users.Create(ctx, repo.UserCreate{
		Name:           "Legacy Origins Member",
		Email:          memberEmail,
		Password:       &memberHash,
		DefaultGroupID: profile.DefaultGroupID,
		IsOwner:        false,
	})
	require.NoError(t, err)
	memberSession, err := a.services.User.Login(ctx, memberEmail, memberPassword, false)
	require.NoError(t, err)
	_, err = a.db.UserGroup.Update().
		Where(
			usergroup.UserID(profile.ID),
			usergroup.GroupID(profile.DefaultGroupID),
		).
		SetRole(usergroup.RoleOwner).
		Save(ctx)
	require.NoError(t, err)

	router := newRouterForTest(a)
	request := func(method, path, token, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Tenant", profile.DefaultGroupID.String())
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	type groupResponse struct {
		Name               string   `json:"name"`
		LegacyLabelOrigins []string `json:"legacyLabelOrigins"`
	}

	initial := request(http.MethodGet, "/api/v1/groups", ownerSession.Raw, "")
	require.Equal(t, http.StatusOK, initial.Code, initial.Body.String())
	var initialGroup groupResponse
	require.NoError(t, json.Unmarshal(initial.Body.Bytes(), &initialGroup))
	require.NotNil(t, initialGroup.LegacyLabelOrigins)
	assert.Empty(t, initialGroup.LegacyLabelOrigins)
	assert.Contains(t, initial.Body.String(), `"legacyLabelOrigins":[]`)

	updated := request(http.MethodPut, "/api/v1/groups", ownerSession.Raw, `{
		"name": "Origins collection",
		"currency": "eur",
		"legacyLabelOrigins": ["homebox.example.com", "http://localhost:7745", "homebox.example.com"]
	}`)
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	var updatedGroup groupResponse
	require.NoError(t, json.Unmarshal(updated.Body.Bytes(), &updatedGroup))
	assert.Equal(t, []string{"https://homebox.example.com", "http://localhost:7745"}, updatedGroup.LegacyLabelOrigins)

	fetched := request(http.MethodGet, "/api/v1/groups", ownerSession.Raw, "")
	require.Equal(t, http.StatusOK, fetched.Code, fetched.Body.String())
	var fetchedGroup groupResponse
	require.NoError(t, json.Unmarshal(fetched.Body.Bytes(), &fetchedGroup))
	assert.Equal(t, updatedGroup.LegacyLabelOrigins, fetchedGroup.LegacyLabelOrigins)

	listed := request(http.MethodGet, "/api/v1/groups/all", ownerSession.Raw, "")
	require.Equal(t, http.StatusOK, listed.Code, listed.Body.String())
	var list []groupResponse
	require.NoError(t, json.Unmarshal(listed.Body.Bytes(), &list))
	require.Len(t, list, 1)
	assert.Equal(t, updatedGroup.LegacyLabelOrigins, list[0].LegacyLabelOrigins)

	for _, origin := range []string{
		"https://homebox.example.com/path",
		"https://homebox.example.com?query=1",
		"https://homebox.example.com#fragment",
	} {
		invalid := request(http.MethodPut, "/api/v1/groups", ownerSession.Raw, `{
			"name": "Invalid origins",
			"currency": "eur",
			"legacyLabelOrigins": ["`+origin+`"]
		}`)
		require.Equal(t, http.StatusUnprocessableEntity, invalid.Code, "%s: %s", origin, invalid.Body.String())
		var errorBody struct {
			Fields map[string]string `json:"fields"`
		}
		require.NoError(t, json.Unmarshal(invalid.Body.Bytes(), &errorBody))
		assert.NotEmpty(t, errorBody.Fields["legacyLabelOrigins"], "validation must name the field for %s", origin)
	}

	forbidden := request(http.MethodPut, "/api/v1/groups", memberSession.Raw, `{
		"name": "Member origins",
		"currency": "eur",
		"legacyLabelOrigins": ["evil.example.com"]
	}`)
	require.Equal(t, http.StatusForbidden, forbidden.Code, forbidden.Body.String())

	after := request(http.MethodGet, "/api/v1/groups", ownerSession.Raw, "")
	require.Equal(t, http.StatusOK, after.Code, after.Body.String())
	var afterGroup groupResponse
	require.NoError(t, json.Unmarshal(after.Body.Bytes(), &afterGroup))
	assert.Equal(t, "Origins collection", afterGroup.Name)
	assert.Equal(t, updatedGroup.LegacyLabelOrigins, afterGroup.LegacyLabelOrigins)
}
