package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
)

type cloudIsolationFixture struct {
	t          *testing.T
	app        *app
	router     *chi.Mux
	shared     string
	filesToken string
	sharedID   uuid.UUID
	otherOwner string
	first      uuid.UUID
	second     uuid.UUID
}

func newCloudIsolationFixture(t *testing.T) *cloudIsolationFixture {
	t.Helper()
	a, shared := newAuthTestApp(t)
	a.conf.Cloud.Enabled = true
	a.conf.Cloud.ServiceToken = "thingatlas_test_isolation_operator_secret"
	a.conf.Options.AllowLocalLogin = true
	a.conf.Options.Hostname = "https://pilot.example.test"
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = a.bus.Run(ctx) }()

	router := chi.NewRouter()
	a.mountRoutes(router, errchain.New(mid.Errors(zerolog.Nop())), a.repos)
	f := &cloudIsolationFixture{t: t, app: a, router: router, shared: shared.Raw, filesToken: shared.AttachmentToken}

	var invitation string
	a.deliverOwnerInvitation = func(_, token string) error {
		invitation = token
		return nil
	}
	prepare := func(operation, name, email string) uuid.UUID {
		t.Helper()
		body := fmt.Sprintf(`{"operationId":%q,"name":%q,"ownerEmail":%q}`, operation, name, email)
		var prepared struct{ CollectionID uuid.UUID }
		response := f.request("POST", "/api/service/v1/collections", a.conf.Cloud.ServiceToken, uuid.Nil, body, http.StatusOK)
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &prepared))
		require.NotEqual(t, uuid.Nil, prepared.CollectionID)
		require.NotEmpty(t, invitation)
		return prepared.CollectionID
	}

	f.first = prepare("first-isolation-test", "First household", "auth-test@example.com")
	f.request("POST", "/api/v1/groups/owner-invitations/accept", f.shared, uuid.Nil,
		fmt.Sprintf(`{"token":%q}`, invitation), http.StatusOK)
	f.activity(f.first, 1, true)

	const otherEmail, password = "other-owner@example.test", "a-good-password"
	f.second = prepare("second-isolation-test", "Second household", otherEmail)
	f.request("POST", "/api/v1/users/register", "", uuid.Nil,
		fmt.Sprintf(`{"name":"Other owner","email":%q,"password":%q,"token":%q}`, otherEmail, password, invitation), http.StatusNoContent)
	login := f.request("POST", "/api/v1/users/login", "", uuid.Nil,
		fmt.Sprintf(`{"username":%q,"password":%q}`, otherEmail, password), http.StatusOK)
	f.otherOwner = readSessionToken(t, login)
	f.activity(f.second, 1, true)

	memberInvite := f.request("POST", "/api/v1/groups/invitations", f.otherOwner, f.second, `{"uses":1}`, http.StatusCreated)
	var member struct{ Token string }
	require.NoError(t, json.Unmarshal(memberInvite.Body.Bytes(), &member))
	require.NotEmpty(t, member.Token)
	f.request("POST", "/api/v1/groups/invitations/"+member.Token, f.shared, uuid.Nil, "", http.StatusOK)
	profile := f.request("GET", "/api/v1/users/self", f.shared, uuid.Nil, "", http.StatusOK)
	var user struct{ Item struct{ ID uuid.UUID } }
	require.NoError(t, json.Unmarshal(profile.Body.Bytes(), &user))
	require.NotEqual(t, uuid.Nil, user.Item.ID)
	f.sharedID = user.Item.ID
	return f
}

func readSessionToken(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var session struct{ Token string }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &session))
	token := strings.TrimPrefix(session.Token, "Bearer ")
	require.NotEmpty(t, token)
	return token
}

func (f *cloudIsolationFixture) request(method, path, token string, collection uuid.UUID, body string, status int) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, "https://pilot.example.test"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if collection != uuid.Nil {
		r.Header.Set("X-Tenant", collection.String())
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	require.Equal(f.t, status, w.Code, "%s %s: %s", method, path, w.Body.String())
	return w
}

func (f *cloudIsolationFixture) activity(collection uuid.UUID, revision int, active bool) {
	f.t.Helper()
	f.request("PUT", "/api/service/v1/collections/"+collection.String()+"/activity", f.app.conf.Cloud.ServiceToken,
		uuid.Nil, fmt.Sprintf(`{"revision":%d,"active":%t}`, revision, active), http.StatusOK)
}

func (f *cloudIsolationFixture) create(path, token string, collection uuid.UUID, body string) uuid.UUID {
	f.t.Helper()
	response := f.request("POST", path, token, collection, body, http.StatusCreated)
	var created struct{ ID uuid.UUID }
	require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &created))
	require.NotEqual(f.t, uuid.Nil, created.ID)
	return created.ID
}

func TestCloudInventoryFollowsSelectedCollection(t *testing.T) {
	f := newCloudIsolationFixture(t)
	const entities = "/api/v1/entities"
	const entityTypes = "/api/v1/entity-types"
	const tags = "/api/v1/tags"
	const invitations = "/api/v1/groups/invitations"
	f.request("POST", invitations, f.shared, f.first, `{"uses":1}`, http.StatusCreated)
	f.request("POST", invitations, f.shared, f.second, `{"uses":1}`, http.StatusForbidden)
	ownerInvitation := f.create(invitations, f.otherOwner, f.second, `{"uses":1}`)
	f.request("DELETE", invitations+"/"+ownerInvitation.String(), f.shared, f.second, "", http.StatusForbidden)
	f.request("PUT", "/api/v1/groups", f.shared, f.second, `{"name":"Unauthorized rename"}`, http.StatusForbidden)
	f.request("DELETE", "/api/v1/groups/members/"+f.sharedID.String(), f.shared, f.second, "", http.StatusForbidden)
	f.request("GET", entities, f.otherOwner, f.first, "", http.StatusForbidden)
	f.request("POST", tags, f.otherOwner, f.first, `{"name":"Unauthorized tag"}`, http.StatusForbidden)
	f.request("GET", "/api/v1/notifiers", f.shared, f.first, "", http.StatusNotFound)
	f.request("GET", "/api/v1/users/self/api-keys", f.shared, f.first, "", http.StatusNotFound)
	f.request("GET", "/api/v1/users/login/oidc", "", uuid.Nil, "", http.StatusNotFound)
	f.request("POST", "/api/v1/group/import", f.shared, f.first, "", http.StatusNotFound)
	f.request("POST", "/api/v1/entities/import", f.shared, f.first, "", http.StatusMethodNotAllowed)

	firstType := f.create(entityTypes, f.shared, f.first, `{"name":"First type"}`)
	secondType := f.create(entityTypes, f.shared, f.second, `{"name":"Second type"}`)
	foreignTag := f.create(tags, f.shared, f.first, `{"name":"First tag"}`)
	localTag := f.create(tags, f.shared, f.second, `{"name":"Second tag"}`)
	firstItem := f.create(entities, f.shared, f.first, fmt.Sprintf(`{"name":"Isolation first","entityTypeId":%q,"tagIds":[%q]}`, firstType, foreignTag))
	secondItem := f.create(entities, f.shared, f.second, fmt.Sprintf(`{"name":"Isolation second","entityTypeId":%q,"tagIds":[%q]}`, secondType, localTag))
	firstPath, secondPath := entities+"/"+firstItem.String(), entities+"/"+secondItem.String()

	tagFacets := f.request("GET", "/api/v1/groups/statistics/tags", f.shared, f.second, "", http.StatusOK)
	require.Contains(t, tagFacets.Body.String(), "Second tag")
	require.NotContains(t, tagFacets.Body.String(), "First tag")
	f.request("GET", "/api/v1/groups/statistics/tags", f.otherOwner, f.first, "", http.StatusForbidden)

	f.request("GET", firstPath, f.shared, f.second, "", http.StatusNotFound)
	f.request("PATCH", firstPath, f.shared, f.second, `{"name":"Unauthorized change"}`, http.StatusNotFound)
	f.request("DELETE", firstPath, f.shared, f.second, "", http.StatusNotFound)
	f.request("POST", entities, f.shared, f.second,
		fmt.Sprintf(`{"name":"Foreign parent","entityTypeId":%q,"parentId":%q}`, secondType, firstItem), http.StatusNotFound)
	f.request("POST", entities, f.shared, f.second,
		fmt.Sprintf(`{"name":"Foreign type","entityTypeId":%q}`, firstType), http.StatusNotFound)
	f.request("POST", entities, f.shared, f.second,
		fmt.Sprintf(`{"name":"Foreign tag","entityTypeId":%q,"tagIds":[%q]}`, secondType, foreignTag), http.StatusNotFound)

	update := func(path string, collection, entityType uuid.UUID, name, value string) {
		t.Helper()
		f.request("PUT", path, f.shared, collection, fmt.Sprintf(
			`{"name":%q,"entityTypeId":%q,"quantity":1,"fields":[{"name":"Model","type":"text","textValue":%q}]}`,
			name, entityType, value), http.StatusOK)
	}
	update(firstPath, f.first, firstType, "Isolation first", "first-model")
	update(secondPath, f.second, secondType, "Isolation second updated", "second-model")

	list := f.request("GET", entities+"?q=Isolation", f.shared, f.second, "", http.StatusOK)
	require.Contains(t, list.Body.String(), "Isolation second updated")
	require.NotContains(t, list.Body.String(), "Isolation first")
	values := f.request("GET", entities+"/fields/values?field=Model", f.shared, f.second, "", http.StatusOK)
	require.JSONEq(t, `["second-model"]`, values.Body.String())

	for _, id := range []uuid.UUID{firstType, uuid.New()} {
		f.request("PUT", entityTypes+"/"+id.String(), f.shared, f.second, `{"name":"Out of scope"}`, http.StatusNotFound)
	}
	for _, id := range []uuid.UUID{foreignTag, uuid.New()} {
		f.request("POST", "/api/v1/templates", f.shared, f.second,
			fmt.Sprintf(`{"name":"Out of scope","defaultTagIds":[%q]}`, id), http.StatusNotFound)
	}
	f.create("/api/v1/templates", f.shared, f.second,
		fmt.Sprintf(`{"name":"Scoped template","defaultTagIds":[%q]}`, localTag))

	f.request("DELETE", "/api/v1/groups/members/"+f.sharedID.String(), f.otherOwner, f.second, "", http.StatusNoContent)
	f.request("GET", secondPath, f.shared, f.second, "", http.StatusForbidden)
	f.request("PATCH", secondPath, f.shared, f.second, `{"name":"After revocation"}`, http.StatusForbidden)
	f.request("GET", secondPath, f.otherOwner, f.second, "", http.StatusOK)
	f.request("GET", firstPath, f.shared, f.first, "", http.StatusOK)
}

func TestCloudAttachmentDownloadsFollowCurrentAccess(t *testing.T) {
	f := newCloudIsolationFixture(t)
	testCloudAttachmentDownloadsFollowCurrentAccess(t, f)
}

func testCloudAttachmentDownloadsFollowCurrentAccess(t *testing.T, f *cloudIsolationFixture) {
	t.Helper()
	file := image.NewRGBA(image.Rect(0, 0, 8, 8))
	file.Set(2, 2, color.RGBA{R: 255, A: 255})
	var original bytes.Buffer
	require.NoError(t, png.Encode(&original, file))

	upload := func(collection uuid.UUID, token string) (uuid.UUID, uuid.UUID) {
		t.Helper()
		entityType := f.create("/api/v1/entity-types", token, collection, `{"name":"Device"}`)
		item := f.create("/api/v1/entities", token, collection, fmt.Sprintf(`{"name":"Camera","entityTypeId":%q}`, entityType))

		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("file", "camera.png")
		require.NoError(t, err)
		_, err = part.Write(original.Bytes())
		require.NoError(t, err)
		require.NoError(t, form.WriteField("name", "camera.png"))
		require.NoError(t, form.Close())
		r := httptest.NewRequest("POST", "/api/v1/entities/"+item.String()+"/attachments", &body)
		r.Header.Set("Content-Type", form.FormDataContentType())
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Tenant", collection.String())
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, r)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		var result struct{ Attachments []struct{ ID uuid.UUID } }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Len(t, result.Attachments, 1)
		require.NotEqual(t, uuid.Nil, result.Attachments[0].ID)
		return item, result.Attachments[0].ID
	}
	path := func(item, file uuid.UUID) string {
		return "/api/v1/entities/" + item.String() + "/attachments/" + file.String()
	}
	fileQuery := "?access_token=" + url.QueryEscape(f.filesToken)
	firstItem, firstFile := upload(f.first, f.shared)
	secondItem, secondFile := upload(f.second, f.otherOwner)
	firstPath, secondPath := path(firstItem, firstFile), path(secondItem, secondFile)
	thumbnailPath := func(collection, item, file uuid.UUID, token string) string {
		t.Helper()
		require.NoError(t, f.app.repos.Attachments.CreateThumbnail(context.Background(), collection, file))
		response := f.request("GET", "/api/v1/entities/"+item.String(), token, collection, "", http.StatusOK)
		var result struct {
			Attachments []struct {
				Thumbnail struct{ ID uuid.UUID }
			}
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		require.Len(t, result.Attachments, 1)
		thumbnail := result.Attachments[0].Thumbnail.ID
		require.NotEqual(t, uuid.Nil, thumbnail)
		return path(item, thumbnail)
	}
	firstThumb := thumbnailPath(f.first, firstItem, firstFile, f.shared)
	secondThumb := thumbnailPath(f.second, secondItem, secondFile, f.otherOwner)

	f.request("GET", firstPath, "", f.first, "", http.StatusUnauthorized)
	f.request("GET", "/api/v1/entities"+fileQuery, "", f.first, "", http.StatusForbidden)
	assertDownload := func(path string, collection uuid.UUID) {
		t.Helper()
		response := f.request("GET", path+fileQuery, "", collection, "", http.StatusOK)
		require.Equal(t, original.Bytes(), response.Body.Bytes())
		require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	}
	assertDownload(firstPath, f.first)
	assertDownload(secondPath, f.second)
	assertThumbnail := func(path string, collection uuid.UUID) {
		t.Helper()
		response := f.request("GET", path+fileQuery, "", collection, "", http.StatusOK)
		require.Equal(t, "image/webp", http.DetectContentType(response.Body.Bytes()))
		require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	}
	assertThumbnail(firstThumb, f.first)
	assertThumbnail(secondThumb, f.second)

	f.request("GET", secondPath+fileQuery, "", f.first, "", http.StatusNotFound)
	f.request("GET", secondThumb+fileQuery, "", f.first, "", http.StatusNotFound)
	wrongItem := path(secondItem, firstFile)
	f.request("GET", wrongItem+fileQuery, "", f.first, "", http.StatusNotFound)
	f.request("PUT", wrongItem, f.shared, f.first, `{"title":"Wrong item","type":"photo"}`, http.StatusNotFound)
	f.request("DELETE", wrongItem, f.shared, f.first, "", http.StatusNotFound)
	assertDownload(firstPath, f.first)

	f.activity(f.first, 2, false)
	f.request("GET", firstPath+fileQuery, "", f.first, "", http.StatusForbidden)
	f.request("GET", firstThumb+fileQuery, "", f.first, "", http.StatusForbidden)
	assertThumbnail(secondThumb, f.second)
	f.activity(f.first, 3, true)
	assertDownload(firstPath, f.first)

	response := f.revoke(uuid.New(), f.sharedID)
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	f.request("GET", secondPath+fileQuery, "", f.second, "", http.StatusForbidden)
	f.request("GET", secondThumb+fileQuery, "", f.second, "", http.StatusForbidden)
	assertDownload(firstPath, f.first)
	assertThumbnail(firstThumb, f.first)
}

func TestCloudCollectionEventsFollowCurrentAccess(t *testing.T) {
	f := newCloudIsolationFixture(t)
	server := httptest.NewServer(f.router)
	t.Cleanup(server.Close)
	connect := func(collection uuid.UUID) <-chan string {
		t.Helper()
		header := http.Header{"Authorization": {"Bearer " + f.shared}}
		conn, response, err := websocket.DefaultDialer.Dial(
			"ws"+strings.TrimPrefix(server.URL, "http")+"/api/v1/ws/events?tenant="+collection.String(), header,
		)
		if response != nil && err != nil {
			_ = response.Body.Close()
		}
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		ready := make(chan struct{})
		conn.SetPongHandler(func(string) error {
			close(ready)
			return nil
		})
		events := make(chan string, 8)
		go func() {
			defer close(events)
			for {
				var event struct{ Event string }
				if err := conn.ReadJSON(&event); err != nil {
					return
				}
				if event.Event != "ping" {
					select {
					case events <- event.Event:
					case <-t.Context().Done():
						return
					}
				}
			}
		}()
		// The upgrade response can arrive before the server registers its
		// session. A pong confirms the server has reached its read loop.
		require.NoError(t, conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second)))
		select {
		case <-ready:
		case <-time.After(3 * time.Second):
			t.Fatal("WebSocket did not answer its readiness ping")
		}
		return events
	}
	expectEvent := func(events <-chan string, name string) {
		t.Helper()
		select {
		case event, ok := <-events:
			require.True(t, ok, "WebSocket closed while waiting for %s", name)
			require.Equal(t, name, event)
		case <-time.After(3 * time.Second):
			t.Fatalf("WebSocket did not receive %s", name)
		}
	}
	publish := func(collection uuid.UUID, event eventbus.Event) {
		f.app.bus.Publish(event, eventbus.GroupMutationEvent{GID: collection})
	}
	const entities = "/api/v1/entities"
	const profile = "/api/v1/users/self"
	first, second := connect(f.first), connect(f.second)

	f.request("POST", "/api/v1/tags", f.shared, f.first, `{"name":"First collection tag"}`, http.StatusCreated)
	publish(f.second, eventbus.EventEntityMutation)
	expectEvent(first, "tag.mutation")
	expectEvent(second, "entity.mutation")

	const invitations = "/api/v1/groups/invitations"
	invitation := f.create(invitations, f.shared, f.first, `{"uses":1}`)
	f.activity(f.first, 2, false)
	f.request("GET", entities, f.shared, f.first, "", http.StatusForbidden)
	f.request("GET", entities+"?q=tag", f.shared, f.first, "", http.StatusForbidden)
	f.request("GET", entities+"/fields/values?field=Model", f.shared, f.first, "", http.StatusForbidden)
	f.request("POST", invitations, f.shared, f.first, `{"uses":1}`, http.StatusForbidden)
	f.request("DELETE", invitations+"/"+invitation.String(), f.shared, f.first, "", http.StatusNoContent)
	f.request("GET", entities, f.shared, f.second, "", http.StatusOK)
	f.request("GET", profile, f.shared, uuid.Nil, "", http.StatusOK)
	publish(f.first, eventbus.EventTagMutation)
	publish(f.second, eventbus.EventEntityMutation)
	expectEvent(second, "entity.mutation") // The preceding broadcast has been processed.

	f.activity(f.first, 3, true)
	f.request("GET", entities, f.shared, f.first, "", http.StatusOK)
	publish(f.first, eventbus.EventEntityMutation)
	expectEvent(first, "entity.mutation") // No tag event was queued while inactive.

	f.request("DELETE", "/api/v1/groups/members/"+f.sharedID.String(), f.otherOwner, f.second, "", http.StatusNoContent)
	f.request("GET", entities, f.shared, f.second, "", http.StatusForbidden)
	f.request("GET", entities, f.shared, f.first, "", http.StatusOK)
	f.request("GET", profile, f.shared, uuid.Nil, "", http.StatusOK)
	f.activity(f.second, 2, false)
	f.activity(f.second, 3, true)
	f.request("GET", entities, f.shared, f.second, "", http.StatusForbidden)
	publish(f.second, eventbus.EventTagMutation)
	publish(f.first, eventbus.EventEntityMutation)
	expectEvent(first, "entity.mutation")
	select {
	case event, ok := <-second:
		if ok {
			t.Fatalf("revoked collection sent %s", event)
		}
	case <-time.After(200 * time.Millisecond):
	}
}
