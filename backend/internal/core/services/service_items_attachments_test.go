package services

import (
	"context"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

func attachmentHistoryChangeByKey(t *testing.T, payload map[string]any, key string) map[string]any {
	t.Helper()
	changes, ok := payload["changes"].([]any)
	require.True(t, ok)
	for _, raw := range changes {
		change := raw.(map[string]any)
		if change["key"] == key {
			return change
		}
	}
	t.Fatalf("change %q not found in %#v", key, payload)
	return nil
}

func TestEntityService_AddAttachment(t *testing.T) {
	temp := os.TempDir()

	svc := &EntityService{
		repo:     tRepos,
		filepath: temp,
	}

	loc, err := tRepos.Entities.CreateContainer(context.Background(), tGroup.ID, repo.EntityCreate{
		Name: "test",
	})
	require.NoError(t, err)
	assert.NotNil(t, loc)

	itmC := repo.EntityCreate{
		Name:        fk.Str(10),
		Description: fk.Str(10),
		ParentID:    loc.ID,
	}

	itm, err := svc.repo.Entities.Create(context.Background(), tGroup.ID, itmC)
	require.NoError(t, err)
	assert.NotNil(t, itm)
	t.Cleanup(func() {
		err := svc.repo.Entities.Delete(context.Background(), itm.ID)
		require.NoError(t, err)
	})

	contents := fk.Str(1000)
	reader := strings.NewReader(contents)

	// Setup
	afterAttachment, err := svc.AttachmentAdd(tCtx, itm.ID, "testfile.txt", "attachment", false, reader)
	require.NoError(t, err)
	assert.NotNil(t, afterAttachment)

	// Check that the file exists
	storedPath := afterAttachment.Attachments[0].Path

	// path should now be relative: {group}/{documents}
	assert.Equal(t, path.Join(tGroup.ID.String(), "documents"), path.Dir(storedPath))

	// Check that the file contents are correct
	bts, err := os.ReadFile(path.Join(os.TempDir(), storedPath))
	require.NoError(t, err)
	assert.Equal(t, contents, string(bts))
}

func TestEntityService_AttachmentUpdateHistorySingleRevision(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "attachment-update-history-"+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	itemType, err := tRepos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	item, err := tRepos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "Attachment update item", EntityTypeID: itemType.ID,
	})
	require.NoError(t, err)

	user, err := tRepos.Users.GetOneID(ctx, tUser.ID)
	require.NoError(t, err)
	svc := &EntityService{repo: tRepos}
	actorCtx := repo.WithHistoryActor(ctx, repo.HistoryActor{
		UserID: &user.ID,
		Name:   user.Name,
		Kind:   repo.HistoryActorUser,
		Source: repo.HistorySourceWeb,
	})
	serviceCtx := Context{
		Context: actorCtx,
		GID:     group.ID,
		UID:     user.ID,
		User:    &user,
	}

	first, err := tRepos.Attachments.Create(actorCtx, item.ID, repo.ItemCreateAttachment{
		Title: "First", Content: strings.NewReader("first photo"),
	}, "photo", true)
	require.NoError(t, err)
	second, err := tRepos.Attachments.Create(actorCtx, item.ID, repo.ItemCreateAttachment{
		Title: "Second", Content: strings.NewReader("second photo"),
	}, "photo", false)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = tRepos.Attachments.Delete(context.Background(), group.ID, first.ID)
		_ = tRepos.Attachments.Delete(context.Background(), group.ID, second.ID)
	})

	_, err = svc.AttachmentUpdate(serviceCtx, group.ID, item.ID, &repo.ItemAttachmentUpdate{
		ID:      second.ID,
		Type:    "photo",
		Title:   "Second renamed",
		Primary: true,
	})
	require.NoError(t, err)

	page, err := tRepos.Entities.ListEntityHistory(ctx, group.ID, item.ID, repo.EntityHistoryQuery{})
	require.NoError(t, err)
	require.Len(t, page.Items, 4, "item creation, two attachment creations and one combined update event")
	event := page.Items[0]
	assert.Equal(t, repo.HistorySourceWeb, event.Source)
	assert.Equal(t, repo.HistoryActorUser, event.Actor.Kind)
	changes, ok := event.Payload["changes"].([]any)
	require.True(t, ok)
	require.Len(t, changes, 2, "type/title/primary update and primary switch share one event")
	secondChange := attachmentHistoryChangeByKey(t, event.Payload, "attachment:"+second.ID.String())
	assert.Equal(t, "Second renamed", secondChange["label"])
	assert.Equal(t, "Second renamed", secondChange["new"].(map[string]any)["title"])
	firstChange := attachmentHistoryChangeByKey(t, event.Payload, "attachment:"+first.ID.String())
	assert.Equal(t, true, firstChange["old"].(map[string]any)["primary"])
	assert.Equal(t, false, firstChange["new"].(map[string]any)["primary"])
}

func TestEntityService_AddAttachment_InvalidStorage(t *testing.T) {
	// Create a service with an invalid storage path to simulate the issue
	svc := &EntityService{
		repo:     tRepos,
		filepath: "/nonexistent/path/that/should/not/exist",
	}

	// Create a temporary repo with invalid storage config
	invalidRepos := repo.New(tClient, tbus, config.Storage{
		PrefixPath: "/",
		ConnString: "file:///nonexistent/directory/that/does/not/exist",
	}, "mem://{{ .Topic }}", config.Thumbnail{
		Enabled: false,
		Width:   0,
		Height:  0,
	}, nil)

	svc.repo = invalidRepos

	loc, err := invalidRepos.Entities.CreateContainer(context.Background(), tGroup.ID, repo.EntityCreate{
		Name: "test-invalid",
	})
	require.NoError(t, err)
	assert.NotNil(t, loc)

	itmC := repo.EntityCreate{
		Name:        fk.Str(10),
		Description: fk.Str(10),
		ParentID:    loc.ID,
	}

	itm, err := invalidRepos.Entities.Create(context.Background(), tGroup.ID, itmC)
	require.NoError(t, err)
	assert.NotNil(t, itm)
	t.Cleanup(func() {
		err := invalidRepos.Entities.Delete(context.Background(), itm.ID)
		require.NoError(t, err)
	})

	contents := fk.Str(1000)
	reader := strings.NewReader(contents)

	// Attempt to add attachment with invalid storage - should return an error
	_, err = svc.AttachmentAdd(tCtx, itm.ID, "testfile.txt", "attachment", false, reader)

	// This should return an error now (after the fix)
	assert.Error(t, err, "AttachmentAdd should return an error when storage is invalid")
}
