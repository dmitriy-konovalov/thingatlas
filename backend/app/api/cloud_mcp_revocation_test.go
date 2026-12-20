package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	v1 "github.com/sysadminsmedia/homebox/backend/app/api/handlers/v1"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

type mcpRevocationFixture struct {
	t          *testing.T
	app        *app
	public     http.Handler
	internal   http.Handler
	clock      *testClock
	session    string
	profileID  uuid.UUID
	subject    string
	collection uuid.UUID
	entity     uuid.UUID
	key        createdAppKey
	revision   int64
}

func newMCPRevocationFixture(t *testing.T, access string) *mcpRevocationFixture {
	t.Helper()
	a, public, session := newCloudTestApp(t)
	internal := newMCPInternalForTest(a, public)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	clock := newTestClock()
	f := &mcpRevocationFixture{
		t:         t,
		app:       a,
		public:    public,
		internal:  internal,
		clock:     clock,
		session:   session.Raw,
		profileID: profile.ID,
		subject:   subject,
		revision:  1,
	}
	f.recordMCP(repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"}, clock.Now().Add(time.Hour))
	newAppKeyStatus(t, a, clock, time.Minute)
	f.collection = createHostedCollectionHTTP(t, public, session.Raw, "MCP revocation household", http.StatusCreated)
	f.key = createAppKey(t, public, session.Raw,
		fmt.Sprintf(`{"name":"MCP revocation","collections":[{"collectionId":%q,"access":%q}]}`, f.collection, access),
		http.StatusCreated)
	f.entity = createUsageEntityHTTP(t, public, session.Raw, f.collection, "Camera", http.StatusCreated)
	return f
}

func (f *mcpRevocationFixture) recordMCP(owned, personal repo.CommercialScopeOutcome, features []string, expiresAt time.Time) {
	now := f.clock.Now().UTC()
	f.revision++
	recordMCPCommercialSnapshot(f.t, f.app, f.subject, f.revision, owned, personal, features,
		now.Add(-time.Minute), expiresAt, now)
}

func (f *mcpRevocationFixture) disableMCP() {
	f.recordMCP(repo.CommercialEnabled, repo.CommercialDisabled, []string{"mcp"}, f.clock.Now().Add(time.Hour))
}

func mcpSetHeaders(r *http.Request, token string, tenant uuid.UUID) {
	r.Header.Set("Authorization", "Bearer "+token)
	if tenant != uuid.Nil {
		r.Header.Set("X-Tenant", tenant.String())
	}
	r.Header.Set("X-ThingAtlas-MCP-Channel-Token", testCloudMCPChannelToken)
}

type revokingReader struct {
	reader io.Reader
	once   sync.Once
	revoke func()
}

func (r *revokingReader) Read(p []byte) (int, error) {
	r.once.Do(r.revoke)
	return r.reader.Read(p)
}

func TestCloudMCPAttachmentDownloadStopsWhenMCPCloses(t *testing.T) {
	f := newMCPRevocationFixture(t, "read")
	payload := strings.Repeat("attachment payload\n", 4096)
	upload := uploadUsageAttachment(t, f.public, f.session, f.collection, f.entity, "manual.txt", payload, http.StatusCreated)
	attachmentID := attachmentIDFromResponse(t, upload)
	path := "/api/v1/entities/" + f.entity.String() + "/attachments/" + attachmentID.String()

	previous := v1.AttachmentAccessCheckInterval
	v1.AttachmentAccessCheckInterval = 0
	t.Cleanup(func() { v1.AttachmentAccessCheckInterval = previous })

	transfer := httptest.NewRequest(http.MethodGet, "https://pilot.example.test"+path, nil)
	mcpSetHeaders(transfer, f.key.Token, f.collection)
	recorder := &revokingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		revoke:           f.disableMCP,
	}
	f.internal.ServeHTTP(recorder, transfer)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NotEmpty(t, recorder.Body.Bytes(), "the transfer must start before access closes")
	require.Less(t, recorder.Body.Len(), len(payload),
		"an in-flight MCP attachment transfer must stop after the personal mcp capability closes")
	require.Equal(t, fmt.Sprintf("%d", len(payload)), recorder.Header().Get("Content-Length"),
		"the client must see the full advertised length and treat the short body as incomplete")

	refused := mcpTestRequest(t, f.internal, http.MethodGet, path,
		f.key.Token, f.collection, testCloudMCPChannelToken, "", http.StatusForbidden)
	require.Equal(t, "mcp_not_enabled", responseCode(t, refused))

	// The same key keeps its direct REST behavior when only personal mcp closes.
	cloudJSONRequest(t, f.public, http.MethodGet, path, f.key.Token, f.collection, "", http.StatusOK)
}

func TestCloudMCPUploadRemovesIncompleteDataWhenMCPCloses(t *testing.T) {
	f := newMCPRevocationFixture(t, "write")
	body, contentType := multipartAttachmentBody(t, "manual.txt", strings.Repeat("upload payload\n", 4096))
	request := httptest.NewRequest(http.MethodPost,
		"https://pilot.example.test/api/v1/entities/"+f.entity.String()+"/attachments",
		&revokingReader{reader: body, revoke: f.disableMCP})
	request.Header.Set("Content-Type", contentType)
	mcpSetHeaders(request, f.key.Token, f.collection)
	uploaded := httptest.NewRecorder()
	f.internal.ServeHTTP(uploaded, request)
	require.Equal(t, http.StatusForbidden, uploaded.Code, uploaded.Body.String())
	require.Equal(t, "mcp_not_enabled", responseCode(t, uploaded))

	entity := cloudJSONRequest(t, f.public, http.MethodGet, "/api/v1/entities/"+f.entity.String(),
		f.session, f.collection, "", http.StatusOK)
	var result struct {
		Attachments []struct {
			ID uuid.UUID
		}
	}
	require.NoError(t, json.Unmarshal(entity.Body.Bytes(), &result))
	require.Empty(t, result.Attachments, "a refused MCP upload must not expose an attachment")

	bucket, err := blob.OpenBucket(context.Background(), f.app.repos.Attachments.GetConnString())
	require.NoError(t, err)
	t.Cleanup(func() { _ = bucket.Close() })
	prefix := f.app.repos.Attachments.GetFullPath(f.collection.String() + "/documents/")
	list := bucket.List(&blob.ListOptions{Prefix: prefix})
	for {
		_, err := list.Next(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		require.Fail(t, "a refused MCP upload must not leave an attachment blob")
	}

	// The same key keeps its direct REST behavior when only personal mcp closes.
	uploadUsageAttachment(t, f.public, f.key.Token, f.collection, f.entity, "rest.txt", "rest payload", http.StatusCreated)

	f.recordMCP(repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"}, f.clock.Now().Add(time.Hour))
	allowedBody, allowedType := multipartAttachmentBody(t, "allowed.txt", "allowed payload")
	allowedRequest := httptest.NewRequest(http.MethodPost,
		"https://pilot.example.test/api/v1/entities/"+f.entity.String()+"/attachments", allowedBody)
	allowedRequest.Header.Set("Content-Type", allowedType)
	mcpSetHeaders(allowedRequest, f.key.Token, f.collection)
	allowed := httptest.NewRecorder()
	f.internal.ServeHTTP(allowed, allowedRequest)
	require.Equal(t, http.StatusCreated, allowed.Code, allowed.Body.String())
}

func multipartAttachmentBody(t *testing.T, name, content string) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", name)
	require.NoError(t, err)
	_, err = part.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, form.WriteField("name", name))
	require.NoError(t, form.Close())
	return &body, form.FormDataContentType()
}

func TestCloudMCPArchiveDownloadStopsWhenMCPCloses(t *testing.T) {
	f := newMCPRevocationFixture(t, "read")
	ctx := context.Background()
	exported, err := f.app.repos.Exports.Create(ctx, f.collection)
	require.NoError(t, err)
	artifact := f.collection.String() + "/exports/" + exported.ID.String() + ".zip"
	archivePayload := bytes.Repeat([]byte("archive payload\n"), 8192)
	bucket, err := blob.OpenBucket(ctx, f.app.repos.Attachments.GetConnString())
	require.NoError(t, err)
	require.NoError(t, bucket.WriteAll(ctx, f.app.repos.Attachments.GetFullPath(artifact), archivePayload, nil))
	require.NoError(t, bucket.Close())
	require.NoError(t, f.app.repos.Exports.SetCompleted(ctx, f.collection, exported.ID, artifact, int64(len(archivePayload))))

	previous := v1.AttachmentAccessCheckInterval
	v1.AttachmentAccessCheckInterval = 0
	t.Cleanup(func() { v1.AttachmentAccessCheckInterval = previous })

	path := "/api/v1/group/exports/" + exported.ID.String() + "/download"
	download := httptest.NewRequest(http.MethodGet, "https://pilot.example.test"+path, nil)
	mcpSetHeaders(download, f.key.Token, f.collection)
	recorder := &revokingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		revoke:           f.disableMCP,
	}
	f.internal.ServeHTTP(recorder, download)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NotEmpty(t, recorder.Body.Bytes(), "the archive transfer must start before access closes")
	require.Less(t, recorder.Body.Len(), len(archivePayload),
		"an in-flight MCP archive transfer must stop after the personal mcp capability closes")
	require.Equal(t, fmt.Sprintf("%d", len(archivePayload)), recorder.Header().Get("Content-Length"))

	refused := mcpTestRequest(t, f.internal, http.MethodGet, path,
		f.key.Token, f.collection, testCloudMCPChannelToken, "", http.StatusForbidden)
	require.Equal(t, "mcp_not_enabled", responseCode(t, refused))

	// Direct REST keeps its existing behavior when only personal mcp closes.
	rest := cloudJSONRequest(t, f.public, http.MethodGet, path, f.key.Token, f.collection, "", http.StatusOK)
	require.Equal(t, archivePayload, rest.Body.Bytes())
}

func TestCloudMCPExportEnqueueRecordsOrigin(t *testing.T) {
	f := newMCPRevocationFixture(t, "read")
	ctx := context.Background()
	queued := mcpTestRequest(t, f.internal, http.MethodPost, "/api/v1/group/exports",
		f.key.Token, f.collection, testCloudMCPChannelToken, "", http.StatusAccepted)
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal(queued.Body.Bytes(), &created))
	rows, err := f.app.repos.Exports.ListByGroup(ctx, f.collection)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, repo.ExportOriginMCP, rows[0].Origin)
	require.Equal(t, created.ID, rows[0].ID)

	_, err = f.app.repos.Exports.Delete(ctx, f.collection, created.ID)
	require.NoError(t, err)
	f.disableMCP()

	rest := cloudJSONRequest(t, f.public, http.MethodPost, "/api/v1/group/exports",
		f.key.Token, f.collection, "", http.StatusAccepted)
	var restCreated struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rest.Body.Bytes(), &restCreated))
	rows, err = f.app.repos.Exports.ListByGroup(ctx, f.collection)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, restCreated.ID, rows[0].ID)
	require.Equal(t, repo.ExportOriginREST, rows[0].Origin)
}

func TestCloudMCPExportRestoreFailsQueuedWorkWithoutPublishing(t *testing.T) {
	f := newMCPRevocationFixture(t, "read")
	ctx := context.Background()
	queued := mcpTestRequest(t, f.internal, http.MethodPost, "/api/v1/group/exports",
		f.key.Token, f.collection, testCloudMCPChannelToken, "", http.StatusAccepted)
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal(queued.Body.Bytes(), &created))

	// Simulate an unfinished build that already wrote its temporary archive.
	bucket, err := blob.OpenBucket(ctx, f.app.repos.Attachments.GetConnString())
	require.NoError(t, err)
	require.NoError(t, bucket.WriteAll(ctx, f.app.repos.Attachments.GetFullPath(
		f.collection.String()+"/exports/"+created.ID.String()+".zip"), []byte("half-written"), nil))
	require.NoError(t, bucket.Close())

	require.NoError(t, f.app.services.Restore.Start(ctx, "mcp-export-restore", time.Now().UTC().Add(-time.Hour)))
	failed, err := f.app.repos.Exports.Get(ctx, f.collection, created.ID)
	require.NoError(t, err)
	require.Equal(t, "failed", failed.Status)
	require.Contains(t, failed.Error, "restore")
	require.Empty(t, failed.ArtifactPath)

	bucket, err = blob.OpenBucket(ctx, f.app.repos.Attachments.GetConnString())
	require.NoError(t, err)
	t.Cleanup(func() { _ = bucket.Close() })
	list := bucket.List(&blob.ListOptions{Prefix: f.app.repos.Attachments.GetFullPath(f.collection.String() + "/exports/")})
	_, err = list.Next(ctx)
	require.ErrorIs(t, err, io.EOF, "queued MCP export must not leave an archive after restore")
}

func TestCloudMCPAttachmentDownloadStopsWhenKeyRevoked(t *testing.T) {
	f := newMCPRevocationFixture(t, "read")
	payload := strings.Repeat("attachment payload\n", 4096)
	upload := uploadUsageAttachment(t, f.public, f.session, f.collection, f.entity, "manual.txt", payload, http.StatusCreated)
	attachmentID := attachmentIDFromResponse(t, upload)
	path := "/api/v1/entities/" + f.entity.String() + "/attachments/" + attachmentID.String()

	previous := v1.AttachmentAccessCheckInterval
	v1.AttachmentAccessCheckInterval = 0
	t.Cleanup(func() { v1.AttachmentAccessCheckInterval = previous })

	transfer := httptest.NewRequest(http.MethodGet, "https://pilot.example.test"+path, nil)
	mcpSetHeaders(transfer, f.key.Token, f.collection)
	recorder := &revokingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		revoke: func() {
			ctx := services.NewContext(context.Background())
			ctx.UID = f.profileID
			require.NoError(t, f.app.services.AppKeys.Revoke(ctx, f.key.ID))
		},
	}
	f.internal.ServeHTTP(recorder, transfer)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NotEmpty(t, recorder.Body.Bytes())
	require.Less(t, recorder.Body.Len(), len(payload))

	refused := mcpTestRequest(t, f.internal, http.MethodGet, path,
		f.key.Token, f.collection, testCloudMCPChannelToken, "", http.StatusUnauthorized)
	require.Equal(t, "invalid_app_key", responseCode(t, refused))
}

func TestCloudMCPTransferStopsWhenMembershipLost(t *testing.T) {
	f := newMCPRevocationFixture(t, "read")
	ctx := context.Background()
	guest, err := f.app.repos.Users.CreateHostedProfile(ctx, "MCP Guest",
		uuid.NewString()+"@example.test", testCloudIssuer, uuid.NewString())
	require.NoError(t, err)
	_, err = f.app.db.UserGroup.Create().
		SetUserID(guest.ID).SetGroupID(f.collection).SetRole(usergroup.RoleUser).Save(ctx)
	require.NoError(t, err)
	now := f.clock.Now().UTC()
	recordMCPCommercialSnapshot(t, f.app, *guest.OidcSubject, 1,
		repo.CommercialDisabled, repo.CommercialEnabled, []string{"mcp"},
		now.Add(-time.Minute), now.Add(time.Hour), now)
	guestSession := loginHosted(t, f.app, guest)
	guestKey := createAppKey(t, f.public, guestSession,
		fmt.Sprintf(`{"name":"Guest MCP","collections":[{"collectionId":%q,"access":"read"}]}`, f.collection),
		http.StatusCreated)

	payload := strings.Repeat("attachment payload\n", 4096)
	upload := uploadUsageAttachment(t, f.public, f.session, f.collection, f.entity, "manual.txt", payload, http.StatusCreated)
	attachmentID := attachmentIDFromResponse(t, upload)
	path := "/api/v1/entities/" + f.entity.String() + "/attachments/" + attachmentID.String()

	previous := v1.AttachmentAccessCheckInterval
	v1.AttachmentAccessCheckInterval = 0
	t.Cleanup(func() { v1.AttachmentAccessCheckInterval = previous })

	transfer := httptest.NewRequest(http.MethodGet, "https://pilot.example.test"+path, nil)
	mcpSetHeaders(transfer, guestKey.Token, f.collection)
	recorder := &revokingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		revoke: func() {
			_, err := f.app.db.UserGroup.Delete().
				Where(usergroup.GroupID(f.collection), usergroup.UserID(guest.ID)).Exec(ctx)
			require.NoError(t, err)
		},
	}
	f.internal.ServeHTTP(recorder, transfer)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.NotEmpty(t, recorder.Body.Bytes())
	require.Less(t, recorder.Body.Len(), len(payload))

	refused := mcpTestRequest(t, f.internal, http.MethodGet, path,
		guestKey.Token, f.collection, testCloudMCPChannelToken, "", http.StatusForbidden)
	require.Equal(t, "app_key_forbidden", responseCode(t, refused))
}

func TestCloudMCPAllowedCollectionWorksWhileNeighborClosed(t *testing.T) {
	f := newMCPRevocationFixture(t, "read")
	ctx := context.Background()
	neighbor := createHostedCollectionHTTP(t, f.public, f.session, "Closed neighbor", http.StatusCreated)

	guest, err := f.app.repos.Users.CreateHostedProfile(ctx, "MCP Neighbor Guest",
		uuid.NewString()+"@example.test", testCloudIssuer, uuid.NewString())
	require.NoError(t, err)
	for _, collection := range []uuid.UUID{f.collection, neighbor} {
		_, err = f.app.db.UserGroup.Create().
			SetUserID(guest.ID).SetGroupID(collection).SetRole(usergroup.RoleUser).Save(ctx)
		require.NoError(t, err)
	}
	now := f.clock.Now().UTC()
	recordMCPCommercialSnapshot(t, f.app, *guest.OidcSubject, 1,
		repo.CommercialDisabled, repo.CommercialEnabled, []string{"mcp"},
		now.Add(-time.Minute), now.Add(time.Hour), now)
	guestSession := loginHosted(t, f.app, guest)
	guestKey := createAppKey(t, f.public, guestSession, fmt.Sprintf(
		`{"name":"Neighbor MCP","collections":[{"collectionId":%q,"access":"write"},{"collectionId":%q,"access":"read"}]}`,
		f.collection, neighbor), http.StatusCreated)
	_, err = f.app.db.UserGroup.Delete().
		Where(usergroup.GroupID(neighbor), usergroup.UserID(guest.ID)).Exec(ctx)
	require.NoError(t, err)

	payload := strings.Repeat("attachment payload\n", 1024)
	upload := uploadUsageAttachment(t, f.public, f.session, f.collection, f.entity, "manual.txt", payload, http.StatusCreated)
	attachmentID := attachmentIDFromResponse(t, upload)
	download := mcpTestRequest(t, f.internal, http.MethodGet,
		"/api/v1/entities/"+f.entity.String()+"/attachments/"+attachmentID.String(),
		guestKey.Token, f.collection, testCloudMCPChannelToken, "", http.StatusOK)
	require.Equal(t, payload, download.Body.String())

	body, contentType := multipartAttachmentBody(t, "guest.txt", "guest upload")
	allowedUpload := httptest.NewRequest(http.MethodPost,
		"https://pilot.example.test/api/v1/entities/"+f.entity.String()+"/attachments", body)
	allowedUpload.Header.Set("Content-Type", contentType)
	mcpSetHeaders(allowedUpload, guestKey.Token, f.collection)
	uploaded := httptest.NewRecorder()
	f.internal.ServeHTTP(uploaded, allowedUpload)
	require.Equal(t, http.StatusCreated, uploaded.Code, uploaded.Body.String())

	mcpTestRequest(t, f.internal, http.MethodPost, "/api/v1/group/exports",
		guestKey.Token, f.collection, testCloudMCPChannelToken, "", http.StatusAccepted)

	closedNeighbor := mcpTestRequest(t, f.internal, http.MethodGet,
		"/api/v1/entities/"+f.entity.String()+"/attachments/"+attachmentID.String(),
		guestKey.Token, neighbor, testCloudMCPChannelToken, "", http.StatusForbidden)
	require.Equal(t, "app_key_forbidden", responseCode(t, closedNeighbor))
}
