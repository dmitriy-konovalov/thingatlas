package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCloudAttachmentQuotaRefusesUploadsWithoutBlockingExistingWork(t *testing.T) {
	f := newCloudIsolationFixture(t)
	const limit = 8
	f.app.repos.Attachments.SetSizeLimit(limit)

	upload := func(collection uuid.UUID, token string, item uuid.UUID, name, content string, status int) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("file", name)
		require.NoError(t, err)
		_, err = part.Write([]byte(content))
		require.NoError(t, err)
		require.NoError(t, form.WriteField("name", name))
		require.NoError(t, form.Close())

		r := httptest.NewRequest("POST", "/api/v1/entities/"+item.String()+"/attachments", &body)
		r.Header.Set("Content-Type", form.FormDataContentType())
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Tenant", collection.String())
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, w.Body.String())
		return w
	}
	item := func(token string, collection uuid.UUID, name string) uuid.UUID {
		t.Helper()
		entityType := f.create("/api/v1/entity-types", token, collection, `{"name":"Device"}`)
		return f.create("/api/v1/entities", token, collection, fmt.Sprintf(`{"name":%q,"entityTypeId":%q}`, name, entityType))
	}
	attachmentID := func(response *httptest.ResponseRecorder) uuid.UUID {
		t.Helper()
		var result struct {
			Attachments []struct {
				ID uuid.UUID
			}
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		require.Len(t, result.Attachments, 1)
		return result.Attachments[0].ID
	}

	firstItem := item(f.shared, f.first, "First item")
	first := attachmentID(upload(f.first, f.shared, firstItem, "first.txt", "123456", http.StatusCreated))

	// The next file would exceed the ceiling. The refusal is a clear 507 and
	// leaves the stored bytes unchanged.
	refusal := upload(f.first, f.shared, firstItem, "second.txt", "abcdef", http.StatusInsufficientStorage)
	require.Contains(t, refusal.Body.String(), "attachment storage limit reached")
	// The rejected upload did not create another attachment.
	var stillOne struct {
		Attachments []struct {
			ID uuid.UUID
		}
	}
	require.NoError(t, json.Unmarshal(f.request("GET", "/api/v1/entities/"+firstItem.String(), f.shared, f.first, "", http.StatusOK).Body.Bytes(), &stillOne))
	require.Len(t, stillOne.Attachments, 1)

	// Reading, deleting and exporting the collection still work at the limit.
	path := "/api/v1/entities/" + firstItem.String() + "/attachments/" + first.String()
	f.request("GET", path, f.shared, f.first, "", http.StatusOK)
	f.request("POST", "/api/v1/group/exports", f.shared, f.first, "", http.StatusAccepted)

	// Another collection is unaffected by the first collection's ceiling.
	secondItem := item(f.otherOwner, f.second, "Second item")
	upload(f.second, f.otherOwner, secondItem, "second.txt", "abcdef", http.StatusCreated)

	// Deleting the only row for a blob releases its bytes and allows a retry.
	f.request("DELETE", path, f.shared, f.first, "", http.StatusNoContent)
	upload(f.first, f.shared, firstItem, "second.txt", "abcdef", http.StatusCreated)
}
