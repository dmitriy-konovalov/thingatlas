package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "github.com/sysadminsmedia/homebox/backend/app/api/handlers/v1"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
	"gocloud.dev/blob"
)

const offlineTestSessionCookie = "hb.auth.token"

func offlineBackupKitCSVPath(collectionID uuid.UUID) string {
	return "/api/v1/offline/collections/" + collectionID.String() + "/backup-kit.csv"
}

func offlineBackupKitZIPPath(collectionID uuid.UUID) string {
	return "/api/v1/offline/collections/" + collectionID.String() + "/backup-kit.zip"
}

func offlineBackupKitRequest(
	t *testing.T,
	router http.Handler,
	method, path, token, body string,
	mutate func(*http.Request),
) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, "https://pilot.example.test"+path, reader)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if mutate != nil {
		mutate(r)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func offlineBackupKitSelection(ids ...uuid.UUID) string {
	raw := make([]string, 0, len(ids))
	for _, id := range ids {
		raw = append(raw, id.String())
	}
	body, _ := json.Marshal(map[string][]string{"attachmentIds": raw})
	return string(body)
}

func createOfflineTestAttachment(t *testing.T, a *app, itemID uuid.UUID, title string, content []byte) *ent.Attachment {
	t.Helper()
	return createOfflineTestAttachmentOfType(t, a, itemID, title, content, attachment.TypeAttachment)
}

func createOfflineTestAttachmentOfType(t *testing.T, a *app, itemID uuid.UUID, title string, content []byte, typ attachment.Type) *ent.Attachment {
	t.Helper()
	att, err := a.repos.Attachments.Create(context.Background(), itemID, repo.ItemCreateAttachment{
		Title:   title,
		Content: bytes.NewReader(content),
	}, typ, false)
	require.NoError(t, err)
	return att
}

func seedOfflineBackupKitCollection(t *testing.T, a *app, name string, ownerID uuid.UUID) (repo.Group, repo.EntityOut) {
	t.Helper()
	ctx := context.Background()
	group, err := a.repos.Groups.GroupCreate(ctx, name, ownerID)
	require.NoError(t, err)
	locationType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, true)
	require.NoError(t, err)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	root, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{Name: "Дом", EntityTypeID: locationType.ID})
	require.NoError(t, err)
	nested, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "Кладовка", EntityTypeID: locationType.ID, ParentID: root.ID,
	})
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "Дрель аккумуляторная", Description: "18 В", AssetID: repo.AssetID(101),
		EntityTypeID: itemType.ID, ParentID: nested.ID,
	})
	require.NoError(t, err)
	return group, item
}

func parseOfflineBackupKitZip(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	require.NoError(t, err)
	entries := make(map[string][]byte, len(reader.File))
	for _, file := range reader.File {
		rc, err := file.Open()
		require.NoError(t, err)
		body, err := io.ReadAll(rc)
		require.NoError(t, rc.Close())
		require.NoError(t, err)
		entries[file.Name] = body
	}
	return entries
}

func TestOfflineBackupKitSelfHostCSVAndZIP(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)

	group, item := seedOfflineBackupKitCollection(t, a, "Резервная коллекция", profile.ID)
	foreignGroup, foreignItem := seedOfflineBackupKitCollection(t, a, "Чужая секретная коллекция", uuid.Nil)
	foreignAttachment := createOfflineTestAttachment(t, a, foreignItem.ID, "секрет.txt", []byte("foreign secret bytes"))

	firstBytes := []byte("первый оригинал")
	secondBytes := []byte("второй оригинал")
	first := createOfflineTestAttachment(t, a, item.ID, "фото.jpg", firstBytes)
	second := createOfflineTestAttachment(t, a, item.ID, "фото.jpg", secondBytes)
	unsafe := createOfflineTestAttachment(t, a, item.ID, "../../отчёт 2026.txt", []byte("unsafe title bytes"))
	external, err := a.repos.Attachments.CreateExternalLink(ctx, item.ID, "https://example.com/photo.jpg", "Внешняя ссылка", repo.MimeTypeLinkURL, attachment.TypeAttachment)
	require.NoError(t, err)
	thumbnail := createOfflineTestAttachmentOfType(t, a, item.ID, "thumb.webp", []byte("derived thumbnail"), attachment.TypeThumbnail)
	require.NoError(t, a.db.Attachment.UpdateOneID(first.ID).SetThumbnailID(thumbnail.ID).Exec(ctx))

	// The CSV-only kit matches the existing collection export for the same
	// collection and carries Cyrillic text and nested location paths.
	csvResponse := offlineBackupKitRequest(t, router, http.MethodGet, offlineBackupKitCSVPath(group.ID), session.Raw, "", nil)
	require.Equal(t, http.StatusOK, csvResponse.Code, csvResponse.Body.String())
	assertOfflineNoStore(t, csvResponse)
	assert.Contains(t, csvResponse.Header().Get("Content-Type"), "text/csv")
	assert.Contains(t, csvResponse.Header().Get("Content-Disposition"), "attachment;")
	assert.Equal(t, fmt.Sprint(len(csvResponse.Body.Bytes())), csvResponse.Header().Get("Content-Length"))

	existingExport := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/entities/export", nil)
	existingExport.Header.Set("Authorization", "Bearer "+session.Raw)
	existingExport.Header.Set("X-Tenant", group.ID.String())
	existingExportResponse := httptest.NewRecorder()
	router.ServeHTTP(existingExportResponse, existingExport)
	require.Equal(t, http.StatusOK, existingExportResponse.Code, existingExportResponse.Body.String())
	assert.Equal(t, existingExportResponse.Body.String(), csvResponse.Body.String())

	parsedRows, err := csv.NewReader(bytes.NewReader(csvResponse.Body.Bytes())).ReadAll()
	require.NoError(t, err)
	require.NotEmpty(t, parsedRows)
	header := parsedRows[0]
	assetIndex := -1
	nameIndex := -1
	locationIndex := -1
	for i, column := range header {
		switch column {
		case "HB.asset_id":
			assetIndex = i
		case "HB.name":
			nameIndex = i
		case "HB.location":
			locationIndex = i
		}
	}
	require.GreaterOrEqual(t, assetIndex, 0)
	require.GreaterOrEqual(t, nameIndex, 0)
	require.GreaterOrEqual(t, locationIndex, 0)
	foundItem := false
	for _, row := range parsedRows[1:] {
		if row[nameIndex] == "Дрель аккумуляторная" {
			foundItem = true
			assert.Equal(t, "000-101", row[assetIndex])
			assert.Equal(t, "Дом / Кладовка", row[locationIndex])
		}
	}
	require.True(t, foundItem, "the CSV kit must contain the collection item")
	assert.NotContains(t, csvResponse.Body.String(), "Чужая секретная коллекция")
	assert.NotContains(t, csvResponse.Body.String(), foreignGroup.ID.String())
	assert.NotContains(t, csvResponse.Body.String(), foreignItem.ID.String())

	// ZIP contains exactly the CSV, manifest and explicitly selected
	// originals; duplicates in the selection are served once.
	zipResponse := offlineBackupKitRequest(t, router, http.MethodPost, offlineBackupKitZIPPath(group.ID), session.Raw,
		offlineBackupKitSelection(first.ID, second.ID, unsafe.ID, first.ID), nil)
	require.Equal(t, http.StatusOK, zipResponse.Code, zipResponse.Body.String())
	assertOfflineNoStore(t, zipResponse)
	assert.Equal(t, "application/zip", zipResponse.Header().Get("Content-Type"))
	assert.Contains(t, zipResponse.Header().Get("Content-Disposition"), "attachment;")

	entries := parseOfflineBackupKitZip(t, zipResponse.Body.Bytes())
	require.Len(t, entries, 5, "inventory.csv, manifest.json and three selected originals")
	require.Equal(t, csvResponse.Body.Bytes(), entries["inventory.csv"])
	require.Equal(t, firstBytes, entries["attachments/"+first.ID.String()+"/фото.jpg"])
	require.Equal(t, secondBytes, entries["attachments/"+second.ID.String()+"/фото.jpg"])
	require.Equal(t, []byte("unsafe title bytes"), entries["attachments/"+unsafe.ID.String()+"/отчёт 2026.txt"])
	for name := range entries {
		assert.NotContains(t, name, "..")
		assert.NotContains(t, name, thumbnail.ID.String())
		assert.NotContains(t, name, external.ID.String())
		assert.NotContains(t, name, foreignAttachment.ID.String())
		assert.NotContains(t, name, "Внешняя ссылка")
	}

	var manifest struct {
		ContractVersion int    `json:"contractVersion"`
		CollectionID    string `json:"collectionId"`
		CapturedAt      string `json:"capturedAt"`
		CSVFile         string `json:"csvFile"`
		Files           []struct {
			AttachmentID string `json:"attachmentId"`
			EntityID     string `json:"entityId"`
			Title        string `json:"title"`
			MimeType     string `json:"mimeType"`
			SizeBytes    int64  `json:"sizeBytes"`
			Path         string `json:"path"`
		} `json:"files"`
	}
	require.NoError(t, json.Unmarshal(entries["manifest.json"], &manifest))
	assert.Equal(t, 1, manifest.ContractVersion)
	assert.Equal(t, group.ID.String(), manifest.CollectionID)
	assert.Equal(t, "inventory.csv", manifest.CSVFile)
	_, timestampErr := time.Parse(time.RFC3339, manifest.CapturedAt)
	require.NoError(t, timestampErr)
	require.Len(t, manifest.Files, 3)
	assert.Equal(t, first.ID.String(), manifest.Files[0].AttachmentID)
	assert.Equal(t, item.ID.String(), manifest.Files[0].EntityID)
	assert.Equal(t, "фото.jpg", manifest.Files[0].Title)
	assert.Equal(t, first.MimeType, manifest.Files[0].MimeType)
	assert.Equal(t, int64(len(firstBytes)), manifest.Files[0].SizeBytes)
	assert.Equal(t, "attachments/"+first.ID.String()+"/фото.jpg", manifest.Files[0].Path)

	// No server-side archive row or job is created.
	exports, err := a.repos.Exports.ListByGroup(ctx, group.ID)
	require.NoError(t, err)
	assert.Empty(t, exports)
}

func TestOfflineBackupKitSelectionValidation(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)

	group, item := seedOfflineBackupKitCollection(t, a, "Выбор файлов", profile.ID)
	_, foreignItem := seedOfflineBackupKitCollection(t, a, "Чужая коллекция выбора", uuid.Nil)
	valid := createOfflineTestAttachment(t, a, item.ID, "валидный.txt", []byte("valid bytes"))
	foreign := createOfflineTestAttachment(t, a, foreignItem.ID, "чужой.txt", []byte("foreign bytes"))
	external, err := a.repos.Attachments.CreateExternalLink(ctx, item.ID, "https://example.com/file", "Ссылка", repo.MimeTypeLinkURL, attachment.TypeAttachment)
	require.NoError(t, err)
	thumbnail := createOfflineTestAttachmentOfType(t, a, item.ID, "миниатюра.webp", []byte("thumb"), attachment.TypeThumbnail)
	require.NoError(t, a.db.Attachment.UpdateOneID(valid.ID).SetThumbnailID(thumbnail.ID).Exec(ctx))

	remove := createOfflineTestAttachment(t, a, item.ID, "удалённый.txt", []byte("removed"))
	require.NoError(t, a.repos.Attachments.Delete(ctx, group.ID, remove.ID))
	missingBlob := createOfflineTestAttachment(t, a, item.ID, "потерянный.txt", []byte("lost blob"))
	require.NoError(t, a.repos.Attachments.DeleteBlob(ctx, missingBlob.Path))

	cases := []struct {
		name string
		body string
	}{
		{"empty selection", `{"attachmentIds":[]}`},
		{"missing field", `{}`},
		{"malformed JSON", `{"attachmentIds":`},
		{"unknown field", `{"attachmentIds":["` + valid.ID.String() + `"],"extra":true}`},
		{"invalid UUID", `{"attachmentIds":["not-a-uuid"]}`},
		{"unknown UUID", offlineBackupKitSelection(uuid.New())},
		{"foreign attachment", offlineBackupKitSelection(foreign.ID)},
		{"derived thumbnail", offlineBackupKitSelection(thumbnail.ID)},
		{"external link", offlineBackupKitSelection(external.ID)},
		{"removed attachment", offlineBackupKitSelection(remove.ID)},
		{"mixed selection rejects whole request", offlineBackupKitSelection(valid.ID, foreign.ID)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			response := offlineBackupKitRequest(t, router, http.MethodPost, offlineBackupKitZIPPath(group.ID), session.Raw, testCase.body, nil)
			require.Equal(t, http.StatusUnprocessableEntity, response.Code, response.Body.String())
			assert.Equal(t, "invalid_request", offlineErrorCode(t, response))
			assertOfflineNoStore(t, response)
			assert.NotContains(t, response.Body.String(), foreignItem.Name)
			assert.NotContains(t, response.Body.String(), "Чужая коллекция выбора")
			assert.NotContains(t, response.Body.String(), foreign.ID.String())
		})
	}

	// A removed DB row is invalid_request, while a listed row whose blob is
	// missing is an unavailable file. Both produce no ZIP.
	missing := offlineBackupKitRequest(t, router, http.MethodPost, offlineBackupKitZIPPath(group.ID), session.Raw,
		offlineBackupKitSelection(missingBlob.ID), nil)
	require.Equal(t, http.StatusNotFound, missing.Code, missing.Body.String())
	assert.Equal(t, "file_unavailable", offlineErrorCode(t, missing))
	assertOfflineNoStore(t, missing)

	exports, err := a.repos.Exports.ListByGroup(ctx, group.ID)
	require.NoError(t, err)
	assert.Empty(t, exports)
}

func TestOfflineBackupKitSelfHostAccess(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)

	group, item := seedOfflineBackupKitCollection(t, a, "Доступ к комплекту", profile.ID)
	attachmentRow := createOfflineTestAttachment(t, a, item.ID, "файл.txt", []byte("bytes"))
	foreignGroup, foreignItem := seedOfflineBackupKitCollection(t, a, "Чужая коллекция", uuid.Nil)
	foreignAttachment := createOfflineTestAttachment(t, a, foreignItem.ID, "чужой.txt", []byte("foreign"))
	zipBody := offlineBackupKitSelection(attachmentRow.ID)

	// Anonymous and non-interactive credentials cannot create a kit.
	anonymousCSV := offlineBackupKitRequest(t, router, http.MethodGet, offlineBackupKitCSVPath(group.ID), "", "", nil)
	require.Equal(t, http.StatusUnauthorized, anonymousCSV.Code)
	assert.Equal(t, "session_unverified", offlineErrorCode(t, anonymousCSV))
	assertOfflineNoStore(t, anonymousCSV)
	anonymousZIP := offlineBackupKitRequest(t, router, http.MethodPost, offlineBackupKitZIPPath(group.ID), "", zipBody, nil)
	require.Equal(t, http.StatusUnauthorized, anonymousZIP.Code)
	assert.Equal(t, "session_unverified", offlineErrorCode(t, anonymousZIP))
	assertOfflineNoStore(t, anonymousZIP)

	if !hasher.APIKeyPepperConfigured() {
		hasher.SetAPIKeyPepper([]byte("test-api-key-pepper-0123456789abcdef"))
	}
	createdKey, err := a.services.User.CreateAPIKey(ctx, profile.ID, repo.APIKeyCreate{Name: "backup-kit-key"})
	require.NoError(t, err)
	apiKeyCSV := offlineBackupKitRequest(t, router, http.MethodGet, offlineBackupKitCSVPath(group.ID), createdKey.Token, "", nil)
	require.Equal(t, http.StatusUnauthorized, apiKeyCSV.Code)
	assert.Equal(t, "session_unverified", offlineErrorCode(t, apiKeyCSV))
	assertOfflineNoStore(t, apiKeyCSV)

	queryToken := offlineBackupKitRequest(t, router, http.MethodGet,
		offlineBackupKitCSVPath(group.ID)+"?access_token="+url.QueryEscape(session.AttachmentToken), "", "", nil)
	require.Equal(t, http.StatusUnauthorized, queryToken.Code)
	assert.Equal(t, "session_unverified", offlineErrorCode(t, queryToken))
	assertOfflineNoStore(t, queryToken)

	// Cookie session works on both forms.
	cookieCSV := offlineBackupKitRequest(t, router, http.MethodGet, offlineBackupKitCSVPath(group.ID), "", "", func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: offlineTestSessionCookie, Value: session.Raw})
		r.AddCookie(&http.Cookie{Name: "hb.auth.remember", Value: "true"})
	})
	require.Equal(t, http.StatusOK, cookieCSV.Code, cookieCSV.Body.String())
	assertOfflineNoStore(t, cookieCSV)
	cookieZIP := offlineBackupKitRequest(t, router, http.MethodPost, offlineBackupKitZIPPath(group.ID), "", zipBody, func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: offlineTestSessionCookie, Value: session.Raw})
		r.AddCookie(&http.Cookie{Name: "hb.auth.remember", Value: "true"})
	})
	require.Equal(t, http.StatusOK, cookieZIP.Code, cookieZIP.Body.String())
	assertOfflineNoStore(t, cookieZIP)

	// A foreign collection, unknown collection and deleted collection have
	// one indistinguishable final refusal and never leak foreign data.
	foreignCSV := offlineBackupKitRequest(t, router, http.MethodGet, offlineBackupKitCSVPath(foreignGroup.ID), session.Raw, "", nil)
	unknownCSV := offlineBackupKitRequest(t, router, http.MethodGet, offlineBackupKitCSVPath(uuid.New()), session.Raw, "", nil)
	require.Equal(t, http.StatusForbidden, foreignCSV.Code, foreignCSV.Body.String())
	require.Equal(t, http.StatusForbidden, unknownCSV.Code, unknownCSV.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreignCSV))
	assert.Equal(t, unknownCSV.Body.String(), foreignCSV.Body.String())
	assert.NotContains(t, foreignCSV.Body.String(), foreignGroup.ID.String())
	assert.NotContains(t, foreignCSV.Body.String(), foreignItem.Name)
	assertOfflineNoStore(t, foreignCSV)

	foreignZIP := offlineBackupKitRequest(t, router, http.MethodPost, offlineBackupKitZIPPath(foreignGroup.ID), session.Raw,
		offlineBackupKitSelection(foreignAttachment.ID), nil)
	require.Equal(t, http.StatusForbidden, foreignZIP.Code, foreignZIP.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreignZIP))
	assert.Equal(t, unknownCSV.Body.String(), foreignZIP.Body.String())
	assertOfflineNoStore(t, foreignZIP)

	// Membership removal and deletion close both backup kit forms.
	removedGroup, removedItem := seedOfflineBackupKitCollection(t, a, "Утраченный доступ", profile.ID)
	createOfflineTestAttachment(t, a, removedItem.ID, "доступ.txt", []byte("access"))
	require.NoError(t, a.repos.Groups.RemoveMember(ctx, removedGroup.ID, profile.ID))
	removed := offlineBackupKitRequest(t, router, http.MethodGet, offlineBackupKitCSVPath(removedGroup.ID), session.Raw, "", nil)
	require.Equal(t, http.StatusForbidden, removed.Code, removed.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, removed))
	assertOfflineNoStore(t, removed)

	require.NoError(t, a.repos.Groups.GroupDelete(ctx, foreignGroup.ID))
	deleted := offlineBackupKitRequest(t, router, http.MethodGet, offlineBackupKitCSVPath(foreignGroup.ID), session.Raw, "", nil)
	require.Equal(t, http.StatusForbidden, deleted.Code, deleted.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, deleted))
	assert.Equal(t, unknownCSV.Body.String(), deleted.Body.String())

	// Existing self-hosted routes keep their runtime-cache advertisement.
	normal := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/entities", nil)
	normal.Header.Set("Authorization", "Bearer "+session.Raw)
	normal.Header.Set("X-Tenant", group.ID.String())
	normalResponse := httptest.NewRecorder()
	router.ServeHTTP(normalResponse, normal)
	require.Equal(t, http.StatusOK, normalResponse.Code, normalResponse.Body.String())
	assert.Equal(t, "allowed", normalResponse.Header().Get("X-ThingAtlas-Offline-Cache"))

	// Malformed requests and the tenant query switch are rejected, and every
	// offline-prefix response stays no-store.
	invalidPath := offlineBackupKitRequest(t, router, http.MethodGet, "/api/v1/offline/collections/not-a-uuid/backup-kit.csv", session.Raw, "", nil)
	require.Equal(t, http.StatusBadRequest, invalidPath.Code)
	assert.Equal(t, "invalid_request", offlineErrorCode(t, invalidPath))
	assertOfflineNoStore(t, invalidPath)
	tenantQuery := offlineBackupKitRequest(t, router, http.MethodGet,
		offlineBackupKitCSVPath(group.ID)+"?tenant="+foreignGroup.ID.String(), session.Raw, "", nil)
	require.Equal(t, http.StatusBadRequest, tenantQuery.Code)
	assert.Equal(t, "invalid_request", offlineErrorCode(t, tenantQuery))
	assertOfflineNoStore(t, tenantQuery)
	wrongMethod := offlineBackupKitRequest(t, router, http.MethodPost, offlineBackupKitCSVPath(group.ID), session.Raw, "", nil)
	require.Equal(t, http.StatusMethodNotAllowed, wrongMethod.Code)
	assertOfflineNoStore(t, wrongMethod)
}

func TestOfflineBackupKitHostedOutcomes(t *testing.T) {
	f := newCloudIsolationFixture(t)
	ctx := context.Background()
	itemType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.first, false)
	require.NoError(t, err)
	item, err := f.app.repos.Entities.Create(ctx, f.first, repo.EntityCreate{Name: "Hosted drill", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	firstFile := createOfflineTestAttachment(t, f.app, item.ID, "hosted.txt", []byte("hosted bytes"))

	foreignType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.second, false)
	require.NoError(t, err)
	foreignItem, err := f.app.repos.Entities.Create(ctx, f.second, repo.EntityCreate{Name: "Foreign hosted item", EntityTypeID: foreignType.ID})
	require.NoError(t, err)
	foreignFile := createOfflineTestAttachment(t, f.app, foreignItem.ID, "foreign.txt", []byte("foreign hosted bytes"))

	allowedCSV := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(f.first), f.shared, "", nil)
	require.Equal(t, http.StatusOK, allowedCSV.Code, allowedCSV.Body.String())
	assertOfflineNoStore(t, allowedCSV)
	allowedZIP := offlineBackupKitRequest(t, f.router, http.MethodPost, offlineBackupKitZIPPath(f.first), f.shared,
		offlineBackupKitSelection(firstFile.ID), nil)
	require.Equal(t, http.StatusOK, allowedZIP.Code, allowedZIP.Body.String())
	assertOfflineNoStore(t, allowedZIP)
	parseOfflineBackupKitZip(t, allowedZIP.Body.Bytes())

	// Foreign collection and foreign file are refused without leaking data.
	foreignCSV := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(f.first), f.otherOwner, "", nil)
	unknownCSV := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(uuid.New()), f.otherOwner, "", nil)
	require.Equal(t, http.StatusForbidden, foreignCSV.Code, foreignCSV.Body.String())
	require.Equal(t, http.StatusForbidden, unknownCSV.Code, unknownCSV.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, foreignCSV))
	assert.Equal(t, unknownCSV.Body.String(), foreignCSV.Body.String())
	assertOfflineNoStore(t, foreignCSV)

	crossCollection := offlineBackupKitRequest(t, f.router, http.MethodPost, offlineBackupKitZIPPath(f.first), f.shared,
		offlineBackupKitSelection(foreignFile.ID), nil)
	require.Equal(t, http.StatusUnprocessableEntity, crossCollection.Code, crossCollection.Body.String())
	assert.Equal(t, "invalid_request", offlineErrorCode(t, crossCollection))
	assert.NotContains(t, crossCollection.Body.String(), foreignItem.Name)
	assert.NotContains(t, crossCollection.Body.String(), f.second.String())
	assertOfflineNoStore(t, crossCollection)

	// No export row or job was created by backup kit calls.
	exports, err := f.app.repos.Exports.ListByGroup(ctx, f.first)
	require.NoError(t, err)
	assert.Empty(t, exports)

	// Pausing ordinary commercial access is a temporary refusal.
	f.activity(f.first, 2, false)
	pausedCSV := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(f.first), f.shared, "", nil)
	require.Equal(t, http.StatusForbidden, pausedCSV.Code, pausedCSV.Body.String())
	assert.Equal(t, "collection_suspended", offlineErrorCode(t, pausedCSV))
	assertOfflineNoStore(t, pausedCSV)
	pausedZIP := offlineBackupKitRequest(t, f.router, http.MethodPost, offlineBackupKitZIPPath(f.first), f.shared,
		offlineBackupKitSelection(firstFile.ID), nil)
	require.Equal(t, http.StatusForbidden, pausedZIP.Code, pausedZIP.Body.String())
	assert.Equal(t, "collection_suspended", offlineErrorCode(t, pausedZIP))
	f.activity(f.first, 3, true)
	resumed := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(f.first), f.shared, "", nil)
	require.Equal(t, http.StatusOK, resumed.Code, resumed.Body.String())

	// An active closure is a temporary refusal for the backup kit, while the
	// owner closure export-window exception still works on its own route.
	f.closeOpen(t, f.first)
	closedCSV := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(f.first), f.shared, "", nil)
	require.Equal(t, http.StatusForbidden, closedCSV.Code, closedCSV.Body.String())
	assert.Equal(t, "collection_suspended", offlineErrorCode(t, closedCSV))
	closedZIP := offlineBackupKitRequest(t, f.router, http.MethodPost, offlineBackupKitZIPPath(f.first), f.shared,
		offlineBackupKitSelection(firstFile.ID), nil)
	require.Equal(t, http.StatusForbidden, closedZIP.Code, closedZIP.Body.String())
	assert.Equal(t, "collection_suspended", offlineErrorCode(t, closedZIP))
	exports, err = f.app.repos.Exports.ListByGroup(ctx, f.first)
	require.NoError(t, err)
	assert.Empty(t, exports)
	f.request("POST", "/api/v1/group/exports", f.shared, f.first, "", http.StatusAccepted)
	exports, err = f.app.repos.Exports.ListByGroup(ctx, f.first)
	require.NoError(t, err)
	assert.Len(t, exports, 1)
}

func TestOfflineBackupKitHostedRevocationAndDeletion(t *testing.T) {
	f := newCloudIsolationFixture(t)
	ctx := context.Background()
	itemType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.second, false)
	require.NoError(t, err)
	item, err := f.app.repos.Entities.Create(ctx, f.second, repo.EntityCreate{Name: "Shared item", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	sharedFile := createOfflineTestAttachment(t, f.app, item.ID, "shared.txt", []byte("shared bytes"))

	// Membership revocation denies both forms and matches the unknown-UUID
	// generic final refusal.
	unknown := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(uuid.New()), f.shared, "", nil)
	require.Equal(t, http.StatusForbidden, unknown.Code, unknown.Body.String())
	f.request("DELETE", "/api/v1/groups/members/"+f.sharedID.String(), f.otherOwner, f.second, "", http.StatusNoContent)
	revokedCSV := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(f.second), f.shared, "", nil)
	require.Equal(t, http.StatusForbidden, revokedCSV.Code, revokedCSV.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, revokedCSV))
	assert.Equal(t, unknown.Body.String(), revokedCSV.Body.String())
	revokedZIP := offlineBackupKitRequest(t, f.router, http.MethodPost, offlineBackupKitZIPPath(f.second), f.shared,
		offlineBackupKitSelection(sharedFile.ID), nil)
	require.Equal(t, http.StatusForbidden, revokedZIP.Code, revokedZIP.Body.String())
	assert.Equal(t, unknown.Body.String(), revokedZIP.Body.String())
	assertOfflineNoStore(t, revokedZIP)
}

func TestOfflineBackupKitHostedDeletionAndAppKey(t *testing.T) {
	f := newCloudIsolationFixture(t)
	ctx := context.Background()
	itemType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.first, false)
	require.NoError(t, err)
	_, err = f.app.repos.Entities.Create(ctx, f.first, repo.EntityCreate{Name: "Doomed kit item", EntityTypeID: itemType.ID})
	require.NoError(t, err)

	f.closeExpired(t, f.first)
	f.finalize(t, f.first, uuid.New(), http.StatusOK)
	deletedCSV := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(f.first), f.shared, "", nil)
	require.Equal(t, http.StatusForbidden, deletedCSV.Code, deletedCSV.Body.String())
	assert.Equal(t, "collection_access_lost", offlineErrorCode(t, deletedCSV))
	assertOfflineNoStore(t, deletedCSV)

	secondType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.second, false)
	require.NoError(t, err)
	secondItem, err := f.app.repos.Entities.Create(ctx, f.second, repo.EntityCreate{Name: "App key item", EntityTypeID: secondType.ID})
	require.NoError(t, err)
	secondFile := createOfflineTestAttachment(t, f.app, secondItem.ID, "app-key.txt", []byte("app key bytes"))

	clock := newTestClock()
	newAppKeyStatus(t, f.app, clock, time.Minute)
	created := createAppKey(t, f.router, f.otherOwner, fmt.Sprintf(
		`{"name":"Backup kit automation","collections":[{"collectionId":%q,"access":"read"}]}`, f.second), http.StatusCreated)
	appKeyCSV := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(f.second), created.Token, "", func(r *http.Request) {
		r.Header.Set("X-Tenant", f.second.String())
	})
	require.NotEqual(t, http.StatusOK, appKeyCSV.Code, appKeyCSV.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, appKeyCSV))
	assertOfflineNoStore(t, appKeyCSV)
	appKeyZIP := offlineBackupKitRequest(t, f.router, http.MethodPost, offlineBackupKitZIPPath(f.second), created.Token,
		offlineBackupKitSelection(secondFile.ID), func(r *http.Request) {
			r.Header.Set("X-Tenant", f.second.String())
		})
	require.NotEqual(t, http.StatusOK, appKeyZIP.Code, appKeyZIP.Body.String())
	assert.Equal(t, "session_unverified", offlineErrorCode(t, appKeyZIP))
	assertOfflineNoStore(t, appKeyZIP)
}

func TestOfflineBackupKitHostedConsentGate(t *testing.T) {
	f := newCloudIsolationFixture(t)
	ctx := context.Background()
	itemType, err := f.app.repos.EntityTypes.GetDefault(ctx, f.first, false)
	require.NoError(t, err)
	_, err = f.app.repos.Entities.Create(ctx, f.first, repo.EntityCreate{Name: "Consent kit item", EntityTypeID: itemType.ID})
	require.NoError(t, err)

	server := consentTestServer(t, http.StatusOK, `{"restricted":true,"revision":7}`)
	consentGateFor(t, f.app, server.URL)
	required := offlineBackupKitRequest(t, f.router, http.MethodGet, offlineBackupKitCSVPath(f.first), f.shared, "", nil)
	require.Equal(t, http.StatusForbidden, required.Code, required.Body.String())
	assert.Equal(t, personalDataConsentRequiredCode, offlineErrorCode(t, required))
	assert.Equal(t, testConsentURL, required.Header().Get(personalDataConsentURLHeader))
	assertOfflineNoStore(t, required)

	unavailableServer := consentTestServer(t, http.StatusServiceUnavailable, `{"error":"unavailable"}`)
	consentGateFor(t, f.app, unavailableServer.URL)
	unavailable := offlineBackupKitRequest(t, f.router, http.MethodPost, offlineBackupKitZIPPath(f.first), f.shared,
		offlineBackupKitSelection(uuid.New()), nil)
	require.Equal(t, http.StatusForbidden, unavailable.Code, unavailable.Body.String())
	assert.Equal(t, personalDataConsentUnavailableCode, offlineErrorCode(t, unavailable))
	assertOfflineNoStore(t, unavailable)
}

func TestOfflineBackupKitHostedRestoreFileGate(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()
	owner, subject := newHostedProfile(t, a)
	now := time.Now().UTC().Truncate(time.Second)
	body := snapshotBody(testCloudInstanceID, subject, 1, 10, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Restore kit archive", http.StatusCreated)

	itemType, err := a.repos.EntityTypes.GetDefault(ctx, collection, false)
	require.NoError(t, err)
	item, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{Name: "Restored item", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	goodFile := createOfflineTestAttachment(t, a, item.ID, "good.txt", []byte("good restore bytes"))
	brokenFile := createOfflineTestAttachment(t, a, item.ID, "broken.txt", []byte("restore me"))
	require.NoError(t, a.repos.Attachments.DeleteBlob(ctx, brokenFile.Path))

	// An unprepared restore marker is an unknown/unavailable outcome.
	_, err = a.repos.Restore.Start(ctx, "unprepared-kit", now.Add(-time.Hour), now.Add(-time.Minute))
	require.NoError(t, err)
	unpreparedCSV := offlineBackupKitRequest(t, router, http.MethodGet, offlineBackupKitCSVPath(collection), token, "", nil)
	require.Equal(t, http.StatusServiceUnavailable, unpreparedCSV.Code, unpreparedCSV.Body.String())
	assert.Equal(t, "snapshot_unavailable", offlineErrorCode(t, unpreparedCSV))
	assertOfflineNoStore(t, unpreparedCSV)
	unpreparedZIP := offlineBackupKitRequest(t, router, http.MethodPost, offlineBackupKitZIPPath(collection), token,
		offlineBackupKitSelection(goodFile.ID), nil)
	require.Equal(t, http.StatusServiceUnavailable, unpreparedZIP.Code, unpreparedZIP.Body.String())
	assert.Equal(t, "snapshot_unavailable", offlineErrorCode(t, unpreparedZIP))

	// Preparing the restore verifies files; the missing blob closes the file
	// gate while record reads (CSV) become available after commercial
	// redelivery.
	require.NoError(t, a.services.Restore.Start(ctx, "", time.Time{}))
	token = loginHosted(t, a, owner)
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)

	csvResponse := offlineBackupKitRequest(t, router, http.MethodGet, offlineBackupKitCSVPath(collection), token, "", nil)
	require.Equal(t, http.StatusOK, csvResponse.Code, csvResponse.Body.String())
	assertOfflineNoStore(t, csvResponse)

	gatedZIP := offlineBackupKitRequest(t, router, http.MethodPost, offlineBackupKitZIPPath(collection), token,
		offlineBackupKitSelection(goodFile.ID), nil)
	require.Equal(t, http.StatusNotFound, gatedZIP.Code, gatedZIP.Body.String())
	assert.Equal(t, "file_unavailable", offlineErrorCode(t, gatedZIP))
	assertOfflineNoStore(t, gatedZIP)

	// Restoring the stored file reopens the verified file gate.
	bucket, err := blob.OpenBucket(ctx, a.repos.Attachments.GetConnString())
	require.NoError(t, err)
	require.NoError(t, bucket.WriteAll(ctx, a.repos.Attachments.GetFullPath(brokenFile.Path), []byte("restore me"), nil))
	require.NoError(t, bucket.Close())
	reopenedZIP := offlineBackupKitRequest(t, router, http.MethodPost, offlineBackupKitZIPPath(collection), token,
		offlineBackupKitSelection(goodFile.ID), nil)
	require.Equal(t, http.StatusOK, reopenedZIP.Code, reopenedZIP.Body.String())
	assertOfflineNoStore(t, reopenedZIP)
	parseOfflineBackupKitZip(t, reopenedZIP.Body.Bytes())
}

type offlineBackupKitRevokingRecorder struct {
	*httptest.ResponseRecorder
	revoke  func()
	revoked bool
}

func (r *offlineBackupKitRevokingRecorder) Write(p []byte) (int, error) {
	if !r.revoked {
		r.revoked = true
		r.revoke()
	}
	return r.ResponseRecorder.Write(p)
}

func TestOfflineBackupKitZIPStopsWhenAccessClosesMidStream(t *testing.T) {
	f := newCloudIsolationFixture(t)
	itemType, err := f.app.repos.EntityTypes.GetDefault(context.Background(), f.first, false)
	require.NoError(t, err)
	item, err := f.app.repos.Entities.Create(context.Background(), f.first, repo.EntityCreate{Name: "Large kit item", EntityTypeID: itemType.ID})
	require.NoError(t, err)
	payload := make([]byte, 512*1024)
	_, err = rand.New(rand.NewSource(1)).Read(payload)
	require.NoError(t, err)
	file := createOfflineTestAttachment(t, f.app, item.ID, "large.bin", payload)

	previous := v1.AttachmentAccessCheckInterval
	v1.AttachmentAccessCheckInterval = 0
	t.Cleanup(func() { v1.AttachmentAccessCheckInterval = previous })

	full := offlineBackupKitRequest(t, f.router, http.MethodPost, offlineBackupKitZIPPath(f.first), f.shared,
		offlineBackupKitSelection(file.ID), nil)
	require.Equal(t, http.StatusOK, full.Code, full.Body.String())
	fullEntries := parseOfflineBackupKitZip(t, full.Body.Bytes())
	require.Equal(t, payload, fullEntries["attachments/"+file.ID.String()+"/large.bin"])

	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+offlineBackupKitZIPPath(f.first),
		strings.NewReader(offlineBackupKitSelection(file.ID)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+f.shared)
	recorder := &offlineBackupKitRevokingRecorder{
		ResponseRecorder: httptest.NewRecorder(),
		revoke: func() {
			now := time.Now().UTC().Truncate(time.Second)
			paused := ownedStatusBody(
				snapshotBody(testCloudInstanceID, f.sharedSubject, 2, 100, now.Add(-time.Minute), now.Add(30*time.Minute)),
				"disabled")
			deliverCommercial(t, f.router, testCloudCommercialToken, paused, http.StatusOK)
		},
	}
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		f.router.ServeHTTP(recorder, request)
	}()
	require.Equal(t, http.ErrAbortHandler, recovered)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.NotEmpty(t, recorder.Body.Bytes(), "the transfer must start before access closes")
	require.Less(t, recorder.Body.Len(), len(full.Body.Bytes()),
		"an in-flight archive must stop after ordinary access closes")
}
