package services

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/tag"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/testutil/homeboxfixture"
)

var defaultTagImportCases = []struct {
	name        string
	preserveIDs bool
}{
	{name: "default mode", preserveIDs: false},
	{name: "preserve IDs", preserveIDs: true},
}

func TestImportRejectsTemplateDefaultTagOutsideArchive(t *testing.T) {
	ctx := context.Background()
	for _, tc := range defaultTagImportCases {
		t.Run(tc.name, func(t *testing.T) {
			dst, err := tRepos.Groups.GroupCreate(ctx, "default-tag-reject-"+fk.Str(6), uuid.Nil)
			require.NoError(t, err)
			victim, err := tRepos.Groups.GroupCreate(ctx, "default-tag-victim-"+fk.Str(6), uuid.Nil)
			require.NoError(t, err)
			t.Cleanup(func() {
				require.NoError(t, wipeGroup(ctx, tClient.Sql(), "sqlite3", victim.ID))
				require.NoError(t, wipeGroup(ctx, tClient.Sql(), "sqlite3", dst.ID))
			})

			victimTag, err := tRepos.Tags.Create(ctx, victim.ID, repo.TagCreate{Name: "Foreign Tag"})
			require.NoError(t, err)
			rejectTemplateDefaultTagOutsideArchive(t, ctx, tClient, tRepos, tSvc.Exports,
				dst.ID, tUser.ID, victimTag.ID, tc.preserveIDs)
		})
	}
}

func TestPostgresImportRejectsTemplateDefaultTagOutsideArchive(t *testing.T) {
	ctx := context.Background()
	for _, tc := range defaultTagImportCases {
		t.Run(tc.name, func(t *testing.T) {
			client, repos, svc := newPostgresImportTestEnv(t)
			dst, err := repos.Groups.GroupCreate(ctx, "pg-default-tag-reject-"+fk.Str(6), uuid.Nil)
			require.NoError(t, err)
			victim, err := repos.Groups.GroupCreate(ctx, "pg-default-tag-victim-"+fk.Str(6), uuid.Nil)
			require.NoError(t, err)
			password := "postgres-default-tag-test"
			user, err := repos.Users.Create(ctx, repo.UserCreate{
				Name:           "PostgreSQL Default Tag User",
				Email:          "pg-default-tag-" + uuid.NewString() + "@example.test",
				Password:       &password,
				DefaultGroupID: dst.ID,
			})
			require.NoError(t, err)

			victimTag, err := repos.Tags.Create(ctx, victim.ID, repo.TagCreate{Name: "Foreign Tag"})
			require.NoError(t, err)
			rejectTemplateDefaultTagOutsideArchive(t, ctx, client, repos, svc,
				dst.ID, user.ID, victimTag.ID, tc.preserveIDs)
		})
	}
}

func rejectTemplateDefaultTagOutsideArchive(
	t *testing.T,
	ctx context.Context,
	client *ent.Client,
	repos *repo.AllRepos,
	svc *ExportService,
	dstID, userID, victimTagID uuid.UUID,
	preserveIDs bool,
) {
	t.Helper()
	archive := homeBoxFixtureWithDefaultTags(t, []string{victimTagID.String()})
	importKey, size := stageImportArchive(t, ctx, repos, dstID, archive)
	impRow, err := repos.Exports.CreateImport(ctx, dstID, importKey, size, preserveIDs)
	require.NoError(t, err)
	err = svc.runImport(ctx, dstID, userID, impRow.ID, importKey, preserveIDs)
	require.ErrorContains(t, err, "not part of this export")
	assertDefaultTagImportRolledBack(t, ctx, client, dstID, victimTagID)
}

func homeBoxFixtureWithDefaultTags(t *testing.T, tagIDs []string) []byte {
	t.Helper()
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	encodedTagIDs, err := json.Marshal(tagIDs)
	require.NoError(t, err)
	return rewriteZipTable(t, archive, "entity_templates", func(rows []map[string]any) {
		require.NotEmpty(t, rows)
		for _, row := range rows {
			row["default_tag_ids"] = string(encodedTagIDs)
		}
	})
}

func stageImportArchive(t *testing.T, ctx context.Context, repos *repo.AllRepos, gid uuid.UUID, archive []byte) (string, int64) {
	t.Helper()
	importKey := gid.String() + "/imports/" + uuid.NewString() + ".zip"
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	require.NoError(t, bucket.WriteAll(ctx, repos.Attachments.GetFullPath(importKey), archive, nil))
	return importKey, int64(len(archive))
}

func assertDefaultTagImportRolledBack(t *testing.T, ctx context.Context, client *ent.Client, gid, victimTagID uuid.UUID) {
	t.Helper()
	templates, err := client.EntityTemplate.Query().
		Where(entitytemplate.HasGroupWith(group.ID(gid))).
		Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, templates, "failed import must not leave templates behind")

	tags, err := client.Tag.Query().
		Where(tag.HasGroupWith(group.ID(gid))).
		Count(ctx)
	require.NoError(t, err)
	assert.Zero(t, tags, "failed import must not leave archive tags behind")

	victimExists, err := client.Tag.Query().Where(tag.ID(victimTagID)).Exist(ctx)
	require.NoError(t, err)
	assert.True(t, victimExists, "failed import must not touch the foreign collection")
}
