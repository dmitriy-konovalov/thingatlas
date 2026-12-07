package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

// TestCloudCollectionClosureThroughServiceAPI covers issue #15: an operator
// records a closure and its notification, ordinary access stops even while the
// subscription stays active, the owner keeps the bounded export window, a
// renewal does not cancel closure, and an explicit cancellation restores
// access only under confirmed active membership.
// TestCloudCollectionExportWindowMatrix checks that the owner keeps the export
// path inside the window while a member, another owner and an unauthenticated
// caller are refused, and that an expired archive or a new commercial snapshot
// cannot move the deadline.
func TestCloudCollectionExportWindowMatrix(t *testing.T) {
	f := newCloudIsolationFixture(t)
	serviceToken := f.app.conf.Cloud.ServiceToken
	notified := time.Now().UTC().Truncate(time.Second)
	path := "/api/service/v1/collections/" + f.first.String() + "/closure"
	body := fmt.Sprintf(`{"revision":1,"notifiedAt":%q}`, notified.Format(time.RFC3339))

	// Add a member before closure so closure is the only reason to refuse.
	member, memberSubject := newHostedProfile(t, f.app)
	memberToken := loginHosted(t, f.app, member)
	invitationBody := fmt.Sprintf(`{"uses":1,"expiresAt":%q,"recipientIssuer":%q,"recipientSubject":%q}`,
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339), testCloudIssuer, memberSubject)
	invitation := f.request("POST", "/api/v1/groups/invitations", f.shared, f.first, invitationBody, http.StatusCreated)
	var invite struct{ Token string }
	require.NoError(t, json.Unmarshal(invitation.Body.Bytes(), &invite))
	f.request("POST", "/api/v1/groups/invitations/"+invite.Token, memberToken, uuid.Nil, "", http.StatusOK)

	f.request("PUT", path, serviceToken, uuid.Nil, body, http.StatusOK)
	f.request("POST", "/api/v1/group/exports", memberToken, f.first, "", http.StatusForbidden)
	f.request("POST", "/api/v1/group/exports", f.otherOwner, f.first, "", http.StatusForbidden)
	f.request("POST", "/api/v1/group/exports", "", f.first, "", http.StatusUnauthorized)

	started := f.request("POST", "/api/v1/group/exports", f.shared, f.first, "", http.StatusAccepted)
	var exportRow struct{ ID uuid.UUID }
	require.NoError(t, json.Unmarshal(started.Body.Bytes(), &exportRow))
	ctx := context.Background()
	require.NoError(t, f.app.repos.Exports.SetCompleted(ctx, f.first, exportRow.ID,
		f.first.String()+"/exports/"+exportRow.ID.String()+".zip", 128))
	_, err := f.app.db.Sql().Exec(`UPDATE exports SET created_at = ? WHERE id = ?`,
		time.Now().Add(-8*24*time.Hour).UTC().Format(time.RFC3339), exportRow.ID.String())
	require.NoError(t, err)
	f.request("GET", "/api/v1/group/exports/"+exportRow.ID.String()+"/download", f.shared, f.first, "", http.StatusGone)

	// A new commercial snapshot does not cancel closure or shift the deadline.
	before := closureFromCollections(t, f.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK))
	require.NotNil(t, before)
	grantCommercialRight(t, f.app, f.sharedSubject, 2, 100, true)
	after := closureFromCollections(t, f.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK))
	require.NotNil(t, after)
	require.Equal(t, before.DeadlineAt, after.DeadlineAt)
}

func TestCloudCollectionClosureThroughServiceAPI(t *testing.T) {
	f := newCloudIsolationFixture(t)
	serviceToken := f.app.conf.Cloud.ServiceToken
	path := "/api/service/v1/collections/" + f.first.String() + "/closure"
	body := func(revision int64, notifiedAt time.Time) string {
		return fmt.Sprintf(`{"revision":%d,"notifiedAt":%q}`, revision, notifiedAt.UTC().Format(time.RFC3339))
	}
	cancelBody := func(revision int64) string {
		return fmt.Sprintf(`{"revision":%d}`, revision)
	}
	now := time.Now().UTC().Truncate(time.Second)

	initial := f.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK)
	require.NotContains(t, initial.Body.String(), `"closure"`, "inactivity alone must not create a closure")
	attachmentPath := fmt.Sprintf("/api/v1/entities/%s/attachments/%s?access_token=%s",
		uuid.New(), uuid.New(), url.QueryEscape(f.filesToken))
	f.request("GET", attachmentPath, "", f.first, "", http.StatusNotFound)
	invitation := f.create("/api/v1/groups/invitations", f.shared, f.first, f.invitationForShared())

	request := func(method, path, token, body string, status int) *httptest.ResponseRecorder {
		return f.request(method, path, token, uuid.Nil, body, status)
	}
	request("PUT", path, f.shared, body(1, now), http.StatusUnauthorized)
	request("PUT", path, testCloudCommercialToken, body(1, now), http.StatusUnauthorized)
	request("PUT", path, serviceToken, `{"revision":1,"notifiedAt":"not-a-time"}`, http.StatusBadRequest)
	request("PUT", path, serviceToken, `{}`, http.StatusBadRequest)
	request("PUT", path, serviceToken, body(1, time.Now().Add(2*time.Hour)), http.StatusBadRequest)
	request("PUT", "/api/service/v1/collections/not-a-uuid/closure", serviceToken, body(1, now), http.StatusBadRequest)

	plain := httptest.NewRequest("PUT", "http://pilot.example.test"+path, strings.NewReader(body(1, now)))
	plain.Header.Set("Content-Type", "application/json")
	plain.Header.Set("Authorization", "Bearer "+serviceToken)
	plainResponse := httptest.NewRecorder()
	f.router.ServeHTTP(plainResponse, plain)
	require.Equal(t, http.StatusForbidden, plainResponse.Code)

	var closed struct {
		CollectionID uuid.UUID          `json:"collectionId"`
		Closure      *repo.GroupClosure `json:"closure"`
	}
	response := request("PUT", path, serviceToken, body(1, now), http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &closed))
	require.Equal(t, f.first, closed.CollectionID)
	require.NotNil(t, closed.Closure)
	require.Equal(t, repo.ClosureOpen, closed.Closure.State)
	require.True(t, closed.Closure.DeadlineAt.Equal(now.AddDate(0, 0, repo.CollectionClosureWindowDays)))

	// Repeating the same notification is safe, while a different one cannot
	// move an active window.
	request("PUT", path, serviceToken, body(1, now), http.StatusOK)
	request("PUT", path, serviceToken, body(1, now.Add(-time.Hour)), http.StatusConflict)

	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
	f.request("POST", "/api/v1/groups/invitations", f.shared, f.first, f.invitationForShared(), http.StatusForbidden)
	f.request("DELETE", "/api/v1/groups/invitations/"+invitation.String(), f.shared, f.first, "", http.StatusNoContent)
	f.activity(f.first, 2, true) // A renewal does not cancel closure.
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
	f.request("GET", attachmentPath, "", f.first, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", f.otherOwner, f.second, "", http.StatusOK)
	f.request("POST", "/api/v1/group/exports", f.otherOwner, f.second, "", http.StatusAccepted)
	// The owner may still begin an export during the window.
	started := f.request("POST", "/api/v1/group/exports", f.shared, f.first, "", http.StatusAccepted)
	var exportRow struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal(started.Body.Bytes(), &exportRow))
	require.NotEqual(t, uuid.Nil, exportRow.ID)

	cancelled := request("DELETE", path, serviceToken, cancelBody(2), http.StatusOK)
	require.NoError(t, json.Unmarshal(cancelled.Body.Bytes(), &closed))
	require.Equal(t, repo.ClosureCancelled, closed.Closure.State)
	require.NotNil(t, closed.Closure.CancelledAt)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)
	request("DELETE", path, serviceToken, cancelBody(2), http.StatusOK)
	stale := request("PUT", path, serviceToken, body(1, now), http.StatusOK)
	require.NoError(t, json.Unmarshal(stale.Body.Bytes(), &closed))
	require.Equal(t, repo.ClosureCancelled, closed.Closure.State,
		"a delayed close retry must not reopen a cancelled collection")

	// A ready archive cannot be downloaded after the window. Mark the row
	// completed first so only the closure deadline can refuse the request.
	ctx := context.Background()
	require.NoError(t, f.app.repos.Exports.SetCompleted(ctx, f.first, exportRow.ID,
		f.first.String()+"/exports/"+exportRow.ID.String()+".zip", 128))
	expiredNotification := time.Now().UTC().AddDate(0, 0, -(repo.CollectionClosureWindowDays + 1)).Truncate(time.Second)
	expiredResponse := request("PUT", path, serviceToken, body(3, expiredNotification), http.StatusOK)
	require.NoError(t, json.Unmarshal(expiredResponse.Body.Bytes(), &closed))
	require.Equal(t, repo.ClosureExpired, closed.Closure.State)

	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
	f.request("POST", "/api/v1/group/exports", f.shared, f.first, "", http.StatusGone)
	f.request("GET", "/api/v1/group/exports/"+exportRow.ID.String()+"/download", f.shared, f.first, "", http.StatusGone)
	request("PUT", path, serviceToken, body(4, time.Now().UTC()), http.StatusConflict)
	request("DELETE", path, serviceToken, cancelBody(4), http.StatusConflict)

	// Renewing the subscription after the window does not reopen the
	// collection; only a cancelled closure can do that.
	f.activity(f.first, 3, true)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
}
