package services

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
	"github.com/sysadminsmedia/homebox/backend/internal/testutil/homeboxfixture"
)

// TestImportHomeBoxV0271Fixture stages the committed synthetic HomeBox v0.27.1
// export through the real import pipeline and checks that every fixture
// scenario survives: nested locations and items, self-referential FKs,
// custom fields, maintenance, tags with a parent, template fields and default
// tags, and photo/manual/thumbnail attachments with their blobs.
func TestImportHomeBoxV0271Fixture(t *testing.T) {
	ctx := context.Background()

	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	entries, err := homeboxfixture.Entries()
	require.NoError(t, err)

	dst, err := tRepos.Groups.GroupCreate(ctx, "fixture-import-"+fk.Str(4), uuid.Nil)
	require.NoError(t, err)
	// Registration lazily creates the default entity types; the import wipes
	// them before restoring the archive's own two types.
	_, err = tRepos.EntityTypes.GetDefault(ctx, dst.ID, true)
	require.NoError(t, err)
	_, err = tRepos.EntityTypes.GetDefault(ctx, dst.ID, false)
	require.NoError(t, err)

	importKey := dst.ID.String() + "/imports/" + uuid.NewString() + ".zip"
	bucket, err := blob.OpenBucket(ctx, tRepos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	require.NoError(t, bucket.WriteAll(ctx, tRepos.Attachments.GetFullPath(importKey), archive, nil))

	importRow, err := tRepos.Exports.CreateImport(ctx, dst.ID, importKey, int64(len(archive)), false)
	require.NoError(t, err)
	tSvc.Exports.RunImport(ctx, dst.ID, tUser.ID, importRow.ID)

	finished, err := tRepos.Exports.Get(ctx, dst.ID, importRow.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", finished.Status, "fixture import failed: %s", finished.Error)

	entities, err := tClient.Entity.Query().
		Where(entity.HasGroupWith(group.ID(dst.ID))).
		All(ctx)
	require.NoError(t, err)
	require.Len(t, entities, 4)
	entityByName := make(map[string]*ent.Entity, len(entities))
	for _, item := range entities {
		entityByName[item.Name] = item
	}
	home := entityByName["Home"]
	garage := entityByName["Garage"]
	drill := entityByName["Cordless Drill"]
	battery := entityByName["Battery Pack"]
	require.NotNil(t, home)
	require.NotNil(t, garage)
	require.NotNil(t, drill)
	require.NotNil(t, battery)

	garageParent, err := garage.QueryParent().Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, home.ID, garageParent.ID, "nested location parent must be restored")
	drillParent, err := drill.QueryParent().Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, garage.ID, drillParent.ID, "item parent location must be restored")
	batteryParent, err := battery.QueryParent().Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, drill.ID, batteryParent.ID, "child item parent must be restored")
	batteryLocation, err := battery.QueryLocation().Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, home.ID, batteryLocation.ID, "entity_location_entities override must be restored")

	itemType, err := tClient.EntityType.Query().
		Where(
			entitytype.HasGroupWith(group.ID(dst.ID)),
			entitytype.Name("Item"),
		).
		WithDefaultTemplate().
		Only(ctx)
	require.NoError(t, err)
	require.NotNil(t, itemType.Edges.DefaultTemplate)
	assert.Equal(t, "Power Tool Kit", itemType.Edges.DefaultTemplate.Name)

	tags, err := tClient.Tag.Query().
		Where(tag.HasGroupWith(group.ID(dst.ID))).
		All(ctx)
	require.NoError(t, err)
	require.Len(t, tags, 2)
	tagByName := make(map[string]*ent.Tag, len(tags))
	for _, tg := range tags {
		tagByName[tg.Name] = tg
	}
	tools := tagByName["Tools"]
	powerTools := tagByName["Power Tools"]
	require.NotNil(t, tools)
	require.NotNil(t, powerTools)
	tagParent, err := powerTools.QueryParent().Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, tools.ID, tagParent.ID, "tag_children must be restored")

	drillTags, err := drill.QueryTag().All(ctx)
	require.NoError(t, err)
	drillTagNames := make([]string, 0, len(drillTags))
	for _, tg := range drillTags {
		drillTagNames = append(drillTagNames, tg.Name)
	}
	assert.ElementsMatch(t, []string{"Tools", "Power Tools"}, drillTagNames, "tag_entities must be restored")

	fields, err := drill.QueryFields().All(ctx)
	require.NoError(t, err)
	require.Len(t, fields, 1)
	assert.Equal(t, "Voltage", fields[0].Name)
	assert.Equal(t, "text", string(fields[0].Type))
	assert.Equal(t, "18V", fields[0].TextValue)

	maintenance, err := drill.QueryMaintenanceEntries().All(ctx)
	require.NoError(t, err)
	require.Len(t, maintenance, 1)
	assert.Equal(t, "Replace motor brushes", maintenance[0].Name)
	assert.InDelta(t, 15.5, maintenance[0].Cost, 0)

	templates, err := tClient.EntityTemplate.Query().
		Where(entitytemplate.HasGroupWith(group.ID(dst.ID))).
		All(ctx)
	require.NoError(t, err)
	require.Len(t, templates, 1)
	template := templates[0]
	assert.Equal(t, "Power Tool Kit", template.Name)
	// The importer currently preserves the raw JSON column without remapping
	// nested tag UUIDs (known gap tracked as issue #212). Assert the source IDs
	// remain until that mapping is implemented, rather than claiming the
	// imported tag association survived.
	sourceTagIDs := []uuid.UUID{
		uuid.MustParse("66666666-6666-4666-8666-000000000001"),
		uuid.MustParse("66666666-6666-4666-8666-000000000002"),
	}
	assert.ElementsMatch(t, sourceTagIDs, template.DefaultTagIds, "default_tag_ids keeps raw source tag UUIDs until nested IDs are remapped")
	templateFields, err := template.QueryFields().All(ctx)
	require.NoError(t, err)
	require.Len(t, templateFields, 2)
	templateLocation, err := template.QueryLocation().Only(ctx)
	require.NoError(t, err)
	assert.Equal(t, garage.ID, templateLocation.ID, "entity_template_location must be restored")

	attachments, err := drill.QueryAttachments().All(ctx)
	require.NoError(t, err)
	require.Len(t, attachments, 2)
	attachmentsByTitle := make(map[string]*ent.Attachment, len(attachments))
	for _, att := range attachments {
		attachmentsByTitle[att.Title] = att
	}
	photo := attachmentsByTitle["Cordless Drill Photo"]
	manual := attachmentsByTitle["Cordless Drill Manual"]
	require.NotNil(t, photo)
	require.NotNil(t, manual)
	assert.Equal(t, attachment.TypePhoto, photo.Type)
	assert.True(t, photo.Primary)
	assert.Equal(t, attachment.TypeAttachment, manual.Type)

	thumbnail, err := photo.QueryThumbnail().Only(ctx)
	require.NoError(t, err, "attachment_thumbnail edge must be restored")
	assert.Equal(t, attachment.TypeThumbnail, thumbnail.Type)
	assert.Equal(t, "Cordless Drill Photo Thumbnail", thumbnail.Title)

	dstPrefix := dst.ID.String() + "/documents/"
	assert.True(t, strings.HasPrefix(photo.Path, dstPrefix), "photo path must be rewritten to the destination group")
	assert.True(t, strings.HasPrefix(manual.Path, dstPrefix), "manual path must be rewritten to the destination group")
	assert.True(t, strings.HasPrefix(thumbnail.Path, dstPrefix), "thumbnail path must be rewritten to the destination group")

	blobChecks := []struct {
		path string
		name string
		row  *ent.Attachment
	}{
		{path: photo.Path, name: "attachments/99999999-9999-4999-8999-000000000001", row: photo},
		{path: manual.Path, name: "attachments/99999999-9999-4999-8999-000000000002", row: manual},
		{path: thumbnail.Path, name: "attachments/99999999-9999-4999-8999-000000000003", row: thumbnail},
	}
	for _, check := range blobChecks {
		stored, err := bucket.ReadAll(ctx, tRepos.Attachments.GetFullPath(check.path))
		require.NoError(t, err)
		assert.Equal(t, entries[check.name], stored, "blob for %s must match the fixture", check.row.Title)
	}
}
