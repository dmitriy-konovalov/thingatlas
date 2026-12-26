package repo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"gocloud.dev/blob"
	"gocloud.dev/pubsub"
)

func attachmentTestSHA256(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func stageOfflineAttachmentForTest(
	t *testing.T,
	repos *AllRepos,
	gid, uploadID uuid.UUID,
	content []byte,
) OfflineUploadStaging {
	t.Helper()
	upload, err := repos.Attachments.StageOfflineUpload(
		context.Background(), gid, uploadID, bytes.NewReader(content), 1<<20,
	)
	require.NoError(t, err)
	return upload
}

func offlineAttachmentPayload(
	attachmentID, entityID uuid.UUID,
	attachmentType, title, mimeType string,
	content []byte,
) map[string]any {
	return map[string]any{
		offlineAttachmentFieldAttachmentID: attachmentID.String(),
		testEntityIDField:                  entityID.String(),
		"attachmentType":                   attachmentType,
		offlineAttachmentFieldTitle:        title,
		offlineAttachmentFieldPrimary:      false,
		"mimeType":                         mimeType,
		"sizeBytes":                        len(content),
		"sha256":                           attachmentTestSHA256(content),
	}
}

func runOfflineAttachmentCreateFile(
	t *testing.T,
	repos *AllRepos,
	fixture offlineCommandFixture,
	commandID, attachmentID, entityID uuid.UUID,
	attachmentType, title, mimeType string,
	content []byte,
	options OfflineCommandOptions,
) (OfflineCommandResponse, OfflineUploadStaging) {
	t.Helper()
	upload := stageOfflineAttachmentForTest(t, repos, fixture.group.ID, commandID, content)
	options.Upload = &upload
	payload := offlineAttachmentPayload(attachmentID, entityID, attachmentType, title, mimeType, content)
	payload[testCollectionField] = fixture.group.ID.String()
	envelope := parseOfflineCommandForTest(t, commandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, payload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	})
	return runOfflineCommand(t, repos, fixture, envelope, options), upload
}

func offlineAttachmentSnapshot(t *testing.T, repos *AllRepos, gid, entityID uuid.UUID) *OfflineSnapshotEntity {
	t.Helper()
	snapshot, err := repos.Entities.OfflineSnapshot(context.Background(), gid)
	require.NoError(t, err)
	return findOfflineSnapshotEntity(snapshot, entityID)
}

func offlineAttachmentRowCount(t *testing.T, client *ent.Client, gid uuid.UUID) int {
	t.Helper()
	count, err := client.Attachment.Query().
		Where(attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid)))).
		Count(context.Background())
	require.NoError(t, err)
	return count
}

func offlineAttachmentBytes(t *testing.T, client *ent.Client, gid uuid.UUID) int64 {
	t.Helper()
	g, err := client.Group.Query().Where(group.ID(gid)).Only(context.Background())
	require.NoError(t, err)
	return g.AttachmentBytes
}

func offlineAttachmentBlobExists(t *testing.T, repos *AllRepos, upload OfflineUploadStaging) bool {
	t.Helper()
	return offlineAttachmentKeyExists(t, repos, upload.path)
}

func offlineAttachmentKeyExists(t *testing.T, repos *AllRepos, key string) bool {
	t.Helper()
	bucket, err := blob.OpenBucket(context.Background(), repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	_, err = bucket.Attributes(context.Background(), repos.Attachments.GetFullPath(key))
	return err == nil
}

func TestOfflineCommandAttachmentLifecycleSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandAttachmentLifecycle(t, client, repos)
}

func TestOfflineCommandAttachmentLifecyclePostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandAttachmentLifecycle(t, client, repos)
}

//nolint:gocyclo // end-to-end attachment lifecycle assertions stay in one scenario
func runOfflineCommandAttachmentLifecycle(t *testing.T, client *ent.Client, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "attachments")
	foreign := seedOfflineCommandFixture(t, repos, "attachments-foreign")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Attachment item", EntityTypeID: fixture.itemType.ID,
	})
	require.NoError(t, err)
	foreignItem, err := repos.Entities.Create(ctx, foreign.group.ID, EntityCreate{
		Name: "Foreign attachment item", EntityTypeID: foreign.itemType.ID,
	})
	require.NoError(t, err)

	content := []byte("hello")
	commandID := uuid.New()
	attachmentID := uuid.New()
	created, upload := runOfflineAttachmentCreateFile(
		t, repos, fixture, commandID, attachmentID, item.ID,
		"attachment", "../../note.txt", "text/plain", content, OfflineCommandOptions{},
	)
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	createdResult := decodeOfflineCommandResult(t, created)
	assert.Equal(t, offlineCommandStatusApplied, createdResult.Status)
	require.NotNil(t, createdResult.Records)
	require.Len(t, createdResult.Records.Entities, 1)
	attachments := createdResult.Records.Entities[0].Attachments
	require.Len(t, attachments, 1)
	assert.Equal(t, attachmentID, attachments[0].ID)
	assert.Equal(t, "note.txt", attachments[0].Title)
	assert.Equal(t, "text/plain", attachments[0].MimeType)
	assert.Equal(t, int64(len(content)), attachments[0].SizeBytes)
	assert.False(t, attachments[0].Primary)
	assert.NotEmpty(t, attachments[0].Version)
	assert.Equal(t, int64(5), offlineAttachmentBytes(t, client, fixture.group.ID))
	assert.Equal(t, 1, offlineAttachmentRowCount(t, client, fixture.group.ID))
	assert.True(t, offlineAttachmentBlobExists(t, repos, upload))
	require.NoError(t, repos.Attachments.DiscardOfflineUpload(ctx, fixture.group.ID, upload))
	assert.False(t, offlineAttachmentKeyExists(t, repos, upload.stagingKey))

	// Exact retry with the same command ID and bytes returns the recorded body
	// and creates no second row, charge or receipt.
	retryUpload := stageOfflineAttachmentForTest(t, repos, fixture.group.ID, commandID, content)
	retryPayload := offlineAttachmentPayload(attachmentID, item.ID, "attachment", "../../note.txt", "text/plain", content)
	retryPayload[testCollectionField] = fixture.group.ID.String()
	retryEnvelope := parseOfflineCommandForTest(t, commandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, retryPayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	})
	retried := runOfflineCommand(t, repos, fixture, retryEnvelope, OfflineCommandOptions{Upload: &retryUpload})
	require.Equal(t, 200, offlineResponseHTTPStatus(retried), string(retried.Body))
	assert.Equal(t, created.Body, retried.Body)
	assert.Equal(t, 1, offlineAttachmentRowCount(t, client, fixture.group.ID))
	assert.Equal(t, int64(5), offlineAttachmentBytes(t, client, fixture.group.ID))
	receipts, err := client.OfflineCommandReceipt.Query().Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, receipts)
	require.NoError(t, repos.Attachments.DiscardOfflineUpload(ctx, fixture.group.ID, retryUpload))

	// Same command ID with different canonical content is a command_id_conflict.
	changedUpload := stageOfflineAttachmentForTest(t, repos, fixture.group.ID, commandID, []byte("other"))
	changedPayload := offlineAttachmentPayload(attachmentID, item.ID, "attachment", "changed.txt", "text/plain", []byte("other"))
	changedPayload[testCollectionField] = fixture.group.ID.String()
	changedEnvelope := parseOfflineCommandForTest(t, commandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, changedPayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	})
	changed := runOfflineCommand(t, repos, fixture, changedEnvelope, OfflineCommandOptions{Upload: &changedUpload})
	require.Equal(t, 409, offlineResponseHTTPStatus(changed), string(changed.Body))
	assert.Equal(t, "command_id_conflict", decodeOfflineCommandResult(t, changed).Code)
	assert.Equal(t, 1, offlineAttachmentRowCount(t, client, fixture.group.ID))
	assert.Equal(t, int64(5), offlineAttachmentBytes(t, client, fixture.group.ID))
	assert.False(t, offlineAttachmentBlobExists(t, repos, changedUpload))

	// Mismatched declared metadata is rejected with no effect.
	wrongHashPayload := offlineAttachmentPayload(uuid.New(), item.ID, "attachment", "wrong.txt", "text/plain", content)
	wrongHashPayload["sha256"] = attachmentTestSHA256([]byte("different"))
	wrongHashPayload[testCollectionField] = fixture.group.ID.String()
	wrongHashCommandID := uuid.New()
	wrongHashUpload := stageOfflineAttachmentForTest(t, repos, fixture.group.ID, wrongHashCommandID, content)
	wrongHash := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, wrongHashCommandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, wrongHashPayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}), OfflineCommandOptions{Upload: &wrongHashUpload})
	require.Equal(t, 409, offlineResponseHTTPStatus(wrongHash), string(wrongHash.Body))
	wrongHashResult := decodeOfflineCommandResult(t, wrongHash)
	assert.Equal(t, "rejected", wrongHashResult.Status)
	assert.Equal(t, "invalid_request", wrongHashResult.Code)
	assert.Equal(t, "sha256_mismatch", wrongHashResult.Reason)

	wrongMimePayload := offlineAttachmentPayload(uuid.New(), item.ID, "attachment", "wrong-mime.txt", "image/png", content)
	wrongMimePayload[testCollectionField] = fixture.group.ID.String()
	wrongMimeCommandID := uuid.New()
	wrongMimeUpload := stageOfflineAttachmentForTest(t, repos, fixture.group.ID, wrongMimeCommandID, content)
	wrongMime := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, wrongMimeCommandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, wrongMimePayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}), OfflineCommandOptions{Upload: &wrongMimeUpload})
	wrongMimeResult := decodeOfflineCommandResult(t, wrongMime)
	assert.Equal(t, "rejected", wrongMimeResult.Status)
	assert.Equal(t, "invalid_request", wrongMimeResult.Code)
	assert.Equal(t, "mime_type_mismatch", wrongMimeResult.Reason)
	assert.Equal(t, 1, offlineAttachmentRowCount(t, client, fixture.group.ID))

	// Missing entity and a foreign entity are record_missing without effect.
	missingCommandID := uuid.New()
	missingUpload := stageOfflineAttachmentForTest(t, repos, fixture.group.ID, missingCommandID, content)
	missingPayload := offlineAttachmentPayload(uuid.New(), uuid.New(), "attachment", "missing.txt", "text/plain", content)
	missingPayload[testCollectionField] = fixture.group.ID.String()
	missing := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, missingCommandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, missingPayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}), OfflineCommandOptions{Upload: &missingUpload})
	require.Equal(t, 409, offlineResponseHTTPStatus(missing), string(missing.Body))
	missingResult := decodeOfflineCommandResult(t, missing)
	assert.Equal(t, "conflict", missingResult.Status)
	assert.Equal(t, "record_missing", missingResult.Code)

	foreignTargetCommandID := uuid.New()
	foreignTargetUpload := stageOfflineAttachmentForTest(t, repos, fixture.group.ID, foreignTargetCommandID, content)
	foreignTargetPayload := offlineAttachmentPayload(uuid.New(), foreignItem.ID, "attachment", "foreign.txt", "text/plain", content)
	foreignTargetPayload[testCollectionField] = fixture.group.ID.String()
	foreignTarget := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, foreignTargetCommandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, foreignTargetPayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}), OfflineCommandOptions{Upload: &foreignTargetUpload})
	assert.Equal(t, "record_missing", decodeOfflineCommandResult(t, foreignTarget).Code)
	assert.Equal(t, 1, offlineAttachmentRowCount(t, client, fixture.group.ID))
	assert.Equal(t, 0, offlineAttachmentRowCount(t, client, foreign.group.ID))

	// A pre-existing attachment ID is a record_id_conflict and never replaces.
	reusedPayload := offlineAttachmentPayload(attachmentID, item.ID, "attachment", "reuse.txt", "text/plain", content)
	reusedPayload[testCollectionField] = fixture.group.ID.String()
	reusedCommandID := uuid.New()
	reusedUpload := stageOfflineAttachmentForTest(t, repos, fixture.group.ID, reusedCommandID, content)
	reused := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, reusedCommandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, reusedPayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}), OfflineCommandOptions{Upload: &reusedUpload})
	require.Equal(t, 409, offlineResponseHTTPStatus(reused), string(reused.Body))
	assert.Equal(t, "record_id_conflict", decodeOfflineCommandResult(t, reused).Code)

	// Technical collection ceiling rejects cleanly without charging or publishing.
	repos.Attachments.SetSizeLimit(5)
	ceilingCommandID := uuid.New()
	ceilingUpload := stageOfflineAttachmentForTest(t, repos, fixture.group.ID, ceilingCommandID, []byte("xy"))
	ceilingPayload := offlineAttachmentPayload(uuid.New(), item.ID, "attachment", "ceiling.txt", "text/plain", []byte("xy"))
	ceilingPayload[testCollectionField] = fixture.group.ID.String()
	ceiling := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, ceilingCommandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, ceilingPayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}), OfflineCommandOptions{Upload: &ceilingUpload})
	require.Equal(t, 409, offlineResponseHTTPStatus(ceiling), string(ceiling.Body))
	ceilingResult := decodeOfflineCommandResult(t, ceiling)
	assert.Equal(t, "rejected", ceilingResult.Status)
	assert.Equal(t, "attachment_storage_full", ceilingResult.Code)
	assert.False(t, offlineAttachmentBlobExists(t, repos, ceilingUpload))
	assert.Equal(t, 1, offlineAttachmentRowCount(t, client, fixture.group.ID))
	assert.Equal(t, int64(5), offlineAttachmentBytes(t, client, fixture.group.ID))
	repos.Attachments.SetSizeLimit(0)

	// External link is metadata only: no blob path and no file bytes are stored.
	externalID := "https://example.com/manual?token=secret"
	linkID := uuid.New()
	linkPayload := map[string]any{
		offlineAttachmentFieldAttachmentID: linkID.String(),
		testEntityIDField:                  item.ID.String(),
		"sourceType":                       "link",
		"externalId":                       externalID,
		offlineAttachmentFieldTitle:        "",
		"attachmentType":                   "manual",
		testCollectionField:                fixture.group.ID.String(),
	}
	link := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.createLink", fixture.epoch, fixture.membership, linkPayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(link), string(link.Body))
	linkResult := decodeOfflineCommandResult(t, link)
	require.NotNil(t, linkResult.Records)
	require.Len(t, linkResult.Records.Entities, 1)
	var linkEntry *OfflineSnapshotAttachment
	for i := range linkResult.Records.Entities[0].Attachments {
		if linkResult.Records.Entities[0].Attachments[i].ID == linkID {
			linkEntry = &linkResult.Records.Entities[0].Attachments[i]
		}
	}
	require.NotNil(t, linkEntry)
	assert.True(t, linkEntry.ExternalLink)
	assert.Equal(t, MimeTypeLinkURL, linkEntry.MimeType)
	assert.Equal(t, "https://example.com/manual", linkEntry.Title)
	require.NotNil(t, linkEntry.URL)
	assert.Equal(t, externalID, *linkEntry.URL)
	linkRow, err := client.Attachment.Get(ctx, linkID)
	require.NoError(t, err)
	assert.Equal(t, externalID, linkRow.Path)
	assert.Equal(t, MimeTypeLinkURL, linkRow.MimeType)
	assert.Equal(t, int64(5), offlineAttachmentBytes(t, client, fixture.group.ID))

	invalidLinkPayload := map[string]any{
		offlineAttachmentFieldAttachmentID: uuid.New().String(),
		testEntityIDField:                  item.ID.String(),
		"sourceType":                       "link",
		"externalId":                       "javascript:alert(1)",
		offlineAttachmentFieldTitle:        "bad",
		"attachmentType":                   "manual",
		testCollectionField:                fixture.group.ID.String(),
	}
	invalidLink := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.createLink", fixture.epoch, fixture.membership, invalidLinkPayload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(invalidLink), string(invalidLink.Body))
	assert.Equal(t, "invalid_request", decodeOfflineCommandResult(t, invalidLink).Code)

	repos.Attachments.SetSizeLimit(0)
	_ = foreign
	_ = attachment.TypePhoto
}

func TestOfflineCommandAttachmentUpdateDeleteSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandAttachmentUpdateDelete(t, client, repos)
}

func TestOfflineCommandAttachmentUpdateDeletePostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandAttachmentUpdateDelete(t, client, repos)
}

//nolint:gocyclo // complete primary-photo, update conflict, shared blob and cleanup flow
func runOfflineCommandAttachmentUpdateDelete(t *testing.T, client *ent.Client, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "update-delete")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Photo item", EntityTypeID: fixture.itemType.ID,
	})
	require.NoError(t, err)

	// Two photos: the first automatically becomes primary.
	firstID := uuid.New()
	firstCommandID := uuid.New()
	firstContent := []byte("first photo bytes")
	first, _ := runOfflineAttachmentCreateFile(
		t, repos, fixture, firstCommandID, firstID, item.ID,
		"photo", "first.jpg", "text/plain", firstContent, OfflineCommandOptions{},
	)
	require.Equal(t, 200, offlineResponseHTTPStatus(first), string(first.Body))
	secondID := uuid.New()
	secondCommandID := uuid.New()
	secondContent := []byte("second photo bytes")
	second, _ := runOfflineAttachmentCreateFile(
		t, repos, fixture, secondCommandID, secondID, item.ID,
		"photo", "second.jpg", "text/plain", secondContent, OfflineCommandOptions{},
	)
	require.Equal(t, 200, offlineResponseHTTPStatus(second), string(second.Body))
	snapshot := offlineAttachmentSnapshot(t, repos, fixture.group.ID, item.ID)
	require.NotNil(t, snapshot)
	firstEntry := findAttachmentInEntity(t, *snapshot, firstID)
	secondEntry := findAttachmentInEntity(t, *snapshot, secondID)
	assert.True(t, firstEntry.Primary)
	assert.False(t, secondEntry.Primary)

	// Stale primary expectation conflicts with current primary photo.
	racePayload := map[string]any{
		testEntityIDField:                  item.ID.String(),
		offlineAttachmentFieldAttachmentID: secondID.String(),
		"set":                              map[string]any{offlineAttachmentFieldPrimary: true},
		testExpectedField:                  map[string]any{offlineAttachmentFieldPrimary: false},
		"expectedPrimaryPhotoId":           uuid.New().String(),
		testCollectionField:                fixture.group.ID.String(),
	}
	race := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, racePayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(race), string(race.Body))
	raceResult := decodeOfflineCommandResult(t, race)
	assert.Equal(t, "precondition_conflict", raceResult.Code)
	snapshot = offlineAttachmentSnapshot(t, repos, fixture.group.ID, item.ID)
	assert.True(t, findAttachmentInEntity(t, *snapshot, firstID).Primary)
	assert.False(t, findAttachmentInEntity(t, *snapshot, secondID).Primary)

	// Setting the second photo primary clears the first atomically.
	primaryPayload := map[string]any{
		testEntityIDField:                  item.ID.String(),
		offlineAttachmentFieldAttachmentID: secondID.String(),
		"set":                              map[string]any{offlineAttachmentFieldPrimary: true},
		testExpectedField:                  map[string]any{offlineAttachmentFieldPrimary: false},
		"expectedPrimaryPhotoId":           firstID.String(),
		testCollectionField:                fixture.group.ID.String(),
	}
	primary := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, primaryPayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(primary), string(primary.Body))
	primaryResult := decodeOfflineCommandResult(t, primary)
	require.NotNil(t, primaryResult.Records)
	require.Len(t, primaryResult.Records.Entities, 1)
	updatedFirst := findAttachmentInEntity(t, primaryResult.Records.Entities[0], firstID)
	updatedSecond := findAttachmentInEntity(t, primaryResult.Records.Entities[0], secondID)
	assert.False(t, updatedFirst.Primary)
	assert.True(t, updatedSecond.Primary)
	assert.NotEqual(t, firstEntry.Version, updatedFirst.Version)

	// Title edit requires matching expected value.
	snapshot = offlineAttachmentSnapshot(t, repos, fixture.group.ID, item.ID)
	secondEntry = findAttachmentInEntity(t, *snapshot, secondID)
	staleTitlePayload := map[string]any{
		testEntityIDField:                  item.ID.String(),
		offlineAttachmentFieldAttachmentID: secondID.String(),
		"set":                              map[string]any{offlineAttachmentFieldTitle: "renamed.jpg"},
		testExpectedField:                  map[string]any{offlineAttachmentFieldTitle: "other.jpg"},
		testCollectionField:                fixture.group.ID.String(),
	}
	staleTitle := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, staleTitlePayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(staleTitle), string(staleTitle.Body))
	assert.Equal(t, "precondition_conflict", decodeOfflineCommandResult(t, staleTitle).Code)
	titlePayload := map[string]any{
		testEntityIDField:                  item.ID.String(),
		offlineAttachmentFieldAttachmentID: secondID.String(),
		"set":                              map[string]any{offlineAttachmentFieldTitle: "renamed.jpg"},
		testExpectedField:                  map[string]any{offlineAttachmentFieldTitle: secondEntry.Title},
		testCollectionField:                fixture.group.ID.String(),
	}
	title := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, titlePayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(title), string(title.Body))
	assert.Equal(t, "renamed.jpg", findAttachmentInEntity(t, decodeOfflineCommandResult(t, title).Records.Entities[0], secondID).Title)

	// Setting type to non-photo clears primary and rejects primary=true.
	snapshot = offlineAttachmentSnapshot(t, repos, fixture.group.ID, item.ID)
	secondEntry = findAttachmentInEntity(t, *snapshot, secondID)
	typePayload := map[string]any{
		testEntityIDField:                  item.ID.String(),
		offlineAttachmentFieldAttachmentID: secondID.String(),
		"set":                              map[string]any{"type": "attachment"},
		testExpectedField:                  map[string]any{"type": "photo"},
		testCollectionField:                fixture.group.ID.String(),
	}
	typeChange := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, typePayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(typeChange), string(typeChange.Body))
	afterType := findAttachmentInEntity(t, decodeOfflineCommandResult(t, typeChange).Records.Entities[0], secondID)
	assert.Equal(t, "attachment", afterType.Type)
	assert.False(t, afterType.Primary)

	invalidPrimaryPayload := map[string]any{
		testEntityIDField:                  item.ID.String(),
		offlineAttachmentFieldAttachmentID: secondID.String(),
		"set":                              map[string]any{offlineAttachmentFieldPrimary: true},
		testExpectedField:                  map[string]any{offlineAttachmentFieldPrimary: false},
		testCollectionField:                fixture.group.ID.String(),
	}
	invalidPrimary := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, invalidPrimaryPayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(invalidPrimary), string(invalidPrimary.Body))
	assert.Equal(t, "invalid_request", decodeOfflineCommandResult(t, invalidPrimary).Code)

	// Update/delete of foreign or other-entity attachments is unavailable.
	otherItem, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Other item", EntityTypeID: fixture.itemType.ID,
	})
	require.NoError(t, err)
	foreignEntityPayload := map[string]any{
		testEntityIDField:                  otherItem.ID.String(),
		offlineAttachmentFieldAttachmentID: firstID.String(),
		"set":                              map[string]any{offlineAttachmentFieldTitle: "stolen.jpg"},
		testExpectedField:                  map[string]any{offlineAttachmentFieldTitle: "first.jpg"},
		testCollectionField:                fixture.group.ID.String(),
	}
	foreignEntity := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.update", fixture.epoch, fixture.membership, foreignEntityPayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(foreignEntity), string(foreignEntity.Body))
	assert.Equal(t, "record_missing", decodeOfflineCommandResult(t, foreignEntity).Code)

	// Version mismatch on delete leaves the attachment in place.
	snapshot = offlineAttachmentSnapshot(t, repos, fixture.group.ID, item.ID)
	firstEntry = findAttachmentInEntity(t, *snapshot, firstID)
	staleDeletePayload := map[string]any{
		testEntityIDField:                  item.ID.String(),
		offlineAttachmentFieldAttachmentID: firstID.String(),
		testExpectedVersionField:           testStaleVersion,
		testCollectionField:                fixture.group.ID.String(),
	}
	staleDelete := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.delete", fixture.epoch, fixture.membership, staleDeletePayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(staleDelete), string(staleDelete.Body))
	assert.Equal(t, "precondition_conflict", decodeOfflineCommandResult(t, staleDelete).Code)

	// Shared content is charged once and keeps its blob until the last row goes.
	sharedBytes := []byte("shared attachment bytes")
	sharedFirstID := uuid.New()
	sharedFirstCommandID := uuid.New()
	sharedFirst, _ := runOfflineAttachmentCreateFile(
		t, repos, fixture, sharedFirstCommandID, sharedFirstID, item.ID,
		"attachment", "shared-one.txt", "text/plain", sharedBytes, OfflineCommandOptions{},
	)
	require.Equal(t, 200, offlineResponseHTTPStatus(sharedFirst), string(sharedFirst.Body))
	sharedSecondID := uuid.New()
	sharedSecondCommandID := uuid.New()
	sharedSecond, _ := runOfflineAttachmentCreateFile(
		t, repos, fixture, sharedSecondCommandID, sharedSecondID, item.ID,
		"attachment", "shared-two.txt", "text/plain", sharedBytes, OfflineCommandOptions{},
	)
	require.Equal(t, 200, offlineResponseHTTPStatus(sharedSecond), string(sharedSecond.Body))
	beforeSharedDelete := offlineAttachmentBytes(t, client, fixture.group.ID)
	sharedRow, err := client.Attachment.Get(ctx, sharedFirstID)
	require.NoError(t, err)

	// Delete the second shared row; the first still owns the blob and bytes.
	snapshot = offlineAttachmentSnapshot(t, repos, fixture.group.ID, item.ID)
	sharedSecondEntry := findAttachmentInEntity(t, *snapshot, sharedSecondID)
	deleteSecondPayload := map[string]any{
		testEntityIDField:                  item.ID.String(),
		offlineAttachmentFieldAttachmentID: sharedSecondID.String(),
		testExpectedVersionField:           sharedSecondEntry.Version,
		testCollectionField:                fixture.group.ID.String(),
	}
	deletedSecond := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.delete", fixture.epoch, fixture.membership, deleteSecondPayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(deletedSecond), string(deletedSecond.Body))
	deletedSecondResult := decodeOfflineCommandResult(t, deletedSecond)
	require.NotNil(t, deletedSecondResult.Removed)
	assert.Contains(t, deletedSecondResult.Removed.Attachments, sharedSecondID)
	assert.Equal(t, beforeSharedDelete, offlineAttachmentBytes(t, client, fixture.group.ID))
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	_, err = bucket.Attributes(ctx, repos.Attachments.GetFullPath(sharedRow.Path))
	require.NoError(t, err)
	require.NoError(t, bucket.Close())

	snapshot = offlineAttachmentSnapshot(t, repos, fixture.group.ID, item.ID)
	sharedFirstEntry := findAttachmentInEntity(t, *snapshot, sharedFirstID)
	deleteFirstPayload := map[string]any{
		testEntityIDField:                  item.ID.String(),
		offlineAttachmentFieldAttachmentID: sharedFirstID.String(),
		testExpectedVersionField:           sharedFirstEntry.Version,
		testCollectionField:                fixture.group.ID.String(),
	}
	deletedFirst := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.delete", fixture.epoch, fixture.membership, deleteFirstPayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(deletedFirst), string(deletedFirst.Body))
	assert.Less(t, offlineAttachmentBytes(t, client, fixture.group.ID), beforeSharedDelete)
	bucket, err = blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	_, err = bucket.Attributes(ctx, repos.Attachments.GetFullPath(sharedRow.Path))
	require.Error(t, err)
	require.NoError(t, bucket.Close())

	// A photo thumbnail is removed together with its parent and reported.
	imageBytes := offlineAttachmentTestPNG(t)
	photoID := uuid.New()
	photoCommandID := uuid.New()
	photo, _ := runOfflineAttachmentCreateFile(
		t, repos, fixture, photoCommandID, photoID, item.ID,
		"photo", "photo.png", "image/png", imageBytes, OfflineCommandOptions{},
	)
	require.Equal(t, 200, offlineResponseHTTPStatus(photo), string(photo.Body))
	require.NoError(t, repos.Attachments.CreateThumbnail(ctx, fixture.group.ID, photoID))
	thumbSnapshot, err := client.Attachment.Query().Where(attachment.ID(photoID)).WithThumbnail().Only(ctx)
	require.NoError(t, err)
	require.NotNil(t, thumbSnapshot.Edges.Thumbnail)
	thumbnailID := thumbSnapshot.Edges.Thumbnail.ID
	snapshot = offlineAttachmentSnapshot(t, repos, fixture.group.ID, item.ID)
	photoEntry := findAttachmentInEntity(t, *snapshot, photoID)
	deletePhotoPayload := map[string]any{
		testEntityIDField:                  item.ID.String(),
		offlineAttachmentFieldAttachmentID: photoID.String(),
		testExpectedVersionField:           photoEntry.Version,
		testCollectionField:                fixture.group.ID.String(),
	}
	deletedPhoto := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, uuid.New(), "attachment.delete", fixture.epoch, fixture.membership, deletePhotoPayload, map[string]any{
		offlinePreconditionEntityExists:     true,
		offlinePreconditionAttachmentExists: true,
	}), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(deletedPhoto), string(deletedPhoto.Body))
	deletedPhotoResult := decodeOfflineCommandResult(t, deletedPhoto)
	assert.Contains(t, deletedPhotoResult.Removed.Attachments, photoID)
	assert.Contains(t, deletedPhotoResult.Removed.Attachments, thumbnailID)
	thumbExists, err := client.Attachment.Query().Where(attachment.ID(thumbnailID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, thumbExists)
}

func findAttachmentInEntity(t *testing.T, entity OfflineSnapshotEntity, id uuid.UUID) OfflineSnapshotAttachment {
	t.Helper()
	for _, entry := range entity.Attachments {
		if entry.ID == id {
			return entry
		}
	}
	t.Fatalf("attachment %s not found on entity %s", id, entity.ID)
	return OfflineSnapshotAttachment{}
}

func offlineAttachmentTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(2, 2, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestOfflineCommandAttachmentCommercialLimitSQLite(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandAttachmentCommercialLimit(t, repos)
}

func TestOfflineCommandAttachmentCommercialLimitPostgres(t *testing.T) {
	_, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandAttachmentCommercialLimit(t, repos)
}

func runOfflineCommandAttachmentCommercialLimit(t *testing.T, repos *AllRepos) {
	ctx := context.Background()
	owner, err := repos.Users.CreateHostedProfile(
		ctx, "Attachment commercial owner", uuid.NewString()+"@example.test",
		"https://identity.example.test", uuid.NewString(),
	)
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Second)
	_, _, err = repos.Commercial.RecordCommercialSnapshot(ctx, CommercialSnapshot{
		InstanceID:           testCloudInstanceForRepo,
		Issuer:               "https://identity.example.test",
		Subject:              *owner.OidcSubject,
		Version:              1,
		Revision:             1,
		IssuedAt:             now.Add(-time.Minute),
		ExpiresAt:            now.Add(time.Hour),
		ReceivedAt:           now,
		OwnedStatus:          CommercialEnabled,
		PersonalStatus:       CommercialEnabled,
		CollectionSlots:      1,
		ItemsLimit:           10,
		AttachmentBytesLimit: 4,
		CanonicalContent:     uuid.NewString(),
	})
	require.NoError(t, err)
	group, err := repos.Groups.CreateHostedCollection(ctx, owner.ID, "Attachment commercial collection")
	require.NoError(t, err)
	itemType, err := repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	item, err := repos.Entities.Create(ctx, group.ID, EntityCreate{Name: "Commercial item", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	membership, ok, err := repos.Groups.OfflineMembershipIncarnation(ctx, group.ID, owner.ID)
	require.NoError(t, err)
	require.True(t, ok)
	state, err := repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	fixture := offlineCommandFixture{
		group:      group,
		user:       owner,
		itemType:   itemType,
		epoch:      state.InstanceEpoch,
		membership: membership,
	}
	content := []byte("hello")
	commandID := uuid.New()
	upload := stageOfflineAttachmentForTest(t, repos, group.ID, commandID, content)
	payload := offlineAttachmentPayload(uuid.New(), item.ID, "attachment", "over-limit.txt", "text/plain", content)
	payload[testCollectionField] = group.ID.String()
	response := runOfflineCommand(t, repos, fixture, parseOfflineCommandForTest(t, commandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, payload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	}), OfflineCommandOptions{Upload: &upload})
	require.Equal(t, 409, offlineResponseHTTPStatus(response), string(response.Body))
	result := decodeOfflineCommandResult(t, response)
	assert.Equal(t, "rejected", result.Status)
	assert.Equal(t, "limit_exceeded", result.Code)
	assert.Equal(t, 0, offlineAttachmentRowCount(t, repos.Entities.db, group.ID))
	assert.False(t, offlineAttachmentBlobExists(t, repos, upload))
}

func TestOfflineCommandAttachmentConcurrentReplaySQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "attachment-concurrent")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{Name: "Concurrent attachment item", EntityTypeID: fixture.itemType.ID})
	require.NoError(t, err)
	content := []byte("concurrent attachment bytes")
	attachmentID := uuid.New()
	commandID := uuid.New()
	payload := offlineAttachmentPayload(attachmentID, item.ID, "attachment", "concurrent.txt", "text/plain", content)
	payload[testCollectionField] = fixture.group.ID.String()
	envelope := parseOfflineCommandForTest(t, commandID, offlineCommandTypeAttachmentCreateFile, fixture.epoch, fixture.membership, payload, map[string]any{
		offlinePreconditionEntityExists:       true,
		offlinePreconditionAttachmentIDAbsent: true,
	})

	type attempt struct {
		response OfflineCommandResponse
		err      error
	}
	const workers = 4
	results := make(chan attempt, workers)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		go func() {
			<-start
			upload, stageErr := repos.Attachments.StageOfflineUpload(ctx, fixture.group.ID, uuid.New(), bytes.NewReader(content), 1<<20)
			if stageErr != nil {
				results <- attempt{err: stageErr}
				return
			}
			defer func() { _ = repos.Attachments.DiscardOfflineUpload(ctx, fixture.group.ID, upload) }()
			response, execErr := repos.Entities.ExecuteOfflineCommand(
				ctx, fixture.group.ID, fixture.user.ID, envelope, fixture.epoch,
				OfflineCommandOptions{AutoIncrementAssetID: true, Upload: &upload},
			)
			results <- attempt{response: response, err: execErr}
		}()
	}
	close(start)
	var firstBody []byte
	for i := 0; i < workers; i++ {
		outcome := <-results
		require.NoError(t, outcome.err)
		require.Equal(t, 200, offlineResponseHTTPStatus(outcome.response), string(outcome.response.Body))
		if firstBody == nil {
			firstBody = outcome.response.Body
		}
		assert.Equal(t, firstBody, outcome.response.Body)
	}
	assert.Equal(t, 1, offlineAttachmentRowCount(t, client, fixture.group.ID))
	assert.Equal(t, int64(len(content)), offlineAttachmentBytes(t, client, fixture.group.ID))
	row, err := client.Attachment.Get(ctx, attachmentID)
	require.NoError(t, err)
	assert.True(t, offlineAttachmentKeyExists(t, repos, row.Path))
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	stored, err := bucket.ReadAll(ctx, repos.Attachments.GetFullPath(row.Path))
	require.NoError(t, err)
	require.NoError(t, bucket.Close())
	assert.Equal(t, content, stored)
}

// TestOfflineAttachmentUploadKeepsThumbnailTopicOpen guards the shared mem://
// pubsub singleton: an accepted offline attachment must not shut down the
// thumbnails topic for later REST or offline uploads in the same process.
func TestOfflineAttachmentUploadKeepsThumbnailTopicOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	topicURL := "mem://offline-thumbnails-" + uuid.NewString()
	repos.Attachments.pubSubConn = topicURL
	repos.Attachments.thumbnail.Enabled = true
	topic, err := pubsub.OpenTopic(ctx, topicURL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = topic.Shutdown(context.Background()) })
	sub, err := pubsub.OpenSubscription(ctx, topicURL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sub.Shutdown(context.Background()) })

	fixture := seedOfflineCommandFixture(t, repos, "thumbnail-topic")
	item, err := repos.Entities.Create(ctx, fixture.group.ID, EntityCreate{
		Name: "Topic item", EntityTypeID: fixture.itemType.ID,
	})
	require.NoError(t, err)
	content := []byte("photo bytes")
	created, upload := runOfflineAttachmentCreateFile(
		t, repos, fixture, uuid.New(), uuid.New(), item.ID,
		"attachment", "first.txt", "text/plain", content, OfflineCommandOptions{},
	)
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	require.NoError(t, repos.Attachments.DiscardOfflineUpload(ctx, fixture.group.ID, upload))

	secondID := uuid.New()
	repos.Attachments.notifyOfflineAttachmentCreated(ctx, fixture.group.ID, secondID, "second.txt", "/second")
	received := make([]string, 0, 2)
	for range 2 {
		message, receiveErr := sub.Receive(ctx)
		require.NoError(t, receiveErr, "thumbnail topic must remain open for later uploads")
		received = append(received, message.Metadata["attachment_id"])
		message.Ack()
	}
	assert.ElementsMatch(t, []string{createdResultAttachmentID(t, created), secondID.String()}, received)
}

func createdResultAttachmentID(t *testing.T, response OfflineCommandResponse) string {
	t.Helper()
	result := decodeOfflineCommandResult(t, response)
	require.NotNil(t, result.Records)
	require.Len(t, result.Records.Entities, 1)
	require.NotEmpty(t, result.Records.Entities[0].Attachments)
	return result.Records.Entities[0].Attachments[0].ID.String()
}
