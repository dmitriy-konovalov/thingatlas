package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "github.com/sysadminsmedia/homebox/backend/app/api/handlers/v1"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"gocloud.dev/blob"
)

func offlineFilePath(collectionID, fileID uuid.UUID) string {
	return "/api/v1/offline/collections/" + collectionID.String() + "/files/" + fileID.String()
}

func TestOfflineFilesSelfHostBytesAndIsolation(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)

	group, item := seedOfflineBackupKitCollection(t, a, "Офлайн-файлы", profile.ID)
	foreignGroup, foreignItem := seedOfflineBackupKitCollection(t, a, "Чужая коллекция", uuid.Nil)

	originalBytes := []byte("exact original bytes with 18 V details")
	original := createOfflineTestAttachmentOfType(t, a, item.ID, "дрель.txt", originalBytes, attachment.TypeAttachment)
	thumbnailBytes := []byte("exact thumbnail bytes")
	thumbnail := createOfflineTestAttachmentOfType(t, a, item.ID, "дрель-thumb.webp", thumbnailBytes, attachment.TypeThumbnail)
	require.NoError(t, a.db.Attachment.UpdateOneID(original.ID).SetThumbnailID(thumbnail.ID).Exec(ctx))
	external, err := a.repos.Attachments.CreateExternalLink(ctx, item.ID, "https://example.com/manual", "Внешняя ссылка", repo.MimeTypeLinkURL, attachment.TypeAttachment)
	require.NoError(t, err)
	foreign := createOfflineTestAttachment(t, a, foreignItem.ID, "секрет.txt", []byte("foreign secret bytes"))

	originalResponse := offlineRequest(t, router, http.MethodGet, offlineFilePath(group.ID, original.ID), session.Raw, nil)
	require.Equal(t, http.StatusOK, originalResponse.Code, originalResponse.Body.String())
	assertOfflineNoStore(t, originalResponse)
	assert.Equal(t, original.MimeType, originalResponse.Header().Get("Content-Type"))
	assert.Equal(t, originalBytes, originalResponse.Body.Bytes())
	assert.Empty(t, originalResponse.Header().Get("Location"))

	thumbnailResponse := offlineRequest(t, router, http.MethodGet, offlineFilePath(group.ID, thumbnail.ID), session.Raw, nil)
	require.Equal(t, http.StatusOK, thumbnailResponse.Code, thumbnailResponse.Body.String())
	assertOfflineNoStore(t, thumbnailResponse)
	assert.Equal(t, thumbnail.MimeType, thumbnailResponse.Header().Get("Content-Type"))
	assert.Equal(t, thumbnailBytes, thumbnailResponse.Body.Bytes())

	// External links are metadata only and are never redirected or fetched.
	externalResponse := offlineRequest(t, router, http.MethodGet, offlineFilePath(group.ID, external.ID), session.Raw, nil)
	require.Equal(t, http.StatusNotFound, externalResponse.Code, externalResponse.Body.String())
	assert.Equal(t, "file_unavailable", offlineErrorCode(t, externalResponse))
	assert.Empty(t, externalResponse.Header().Get("Location"))
	assert.NotContains(t, externalResponse.Body.String(), "example.com")
	assertOfflineNoStore(t, externalResponse)

	// A file of another collection is indistinguishable from a missing file.
	foreignResponse := offlineRequest(t, router, http.MethodGet, offlineFilePath(group.ID, foreign.ID), session.Raw, nil)
	unknownResponse := offlineRequest(t, router, http.MethodGet, offlineFilePath(group.ID, uuid.New()), session.Raw, nil)
	for _, response := range []*httptest.ResponseRecorder{foreignResponse, unknownResponse} {
		require.Equal(t, http.StatusNotFound, response.Code, response.Body.String())
		assert.Equal(t, "file_unavailable", offlineErrorCode(t, response))
		assert.NotContains(t, response.Body.String(), "foreign")
		assertOfflineNoStore(t, response)
	}

	// The path collection is the authority for membership and access.
	foreignCollection := offlineRequest(t, router, http.MethodGet, offlineFilePath(foreignGroup.ID, foreign.ID), session.Raw, nil)
	require.Equal(t, http.StatusForbidden, foreignCollection.Code, foreignCollection.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreignCollection))
	assertOfflineNoStore(t, foreignCollection)

	crossCollection := offlineRequest(t, router, http.MethodGet, offlineFilePath(foreignGroup.ID, original.ID), session.Raw, nil)
	require.Equal(t, http.StatusForbidden, crossCollection.Code, crossCollection.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, crossCollection))

	invalidFileID := offlineRequest(t, router, http.MethodGet, "/api/v1/offline/collections/"+group.ID.String()+"/files/not-a-uuid", session.Raw, nil)
	require.Equal(t, http.StatusBadRequest, invalidFileID.Code, invalidFileID.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, invalidFileID))
	assertOfflineNoStore(t, invalidFileID)

	tenantQuery := offlineRequest(t, router, http.MethodGet, offlineFilePath(group.ID, original.ID)+"?tenant="+foreignGroup.ID.String(), session.Raw, nil)
	require.Equal(t, http.StatusBadRequest, tenantQuery.Code, tenantQuery.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, tenantQuery))

	anonymous := offlineRequest(t, router, http.MethodGet, offlineFilePath(group.ID, original.ID), "", nil)
	require.Equal(t, http.StatusUnauthorized, anonymous.Code, anonymous.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, anonymous))
	assertOfflineNoStore(t, anonymous)

	// Removing the row makes the listed ID unavailable without deleting the copy.
	require.NoError(t, a.db.Attachment.DeleteOneID(original.ID).Exec(ctx))
	removed := offlineRequest(t, router, http.MethodGet, offlineFilePath(group.ID, original.ID), session.Raw, nil)
	require.Equal(t, http.StatusNotFound, removed.Code, removed.Body.String())
	assert.Equal(t, "file_unavailable", offlineErrorCode(t, removed))
	assertOfflineNoStore(t, removed)
}

type offlineFileRevokingRecorder struct {
	*httptest.ResponseRecorder
	revoke  func()
	revoked bool
}

func (r *offlineFileRevokingRecorder) Write(p []byte) (int, error) {
	if !r.revoked {
		r.revoked = true
		r.revoke()
	}
	return r.ResponseRecorder.Write(p)
}

func TestOfflineFilesSelfHostStopsWhenAccessClosesMidStream(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	group, item := seedOfflineBackupKitCollection(t, a, "Потоковый файл", profile.ID)
	payload := bytes.Repeat([]byte("x"), 512*1024)
	file := createOfflineTestAttachment(t, a, item.ID, "large.bin", payload)

	previous := v1.AttachmentAccessCheckInterval
	v1.AttachmentAccessCheckInterval = 0
	t.Cleanup(func() { v1.AttachmentAccessCheckInterval = previous })

	request := httptest.NewRequest(http.MethodGet, "https://pilot.example.test"+offlineFilePath(group.ID, file.ID), nil)
	request.Header.Set("Authorization", "Bearer "+session.Raw)
	recorder := &offlineFileRevokingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		revoke: func() {
			require.NoError(t, a.repos.Groups.RemoveMember(ctx, group.ID, profile.ID))
		},
	}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		router.ServeHTTP(recorder, request)
	}()
	require.Equal(t, http.ErrAbortHandler, recovered)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.NotEmpty(t, recorder.Body.Bytes(), "the transfer must start before access closes")
	require.Less(t, recorder.Body.Len(), len(payload))
	assertOfflineNoStore(t, recorder.ResponseRecorder)
}

func TestOfflineFilesHostedOutcomes(t *testing.T) {
	f := newCloudIsolationFixture(t)
	ctx := context.Background()
	itemType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.first, false)
	require.NoError(t, err)
	item, err := f.app.repos.Entities.Create(ctx, f.first, repo.EntityCreate{Name: "Hosted file item", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	fileBytes := []byte("hosted file bytes")
	file := createOfflineTestAttachment(t, f.app, item.ID, "hosted.txt", fileBytes)

	allowed := offlineRequest(t, f.router, http.MethodGet, offlineFilePath(f.first, file.ID), f.shared, nil)
	require.Equal(t, http.StatusOK, allowed.Code, allowed.Body.String())
	assert.Equal(t, fileBytes, allowed.Body.Bytes())
	assertOfflineNoStore(t, allowed)

	foreign := offlineRequest(t, f.router, http.MethodGet, offlineFilePath(f.first, file.ID), f.otherOwner, nil)
	unknown := offlineRequest(t, f.router, http.MethodGet, offlineFilePath(f.first, uuid.New()), f.otherOwner, nil)
	require.Equal(t, http.StatusForbidden, foreign.Code, foreign.Body.String())
	require.Equal(t, http.StatusForbidden, unknown.Code, unknown.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreign))
	assert.Equal(t, unknown.Body.String(), foreign.Body.String())
	assertOfflineNoStore(t, foreign)

	f.activity(f.first, 2, false)
	paused := offlineRequest(t, f.router, http.MethodGet, offlineFilePath(f.first, file.ID), f.shared, nil)
	require.Equal(t, http.StatusForbidden, paused.Code, paused.Body.String())
	assert.Equal(t, "collection_suspended", offlineErrorCode(t, paused))
	assertOfflineNoStore(t, paused)
	f.activity(f.first, 3, true)
	resumed := offlineRequest(t, f.router, http.MethodGet, offlineFilePath(f.first, file.ID), f.shared, nil)
	require.Equal(t, http.StatusOK, resumed.Code, resumed.Body.String())

	// Hosted consent refusals use the typed temporary refusal codes.
	consentServer := consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`)
	consentGateFor(t, f.app, consentServer.URL)
	required := offlineRequest(t, f.router, http.MethodGet, offlineFilePath(f.first, file.ID), f.shared, nil)
	require.Equal(t, http.StatusForbidden, required.Code, required.Body.String())
	assert.Equal(t, personalDataConsentRequiredCode, offlineErrorCode(t, required))
	assertOfflineNoStore(t, required)
	unavailableServer := consentTestServer(t, http.StatusServiceUnavailable, `{"error":"unavailable"}`)
	consentGateFor(t, f.app, unavailableServer.URL)
	unavailable := offlineRequest(t, f.router, http.MethodGet, offlineFilePath(f.first, file.ID), f.shared, nil)
	require.Equal(t, http.StatusForbidden, unavailable.Code, unavailable.Body.String())
	assert.Equal(t, personalDataConsentUnavailableCode, offlineErrorCode(t, unavailable))
	assertOfflineNoStore(t, unavailable)
}

func TestOfflineFilesHostedRestoreFileGate(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()
	owner, subject := newHostedProfile(t, a)
	now := time.Now().UTC().Truncate(time.Second)
	body := snapshotBody(testCloudInstanceID, subject, 1, 10, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Restore files archive", http.StatusCreated)

	itemType, err := a.repos.EntityTypes.GetDefault(ctx, collection, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{Name: "Restored file item", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	goodBytes := []byte("good restore file bytes")
	goodFile := createOfflineTestAttachment(t, a, item.ID, "good.txt", goodBytes)
	brokenFile := createOfflineTestAttachment(t, a, item.ID, "broken.txt", []byte("restore me"))
	require.NoError(t, a.repos.Attachments.DeleteBlob(ctx, brokenFile.Path))

	// An unprepared restore marker is an unknown/unavailable outcome.
	_, err = a.repos.Restore.Start(ctx, "unprepared-files", now.Add(-time.Hour), now.Add(-time.Minute))
	require.NoError(t, err)
	unprepared := offlineRequest(t, router, http.MethodGet, offlineFilePath(collection, goodFile.ID), token, nil)
	require.Equal(t, http.StatusServiceUnavailable, unprepared.Code, unprepared.Body.String())
	assert.Equal(t, "snapshot_unavailable", offlineErrorCode(t, unprepared))
	assertOfflineNoStore(t, unprepared)

	// Preparing the restore verifies files; the missing blob closes the file
	// gate while record reads remain available after commercial redelivery.
	require.NoError(t, a.services.Restore.Start(ctx, "", time.Time{}))
	token = loginHosted(t, a, owner)
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	gated := offlineRequest(t, router, http.MethodGet, offlineFilePath(collection, goodFile.ID), token, nil)
	require.Equal(t, http.StatusNotFound, gated.Code, gated.Body.String())
	assert.Equal(t, "file_unavailable", offlineErrorCode(t, gated))
	assertOfflineNoStore(t, gated)

	bucket, err := blob.OpenBucket(ctx, a.repos.Attachments.GetConnString())
	require.NoError(t, err)
	require.NoError(t, bucket.WriteAll(ctx, a.repos.Attachments.GetFullPath(brokenFile.Path), []byte("restore me"), nil))
	require.NoError(t, bucket.Close())

	reopened := offlineRequest(t, router, http.MethodGet, offlineFilePath(collection, goodFile.ID), token, nil)
	require.Equal(t, http.StatusOK, reopened.Code, reopened.Body.String())
	assert.Equal(t, goodBytes, reopened.Body.Bytes())
	assertOfflineNoStore(t, reopened)
}

func TestOfflineFilesSelfHostMissingBlob(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)

	group, item := seedOfflineBackupKitCollection(t, a, "Потерянный файл", profile.ID)
	file := createOfflineTestAttachment(t, a, item.ID, "потерян.txt", []byte("gone"))
	require.NoError(t, a.repos.Attachments.DeleteBlob(ctx, file.Path))

	response := offlineRequest(t, router, http.MethodGet, offlineFilePath(group.ID, file.ID), session.Raw, nil)
	require.Equal(t, http.StatusNotFound, response.Code, response.Body.String())
	assert.Equal(t, "file_unavailable", offlineErrorCode(t, response))
	assertOfflineNoStore(t, response)
}
