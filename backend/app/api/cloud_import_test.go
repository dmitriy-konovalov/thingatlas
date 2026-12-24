package main

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/testutil/homeboxfixture"
)

const (
	collectionImportPath = "/api/v1/group/import"
	csvImportPath        = "/api/v1/entities/import"
	archiveField         = "file"
	csvField             = "csv"
	archiveFilename      = "archive.zip"
	csvFilename          = "inventory.csv"
)

type cloudImportUpload struct {
	path       string
	token      string
	collection uuid.UUID
	field      string
	filename   string
	content    []byte
	status     int
}

func serveCloudImport(t *testing.T, handler http.Handler, upload cloudImportUpload) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile(upload.field, upload.filename)
	require.NoError(t, err)
	_, err = part.Write(upload.content)
	require.NoError(t, err)
	require.NoError(t, form.Close())

	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+upload.path, &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	if upload.token != "" {
		request.Header.Set("Authorization", "Bearer "+upload.token)
	}
	if upload.collection != uuid.Nil {
		request.Header.Set("X-Tenant", upload.collection.String())
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, upload.status, response.Code, "%s: %s", upload.path, response.Body.String())
	return response
}

func TestCloudHostedImportRolesAndIsolation(t *testing.T) {
	f := newCloudIsolationFixture(t)
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	csv := []byte("HB.import_ref,HB.location,HB.name,HB.quantity\n,Kitchen,Imported CSV item,1\n")

	// An unauthenticated request is refused before parsing the upload.
	serveCloudImport(t, f.router, cloudImportUpload{
		path: collectionImportPath, collection: f.first, field: archiveField, filename: archiveFilename, content: archive, status: http.StatusUnauthorized,
	})
	serveCloudImport(t, f.router, cloudImportUpload{
		path: csvImportPath, collection: f.first, field: csvField, filename: csvFilename, content: csv, status: http.StatusUnauthorized,
	})

	// A user outside the selected collection cannot reach either route.
	serveCloudImport(t, f.router, cloudImportUpload{
		path: collectionImportPath, token: f.otherOwner, collection: f.first, field: archiveField, filename: archiveFilename, content: archive, status: http.StatusForbidden,
	})
	serveCloudImport(t, f.router, cloudImportUpload{
		path: csvImportPath, token: f.otherOwner, collection: f.first, field: csvField, filename: csvFilename, content: csv, status: http.StatusForbidden,
	})

	// A member cannot import an archive, but may import CSV.
	serveCloudImport(t, f.router, cloudImportUpload{
		path: collectionImportPath, token: f.shared, collection: f.second, field: archiveField, filename: archiveFilename, content: archive, status: http.StatusForbidden,
	})
	serveCloudImport(t, f.router, cloudImportUpload{
		path: csvImportPath, token: f.shared, collection: f.second, field: csvField, filename: csvFilename, content: csv, status: http.StatusNoContent,
	})
	listed := f.request("GET", "/api/v1/entities?q=Imported", f.shared, f.second, "", http.StatusOK)
	require.Contains(t, listed.Body.String(), "Imported CSV item")

	// The owner may import an archive into an empty collection; the job is
	// recorded in the requested collection and queued for the worker.
	accepted := serveCloudImport(t, f.router, cloudImportUpload{
		path: collectionImportPath, token: f.shared, collection: f.first, field: archiveField, filename: archiveFilename, content: archive, status: http.StatusAccepted,
	})
	var row repo.ExportOut
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &row))
	require.NotEqual(t, uuid.Nil, row.ID)
	require.Equal(t, f.first, row.GroupID)
	require.Equal(t, "import", row.Kind)
	require.Equal(t, "pending", row.Status)

	// Once the collection has user-created data, another archive import is
	// refused with the conflict precondition.
	serveCloudImport(t, f.router, cloudImportUpload{
		path: collectionImportPath, token: f.otherOwner, collection: f.second, field: archiveField, filename: archiveFilename, content: archive, status: http.StatusConflict,
	})
}

func TestCloudHostedCollectionImportRespectsRestoreWriteGate(t *testing.T) {
	f := newCloudIsolationFixture(t)
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	csv := []byte("HB.import_ref,HB.location,HB.name,HB.quantity\n,Kitchen,Gate item,1\n")

	profile, err := f.app.services.User.GetSelf(context.Background(), f.otherOwner)
	require.NoError(t, err)
	require.NoError(t, f.app.services.Restore.Start(context.Background(), "backup-import-gate", time.Now().Add(-time.Hour)))
	token := loginHosted(t, f.app, profile)

	// The owner of the collection is still authenticated, but writes are
	// closed until the restore reconciliation completes.
	serveCloudImport(t, f.router, cloudImportUpload{
		path: collectionImportPath, token: token, collection: f.second, field: archiveField, filename: archiveFilename, content: archive, status: http.StatusServiceUnavailable,
	})
	serveCloudImport(t, f.router, cloudImportUpload{
		path: csvImportPath, token: token, collection: f.second, field: csvField, filename: csvFilename, content: csv, status: http.StatusServiceUnavailable,
	})
}

func TestCollectionImportRefusedInDemoMode(t *testing.T) {
	a, session := newAuthTestApp(t)
	a.conf.Demo = true
	router := newRouterForTest(a)
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)

	// Archive import keeps its existing demo restriction. CSV import stays
	// available in demo mode as in upstream.
	serveCloudImport(t, router, cloudImportUpload{
		path: collectionImportPath, token: session.Raw, field: archiveField, filename: archiveFilename, content: archive, status: http.StatusForbidden,
	})
}
