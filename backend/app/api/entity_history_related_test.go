package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

func TestEntityHistoryHTTPAttachmentDeleteAndMaintenanceActor(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	gid := profile.DefaultGroupID
	itemID := createHistoryEntityHTTP(t, router, session.Raw, uuid.Nil, "Related history HTTP item")

	att, err := a.repos.Attachments.Create(ctx, itemID, repo.ItemCreateAttachment{
		Title: "Delete me", Content: strings.NewReader("attachment bytes"),
	}, attachment.TypeAttachment, false)
	require.NoError(t, err)
	attachmentPath := fmt.Sprintf("/api/v1/entities/%s/attachments/%s", itemID, att.ID)
	entityHistoryHTTP(t, router, http.MethodDelete, attachmentPath, session.Raw, uuid.Nil, "", http.StatusNoContent)

	history := decodeEntityHistory(t, entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(itemID), session.Raw, uuid.Nil, "", http.StatusOK))
	require.NotEmpty(t, history.Items)
	event := history.Items[0]
	assert.Equal(t, repo.HistoryKindUpdated, event.Kind)
	assert.Equal(t, repo.HistorySourceWeb, event.Source)
	assert.Equal(t, repo.HistoryActorUser, event.Actor.Kind)
	assert.Equal(t, profile.Name, event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, profile.ID, *event.Actor.ID)
	change := historyChange(t, event.Payload, "attachment:"+att.ID.String())
	require.NotNil(t, change)
	assert.Equal(t, "Delete me", change["label"])
	assert.Nil(t, change["new"])

	entry, err := a.repos.MaintEntry.Create(ctx, gid, itemID, repo.MaintenanceEntryCreate{
		CompletedDate: types.DateFromString("2026-12-30"),
		Name:          "Old maintenance",
		Description:   "desc",
		Cost:          10,
	})
	require.NoError(t, err)
	updatePath := "/api/v1/maintenance/" + entry.ID.String()
	entityHistoryHTTP(t, router, http.MethodPut, updatePath, session.Raw, uuid.Nil,
		`{"completedDate":"2026-12-30","scheduledDate":"","name":"HTTP maintenance","description":"desc","cost":"12.5"}`,
		http.StatusOK)
	history = decodeEntityHistory(t, entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(itemID), session.Raw, uuid.Nil, "", http.StatusOK))
	event = history.Items[0]
	assert.Equal(t, repo.HistorySourceWeb, event.Source)
	assert.Equal(t, repo.HistoryActorUser, event.Actor.Kind)
	assert.Equal(t, profile.Name, event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, profile.ID, *event.Actor.ID)
	change = historyChange(t, event.Payload, "maintenance:"+entry.ID.String())
	require.NotNil(t, change)
	assert.Equal(t, "HTTP maintenance", change["label"])
	assert.Equal(t, "Old maintenance", change["old"].(map[string]any)["name"])
	assert.Equal(t, "HTTP maintenance", change["new"].(map[string]any)["name"])

	entityHistoryHTTP(t, router, http.MethodDelete, updatePath, session.Raw, uuid.Nil, "", http.StatusNoContent)
	history = decodeEntityHistory(t, entityHistoryHTTP(t, router, http.MethodGet, entityHistoryPath(itemID), session.Raw, uuid.Nil, "", http.StatusOK))
	event = history.Items[0]
	assert.Equal(t, repo.HistorySourceWeb, event.Source)
	assert.Equal(t, repo.HistoryActorUser, event.Actor.Kind)
	assert.Equal(t, profile.Name, event.Actor.Name)
	require.NotNil(t, event.Actor.ID)
	assert.Equal(t, profile.ID, *event.Actor.ID)
	change = historyChange(t, event.Payload, "maintenance:"+entry.ID.String())
	require.NotNil(t, change)
	assert.Equal(t, "HTTP maintenance", change["label"])
	assert.Nil(t, change["new"])
}
