package repo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

func nowDate() types.Date {
	return types.DateFromTime(time.Now())
}

// makeForeignGroup creates a second tenant group with its own item entity type
// and tag, returning the group ID, a tag ID, and an entity type ID that all
// belong to that foreign group. Callers use these IDs to assert that the
// primary tGroup write paths refuse to attach foreign-tenant references.
func makeForeignGroup(t *testing.T) (gid uuid.UUID, foreignTagID uuid.UUID, foreignTypeID uuid.UUID) {
	t.Helper()
	ctx := context.Background()

	other, err := tRepos.Groups.GroupCreate(ctx, "authz-foreign-"+uuid.NewString(), uuid.Nil)
	require.NoError(t, err)

	otherType, err := tRepos.EntityTypes.GetDefault(ctx, other.ID, false)
	require.NoError(t, err)

	otherTag, err := tRepos.Tags.Create(ctx, other.ID, TagCreate{Name: "foreign-tag-" + uuid.NewString()})
	require.NoError(t, err)

	return other.ID, otherTag.ID, otherType.ID
}

func Test_EntityCreate_RejectsForeignParent(t *testing.T) {
	itemET := useItemEntityType(t)

	foreignGID, _, foreignTypeID := makeForeignGroup(t)
	foreignParent, err := tRepos.Entities.Create(context.Background(), foreignGID, EntityCreate{
		Name:         "foreign-parent",
		EntityTypeID: foreignTypeID,
	})
	require.NoError(t, err)

	_, err = tRepos.Entities.Create(context.Background(), tGroup.ID, EntityCreate{
		Name:         "victim",
		EntityTypeID: itemET.ID,
		ParentID:     foreignParent.ID,
	})
	require.Error(t, err)
	assert.True(t, ent.IsNotFound(err), "expected NotFound for cross-group ParentID, got %T: %v", err, err)
}

func Test_EntityCreate_RejectsForeignEntityType(t *testing.T) {
	_, _, foreignTypeID := makeForeignGroup(t)

	_, err := tRepos.Entities.Create(context.Background(), tGroup.ID, EntityCreate{
		Name:         "victim",
		EntityTypeID: foreignTypeID,
	})
	require.Error(t, err)
	assert.True(t, ent.IsNotFound(err), "expected NotFound for cross-group EntityTypeID, got %T: %v", err, err)
}

func Test_EntityCreate_RejectsForeignTag(t *testing.T) {
	itemET := useItemEntityType(t)
	_, foreignTagID, _ := makeForeignGroup(t)

	_, err := tRepos.Entities.Create(context.Background(), tGroup.ID, EntityCreate{
		Name:         "victim",
		EntityTypeID: itemET.ID,
		TagIDs:       []uuid.UUID{foreignTagID},
	})
	require.Error(t, err)
	assert.True(t, ent.IsNotFound(err), "expected NotFound for cross-group TagIDs, got %T: %v", err, err)
}

func Test_EntityPatch_RejectsForeignTag(t *testing.T) {
	itemET := useItemEntityType(t)
	_, foreignTagID, _ := makeForeignGroup(t)

	// Create a victim entity inside tGroup first.
	victim, err := tRepos.Entities.Create(context.Background(), tGroup.ID, EntityCreate{
		Name:         "victim-patch",
		EntityTypeID: itemET.ID,
	})
	require.NoError(t, err)

	err = tRepos.Entities.Patch(context.Background(), tGroup.ID, victim.ID, EntityPatch{
		TagIDs: []uuid.UUID{foreignTagID},
	})
	require.Error(t, err)
	assert.True(t, ent.IsNotFound(err), "expected NotFound for cross-group tag in Patch, got %T: %v", err, err)
}

func Test_MaintEntryCreate_RejectsForeignItem(t *testing.T) {
	itemET := useItemEntityType(t)
	foreignGID, _, _ := makeForeignGroup(t)
	foreignType, err := tRepos.EntityTypes.GetDefault(context.Background(), foreignGID, false)
	require.NoError(t, err)

	foreignItem, err := tRepos.Entities.Create(context.Background(), foreignGID, EntityCreate{
		Name:         "foreign-item",
		EntityTypeID: foreignType.ID,
	})
	require.NoError(t, err)

	// Caller is in tGroup but supplies a foreign item ID — must be rejected
	// before any maintenance row is written against B's item.
	_, err = tRepos.MaintEntry.Create(context.Background(), tGroup.ID, foreignItem.ID, MaintenanceEntryCreate{
		CompletedDate: nowDate(),
		Name:          "should-be-rejected",
	})
	require.Error(t, err)
	assert.True(t, ent.IsNotFound(err), "expected NotFound for cross-group MaintEntry.Create, got %T: %v", err, err)

	// Confirm the legitimate tGroup item path still works.
	ownItem, err := tRepos.Entities.Create(context.Background(), tGroup.ID, EntityCreate{
		Name:         "own-item",
		EntityTypeID: itemET.ID,
	})
	require.NoError(t, err)
	_, err = tRepos.MaintEntry.Create(context.Background(), tGroup.ID, ownItem.ID, MaintenanceEntryCreate{
		CompletedDate: nowDate(),
		Name:          "legit",
	})
	require.NoError(t, err)
}

func Test_EntityTemplateCreate_RejectsForeignDefaultLocation(t *testing.T) {
	foreignGID, _, _ := makeForeignGroup(t)
	foreignContainerType, err := tRepos.EntityTypes.GetDefault(context.Background(), foreignGID, true)
	require.NoError(t, err)
	foreignLoc, err := tRepos.Entities.Create(context.Background(), foreignGID, EntityCreate{
		Name:         "foreign-loc",
		EntityTypeID: foreignContainerType.ID,
	})
	require.NoError(t, err)

	_, err = tRepos.EntityTemplates.Create(context.Background(), tGroup.ID, EntityTemplateCreate{
		Name:              "victim-template",
		DefaultLocationID: foreignLoc.ID,
	})
	require.Error(t, err)
	assert.True(t, ent.IsNotFound(err), "expected NotFound for cross-group DefaultLocationID, got %T: %v", err, err)
}

func Test_EntityTypeUpdate_RejectsForeignIDLikeMissingID(t *testing.T) {
	ctx := context.Background()
	foreignGID, _, _ := makeForeignGroup(t)

	foreignType, err := tRepos.EntityTypes.Create(ctx, foreignGID, EntityTypeCreate{
		Name:       "foreign-secret-type-" + uuid.NewString(),
		IsLocation: false,
	})
	require.NoError(t, err)

	t.Run("foreign id is not found and does not leak a response", func(t *testing.T) {
		out, err := tRepos.EntityTypes.Update(ctx, tGroup.ID, EntityTypeUpdate{
			ID:   foreignType.ID,
			Name: "attacker-renamed",
		})
		require.Error(t, err)
		assert.True(t, ent.IsNotFound(err), "expected NotFound for cross-group EntityTypeID, got %T: %v", err, err)
		assert.Equal(t, uuid.Nil, out.ID, "no entity type should be returned to the caller")

		// The group-scoped update must not have modified the foreign row.
		types, err := tRepos.EntityTypes.GetAll(ctx, foreignGID)
		require.NoError(t, err)
		found := false
		for _, et := range types {
			if et.ID == foreignType.ID {
				found = true
				assert.Equal(t, foreignType.Name, et.Name)
			}
		}
		assert.True(t, found, "foreign entity type should still exist")
	})

	t.Run("missing id is not found", func(t *testing.T) {
		out, err := tRepos.EntityTypes.Update(ctx, tGroup.ID, EntityTypeUpdate{
			ID:   uuid.New(),
			Name: "does-not-exist",
		})
		require.Error(t, err)
		assert.True(t, ent.IsNotFound(err), "expected NotFound for a missing EntityTypeID, got %T: %v", err, err)
		assert.Equal(t, uuid.Nil, out.ID)
	})

	t.Run("own id still updates", func(t *testing.T) {
		own, err := tRepos.EntityTypes.Create(ctx, tGroup.ID, EntityTypeCreate{
			Name:       "local-type-" + uuid.NewString(),
			IsLocation: false,
		})
		require.NoError(t, err)

		out, err := tRepos.EntityTypes.Update(ctx, tGroup.ID, EntityTypeUpdate{
			ID:   own.ID,
			Name: "local-type-renamed",
		})
		require.NoError(t, err)
		assert.Equal(t, own.ID, out.ID)
		assert.Equal(t, "local-type-renamed", out.Name)
	})
}

func Test_EntityTemplateCreate_RejectsForeignDefaultTag(t *testing.T) {
	_, foreignTagID, _ := makeForeignGroup(t)

	out, err := tRepos.EntityTemplates.Create(context.Background(), tGroup.ID, EntityTemplateCreate{
		Name:          "template-with-foreign-tag",
		DefaultTagIDs: &[]uuid.UUID{foreignTagID},
	})
	require.Error(t, err)
	assert.True(t, ent.IsNotFound(err), "expected NotFound for cross-group DefaultTagIDs, got %T: %v", err, err)
	assert.Equal(t, uuid.Nil, out.ID)
	assert.Empty(t, out.DefaultTags)
}

func Test_EntityTemplateUpdate_RejectsForeignDefaultTagAndKeepsLocal(t *testing.T) {
	ctx := context.Background()
	localTag := useTags(t, 1)[0]
	_, foreignTagID, _ := makeForeignGroup(t)

	created, err := tRepos.EntityTemplates.Create(ctx, tGroup.ID, EntityTemplateCreate{
		Name:          "template-with-local-tag",
		DefaultTagIDs: &[]uuid.UUID{localTag.ID},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = tRepos.EntityTemplates.Delete(context.Background(), tGroup.ID, created.ID) })
	require.Len(t, created.DefaultTags, 1)

	out, err := tRepos.EntityTemplates.Update(ctx, tGroup.ID, EntityTemplateUpdate{
		ID:            created.ID,
		Name:          created.Name,
		DefaultTagIDs: &[]uuid.UUID{foreignTagID},
	})
	require.Error(t, err)
	assert.True(t, ent.IsNotFound(err), "expected NotFound for cross-group DefaultTagIDs, got %T: %v", err, err)
	assert.Equal(t, uuid.Nil, out.ID)

	after, err := tRepos.EntityTemplates.GetOne(ctx, tGroup.ID, created.ID)
	require.NoError(t, err)
	require.Len(t, after.DefaultTags, 1)
	assert.Equal(t, localTag.ID, after.DefaultTags[0].ID, "local default tag must be retained")

	// A mixed local/foreign list is rejected as a whole.
	_, err = tRepos.EntityTemplates.Update(ctx, tGroup.ID, EntityTemplateUpdate{
		ID:            created.ID,
		Name:          created.Name,
		DefaultTagIDs: &[]uuid.UUID{localTag.ID, foreignTagID},
	})
	require.Error(t, err)
	assert.True(t, ent.IsNotFound(err), "expected NotFound for mixed local/foreign DefaultTagIDs, got %T: %v", err, err)

	// The local-only path still works.
	out, err = tRepos.EntityTemplates.Update(ctx, tGroup.ID, EntityTemplateUpdate{
		ID:            created.ID,
		Name:          "template-renamed",
		DefaultTagIDs: &[]uuid.UUID{localTag.ID},
	})
	require.NoError(t, err)
	require.Len(t, out.DefaultTags, 1)
	assert.Equal(t, localTag.ID, out.DefaultTags[0].ID)
}

func Test_EntityTemplateRead_FiltersForeignDefaultsFromExistingRows(t *testing.T) {
	ctx := context.Background()
	localTag := useTags(t, 1)[0]
	foreignGID, foreignTagID, _ := makeForeignGroup(t)
	locationType, err := tRepos.EntityTypes.GetDefault(ctx, foreignGID, true)
	require.NoError(t, err)
	location, err := tRepos.Entities.Create(ctx, foreignGID, EntityCreate{
		Name:         "foreign-template-location",
		EntityTypeID: locationType.ID,
	})
	require.NoError(t, err)

	// Seed an older row with references the current write paths reject.
	legacy, err := tClient.EntityTemplate.Create().
		SetName("legacy-template-" + uuid.NewString()).
		SetGroupID(tGroup.ID).
		SetLocationID(location.ID).
		SetDefaultTagIds([]uuid.UUID{localTag.ID, foreignTagID}).
		Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tRepos.EntityTemplates.Delete(context.Background(), tGroup.ID, legacy.ID) })

	got, err := tRepos.EntityTemplates.GetOne(ctx, tGroup.ID, legacy.ID)
	require.NoError(t, err)
	require.Len(t, got.DefaultTags, 1, "only tags from the template's group may be returned")
	assert.Equal(t, localTag.ID, got.DefaultTags[0].ID)
	assert.Nil(t, got.DefaultLocation)
}

func Test_EntityTypeRead_FiltersForeignDefaultTemplateFromExistingRows(t *testing.T) {
	ctx := context.Background()
	foreignGID, _, _ := makeForeignGroup(t)
	foreignTemplate, err := tRepos.EntityTemplates.Create(ctx, foreignGID, EntityTemplateCreate{Name: "foreign-template"})
	require.NoError(t, err)
	legacy, err := tClient.EntityType.Create().
		SetName("legacy-type-" + uuid.NewString()).
		SetGroupID(tGroup.ID).
		SetDefaultTemplateID(foreignTemplate.ID).
		Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tRepos.EntityTypes.Delete(context.Background(), tGroup.ID, legacy.ID) })

	types, err := tRepos.EntityTypes.GetAll(ctx, tGroup.ID)
	require.NoError(t, err)
	for _, typ := range types {
		if typ.ID == legacy.ID {
			assert.Nil(t, typ.DefaultTemplate)
			assert.Nil(t, typ.DefaultTemplateID)
			return
		}
	}
	t.Fatal("the entity type itself must remain visible in its collection")
}
