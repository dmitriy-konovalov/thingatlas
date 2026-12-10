package main

import (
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
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

// restoreRequest sends one JSON request with an optional bearer token and
// tenant header and returns the raw response.
func restoreRequest(t *testing.T, router http.Handler, method, path, token, tenant, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "https://pilot.example.test"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if tenant != "" {
		r.Header.Set("X-Tenant", tenant)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func restoreState(t *testing.T, router http.Handler) restoreResponse {
	t.Helper()
	w := restoreRequest(t, router, http.MethodGet, "/api/service/v1/restore", testCloudServiceToken, "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var state restoreResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &state))
	return state
}

// TestCloudRestoreClosesRestoredAccessAndOpensWritesAfterReconciliation walks
// the recovery phases through the real router: a restored session and a
// snapshot copied before the restore grant nothing; a fresh sign-in and a
// redelivered revision open reads; writes stay closed until reconciliation.
func TestCloudRestoreClosesRestoredAccessAndOpensWritesAfterReconciliation(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	ctx := context.Background()

	owner, subject := newHostedProfile(t, a)
	now := time.Now()
	body := snapshotBody(testCloudInstanceID, subject, 1, 10, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)

	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Restore household", http.StatusCreated)
	item, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{Name: "kept item"})
	require.NoError(t, err)

	require.NoError(t, a.services.Restore.Start(ctx, "daily-2026-12-09", now.Add(-24*time.Hour)))

	// Every credential from the restored copy is gone, including the
	// attachment credential derived from the same session.
	old := restoreRequest(t, router, http.MethodGet, "/api/v1/users/self", session.Raw, "", "")
	require.Equal(t, http.StatusUnauthorized, old.Code, old.Body.String())
	oldAttachment := restoreRequest(t, router, http.MethodGet,
		fmt.Sprintf("/api/v1/entities/%s/attachments/%s", item.ID, uuid.New()), session.AttachmentToken, collection.String(), "")
	require.Equal(t, http.StatusUnauthorized, oldAttachment.Code, oldAttachment.Body.String())

	state := restoreState(t, router)
	require.Equal(t, "read", state.Phase)
	require.Equal(t, "daily-2026-12-09", state.BackupID)
	require.Empty(t, state.BlockingReasons)

	token = loginHosted(t, a, owner)

	// The snapshot recorded before the restore cannot grant ordinary access.
	before := restoreRequest(t, router, http.MethodGet, "/api/v1/entities", token, collection.String(), "")
	require.Equal(t, http.StatusForbidden, before.Code, before.Body.String())

	// The producer redelivers the same revision. That proves the rights are
	// current, and reads open without opening writes.
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	read := restoreRequest(t, router, http.MethodGet, "/api/v1/entities", token, collection.String(), "")
	require.Equal(t, http.StatusOK, read.Code, read.Body.String())
	require.Contains(t, read.Body.String(), "kept item")

	write := restoreRequest(t, router, http.MethodPost, "/api/v1/entities", token, collection.String(), `{"name":"blocked write"}`)
	require.Equal(t, http.StatusServiceUnavailable, write.Code, write.Body.String())

	// A second restore cannot start over an unfinished one.
	require.Error(t, a.services.Restore.Start(ctx, "another-backup", now.Add(-time.Hour)))

	// The operator must name the restored backup; a bare reconcile cannot open
	// writes by accident.
	missing := restoreRequest(t, router, http.MethodPost, "/api/service/v1/restore/reconcile",
		testCloudServiceToken, "", `{}`)
	require.Equal(t, http.StatusBadRequest, missing.Code, missing.Body.String())

	// A reconcile for another backup is refused; the exact backup opens writes.
	mismatch := restoreRequest(t, router, http.MethodPost, "/api/service/v1/restore/reconcile",
		testCloudServiceToken, "", `{"backupId":"another-backup"}`)
	require.Equal(t, http.StatusConflict, mismatch.Code, mismatch.Body.String())

	reconciled := restoreRequest(t, router, http.MethodPost, "/api/service/v1/restore/reconcile",
		testCloudServiceToken, "", `{"backupId":"daily-2026-12-09"}`)
	require.Equal(t, http.StatusOK, reconciled.Code, reconciled.Body.String())
	var stateAfter restoreResponse
	require.NoError(t, json.Unmarshal(reconciled.Body.Bytes(), &stateAfter))
	require.Equal(t, "write", stateAfter.Phase)
	require.NotNil(t, stateAfter.ReconciledAt)

	allowed := restoreRequest(t, router, http.MethodPost, "/api/v1/entities", token, collection.String(), `{"name":"allowed write"}`)
	require.Equal(t, http.StatusCreated, allowed.Code, allowed.Body.String())

	// A restart with the same backup and without the restore environment keeps
	// the reconciled writes open.
	require.NoError(t, a.services.Restore.Start(ctx, "daily-2026-12-09", now.Add(-24*time.Hour)))
	require.NoError(t, a.services.Restore.Start(ctx, "", time.Time{}))
	afterRestart := restoreRequest(t, router, http.MethodPost, "/api/v1/entities", token, collection.String(), `{"name":"write after restart"}`)
	require.Equal(t, http.StatusCreated, afterRestart.Code, afterRestart.Body.String())

	// An exact retry is safe and does not move the state.
	again := restoreRequest(t, router, http.MethodPost, "/api/service/v1/restore/reconcile",
		testCloudServiceToken, "", `{"backupId":"daily-2026-12-09"}`)
	require.Equal(t, http.StatusOK, again.Code, again.Body.String())
	var stateAgain restoreResponse
	require.NoError(t, json.Unmarshal(again.Body.Bytes(), &stateAgain))
	require.Equal(t, *stateAfter.ReconciledAt, *stateAgain.ReconciledAt)
}

// TestCloudRestoreBlocksFilesWhileRecordsStayReadable proves the attachment
// gate is separate from record reads and heals after the stored object is put
// back, before writes are reconciled.
func TestCloudRestoreBlocksFilesWhileRecordsStayReadable(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()

	owner, subject := newHostedProfile(t, a)
	now := time.Now()
	body := snapshotBody(testCloudInstanceID, subject, 1, 10, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Files household", http.StatusCreated)

	item, err := a.repos.Entities.Create(ctx, collection, repo.EntityCreate{Name: "item with file"})
	require.NoError(t, err)
	content := []byte("restored attachment body")
	attachment, err := a.repos.Attachments.Create(ctx, item.ID, repo.ItemCreateAttachment{
		Title:   "manual.txt",
		Content: strings.NewReader(string(content)),
	}, "manual", false)
	require.NoError(t, err)

	// The copy lost this file even though its row survived.
	require.NoError(t, a.repos.Attachments.DeleteBlob(ctx, attachment.Path))

	require.NoError(t, a.services.Restore.Start(ctx, "daily-2026-12-09", now.Add(-24*time.Hour)))
	state := restoreState(t, router)
	require.Equal(t, "blocked", state.Collections[0].Files)
	require.Contains(t, state.Collections[0].Reason, "missing")

	token = loginHosted(t, a, owner)
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)

	records := restoreRequest(t, router, http.MethodGet, "/api/v1/entities", token, collection.String(), "")
	require.Equal(t, http.StatusOK, records.Code, records.Body.String())

	files := restoreRequest(t, router, http.MethodGet,
		fmt.Sprintf("/api/v1/entities/%s/attachments/%s", item.ID, attachment.ID), token, collection.String(), "")
	require.Equal(t, http.StatusServiceUnavailable, files.Code, files.Body.String())

	// Putting the object back is enough; no restart or reconcile is needed.
	group, err := a.db.Group.Get(ctx, collection)
	require.NoError(t, err)
	_, err = a.repos.Attachments.UploadFile(ctx, group, repo.ItemCreateAttachment{
		Title:   "manual.txt",
		Content: strings.NewReader(string(content)),
	})
	require.NoError(t, err)

	healed := restoreRequest(t, router, http.MethodGet,
		fmt.Sprintf("/api/v1/entities/%s/attachments/%s", item.ID, attachment.ID), token, collection.String(), "")
	require.Equal(t, http.StatusOK, healed.Code, healed.Body.String())
	require.Equal(t, string(content), healed.Body.String())

	// Writes are still closed: healing a file does not reconcile accounting.
	write := restoreRequest(t, router, http.MethodPost, "/api/v1/entities", token, collection.String(), `{"name":"still blocked"}`)
	require.Equal(t, http.StatusServiceUnavailable, write.Code, write.Body.String())
	state = restoreState(t, router)
	require.Equal(t, "verified", state.Collections[0].Files)
}

// TestCloudRestoreReconciliationRefusesBrokenAccounting covers a hosted
// collection whose owner membership is missing. That cannot be authorized
// consistently, so writes stay closed and the reason is reported.
func TestCloudRestoreReconciliationRefusesBrokenAccounting(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()

	owner, subject := newHostedProfile(t, a)
	now := time.Now()
	body := snapshotBody(testCloudInstanceID, subject, 1, 10, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Broken accounting", http.StatusCreated)

	_, err := a.db.UserGroup.Delete().
		Where(usergroup.GroupID(collection), usergroup.RoleEQ(usergroup.RoleOwner)).
		Exec(ctx)
	require.NoError(t, err)
	require.NoError(t, a.services.Restore.Start(ctx, "daily-2026-12-09", now.Add(-24*time.Hour)))

	state := restoreState(t, router)
	require.NotEmpty(t, state.BlockingReasons)

	blocked := restoreRequest(t, router, http.MethodPost, "/api/service/v1/restore/reconcile",
		testCloudServiceToken, "", `{"backupId":"daily-2026-12-09"}`)
	require.Equal(t, http.StatusConflict, blocked.Code, blocked.Body.String())
	require.Contains(t, blocked.Body.String(), "reconciliationBlocked")
	require.Contains(t, blocked.Body.String(), "owner membership")

	token = loginHosted(t, a, owner)
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	write := restoreRequest(t, router, http.MethodPost, "/api/v1/entities", token, collection.String(), `{"name":"blocked"}`)
	require.Equal(t, http.StatusForbidden, write.Code, write.Body.String())
}

// TestCloudRestoreFailsQueuedExports proves restored queue work cannot produce
// a result and that the worker gate reads the same state.
func TestCloudRestoreFailsQueuedExports(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	ctx := context.Background()

	owner, subject := newHostedProfile(t, a)
	now := time.Now()
	body := snapshotBody(testCloudInstanceID, subject, 1, 10, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	token := loginHosted(t, a, owner)
	collection := createHostedCollectionHTTP(t, router, token, "Export household", http.StatusCreated)

	queued, err := a.repos.Exports.Create(ctx, collection)
	require.NoError(t, err)
	require.True(t, a.services.Restore.WritesOpen())

	require.NoError(t, a.services.Restore.Start(ctx, "daily-2026-12-09", now.Add(-24*time.Hour)))
	failed, err := a.repos.Exports.Get(ctx, collection, queued.ID)
	require.NoError(t, err)
	require.Equal(t, "failed", failed.Status)
	require.Contains(t, failed.Error, "restore")

	unfinished, err := a.repos.Exports.CountUnfinished(ctx)
	require.NoError(t, err)
	require.Zero(t, unfinished)
	require.False(t, a.services.Restore.WritesOpen())
}
