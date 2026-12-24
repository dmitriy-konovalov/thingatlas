package main

import (
	"archive/zip"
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

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/otel"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

func newImportUploadTestApp(t *testing.T, configure func(*config.Config)) (*app, http.Handler, services.UserAuthTokenDetail) {
	t.Helper()
	if !hasher.APIKeyPepperConfigured() {
		hasher.SetAPIKeyPepper([]byte("test-api-key-pepper-0123456789abcdef"))
	}
	a, session := newAuthTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	// Collection ZIP import is owner-only; the auth fixture creates a member,
	// so promote it to the collection owner for these tests.
	_, err = a.db.UserGroup.Update().
		Where(usergroup.UserID(profile.ID)).
		SetRole(usergroup.RoleOwner).
		Save(context.Background())
	require.NoError(t, err)
	storage := config.Storage{PrefixPath: "/", ConnString: a.repos.Attachments.GetConnString()}
	a.services = services.New(a.repos,
		services.WithExportPlumbing(a.bus, a.db, storage, "mem://{{ .Topic }}", "sqlite3"),
		services.WithExportQueue(config.ExportQueueConfig{Running: 1, Waiting: 10}),
	)
	a.conf.Web = config.WebConfig{
		MaxUploadSize:  10,
		MaxImportSize:  2048,
		MaxParseMemory: 64,
		ReadTimeout:    10 * time.Second,
		WriteTimeout:   10 * time.Second,
		IdleTimeout:    30 * time.Second,
	}
	if configure != nil {
		configure(a.conf)
	}

	routes := chi.NewRouter()
	a.mountRoutes(routes, errchain.New(mid.Errors(zerolog.Nop())), a.repos)
	router := chi.NewMux()
	applyServerMiddleware(router, a.conf, &otel.Provider{}, zerolog.Nop())
	router.Mount("/", routes)
	return a, router, session
}

func newImportUploadServer(t *testing.T, a *app, router http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(router)
	server.Config.ReadTimeout = a.conf.Web.ReadTimeout
	server.Config.WriteTimeout = a.conf.Web.WriteTimeout
	server.Config.IdleTimeout = a.conf.Web.IdleTimeout
	server.Start()
	t.Cleanup(server.Close)
	return server
}

func importUploadIdentity(t *testing.T, a *app, token string) (uuid.UUID, repo.UserOut) {
	t.Helper()
	profile, err := a.services.User.GetSelf(context.Background(), token)
	require.NoError(t, err)
	return profile.DefaultGroupID, profile
}

func importUploadMultipart(t *testing.T, field, filename string, payload []byte) ([]byte, string) {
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

func importUploadBlobKeys(t *testing.T, a *app, gid uuid.UUID) []string {
	t.Helper()
	ctx := context.Background()
	bucket, err := blob.OpenBucket(ctx, a.repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()

	prefix := a.repos.Attachments.GetFullPath(gid.String() + "/imports/")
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

func importUploadZipPayload(t *testing.T, contentSize int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "data.bin", Method: zip.Store})
	require.NoError(t, err)
	_, err = w.Write(bytes.Repeat([]byte("x"), contentSize))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

type slowUploadBody struct {
	data  []byte
	chunk int
	delay time.Duration
}

func (s *slowUploadBody) Read(p []byte) (int, error) {
	if len(s.data) == 0 {
		return 0, io.EOF
	}
	time.Sleep(s.delay)
	if len(p) > s.chunk {
		p = p[:s.chunk]
	}
	if len(p) > len(s.data) {
		p = p[:len(s.data)]
	}
	n := copy(p, s.data)
	s.data = s.data[n:]
	return n, nil
}

func (s *slowUploadBody) Close() error { return nil }

func TestImportUploadsContinuePastReadAndWriteTimeouts(t *testing.T) {
	t.Run("collection zip", func(t *testing.T) {
		a, router, session := newImportUploadTestApp(t, func(cfg *config.Config) {
			cfg.Web.ReadTimeout = 100 * time.Millisecond
			cfg.Web.WriteTimeout = 100 * time.Millisecond
		})
		server := newImportUploadServer(t, a, router)

		payload := []byte("slow collection archive")
		body, contentType := importUploadMultipart(t, "file", "slow.zip", payload)
		request, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/group/import?preserveIds=true",
			&slowUploadBody{data: body, chunk: 16, delay: 10 * time.Millisecond})
		require.NoError(t, err)
		request.Header.Set("Content-Type", contentType)
		request.Header.Set("Authorization", "Bearer "+session.Raw)

		started := time.Now()
		response, err := server.Client().Do(request)
		require.NoError(t, err, "a slow upload must not be cut off by the server read timeout")
		defer func() { _ = response.Body.Close() }()
		responseBody, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusAccepted, response.StatusCode, string(responseBody))
		assert.Greater(t, time.Since(started), a.conf.Web.ReadTimeout, "upload must outlast the server read timeout")

		var out repo.ExportOut
		require.NoError(t, json.Unmarshal(responseBody, &out))
		assert.True(t, out.PreserveIDs)
		assert.Equal(t, int64(len(payload)), out.SizeBytes)
	})

	t.Run("entities csv", func(t *testing.T) {
		a, router, session := newImportUploadTestApp(t, func(cfg *config.Config) {
			cfg.Web.ReadTimeout = 100 * time.Millisecond
			cfg.Web.WriteTimeout = 100 * time.Millisecond
		})
		server := newImportUploadServer(t, a, router)

		csvData := "HB.import_ref,HB.location,HB.name,HB.quantity\nslow-1,Loc A,Widget,1\n"
		body, contentType := importUploadMultipart(t, "csv", "slow.csv", []byte(csvData))
		request, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/entities/import",
			&slowUploadBody{data: body, chunk: 16, delay: 10 * time.Millisecond})
		require.NoError(t, err)
		request.Header.Set("Content-Type", contentType)
		request.Header.Set("Authorization", "Bearer "+session.Raw)

		started := time.Now()
		response, err := server.Client().Do(request)
		require.NoError(t, err, "a slow CSV upload must not be cut off by the server read timeout")
		defer func() { _ = response.Body.Close() }()
		responseBody, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusNoContent, response.StatusCode, string(responseBody))
		assert.Greater(t, time.Since(started), a.conf.Web.ReadTimeout, "upload must outlast the server read timeout")
	})
}

func TestCollectionImportAcceptsLargeZipViaCurlLikeAPIKey(t *testing.T) {
	const uploadLimit = 10 * 1024 * 1024
	payload := importUploadZipPayload(t, uploadLimit+1024)
	require.Greater(t, len(payload), uploadLimit, "fixture must exceed the ordinary max_file_upload limit")

	a, router, session := newImportUploadTestApp(t, nil)
	server := newImportUploadServer(t, a, router)
	gid, profile := importUploadIdentity(t, a, session.Raw)
	key, err := a.services.User.CreateAPIKey(context.Background(), profile.ID, repo.APIKeyCreate{Name: "curl-like-import"})
	require.NoError(t, err)

	body, contentType := importUploadMultipart(t, "file", "collection.zip", payload)
	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/group/import?preserveIds=true", bytes.NewReader(body))
	require.NoError(t, err)
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+key.Token)

	response, err := server.Client().Do(request)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	responseBody, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, response.StatusCode, string(responseBody))

	var out repo.ExportOut
	require.NoError(t, json.Unmarshal(responseBody, &out))
	assert.True(t, out.PreserveIDs)
	assert.Equal(t, int64(len(payload)), out.SizeBytes, "staged size must be the zip file part, not the multipart overhead")
	assert.True(t, strings.HasPrefix(out.ArtifactPath, gid.String()+"/imports/"), out.ArtifactPath)

	ctx := context.Background()
	bucket, err := blob.OpenBucket(ctx, a.repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	attrs, err := bucket.Attributes(ctx, a.repos.Attachments.GetFullPath(out.ArtifactPath))
	require.NoError(t, err)
	assert.Equal(t, int64(len(payload)), attrs.Size)
}

func TestCollectionImportRejectsOverConfiguredLimit(t *testing.T) {
	a, router, session := newImportUploadTestApp(t, func(cfg *config.Config) {
		cfg.Web.MaxUploadSize = 10
		cfg.Web.MaxImportSize = 1
	})
	gid, _ := importUploadIdentity(t, a, session.Raw)

	// The body middleware caps /group/import at MaxImportSize + 1 MiB.
	payload := bytes.Repeat([]byte("x"), 2*1024*1024+512*1024)
	body, contentType := importUploadMultipart(t, "file", "too-large.zip", payload)
	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test/api/v1/group/import", bytes.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+session.Raw)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusRequestEntityTooLarge, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), "exceeds the size limit")
	assert.Empty(t, importUploadBlobKeys(t, a, gid), "a rejected upload must not leave a staged blob")

	rows, err := a.repos.Exports.ListByGroup(context.Background(), gid)
	require.NoError(t, err)
	assert.Empty(t, rows, "a rejected upload must not enqueue an import job")
}

func TestCollectionImportLimitIncludesMultipartOverhead(t *testing.T) {
	a, router, session := newImportUploadTestApp(t, func(cfg *config.Config) {
		cfg.Web.MaxImportSize = 1
	})
	gid, _ := importUploadIdentity(t, a, session.Raw)

	payload := bytes.Repeat([]byte("y"), 1536*1024)
	body, contentType := importUploadMultipart(t, "file", "with-overhead.zip", payload)
	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test/api/v1/group/import", bytes.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+session.Raw)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
	assert.Len(t, importUploadBlobKeys(t, a, gid), 1)
}

func TestEntitiesImportKeepsCSVUploadLimit(t *testing.T) {
	a, router, session := newImportUploadTestApp(t, func(cfg *config.Config) {
		cfg.Web.MaxUploadSize = 1
		cfg.Web.MaxImportSize = 100
	})
	_, _ = importUploadIdentity(t, a, session.Raw)

	// This exceeds max_file_upload + 1 MiB but is far below the collection
	// archive cap, so a 413 proves CSV import still uses the ordinary limit.
	payload := strings.Repeat("x", 2*1024*1024+512*1024)
	body, contentType := importUploadMultipart(t, "csv", "too-large.csv", []byte(payload))
	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test/api/v1/entities/import", bytes.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Authorization", "Bearer "+session.Raw)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusRequestEntityTooLarge, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), "exceeds the size limit")
}
