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

func cloudImportRequest(
	t *testing.T,
	handler http.Handler,
	path, token string,
	collection uuid.UUID,
	field, filename string,
	content []byte,
	status int,
) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile(field, filename)
	require.NoError(t, err)
	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, form.Close())

	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+path, &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if collection != uuid.Nil {
		request.Header.Set("X-Tenant", collection.String())
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, status, response.Code, "%s: %s", path, response.Body.String())
	return response
}

func TestCloudHostedImportRolesAndIsolation(t *testing.T) {
	f := newCloudIsolationFixture(t)
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	csv := []byte("HB.import_ref,HB.location,HB.name,HB.quantity\n,Kitchen,Imported CSV item,1\n")
	const (
		collectionImportPath = "/api/v1/group/import"
		csvImportPath        = "/api/v1/entities/import"
	)

	// An unauthenticated request is refused before parsing the upload.
	cloudImportRequest(t, f.router, collectionImportPath, "", f.first, "file", "archive.zip", archive, http.StatusUnauthorized)
	cloudImportRequest(t, f.router, csvImportPath, "", f.first, "csv", "inventory.csv", csv, http.StatusUnauthorized)

	// A user outside the selected collection cannot reach either route.
	cloudImportRequest(t, f.router, collectionImportPath, f.otherOwner, f.first, "file", "archive.zip", archive, http.StatusForbidden)
	cloudImportRequest(t, f.router, csvImportPath, f.otherOwner, f.first, "csv", "inventory.csv", csv, http.StatusForbidden)

	// A member cannot import an archive, but may import CSV.
	cloudImportRequest(t, f.router, collectionImportPath, f.shared, f.second, "file", "archive.zip", archive, http.StatusForbidden)
	cloudImportRequest(t, f.router, csvImportPath, f.shared, f.second, "csv", "inventory.csv", csv, http.StatusNoContent)
	listed := f.request("GET", "/api/v1/entities?q=Imported", f.shared, f.second, "", http.StatusOK)
	require.Contains(t, listed.Body.String(), "Imported CSV item")

	// The owner may import an archive into an empty collection; the job is
	// recorded in the requested collection and queued for the worker.
	accepted := cloudImportRequest(t, f.router, collectionImportPath, f.shared, f.first, "file", "archive.zip", archive, http.StatusAccepted)
	var row repo.ExportOut
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &row))
	require.NotEqual(t, uuid.Nil, row.ID)
	require.Equal(t, f.first, row.GroupID)
	require.Equal(t, "import", row.Kind)
	require.Equal(t, "pending", row.Status)

	// Once the collection has user-created data, another archive import is
	// refused with the conflict precondition.
	cloudImportRequest(t, f.router, collectionImportPath, f.otherOwner, f.second, "file", "archive.zip", archive, http.StatusConflict)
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
	cloudImportRequest(t, f.router, "/api/v1/group/import", token, f.second, "file", "archive.zip", archive, http.StatusServiceUnavailable)
	cloudImportRequest(t, f.router, "/api/v1/entities/import", token, f.second, "csv", "inventory.csv", csv, http.StatusServiceUnavailable)
}

func TestCollectionImportRefusedInDemoMode(t *testing.T) {
	a, session := newAuthTestApp(t)
	a.conf.Demo = true
	router := newRouterForTest(a)
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)

	cloudImportRequest(t, router, "/api/v1/group/import", session.Raw, uuid.Nil, "file", "archive.zip", archive, http.StatusForbidden)
}
