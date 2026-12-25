package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"gocloud.dev/blob"
)

const (
	testOfflineEntityExistsField = "entityExists"
	testOfflineExpectedField     = "expected"
)

func offlineAttachmentCommandPath(collectionID uuid.UUID) string {
	return "/api/v1/offline/collections/" + collectionID.String() + "/attachments"
}

func offlineAttachmentSHA256(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func offlineAttachmentMultipartBody(
	t *testing.T,
	command []byte,
	fileName string,
	content []byte,
) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	commandPart, err := writer.CreateFormFile("command", "command.json")
	require.NoError(t, err)
	_, err = commandPart.Write(command)
	require.NoError(t, err)
	filePart, err := writer.CreateFormFile("file", fileName)
	require.NoError(t, err)
	_, err = filePart.Write(content)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	return body.Bytes(), writer.FormDataContentType()
}

func offlineAttachmentPOST(
	t *testing.T,
	router http.Handler,
	token string,
	collectionID uuid.UUID,
	command []byte,
	fileName string,
	content []byte,
) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := offlineAttachmentMultipartBody(t, command, fileName, content)
	r := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+offlineAttachmentCommandPath(collectionID), bytes.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func offlineAttachmentPayloadForAPI(
	attachmentID, entityID uuid.UUID,
	attachmentType, title, mimeType string,
	content []byte,
) map[string]any {
	return map[string]any{
		"attachmentId":           attachmentID.String(),
		testCommandEntityIDField: entityID.String(),
		"attachmentType":         attachmentType,
		"title":                  title,
		"primary":                false,
		"mimeType":               mimeType,
		"sizeBytes":              len(content),
		"sha256":                 offlineAttachmentSHA256(content),
	}
}

func offlineAttachmentCreateFileBody(
	t *testing.T,
	commandID, collectionID uuid.UUID,
	epoch, membership string,
	entityID, attachmentID uuid.UUID,
	title, attachmentType, mimeType string,
	content []byte,
) []byte {
	t.Helper()
	return offlineCommandBody(t, commandID, collectionID, epoch, membership, "attachment.createFile", offlineAttachmentPayloadForAPI(
		attachmentID, entityID, attachmentType, title, mimeType, content,
	), map[string]any{
		testOfflineEntityExistsField: true,
		"attachmentIdAbsent":         true,
	})
}

func offlineAttachmentKeyExists(t *testing.T, a *app, collectionID uuid.UUID, key string) bool {
	t.Helper()
	bucket, err := blob.OpenBucket(context.Background(), a.repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	_, err = bucket.Attributes(context.Background(), a.repos.Attachments.GetFullPath(key))
	return err == nil
}

func offlineAttachmentKeysInCollection(t *testing.T, a *app, collectionID uuid.UUID, suffixPrefix string) []string {
	t.Helper()
	bucket, err := blob.OpenBucket(context.Background(), a.repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	prefix := collectionID.String() + "/" + suffixPrefix
	iterator := bucket.List(&blob.ListOptions{Prefix: prefix})
	keys := []string{}
	for {
		obj, err := iterator.Next(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		keys = append(keys, obj.Key)
	}
	return keys
}

func offlineAttachmentCount(t *testing.T, a *app, collectionID uuid.UUID) int {
	t.Helper()
	count, err := a.db.Attachment.Query().
		Where(attachment.HasEntityWith(entity.HasGroupWith(group.ID(collectionID)))).
		Count(context.Background())
	require.NoError(t, err)
	return count
}

func offlineAttachmentQuotaBytes(t *testing.T, a *app, collectionID uuid.UUID) int64 {
	t.Helper()
	row, err := a.db.Group.Get(context.Background(), collectionID)
	require.NoError(t, err)
	return row.AttachmentBytes
}

func attachmentEntryFromResult(t *testing.T, result repo.OfflineCommandResult, entityID, attachmentID uuid.UUID) repo.OfflineSnapshotAttachment {
	t.Helper()
	require.NotNil(t, result.Records)
	for _, item := range result.Records.Entities {
		if item.ID != entityID {
			continue
		}
		for _, entry := range item.Attachments {
			if entry.ID == attachmentID {
				return entry
			}
		}
	}
	t.Fatalf("attachment %s not found in command result", attachmentID)
	return repo.OfflineSnapshotAttachment{}
}

func TestOfflineAttachmentCommandSelfHostAPI(t *testing.T) {
	a, token, router, group, _, snapshot, markerPath := selfHostOfflineFixture(t)
	ctx := context.Background()
	require.NotNil(t, snapshot.Write)
	require.NotEmpty(t, snapshot.Entities)
	itemID := snapshot.Entities[0].ID
	epoch := snapshot.Write.InstanceEpoch
	membership := snapshot.Write.MembershipID

	// A foreign collection's item is not reachable from this collection route.
	foreignGroup, _ := seedOfflineCollection(t, a, "Attachment foreign collection", uuid.Nil)
	foreignItemType, err := a.repos.EntityTypes.GetDefault(ctx, foreignGroup.ID, false)
	require.NoError(t, err)

	content := []byte("hello")
	commandID := uuid.New()
	attachmentID := uuid.New()
	commandBody := offlineAttachmentCreateFileBody(
		t, commandID, group.ID, epoch, membership, itemID,
		attachmentID, "../../offline-note.txt", "attachment", "text/plain", content,
	)
	response := offlineAttachmentPOST(t, router, token, group.ID, commandBody, "offline-note.txt", content)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assertOfflineNoStore(t, response)
	created := decodeOfflineCommandAPIResult(t, response)
	assert.Equal(t, "applied", created.Status)
	createdAttachment := attachmentEntryFromResult(t, created, itemID, attachmentID)
	assert.Equal(t, "offline-note.txt", createdAttachment.Title)
	assert.Equal(t, "text/plain", createdAttachment.MimeType)
	assert.Equal(t, int64(5), createdAttachment.SizeBytes)
	assert.Equal(t, 1, offlineAttachmentCount(t, a, group.ID))
	assert.Equal(t, int64(5), offlineAttachmentQuotaBytes(t, a, group.ID))
	stagingKey := group.ID.String() + "/offline-staging/" + commandID.String()
	assert.False(t, offlineAttachmentKeyExists(t, a, group.ID, stagingKey), "successful upload must remove staging")

	row, err := a.db.Attachment.Get(ctx, attachmentID)
	require.NoError(t, err)
	assert.True(t, offlineAttachmentKeyExists(t, a, group.ID, row.Path))
	bucket, err := blob.OpenBucket(ctx, a.repos.Attachments.GetConnString())
	require.NoError(t, err)
	stored, err := bucket.ReadAll(ctx, a.repos.Attachments.GetFullPath(row.Path))
	require.NoError(t, err)
	require.NoError(t, bucket.Close())
	assert.Equal(t, content, stored)

	// Replaying the exact multipart command after a lost response returns the
	// recorded bytes, one row and one quota charge.
	replay := offlineAttachmentPOST(t, router, token, group.ID, commandBody, "offline-note.txt", content)
	require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
	assert.Equal(t, response.Body.Bytes(), replay.Body.Bytes())
	assert.Equal(t, 1, offlineAttachmentCount(t, a, group.ID))
	assert.Equal(t, int64(5), offlineAttachmentQuotaBytes(t, a, group.ID))
	assert.False(t, offlineAttachmentKeyExists(t, a, group.ID, stagingKey))

	// Receipt lookup precedes body staging: an exact replay returns the
	// recorded result even when the retried file bytes are not re-read.
	tampered := offlineAttachmentPOST(t, router, token, group.ID, commandBody, "offline-note.txt", []byte("hellx"))
	require.Equal(t, http.StatusOK, tampered.Code, tampered.Body.String())
	assert.Equal(t, response.Body.Bytes(), tampered.Body.Bytes())
	assert.Equal(t, 1, offlineAttachmentCount(t, a, group.ID))
	assert.Equal(t, int64(5), offlineAttachmentQuotaBytes(t, a, group.ID))

	// A command-only replay part also returns the recorded result.
	var commandOnlyBuffer bytes.Buffer
	commandOnlyWriter := multipart.NewWriter(&commandOnlyBuffer)
	commandOnlyPart, err := commandOnlyWriter.CreateFormFile("command", "command.json")
	require.NoError(t, err)
	_, err = commandOnlyPart.Write(commandBody)
	require.NoError(t, err)
	require.NoError(t, commandOnlyWriter.Close())
	commandOnlyRequest := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+offlineAttachmentCommandPath(group.ID), bytes.NewReader(commandOnlyBuffer.Bytes()))
	commandOnlyRequest.Header.Set("Content-Type", commandOnlyWriter.FormDataContentType())
	commandOnlyRequest.Header.Set("Authorization", "Bearer "+token)
	commandOnlyRecorder := httptest.NewRecorder()
	router.ServeHTTP(commandOnlyRecorder, commandOnlyRequest)
	require.Equal(t, http.StatusOK, commandOnlyRecorder.Code, commandOnlyRecorder.Body.String())
	assert.Equal(t, response.Body.Bytes(), commandOnlyRecorder.Body.Bytes())

	// Same command ID with different content is refused without overwriting.
	changedBody := offlineAttachmentCreateFileBody(
		t, commandID, group.ID, epoch, membership, itemID,
		uuid.New(), "other.txt", "attachment", "text/plain", []byte("other"),
	)
	changed := offlineAttachmentPOST(t, router, token, group.ID, changedBody, "other.txt", []byte("other"))
	require.Equal(t, http.StatusConflict, changed.Code, changed.Body.String())
	assert.Equal(t, "command_id_conflict", decodeOfflineCommandAPIResult(t, changed).Code)
	assert.Equal(t, 1, offlineAttachmentCount(t, a, group.ID))
	assert.Equal(t, int64(5), offlineAttachmentQuotaBytes(t, a, group.ID))
	assert.False(t, offlineAttachmentKeyExists(t, a, group.ID, stagingKey))

	// Wrong declared hash/MIME is rejected with cleanup and no published file.
	wrongHashCommandID := uuid.New()
	wrongHashBody := offlineAttachmentCreateFileBody(
		t, wrongHashCommandID, group.ID, epoch, membership, itemID,
		uuid.New(), "wrong.txt", "attachment", "text/plain", content,
	)
	var wrongHashEnvelope map[string]any
	require.NoError(t, json.Unmarshal(wrongHashBody, &wrongHashEnvelope))
	payload := wrongHashEnvelope["payload"].(map[string]any)
	payload["sha256"] = offlineAttachmentSHA256([]byte("different"))
	wrongHashBody, err = json.Marshal(wrongHashEnvelope)
	require.NoError(t, err)
	wrongHash := offlineAttachmentPOST(t, router, token, group.ID, wrongHashBody, "wrong.txt", content)
	require.Equal(t, http.StatusConflict, wrongHash.Code, wrongHash.Body.String())
	wrongHashResult := decodeOfflineCommandAPIResult(t, wrongHash)
	assert.Equal(t, "rejected", wrongHashResult.Status)
	assert.Equal(t, "invalid_request", wrongHashResult.Code)
	assert.Equal(t, "sha256_mismatch", wrongHashResult.Reason)
	assert.Equal(t, 1, offlineAttachmentCount(t, a, group.ID))
	assert.False(t, offlineAttachmentKeyExists(t, a, group.ID, group.ID.String()+"/offline-staging/"+wrongHashCommandID.String()))

	wrongMimeCommandID := uuid.New()
	wrongMimeBody := offlineAttachmentCreateFileBody(
		t, wrongMimeCommandID, group.ID, epoch, membership, itemID,
		uuid.New(), "wrong-mime.txt", "attachment", "image/png", content,
	)
	wrongMime := offlineAttachmentPOST(t, router, token, group.ID, wrongMimeBody, "wrong-mime.txt", content)
	require.Equal(t, http.StatusConflict, wrongMime.Code, wrongMime.Body.String())
	wrongMimeResult := decodeOfflineCommandAPIResult(t, wrongMime)
	assert.Equal(t, "rejected", wrongMimeResult.Status)
	assert.Equal(t, "mime_type_mismatch", wrongMimeResult.Reason)
	assert.False(t, offlineAttachmentKeyExists(t, a, group.ID, group.ID.String()+"/offline-staging/"+wrongMimeCommandID.String()))

	// Missing and foreign entities are record_missing and leave no staging or row.
	missingID := uuid.New()
	missingCommandID := uuid.New()
	missingBody := offlineAttachmentCreateFileBody(
		t, missingCommandID, group.ID, epoch, membership, missingID,
		uuid.New(), "missing.txt", "attachment", "text/plain", content,
	)
	missing := offlineAttachmentPOST(t, router, token, group.ID, missingBody, "missing.txt", content)
	require.Equal(t, http.StatusConflict, missing.Code, missing.Body.String())
	assert.Equal(t, "record_missing", decodeOfflineCommandAPIResult(t, missing).Code)
	assert.False(t, offlineAttachmentKeyExists(t, a, group.ID, group.ID.String()+"/offline-staging/"+missingCommandID.String()))
	foreignItem, err := a.repos.Entities.Create(ctx, foreignGroup.ID, repo.EntityCreate{Name: "Foreign target", EntityTypeID: foreignItemType.ID})
	require.NoError(t, err)
	_ = foreignItem
	foreignBody := offlineAttachmentCreateFileBody(
		t, uuid.New(), group.ID, epoch, membership, foreignItem.ID,
		uuid.New(), "foreign.txt", "attachment", "text/plain", content,
	)
	foreign := offlineAttachmentPOST(t, router, token, group.ID, foreignBody, "foreign.txt", content)
	require.Equal(t, http.StatusConflict, foreign.Code, foreign.Body.String())
	assert.Equal(t, "record_missing", decodeOfflineCommandAPIResult(t, foreign).Code)
	assert.Equal(t, 1, offlineAttachmentCount(t, a, group.ID))
	assert.Equal(t, 0, offlineAttachmentCount(t, a, foreignGroup.ID))

	// Technical ceiling is a consistent rejected result with no row/charge/blob.
	a.repos.Attachments.SetSizeLimit(5)
	ceilingCommandID := uuid.New()
	ceilingBody := offlineAttachmentCreateFileBody(
		t, ceilingCommandID, group.ID, epoch, membership, itemID,
		uuid.New(), "ceiling.txt", "attachment", "text/plain", []byte("xy"),
	)
	ceiling := offlineAttachmentPOST(t, router, token, group.ID, ceilingBody, "ceiling.txt", []byte("xy"))
	require.Equal(t, http.StatusConflict, ceiling.Code, ceiling.Body.String())
	ceilingResult := decodeOfflineCommandAPIResult(t, ceiling)
	assert.Equal(t, "rejected", ceilingResult.Status)
	assert.Equal(t, "attachment_storage_full", ceilingResult.Code)
	assert.Equal(t, 1, offlineAttachmentCount(t, a, group.ID))
	assert.Equal(t, int64(5), offlineAttachmentQuotaBytes(t, a, group.ID))
	assert.False(t, offlineAttachmentKeyExists(t, a, group.ID, group.ID.String()+"/offline-staging/"+ceilingCommandID.String()))
	a.repos.Attachments.SetSizeLimit(0)

	// External link command stores metadata only and never writes file bytes.
	linkID := uuid.New()
	linkBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "attachment.createLink", map[string]any{
		"attachmentId":           linkID.String(),
		testCommandEntityIDField: itemID.String(),
		"sourceType":             "link",
		"externalId":             "https://example.com/manual?token=secret",
		"title":                  "",
		"attachmentType":         "manual",
	}, map[string]any{
		testOfflineEntityExistsField: true,
		"attachmentIdAbsent":         true,
	})
	link := offlineCommandPOST(t, router, token, group.ID, linkBody)
	require.Equal(t, http.StatusOK, link.Code, link.Body.String())
	linkResult := decodeOfflineCommandAPIResult(t, link)
	assert.Equal(t, "applied", linkResult.Status)
	linkEntry := attachmentEntryFromResult(t, linkResult, itemID, linkID)
	assert.True(t, linkEntry.ExternalLink)
	assert.Equal(t, repo.MimeTypeLinkURL, linkEntry.MimeType)
	assert.Equal(t, "https://example.com/manual", linkEntry.Title)
	assert.Equal(t, int64(5), offlineAttachmentQuotaBytes(t, a, group.ID))
	assert.Empty(t, offlineAttachmentKeysInCollection(t, a, group.ID, "offline-staging/"))
	linkFile := offlineRequest(t, router, http.MethodGet, offlineFilePath(group.ID, linkID), token, nil)
	require.Equal(t, http.StatusNotFound, linkFile.Code, linkFile.Body.String())
	assert.Equal(t, "file_unavailable", offlineErrorCode(t, linkFile))
	assertOfflineNoStore(t, linkFile)

	// Update then delete through the JSON command route returns authoritative records.
	updateBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "attachment.update", map[string]any{
		testCommandEntityIDField: itemID.String(),
		"attachmentId":           attachmentID.String(),
		"set":                    map[string]any{"title": "renamed.txt"},
		testOfflineExpectedField: map[string]any{"title": "offline-note.txt"},
	}, map[string]any{
		testOfflineEntityExistsField: true,
		"attachmentExists":           true,
	})
	updated := offlineCommandPOST(t, router, token, group.ID, updateBody)
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	assert.Equal(t, "renamed.txt", attachmentEntryFromResult(t, decodeOfflineCommandAPIResult(t, updated), itemID, attachmentID).Title)
	freshSnapshot := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), token, nil))
	freshAttachment := attachmentEntryFromResult(t, repo.OfflineCommandResult{Records: &repo.OfflineCommandResultRecords{Entities: freshSnapshot.Entities}}, itemID, attachmentID)
	deleteBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "attachment.delete", map[string]any{
		testCommandEntityIDField: itemID.String(),
		"attachmentId":           attachmentID.String(),
		"expectedVersion":        freshAttachment.Version,
	}, map[string]any{
		testOfflineEntityExistsField: true,
		"attachmentExists":           true,
	})
	deleted := offlineCommandPOST(t, router, token, group.ID, deleteBody)
	require.Equal(t, http.StatusOK, deleted.Code, deleted.Body.String())
	deletedResult := decodeOfflineCommandAPIResult(t, deleted)
	require.NotNil(t, deletedResult.Removed)
	assert.Contains(t, deletedResult.Removed.Attachments, attachmentID)
	assert.Equal(t, 1, offlineAttachmentCount(t, a, group.ID), "the external link metadata row remains")
	assert.Equal(t, int64(0), offlineAttachmentQuotaBytes(t, a, group.ID))
	assert.False(t, offlineAttachmentKeyExists(t, a, group.ID, row.Path))

	// The command part must arrive before the file part so access and write
	// gates are checked before any file bytes are accepted.
	fileFirstBody := offlineAttachmentCreateFileBody(
		t, uuid.New(), group.ID, epoch, membership, itemID,
		uuid.New(), "file-first.txt", "attachment", "text/plain", []byte("order"),
	)
	var fileFirstBuffer bytes.Buffer
	fileFirstWriter := multipart.NewWriter(&fileFirstBuffer)
	fileFirstPart, err := fileFirstWriter.CreateFormFile("file", "file-first.txt")
	require.NoError(t, err)
	_, err = fileFirstPart.Write([]byte("order"))
	require.NoError(t, err)
	fileFirstCommandPart, err := fileFirstWriter.CreateFormFile("command", "command.json")
	require.NoError(t, err)
	_, err = fileFirstCommandPart.Write(fileFirstBody)
	require.NoError(t, err)
	require.NoError(t, fileFirstWriter.Close())
	fileFirstRequest := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+offlineAttachmentCommandPath(group.ID), bytes.NewReader(fileFirstBuffer.Bytes()))
	fileFirstRequest.Header.Set("Content-Type", fileFirstWriter.FormDataContentType())
	fileFirstRequest.Header.Set("Authorization", "Bearer "+token)
	fileFirstRecorder := httptest.NewRecorder()
	router.ServeHTTP(fileFirstRecorder, fileFirstRequest)
	require.Equal(t, http.StatusBadRequest, fileFirstRecorder.Code, fileFirstRecorder.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, fileFirstRecorder))
	assert.Equal(t, 1, offlineAttachmentCount(t, a, group.ID))

	// Closed self-host marker fails closed with epoch_closed and no row/staging.
	writeOfflineMarker(t, markerPath, epoch, false)
	closedID := uuid.New()
	closedCommandID := uuid.New()
	closedBody := offlineAttachmentCreateFileBody(
		t, closedCommandID, group.ID, epoch, membership, itemID,
		closedID, "closed.txt", "attachment", "text/plain", content,
	)
	closed := offlineAttachmentPOST(t, router, token, group.ID, closedBody, "closed.txt", content)
	require.Equal(t, http.StatusConflict, closed.Code, closed.Body.String())
	closedResult := decodeOfflineCommandAPIResult(t, closed)
	assert.Equal(t, "outcome_unknown", closedResult.Status)
	assert.Equal(t, "epoch_closed", closedResult.Code)
	assert.Equal(t, 1, offlineAttachmentCount(t, a, group.ID))
	assert.Empty(t, offlineAttachmentKeysInCollection(t, a, group.ID, "offline-staging/"))
}

type offlineRevokingBodyReader struct {
	data     []byte
	offset   int
	revoked  bool
	onRead   func()
	readStep int
}

func (r *offlineRevokingBodyReader) Read(p []byte) (int, error) {
	if r.offset >= len(r.data) {
		return 0, io.EOF
	}
	limit := len(p)
	if r.readStep > 0 && limit > r.readStep {
		limit = r.readStep
	}
	if remaining := len(r.data) - r.offset; limit > remaining {
		limit = remaining
	}
	n := copy(p[:limit], r.data[r.offset:r.offset+limit])
	r.offset += n
	if !r.revoked && r.onRead != nil {
		r.revoked = true
		r.onRead()
	}
	return n, nil
}

func TestOfflineAttachmentUploadAccessCheckAndCleanup(t *testing.T) {
	a, token, router, group, _, snapshot, _ := selfHostOfflineFixture(t)
	ctx := context.Background()
	require.NotNil(t, snapshot.Write)
	require.NotEmpty(t, snapshot.Entities)
	itemID := snapshot.Entities[0].ID
	epoch := snapshot.Write.InstanceEpoch
	membership := snapshot.Write.MembershipID

	// Truncated multipart body: no row, no canonical blob and staging cleaned.
	content := []byte("hello")
	commandID := uuid.New()
	commandBody := offlineAttachmentCreateFileBody(
		t, commandID, group.ID, epoch, membership, itemID,
		uuid.New(), "truncated.txt", "attachment", "text/plain", content,
	)
	body, contentType := offlineAttachmentMultipartBody(t, commandBody, "truncated.txt", content)
	truncated := body[:len(body)-12]
	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+offlineAttachmentCommandPath(group.ID), bytes.NewReader(truncated))
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, recorder))
	assertOfflineNoStore(t, recorder)
	assert.Equal(t, 0, offlineAttachmentCount(t, a, group.ID))
	assert.Equal(t, int64(0), offlineAttachmentQuotaBytes(t, a, group.ID))
	assert.False(t, offlineAttachmentKeyExists(t, a, group.ID, group.ID.String()+"/offline-staging/"+commandID.String()))

	// Access loss while the body is being received is rechecked before commit.
	profile, err := a.services.User.GetSelf(ctx, token)
	require.NoError(t, err)
	accessCommandID := uuid.New()
	accessBody := offlineAttachmentCreateFileBody(
		t, accessCommandID, group.ID, epoch, membership, itemID,
		uuid.New(), "revoked.txt", "attachment", "text/plain", content,
	)
	fullBody, contentType := offlineAttachmentMultipartBody(t, accessBody, "revoked.txt", content)
	reader := &offlineRevokingBodyReader{
		data:     fullBody,
		readStep: 64,
		onRead: func() {
			require.NoError(t, a.repos.Groups.RemoveMember(ctx, group.ID, profile.ID))
		},
	}
	revokeRequest := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+offlineAttachmentCommandPath(group.ID), reader)
	revokeRequest.Header.Set("Content-Type", contentType)
	revokeRequest.Header.Set("Authorization", "Bearer "+token)
	revoked := httptest.NewRecorder()
	router.ServeHTTP(revoked, revokeRequest)
	require.Equal(t, http.StatusForbidden, revoked.Code, revoked.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, revoked))
	assertOfflineNoStore(t, revoked)
	assert.Equal(t, 0, offlineAttachmentCount(t, a, group.ID))
	assert.Equal(t, int64(0), offlineAttachmentQuotaBytes(t, a, group.ID))
	assert.Empty(t, offlineAttachmentKeysInCollection(t, a, group.ID, "offline-staging/"))
	assert.Empty(t, offlineAttachmentKeysInCollection(t, a, group.ID, "documents/"))
}

func TestOfflineAttachmentCommandHostedCommercialAndRestore(t *testing.T) {
	// Commercial attachment allowance applies owner-wide and rejects cleanly.
	f := newCloudIsolationFixture(t)
	ctx := context.Background()
	itemType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.first, false)
	require.NoError(t, err)
	item, err := f.app.repos.Entities.Create(ctx, f.first, repo.EntityCreate{Name: "Hosted attachment item", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	grantCommercialRightWithLimits(t, f.app, f.sharedSubject, 2, 100, 0, 4, true)
	hostedSnapshot := decodeOfflineSnapshot(t, offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.shared, nil))
	require.NotNil(t, hostedSnapshot.Write)
	content := []byte("hello")
	commandID := uuid.New()
	commandBody := offlineAttachmentCreateFileBody(
		t, commandID, f.first, hostedSnapshot.Write.InstanceEpoch, hostedSnapshot.Write.MembershipID,
		item.ID, uuid.New(), "over-limit.txt", "attachment", "text/plain", content,
	)
	limited := offlineAttachmentPOST(t, f.router, f.shared, f.first, commandBody, "over-limit.txt", content)
	require.Equal(t, http.StatusConflict, limited.Code, limited.Body.String())
	limitedResult := decodeOfflineCommandAPIResult(t, limited)
	assert.Equal(t, "rejected", limitedResult.Status)
	assert.Equal(t, "limit_exceeded", limitedResult.Code)
	assert.Equal(t, 0, offlineAttachmentCount(t, f.app, f.first))
	assert.Equal(t, int64(0), offlineAttachmentQuotaBytes(t, f.app, f.first))
	assert.False(t, offlineAttachmentKeyExists(t, f.app, f.first, f.first.String()+"/offline-staging/"+commandID.String()))

	// Foreign collection is refused before any upload processing.
	foreign := offlineAttachmentPOST(t, f.router, f.otherOwner, f.first, commandBody, "over-limit.txt", content)
	require.Equal(t, http.StatusForbidden, foreign.Code, foreign.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreign))

	// Hosted restore write gate refuses uploads while writes are closed and
	// returns epoch_closed after reconciliation rotates the replay epoch.
	a, router, session := newCloudTestApp(t)
	owner, subject := newHostedProfile(t, a)
	now := time.Now().UTC().Truncate(time.Second)
	commercialBody := snapshotBody(testCloudInstanceID, subject, 1, 100, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, commercialBody, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Attachment restore writes", http.StatusCreated)
	restoreItemType, err := a.repos.EntityTypes.GetDefault(ctx, collection, false)
	require.NoError(t, err)
	restoreItem, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{Name: "Restore upload item", EntityTypeID: restoreItemType.ID})
	require.NoError(t, err)
	before := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, before.Write)
	_ = session
	restoreCommandID := uuid.New()
	restoreBody := offlineAttachmentCreateFileBody(
		t, restoreCommandID, collection, before.Write.InstanceEpoch, before.Write.MembershipID,
		restoreItem.ID, uuid.New(), "paused.txt", "attachment", "text/plain", content,
	)
	require.NoError(t, a.services.Restore.Start(ctx, "attachment-restore", now.Add(-time.Hour)))
	deliverCommercial(t, router, testCloudCommercialToken, commercialBody, http.StatusOK)
	token = loginHosted(t, a, owner)
	paused := offlineAttachmentPOST(t, router, token, collection, restoreBody, "paused.txt", content)
	require.Equal(t, http.StatusServiceUnavailable, paused.Code, paused.Body.String())
	assert.Equal(t, "write_paused", offlineErrorCode(t, paused))
	assertOfflineNoStore(t, paused)
	assert.Equal(t, 0, offlineAttachmentCount(t, a, collection))
	assert.False(t, offlineAttachmentKeyExists(t, a, collection, collection.String()+"/offline-staging/"+restoreCommandID.String()))

	_, err = a.services.Restore.Reconcile(ctx, "attachment-restore")
	require.NoError(t, err)
	after := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, after.Write)
	assert.NotEqual(t, before.Write.InstanceEpoch, after.Write.InstanceEpoch)
	closed := offlineAttachmentPOST(t, router, token, collection, restoreBody, "paused.txt", content)
	require.Equal(t, http.StatusConflict, closed.Code, closed.Body.String())
	closedResult := decodeOfflineCommandAPIResult(t, closed)
	assert.Equal(t, "outcome_unknown", closedResult.Status)
	assert.Equal(t, "epoch_closed", closedResult.Code)
	assert.Equal(t, 0, offlineAttachmentCount(t, a, collection))

	freshID := uuid.New()
	freshCommandID := uuid.New()
	freshBody := offlineAttachmentCreateFileBody(
		t, freshCommandID, collection, after.Write.InstanceEpoch, after.Write.MembershipID,
		restoreItem.ID, freshID, "fresh.txt", "attachment", "text/plain", content,
	)
	fresh := offlineAttachmentPOST(t, router, token, collection, freshBody, "fresh.txt", content)
	require.Equal(t, http.StatusOK, fresh.Code, fresh.Body.String())
	assert.Equal(t, "applied", decodeOfflineCommandAPIResult(t, fresh).Status)
	assert.Equal(t, 1, offlineAttachmentCount(t, a, collection))
}

func TestOfflineAttachmentUploadTooLargeCleansStaging(t *testing.T) {
	a, session := newAuthTestApp(t)
	a.conf.Web.MaxUploadSize = 1
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	group, item := seedOfflineCollection(t, a, "Attachment upload limit", profile.ID)
	state, err := a.repos.Offline.Current(ctx)
	require.NoError(t, err)
	require.NotNil(t, state)
	markerPath := t.TempDir() + "/offline-epoch"
	t.Setenv("HBOX_OFFLINE_EPOCH_FILE", markerPath)
	writeOfflineMarker(t, markerPath, state.InstanceEpoch, true)
	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(group.ID), session.Raw, nil))
	require.NotNil(t, snapshot.Write)
	content := bytes.Repeat([]byte("x"), (1<<20)+1)
	commandID := uuid.New()
	commandBody := offlineAttachmentCreateFileBody(
		t, commandID, group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		item.ID, uuid.New(), "too-large.bin", "attachment", "application/octet-stream", content,
	)
	response := offlineAttachmentPOST(t, router, session.Raw, group.ID, commandBody, "too-large.bin", content)
	require.Equal(t, http.StatusRequestEntityTooLarge, response.Code, response.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, response))
	assertOfflineNoStore(t, response)
	assert.Equal(t, 0, offlineAttachmentCount(t, a, group.ID))
	assert.Equal(t, int64(0), offlineAttachmentQuotaBytes(t, a, group.ID))
	assert.False(t, offlineAttachmentKeyExists(t, a, group.ID, group.ID.String()+"/offline-staging/"+commandID.String()))
	assert.Empty(t, offlineAttachmentKeysInCollection(t, a, group.ID, "offline-staging/"))
}

func TestOfflineAttachmentUploadHostedSessionRevokedDuringUpload(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()
	owner, subject := newHostedProfile(t, a)
	now := time.Now().UTC().Truncate(time.Second)
	commercialBody := snapshotBody(testCloudInstanceID, subject, 1, 100, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, commercialBody, http.StatusOK)
	collection := createHostedCollectionHTTP(t, router, loginHosted(t, a, owner), "Attachment session revoke", http.StatusCreated)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, collection, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{Name: "Session upload item", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	tokens, err := a.services.User.LoginHostedIdentityWithSession(
		ctx, *owner.OidcIssuer, *owner.OidcSubject, owner.Email, owner.Name,
		"sid-attachment-upload", "provider-access", "provider-refresh", "provider-id", now.Add(time.Hour),
	)
	require.NoError(t, err)
	require.NotEqual(t, uuid.Nil, tokens.HostedSessionID)
	_, err = a.db.HostedSession.UpdateOneID(tokens.HostedSessionID).
		SetLeaseUntil(now.Add(time.Hour)).
		SetLeaseCheckedAt(now).
		Save(ctx)
	require.NoError(t, err)
	token := tokens.Raw
	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, snapshot.Write)

	content := []byte("hello")
	commandID := uuid.New()
	commandBody := offlineAttachmentCreateFileBody(
		t, commandID, collection, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		item.ID, uuid.New(), "revoked-session.txt", "attachment", "text/plain", content,
	)
	fullBody, contentType := offlineAttachmentMultipartBody(t, commandBody, "revoked-session.txt", content)
	reader := &offlineRevokingBodyReader{
		data:     fullBody,
		readStep: 64,
		onRead: func() {
			require.NoError(t, a.services.HostedSessions.Revoke(ctx, tokens.HostedSessionID, "test_upload_revoke"))
		},
	}
	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+offlineAttachmentCommandPath(collection), reader)
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusUnauthorized, recorder.Code, recorder.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, recorder))
	assertOfflineNoStore(t, recorder)
	assert.Equal(t, 0, offlineAttachmentCount(t, a, collection))
	assert.Equal(t, int64(0), offlineAttachmentQuotaBytes(t, a, collection))
	assert.Empty(t, offlineAttachmentKeysInCollection(t, a, collection, "offline-staging/"))
	assert.Empty(t, offlineAttachmentKeysInCollection(t, a, collection, "documents/"))
}

func TestOfflineAttachmentUploadHostedConsentWithdrawnDuringUpload(t *testing.T) {
	f := newCloudIsolationFixture(t)
	ctx := context.Background()
	itemType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.first, false)
	require.NoError(t, err)
	item, err := f.app.repos.Entities.Create(ctx, f.first, repo.EntityCreate{Name: "Consent upload item", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, f.router, http.MethodGet, offlineSnapshotPath(f.first), f.shared, nil))
	require.NotNil(t, snapshot.Write)

	var restricted atomic.Bool
	consentServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if restricted.Load() {
			_, _ = w.Write([]byte(`{"restricted":true,"revision":7}`))
			return
		}
		_, _ = w.Write([]byte(`{"restricted":false,"revision":7}`))
	}))
	t.Cleanup(consentServer.Close)
	consentGateFor(t, f.app, consentServer.URL)

	content := []byte("hello")
	commandID := uuid.New()
	commandBody := offlineAttachmentCreateFileBody(
		t, commandID, f.first, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		item.ID, uuid.New(), "consent-withdrawn.txt", "attachment", "text/plain", content,
	)
	fullBody, contentType := offlineAttachmentMultipartBody(t, commandBody, "consent-withdrawn.txt", content)
	reader := &offlineRevokingBodyReader{
		data:     fullBody,
		readStep: 64,
		onRead: func() {
			restricted.Store(true)
		},
	}
	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+offlineAttachmentCommandPath(f.first), reader)
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+f.shared)
	recorder := httptest.NewRecorder()
	f.router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
	assert.Equal(t, personalDataConsentRequiredCode, offlineErrorCode(t, recorder))
	assert.Equal(t, testConsentURL, recorder.Header().Get(personalDataConsentURLHeader))
	assertOfflineNoStore(t, recorder)
	assert.Equal(t, 0, offlineAttachmentCount(t, f.app, f.first))
	assert.Equal(t, int64(0), offlineAttachmentQuotaBytes(t, f.app, f.first))
	assert.Empty(t, offlineAttachmentKeysInCollection(t, f.app, f.first, "offline-staging/"))
	assert.Empty(t, offlineAttachmentKeysInCollection(t, f.app, f.first, "documents/"))
}

func TestOfflineAttachmentUploadRestoreFileGateClosed(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()
	owner, subject := newHostedProfile(t, a)
	now := time.Now().UTC().Truncate(time.Second)
	commercialBody := snapshotBody(testCloudInstanceID, subject, 1, 100, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, commercialBody, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Attachment restore file gate", http.StatusCreated)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, collection, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{Name: "Restore gate item", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	broken := createOfflineTestAttachment(t, a, item.ID, "broken.txt", []byte("restore me"))
	require.NoError(t, a.repos.Attachments.DeleteBlob(ctx, broken.Path))
	require.NoError(t, a.services.Restore.Start(ctx, "upload-file-gate", now.Add(-time.Hour)))
	_, err = a.services.Restore.Reconcile(ctx, "upload-file-gate")
	require.NoError(t, err)
	token = loginHosted(t, a, owner)
	deliverCommercial(t, router, testCloudCommercialToken, commercialBody, http.StatusOK)
	snapshot := decodeOfflineSnapshot(t, offlineRequest(t, router, http.MethodGet, offlineSnapshotPath(collection), token, nil))
	require.NotNil(t, snapshot.Write)

	content := []byte("hello")
	commandID := uuid.New()
	commandBody := offlineAttachmentCreateFileBody(
		t, commandID, collection, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		item.ID, uuid.New(), "unverified.txt", "attachment", "text/plain", content,
	)
	response := offlineAttachmentPOST(t, router, token, collection, commandBody, "unverified.txt", content)
	require.Equal(t, http.StatusServiceUnavailable, response.Code, response.Body.String())
	assert.Equal(t, "write_paused", offlineErrorCode(t, response))
	assertOfflineNoStore(t, response)
	assert.Equal(t, 1, offlineAttachmentCount(t, a, collection), "only the pre-existing broken attachment remains")
	assert.Empty(t, offlineAttachmentKeysInCollection(t, a, collection, "offline-staging/"))
	assert.False(t, offlineAttachmentKeyExists(t, a, collection, collection.String()+"/offline-staging/"+commandID.String()))
}

func TestOfflineAttachmentCommandRejectsMalformedShape(t *testing.T) {
	a, token, router, group, _, snapshot, _ := selfHostOfflineFixture(t)
	require.NotNil(t, snapshot.Write)
	ctx := context.Background()
	response := offlineRequest(t, router, http.MethodPost, offlineAttachmentCommandPath(group.ID), token, func(r *http.Request) {
		r.Header.Set("Content-Type", "application/json")
	})
	require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, response))
	assertOfflineNoStore(t, response)

	// createFile posted to the JSON command route is rejected; no file is created.
	jsonBody := offlineAttachmentCreateFileBody(
		t, uuid.New(), group.ID, snapshot.Write.InstanceEpoch, snapshot.Write.MembershipID,
		snapshot.Entities[0].ID, uuid.New(), "json.txt", "attachment", "text/plain", []byte("hello"),
	)
	jsonResponse := offlineCommandPOST(t, router, token, group.ID, jsonBody)
	require.Equal(t, http.StatusConflict, jsonResponse.Code, jsonResponse.Body.String())
	jsonResult := decodeOfflineCommandAPIResult(t, jsonResponse)
	assert.Equal(t, "rejected", jsonResult.Status)
	assert.Equal(t, "invalid_request", jsonResult.Code)
	assert.Equal(t, 0, offlineAttachmentCount(t, a, group.ID))

	// Malformed multipart with no command part is refused.
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	filePart, err := writer.CreateFormFile("file", "only.txt")
	require.NoError(t, err)
	_, err = filePart.Write([]byte("only file"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+offlineAttachmentCommandPath(group.ID), bytes.NewReader(body.Bytes()))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, recorder))
	assert.Equal(t, 0, offlineAttachmentCount(t, a, group.ID))
	assert.Empty(t, offlineAttachmentKeysInCollection(t, a, group.ID, "offline-staging/"))
	_ = ctx
}
