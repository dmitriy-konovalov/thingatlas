package v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"gocloud.dev/blob"

	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
	_ "github.com/sysadminsmedia/homebox/backend/pkgs/cgofreesqlite"
)

func newExportHandlerController(t *testing.T, waiting int) (*V1Controller, *repo.AllRepos) {
	t.Helper()
	ctx := context.Background()

	client, err := ent.Open("sqlite3", "file:"+uuid.NewString()+"?mode=memory&cache=shared&_fk=1&_time_format=sqlite")
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Schema.Create(ctx))

	bus := eventbus.New()
	storage := config.Storage{PrefixPath: "/", ConnString: "file://" + t.TempDir()}
	repos := repo.New(client, bus, storage, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	svc := services.New(repos,
		services.WithExportPlumbing(bus, client, storage, "mem://{{ .Topic }}", "sqlite3"),
		services.WithExportQueue(config.ExportQueueConfig{Running: 1, Waiting: waiting}),
	)
	return &V1Controller{svc: svc, repo: repos}, repos
}

func newExportHandlerGroup(t *testing.T, repos *repo.AllRepos) uuid.UUID {
	t.Helper()
	group, err := repos.Groups.GroupCreate(context.Background(), "export-http-"+uuid.NewString()[:8], uuid.Nil)
	require.NoError(t, err)
	return group.ID
}

func TestHandleExportsCreateReturnsQueueOutcomes(t *testing.T) {
	ctrl, repos := newExportHandlerController(t, 1)
	firstGroup := newExportHandlerGroup(t, repos)
	secondGroup := newExportHandlerGroup(t, repos)

	_, err := repos.Exports.Create(context.Background(), firstGroup)
	require.NoError(t, err)

	serve := func(gid uuid.UUID) (*httptest.ResponseRecorder, error) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/group/exports", nil)
		req = req.WithContext(services.SetTenantCtx(req.Context(), gid))
		w := httptest.NewRecorder()
		return w, ctrl.HandleExportsCreate()(w, req)
	}

	// The first collection already has an unfinished export.
	_, err = serve(firstGroup)
	var requestErr *validate.RequestError
	require.ErrorAs(t, err, &requestErr)
	require.Equal(t, http.StatusConflict, requestErr.Status)

	// The second collection would have to wait, but the waiting limit is one.
	w, err := serve(secondGroup)
	require.ErrorAs(t, err, &requestErr)
	require.Equal(t, http.StatusTooManyRequests, requestErr.Status)
	require.Equal(t, exportQueueRetryAfterSeconds, w.Header().Get("Retry-After"))
}

func TestExportArtifactExpired(t *testing.T) {
	now := time.Now()

	require.False(t, exportArtifactExpired(now.Add(-services.CollectionExportRetention+time.Minute)),
		"an archive inside the retention window must stay downloadable")
	require.True(t, exportArtifactExpired(now.Add(-services.CollectionExportRetention-time.Minute)),
		"an archive past the retention window must be refused")
}

func TestHandleCollectionImportParsesPreserveIDsQuery(t *testing.T) {
	cases := []struct {
		name       string
		query      string
		want       bool
		wantStatus int
	}{
		{name: "default false", query: "", want: false, wantStatus: http.StatusAccepted},
		{name: "preserve true", query: "?preserveIds=true", want: true, wantStatus: http.StatusAccepted},
		{name: "explicit false", query: "?preserveIds=false", want: false, wantStatus: http.StatusAccepted},
		{name: "invalid bool", query: "?preserveIds=definitely", want: false, wantStatus: http.StatusBadRequest},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			ctrl, repos := newExportHandlerController(t, 1)

			group, err := repos.Groups.GroupCreate(ctx, "import-http-"+uuid.NewString()[:8], uuid.Nil)
			require.NoError(t, err)
			user, err := repos.Users.Create(ctx, repo.UserCreate{
				Name:           "Import Owner",
				Email:          uuid.NewString() + "@example.test",
				DefaultGroupID: group.ID,
				IsOwner:        true,
			})
			require.NoError(t, err)

			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			part, err := form.CreateFormFile("file", "fixture.zip")
			require.NoError(t, err)
			_, err = part.Write([]byte("staged archive bytes"))
			require.NoError(t, err)
			require.NoError(t, form.Close())

			req := httptest.NewRequest(http.MethodPost, "/api/v1/group/import"+tc.query, &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			req = req.WithContext(services.SetUserCtx(
				services.SetTenantCtx(req.Context(), group.ID), &user, ""))

			w := httptest.NewRecorder()
			err = ctrl.HandleCollectionImport()(w, req)
			if tc.wantStatus != http.StatusAccepted {
				var requestErr *validate.RequestError
				require.ErrorAs(t, err, &requestErr)
				assert.Equal(t, tc.wantStatus, requestErr.Status)
				rows, listErr := repos.Exports.ListByGroup(ctx, group.ID)
				require.NoError(t, listErr)
				assert.Empty(t, rows, "a rejected query must not create an import job")
				return
			}
			require.NoError(t, err)
			require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
			assertNoParsedMultipartForm(t, req)

			var out repo.ExportOut
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
			assert.Equal(t, tc.want, out.PreserveIDs, "response must expose preserveIds")
			stored, err := repos.Exports.Get(ctx, group.ID, out.ID)
			require.NoError(t, err)
			assert.Equal(t, tc.want, stored.PreserveIDs, "stored import row must persist preserveIds")
		})
	}
}

func newImportHandlerFixture(t *testing.T) (*V1Controller, *repo.AllRepos, uuid.UUID, repo.UserOut) {
	t.Helper()
	ctx := context.Background()
	ctrl, repos := newExportHandlerController(t, 1)

	group, err := repos.Groups.GroupCreate(ctx, "import-http-"+uuid.NewString()[:8], uuid.Nil)
	require.NoError(t, err)
	user, err := repos.Users.Create(ctx, repo.UserCreate{
		Name:           "Import Owner",
		Email:          uuid.NewString() + "@example.test",
		DefaultGroupID: group.ID,
		IsOwner:        true,
	})
	require.NoError(t, err)
	return ctrl, repos, group.ID, user
}

func importMultipartBody(t *testing.T, field, filename string, payload []byte) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile(field, filename)
	require.NoError(t, err)
	_, err = part.Write(payload)
	require.NoError(t, err)
	require.NoError(t, form.Close())
	return body.Bytes(), form.FormDataContentType()
}

func assertNoParsedMultipartForm(t *testing.T, req *http.Request) {
	t.Helper()
	// MultipartReader stores an empty sentinel in MultipartForm so a later
	// ParseMultipartForm/FormFile call is refused. Parsed fields or files
	// mean the handler fell back to ParseMultipartForm and buffered the zip.
	if req.MultipartForm != nil {
		assert.Empty(t, req.MultipartForm.Value, "streaming import must not parse form fields")
		assert.Empty(t, req.MultipartForm.File, "streaming import must not parse multipart files")
	}
}

func importBlobKeys(t *testing.T, repos *repo.AllRepos, gid uuid.UUID) []string {
	t.Helper()
	ctx := context.Background()
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()

	prefix := repos.Attachments.GetFullPath(gid.String() + "/imports/")
	iter := bucket.List(&blob.ListOptions{Prefix: prefix})
	var keys []string
	for {
		obj, err := iter.Next(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		if obj.IsDir {
			continue
		}
		keys = append(keys, obj.Key)
	}
	return keys
}

type failingWriter struct{ err error }

func (f failingWriter) Write([]byte) (int, error) { return 0, f.err }

func TestUploadWriterLabelsWriteFailures(t *testing.T) {
	diskErr := errors.New("disk full")
	_, err := io.Copy(&uploadWriter{w: failingWriter{err: diskErr}}, strings.NewReader("archive bytes"))
	require.Error(t, err)

	var writeErr *uploadWriteError
	require.ErrorAs(t, err, &writeErr)
	assert.ErrorIs(t, writeErr, diskErr)
}

// failingReadCloser returns data and then fails instead of ending at EOF, like
// a client connection dropping mid-upload.
type failingReadCloser struct {
	data []byte
	err  error
}

func (f *failingReadCloser) Read(p []byte) (int, error) {
	if len(f.data) == 0 {
		return 0, f.err
	}
	n := copy(p, f.data)
	f.data = f.data[n:]
	return n, nil
}

func (f *failingReadCloser) Close() error { return nil }

func TestHandleCollectionImportCleansStagedBlobOnOversize(t *testing.T) {
	ctx := context.Background()
	ctrl, repos, gid, user := newImportHandlerFixture(t)
	body, contentType := importMultipartBody(t, "file", "archive.zip", bytes.Repeat([]byte("z"), 4096))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/group/import", nil)
	req.Header.Set("Content-Type", contentType)
	req.Body = http.MaxBytesReader(httptest.NewRecorder(), io.NopCloser(bytes.NewReader(body)), 512)
	req = req.WithContext(services.SetUserCtx(services.SetTenantCtx(req.Context(), gid), &user, ""))
	w := httptest.NewRecorder()

	err := ctrl.HandleCollectionImport()(w, req)
	var requestErr *validate.RequestError
	require.ErrorAs(t, err, &requestErr)
	assert.Equal(t, http.StatusRequestEntityTooLarge, requestErr.Status)
	assertNoParsedMultipartForm(t, req)
	assert.Empty(t, importBlobKeys(t, repos, gid), "oversized upload must not leave a staged blob")

	rows, listErr := repos.Exports.ListByGroup(ctx, gid)
	require.NoError(t, listErr)
	assert.Empty(t, rows, "oversized upload must not enqueue an import job")
}

func TestHandleCollectionImportCleansStagedBlobOnBrokenBody(t *testing.T) {
	ctx := context.Background()
	ctrl, repos, gid, user := newImportHandlerFixture(t)
	body, contentType := importMultipartBody(t, "file", "archive.zip", bytes.Repeat([]byte("z"), 4096))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/group/import", nil)
	req.Header.Set("Content-Type", contentType)
	req.Body = &failingReadCloser{
		data: body[:len(body)-50],
		err:  errors.New("connection reset by peer"),
	}
	req.ContentLength = int64(len(body))
	req = req.WithContext(services.SetUserCtx(services.SetTenantCtx(req.Context(), gid), &user, ""))
	w := httptest.NewRecorder()

	err := ctrl.HandleCollectionImport()(w, req)
	var requestErr *validate.RequestError
	require.ErrorAs(t, err, &requestErr)
	assert.Equal(t, http.StatusBadRequest, requestErr.Status)
	assertNoParsedMultipartForm(t, req)
	assert.Empty(t, importBlobKeys(t, repos, gid), "aborted upload must not leave a staged blob")

	rows, listErr := repos.Exports.ListByGroup(ctx, gid)
	require.NoError(t, listErr)
	assert.Empty(t, rows, "aborted upload must not enqueue an import job")
}
