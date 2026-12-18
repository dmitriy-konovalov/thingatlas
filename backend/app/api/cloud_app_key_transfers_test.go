package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	v1 "github.com/sysadminsmedia/homebox/backend/app/api/handlers/v1"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
)

func TestCloudAppKeyAttachmentAndArchiveTransfersFollowAccess(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantCommercialRight(t, a, subject, 1, 5, true)
	collection := createHostedCollectionHTTP(t, router, session.Raw, "Transfer household", http.StatusCreated)
	clock := newTestClock()
	newAppKeyStatus(t, a, clock, time.Minute)
	key := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Transfer","collections":[{"collectionId":%q,"access":"read"}]}`, collection), http.StatusCreated)

	// App-key attachment download uses only the Authorization header (no
	// derived token, no query secret).
	entity := createUsageEntityHTTP(t, router, session.Raw, collection, "Camera", http.StatusCreated)
	payload := strings.Repeat("attachment payload\n", 4096)
	upload := uploadUsageAttachment(t, router, session.Raw, collection, entity, "manual.txt", payload, http.StatusCreated)
	attachmentID := attachmentIDFromResponse(t, upload)
	path := "/api/v1/entities/" + entity.String() + "/attachments/" + attachmentID.String() + "?access_token=secret-must-be-ignored"
	cloudJSONRequest(t, router, http.MethodGet, path, key.Token, collection, "", http.StatusOK)

	// A transfer already in progress stops when the key is revoked.
	previous := v1.AttachmentAccessCheckInterval
	v1.AttachmentAccessCheckInterval = 0
	t.Cleanup(func() { v1.AttachmentAccessCheckInterval = previous })

	transfer := httptest.NewRequest(http.MethodGet,
		"https://pilot.example.test/api/v1/entities/"+entity.String()+"/attachments/"+attachmentID.String(), nil)
	transfer.Header.Set("Authorization", "Bearer "+key.Token)
	transfer.Header.Set("X-Tenant", collection.String())
	recorder := &revokingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		revoke: func() {
			ctx := services.NewContext(context.Background())
			ctx.UID = profile.ID
			require.NoError(t, a.services.AppKeys.Revoke(ctx, key.ID))
		},
	}
	router.ServeHTTP(recorder, transfer)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.NotEmpty(t, recorder.Body.Bytes(), "the transfer must start before access closes")
	require.Less(t, recorder.Body.Len(), len(payload),
		"an in-flight attachment transfer must stop delivering after key revocation")

	// Archive downloads behave the same way.
	secondKey := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Archive","collections":[{"collectionId":%q,"access":"read"}]}`, collection), http.StatusCreated)
	export := cloudJSONRequest(t, router, http.MethodPost, "/api/v1/group/exports", secondKey.Token, collection, "", http.StatusAccepted)
	var exported struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal(export.Body.Bytes(), &exported))
	artifact := collection.String() + "/exports/" + exported.ID.String() + ".zip"
	archivePayload := bytes.Repeat([]byte("archive payload\n"), 8192)
	bucket, err := blob.OpenBucket(ctx, a.repos.Attachments.GetConnString())
	require.NoError(t, err)
	require.NoError(t, bucket.WriteAll(ctx, a.repos.Attachments.GetFullPath(artifact), archivePayload, nil))
	require.NoError(t, bucket.Close())
	require.NoError(t, a.repos.Exports.SetCompleted(ctx, collection, exported.ID, artifact, int64(len(archivePayload))))

	download := httptest.NewRequest(http.MethodGet,
		"https://pilot.example.test/api/v1/group/exports/"+exported.ID.String()+"/download", nil)
	download.Header.Set("Authorization", "Bearer "+secondKey.Token)
	download.Header.Set("X-Tenant", collection.String())
	archiveRecorder := &revokingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		revoke: func() {
			ctx := services.NewContext(context.Background())
			ctx.UID = profile.ID
			require.NoError(t, a.services.AppKeys.Revoke(ctx, secondKey.ID))
		},
	}
	router.ServeHTTP(archiveRecorder, download)
	require.Equal(t, http.StatusOK, archiveRecorder.Code)
	require.NotEmpty(t, archiveRecorder.Body.Bytes(), "the archive transfer must start before access closes")
	require.Less(t, archiveRecorder.Body.Len(), len(archivePayload),
		"an in-flight archive transfer must stop delivering after key revocation")

	// After revocation the download endpoint refuses a new request.
	cloudJSONRequest(t, router, http.MethodGet,
		"/api/v1/group/exports/"+exported.ID.String()+"/download", secondKey.Token, collection, "", http.StatusUnauthorized)
}
