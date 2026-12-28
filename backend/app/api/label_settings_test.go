package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

func TestGroupLabelSettingsEndpointAndLabels(t *testing.T) {
	a, ownerSession := newAuthTestApp(t)
	ctx := context.Background()

	profile, err := a.services.User.GetSelf(ctx, ownerSession.Raw)
	require.NoError(t, err)

	const memberEmail, memberPassword = "label-settings-member@example.com", "correct horse battery staple"
	memberHash, err := hasher.HashPassword(memberPassword)
	require.NoError(t, err)
	_, err = a.repos.Users.Create(ctx, repo.UserCreate{
		Name:           "Label Settings Member",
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

	type labelSettings struct {
		ShowDescription bool `json:"showDescription"`
		ShowTags        bool `json:"showTags"`
		ShowLocation    bool `json:"showLocation"`
	}
	type groupResponse struct {
		Name          string        `json:"name"`
		LabelSettings labelSettings `json:"labelSettings"`
	}
	readGroup := func() groupResponse {
		t.Helper()
		resp := request(http.MethodGet, "/api/v1/groups", ownerSession.Raw, "")
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		var group groupResponse
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &group))
		return group
	}

	initial := readGroup()
	assert.Equal(t, labelSettings{ShowDescription: false, ShowTags: false, ShowLocation: true}, initial.LabelSettings)
	assert.Contains(t, request(http.MethodGet, "/api/v1/groups", ownerSession.Raw, "").Body.String(), `"labelSettings":{"showDescription":false,"showTags":false,"showLocation":true}`)

	updated := request(http.MethodPut, "/api/v1/groups", ownerSession.Raw, `{
		"name": "Label collection",
		"currency": "eur",
		"labelSettings": {"showDescription": true, "showTags": true, "showLocation": false}
	}`)
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	var updatedGroup groupResponse
	require.NoError(t, json.Unmarshal(updated.Body.Bytes(), &updatedGroup))
	assert.Equal(t, labelSettings{ShowDescription: true, ShowTags: true, ShowLocation: false}, updatedGroup.LabelSettings)
	assert.Equal(t, updatedGroup.LabelSettings, readGroup().LabelSettings)

	// An old client that omits labelSettings must not reset saved switches.
	legacy := request(http.MethodPut, "/api/v1/groups", ownerSession.Raw, `{
		"name": "Renamed by old client",
		"currency": "eur"
	}`)
	require.Equal(t, http.StatusOK, legacy.Code, legacy.Body.String())
	assert.Equal(t, labelSettings{ShowDescription: true, ShowTags: true, ShowLocation: false}, readGroup().LabelSettings)

	// Partial labelSettings merges into the stored values.
	partial := request(http.MethodPut, "/api/v1/groups", ownerSession.Raw, `{
		"name": "Partial update",
		"currency": "eur",
		"labelSettings": {"showTags": false}
	}`)
	require.Equal(t, http.StatusOK, partial.Code, partial.Body.String())
	assert.Equal(t, labelSettings{ShowDescription: true, ShowTags: false, ShowLocation: false}, readGroup().LabelSettings)

	forbidden := request(http.MethodPut, "/api/v1/groups", memberSession.Raw, `{
		"name": "Member edit",
		"currency": "eur",
		"labelSettings": {"showDescription": false, "showTags": true, "showLocation": true}
	}`)
	require.Equal(t, http.StatusForbidden, forbidden.Code, forbidden.Body.String())
	assert.Equal(t, labelSettings{ShowDescription: true, ShowTags: false, ShowLocation: false}, readGroup().LabelSettings)

	// Snapshot carries the same collection label settings for offline printing.
	snapshotResp := offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(profile.DefaultGroupID), ownerSession.Raw, nil)
	require.Equal(t, http.StatusOK, snapshotResp.Code, snapshotResp.Body.String())
	var snapshot repo.OfflineCollectionSnapshot
	require.NoError(t, json.Unmarshal(snapshotResp.Body.Bytes(), &snapshot))
	assert.Equal(t, repo.LabelSettings{ShowDescription: true, ShowTags: false, ShowLocation: false}, snapshot.Collection.LabelSettings)

	// Seed an item, a location with tags and an asset id for label endpoints.
	locationType, err := a.repos.EntityTypes.GetDefault(ctx, profile.DefaultGroupID, true)
	require.NoError(t, err)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, profile.DefaultGroupID, false)
	require.NoError(t, err)
	tagZeta, err := a.repos.Tags.Create(ctx, profile.DefaultGroupID, repo.TagCreate{Name: "Zeta"})
	require.NoError(t, err)
	tagAlpha, err := a.repos.Tags.Create(ctx, profile.DefaultGroupID, repo.TagCreate{Name: "Alpha"})
	require.NoError(t, err)
	location, err := a.repos.Entities.Create(ctx, profile.DefaultGroupID, repo.EntityCreate{
		Name:         "Attic",
		Description:  "Top floor",
		EntityTypeID: locationType.ID,
		TagIDs:       []uuid.UUID{tagZeta.ID, tagAlpha.ID},
	})
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, profile.DefaultGroupID, repo.EntityCreate{
		Name:         "Cordless drill",
		Description:  "18 V brushless",
		EntityTypeID: itemType.ID,
		ParentID:     location.ID,
		TagIDs:       []uuid.UUID{tagZeta.ID, tagAlpha.ID},
		AssetID:      repo.AssetID(7),
	})
	require.NoError(t, err)

	// Enable all sections and verify structured content reaches the external
	// label service alongside the legacy query parameters.
	allOn := request(http.MethodPut, "/api/v1/groups", ownerSession.Raw, `{
		"name": "Label collection",
		"currency": "eur",
		"labelSettings": {"showDescription": true, "showTags": true, "showLocation": true}
	}`)
	require.Equal(t, http.StatusOK, allOn.Code, allOn.Body.String())

	var captured url.Values
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = r.URL.Query()
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("external-label"))
	}))
	defer service.Close()
	serviceURL := service.URL
	labelConfig := config.LabelMakerConf{
		Width:           526,
		Height:          200,
		Margin:          32,
		Padding:         32,
		FontSize:        32,
		DynamicLength:   true,
		LabelServiceUrl: &serviceURL,
	}
	a.conf.LabelMaker = labelConfig
	router = newRouterForTest(a)

	itemLabel := request(http.MethodGet, "/api/v1/labelmaker/item/"+item.ID.String(), ownerSession.Raw, "")
	require.Equal(t, http.StatusOK, itemLabel.Code, itemLabel.Body.String())
	assert.Equal(t, "Cordless drill", captured.Get("TitleText"))
	assert.Equal(t, "\nLocation: Attic", captured.Get("DescriptionText"))
	assert.Equal(t, "true", captured.Get("ShowDescription"))
	assert.Equal(t, "true", captured.Get("ShowTags"))
	assert.Equal(t, "true", captured.Get("ShowLocation"))
	assert.Equal(t, "18 V brushless", captured.Get("Description"))
	assert.Equal(t, "Alpha,Zeta", captured.Get("Tags"))
	assert.Equal(t, "Attic", captured.Get("Location"))

	assetLabel := request(http.MethodGet, "/api/v1/labelmaker/asset/000-007", ownerSession.Raw, "")
	require.Equal(t, http.StatusOK, assetLabel.Code, assetLabel.Body.String())
	assert.Equal(t, "000-007", captured.Get("TitleText"))
	assert.Equal(t, "Cordless drill\nLocation: Attic", captured.Get("DescriptionText"))
	assert.Equal(t, "18 V brushless", captured.Get("Description"))
	assert.Equal(t, "Alpha,Zeta", captured.Get("Tags"))
	assert.Equal(t, "Attic", captured.Get("Location"))

	locationLabel := request(http.MethodGet, "/api/v1/labelmaker/location/"+location.ID.String(), ownerSession.Raw, "")
	require.Equal(t, http.StatusOK, locationLabel.Code, locationLabel.Body.String())
	assert.Equal(t, "Attic", captured.Get("TitleText"))
	assert.Equal(t, "Homebox Location", captured.Get("DescriptionText"))
	assert.Equal(t, "false", captured.Get("ShowLocation"))
	assert.Equal(t, "Top floor", captured.Get("Description"))
	assert.Equal(t, "Alpha,Zeta", captured.Get("Tags"))
	assert.Empty(t, captured.Get("Location"))

	// Built-in rendering changes when each enabled section is toggled.
	a.conf.LabelMaker = labelConfig
	a.conf.LabelMaker.LabelServiceUrl = nil
	router = newRouterForTest(a)
	renderItem := func(settings string) []byte {
		t.Helper()
		resp := request(http.MethodPut, "/api/v1/groups", ownerSession.Raw, `{"name":"Label collection","currency":"eur","labelSettings":`+settings+`}`)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		label := request(http.MethodGet, "/api/v1/labelmaker/item/"+item.ID.String(), ownerSession.Raw, "")
		require.Equal(t, http.StatusOK, label.Code, label.Body.String())
		require.Contains(t, label.Header().Get("Content-Type"), "image/png")
		return label.Body.Bytes()
	}
	base := renderItem(`{"showDescription":false,"showTags":false,"showLocation":false}`)
	assert.NotEqual(t, base, renderItem(`{"showDescription":true,"showTags":false,"showLocation":false}`), "description affects rendered label")
	assert.NotEqual(t, base, renderItem(`{"showDescription":false,"showTags":true,"showLocation":false}`), "tags affect rendered label")
	assert.NotEqual(t, base, renderItem(`{"showDescription":false,"showTags":false,"showLocation":true}`), "location affects rendered label")

	renderLocation := func(showLocation bool) []byte {
		t.Helper()
		settings := `{"showDescription":false,"showTags":false,"showLocation":false}`
		if showLocation {
			settings = `{"showDescription":false,"showTags":false,"showLocation":true}`
		}
		resp := request(http.MethodPut, "/api/v1/groups", ownerSession.Raw, `{"name":"Label collection","currency":"eur","labelSettings":`+settings+`}`)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		label := request(http.MethodGet, "/api/v1/labelmaker/location/"+location.ID.String(), ownerSession.Raw, "")
		require.Equal(t, http.StatusOK, label.Code, label.Body.String())
		return label.Body.Bytes()
	}
	assert.Equal(t, renderLocation(true), renderLocation(false), "a location label never renders a storage-location line")
}
