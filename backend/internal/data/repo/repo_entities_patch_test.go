package repo

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

func TestEntityRepository_Patch_PartialScalarFieldsPreserveOthers(t *testing.T) {
	ctx := context.Background()
	e := useEntities(t, 1)[0]

	tag, err := tRepos.Tags.Create(ctx, tGroup.ID, TagCreate{Name: "patch-preserve-" + fk.Str(6)})
	require.NoError(t, err)

	seeded, err := tRepos.Entities.UpdateByGroup(ctx, tGroup.ID, EntityUpdate{
		ID:           e.ID,
		Name:         "Original Name",
		Description:  "Original Description",
		Notes:        "Original Notes",
		Manufacturer: "Original Maker",
		SerialNumber: "SN-1",
		ModelNumber:  "MN-1",
		Quantity:     3,
		Archived:     true,
		TagIDs:       []uuid.UUID{tag.ID},
		EntityTypeID: e.EntityType.ID,
	})
	require.NoError(t, err)
	require.True(t, seeded.Archived)

	name := "Updated Name"
	err = tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{Name: &name})
	require.NoError(t, err)

	got, err := tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	assert.Equal(t, "Updated Name", got.Name)
	assert.Equal(t, "Original Description", got.Description)
	assert.Equal(t, "Original Notes", got.Notes)
	assert.Equal(t, "Original Maker", got.Manufacturer)
	assert.Equal(t, "SN-1", got.SerialNumber)
	assert.Equal(t, "MN-1", got.ModelNumber)
	assert.InDelta(t, 3, got.Quantity, 0.000001)
	assert.True(t, got.Archived)
	require.Len(t, got.Tags, 1)
	assert.Equal(t, tag.ID, got.Tags[0].ID)

	description := ""
	notes := ""
	manufacturer := ""
	archived := false
	err = tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{
		Description:  &description,
		Notes:        &notes,
		Manufacturer: &manufacturer,
		Archived:     &archived,
	})
	require.NoError(t, err)

	got, err = tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	assert.Equal(t, "Updated Name", got.Name)
	assert.Empty(t, got.Description)
	assert.Empty(t, got.Notes)
	assert.Empty(t, got.Manufacturer)
	assert.False(t, got.Archived)
	assert.InDelta(t, 3, got.Quantity, 0.000001)
	require.Len(t, got.Tags, 1)
	assert.Equal(t, tag.ID, got.Tags[0].ID)
}

func TestEntityRepository_Patch_ValidatesCardFields(t *testing.T) {
	ctx := context.Background()
	e := useEntities(t, 1)[0]
	original, err := tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)

	emptyName := ""
	err = tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{Name: &emptyName})
	require.Error(t, err)
	assert.True(t, validate.IsFieldError(err), "expected field validation error, got %T: %v", err, err)

	tooLong := strings.Repeat("x", 1001)
	tooLongManufacturer := strings.Repeat("x", 256)
	for name, patch := range map[string]EntityPatch{
		offlineMaintenanceFieldDescription: {Description: &tooLong},
		"notes":                            {Notes: &tooLong},
		"manufacturer":                     {Manufacturer: &tooLongManufacturer},
	} {
		t.Run(name, func(t *testing.T) {
			err := tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, patch)
			require.Error(t, err)
			assert.True(t, validate.IsFieldError(err), "expected field validation error, got %T: %v", err, err)
		})
	}

	got, err := tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	assert.Equal(t, original.Name, got.Name)
	assert.Equal(t, original.Description, got.Description)
	assert.Equal(t, original.Notes, got.Notes)
	assert.Equal(t, original.Manufacturer, got.Manufacturer)
}

func TestEntityRepository_Patch_TagIDsReplaceSetAndQuantityZero(t *testing.T) {
	ctx := context.Background()
	e := useEntities(t, 1)[0]

	first, err := tRepos.Tags.Create(ctx, tGroup.ID, TagCreate{Name: "patch-tag-a-" + fk.Str(6)})
	require.NoError(t, err)
	second, err := tRepos.Tags.Create(ctx, tGroup.ID, TagCreate{Name: "patch-tag-b-" + fk.Str(6)})
	require.NoError(t, err)

	_, err = tRepos.Entities.UpdateByGroup(ctx, tGroup.ID, EntityUpdate{
		ID:           e.ID,
		Name:         e.Name,
		Quantity:     5,
		TagIDs:       []uuid.UUID{first.ID, second.ID},
		EntityTypeID: e.EntityType.ID,
	})
	require.NoError(t, err)

	zero := 0.0
	err = tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{
		Quantity: &zero,
		TagIDs:   []uuid.UUID{second.ID},
	})
	require.NoError(t, err)

	got, err := tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	assert.InDelta(t, 0, got.Quantity, 0.000001)
	require.Len(t, got.Tags, 1)
	assert.Equal(t, second.ID, got.Tags[0].ID)

	err = tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{TagIDs: []uuid.UUID{}})
	require.NoError(t, err)
	got, err = tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	assert.Empty(t, got.Tags, "an explicit empty tagIds list replaces the tag set with no tags")
	assert.InDelta(t, 0, got.Quantity, 0.000001, "omitted quantity stays at zero")
}

func TestEntityRepository_Patch_RejectsForeignEntity(t *testing.T) {
	ctx := context.Background()
	foreignGID, _, _ := makeForeignGroup(t)
	foreignET, err := tRepos.EntityTypes.GetDefault(ctx, foreignGID, false)
	require.NoError(t, err)
	victim, err := tRepos.Entities.Create(ctx, foreignGID, EntityCreate{
		Name:         "foreign-patch-target",
		EntityTypeID: foreignET.ID,
	})
	require.NoError(t, err)

	name := "attacker-name"
	err = tRepos.Entities.Patch(ctx, tGroup.ID, victim.ID, EntityPatch{Name: &name})
	require.Error(t, err)
	assert.True(t, ent.IsNotFound(err), "expected NotFound for cross-group patch target, got %T: %v", err, err)

	got, err := tRepos.Entities.GetOneByGroup(ctx, foreignGID, victim.ID)
	require.NoError(t, err)
	assert.Equal(t, "foreign-patch-target", got.Name)
}

func TestEntityRepository_Patch_DoesNotOverwriteOtherFieldEdits(t *testing.T) {
	ctx := context.Background()
	e := useEntities(t, 1)[0]

	// A caller may hold a stale copy of the card while another writer changes
	// a different field. Patching one field must not rewrite the others from
	// the stale copy.
	name := "Concurrent Name"
	description := "Other writer description"
	zero := 0.0
	require.NoError(t, tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{Name: &name}))
	require.NoError(t, tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{Description: &description}))
	require.NoError(t, tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{Quantity: &zero}))

	got, err := tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	assert.Equal(t, "Concurrent Name", got.Name)
	assert.Equal(t, "Other writer description", got.Description)
	assert.InDelta(t, 0, got.Quantity, 0.000001)
}
