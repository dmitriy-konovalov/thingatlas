package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

type groupClosureHTTP struct {
	CollectionID uuid.UUID          `json:"collectionId"`
	Closure      *repo.GroupClosure `json:"closure"`
}

func (f *cloudIsolationFixture) ownerClosure(t *testing.T, method, token string, collection uuid.UUID, status int) groupClosureHTTP {
	t.Helper()
	response := f.request(method, "/api/v1/groups/closure", token, collection, "", status)
	var parsed groupClosureHTTP
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &parsed))
	return parsed
}

// TestCloudOwnerClosesAndCancelsOwnCollection covers the self-service path:
// the owner closes and cancels their own collection without an operator, and
// repeating either action keeps the original window. Members and other
// collection owners cannot perform the transitions.
func TestCloudOwnerClosesAndCancelsOwnCollection(t *testing.T) {
	f := newCloudIsolationFixture(t)

	// The collection list tells the client which collections the user owns so
	// the lifecycle actions are only offered to an owner.
	groupsResponse := f.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK)
	var groups []struct {
		ID   uuid.UUID `json:"id"`
		Role string    `json:"role"`
	}
	require.NoError(t, json.Unmarshal(groupsResponse.Body.Bytes(), &groups))
	roles := make(map[uuid.UUID]string, len(groups))
	for _, group := range groups {
		roles[group.ID] = group.Role
	}
	require.Equal(t, "owner", roles[f.first])
	require.Equal(t, "user", roles[f.second])

	closed := f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
	require.Equal(t, f.first, closed.CollectionID)
	require.NotNil(t, closed.Closure)
	require.Equal(t, repo.ClosureOpen, closed.Closure.State)
	require.NotNil(t, closed.Closure.NotifiedAt)
	require.NotNil(t, closed.Closure.DeadlineAt)
	require.True(t, closed.Closure.DeadlineAt.Equal(closed.Closure.NotifiedAt.AddDate(0, 0, repo.CollectionClosureWindowDays)))
	deadline := *closed.Closure.DeadlineAt
	revision := closed.Closure.Revision

	// Ordinary use stops immediately, while the owner keeps the export path.
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
	f.request("POST", "/api/v1/group/exports", f.shared, f.first, "", http.StatusAccepted)

	// An exact repeat must not move the deadline or create another revision.
	repeated := f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
	require.NotNil(t, repeated.Closure)
	require.Equal(t, revision, repeated.Closure.Revision)
	require.True(t, repeated.Closure.DeadlineAt.Equal(deadline))

	// A member of the collection, an owner of another collection and the
	// commercial credential cannot change this collection's closure.
	f.request("POST", "/api/v1/groups/closure", f.shared, f.second, "", http.StatusForbidden)
	f.request("DELETE", "/api/v1/groups/closure", f.shared, f.second, "", http.StatusForbidden)
	f.request("POST", "/api/v1/groups/closure", f.otherOwner, f.first, "", http.StatusForbidden)
	f.request("DELETE", "/api/v1/groups/closure", f.otherOwner, f.first, "", http.StatusForbidden)
	f.request("POST", "/api/v1/groups/closure", testCloudCommercialToken, f.first, "", http.StatusUnauthorized)
	f.request("DELETE", "/api/v1/groups/closure", testCloudCommercialToken, f.first, "", http.StatusUnauthorized)
	f.request("POST", "/api/v1/groups/deletion-confirmation", f.shared, f.second, "", http.StatusForbidden)
	f.request("POST", "/api/v1/groups/deletion-confirmation", f.otherOwner, f.first, "", http.StatusForbidden)
	f.request("POST", "/api/v1/groups/deletion-confirmation", testCloudCommercialToken, f.first, "", http.StatusUnauthorized)
	unchanged := f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
	require.True(t, unchanged.Closure.DeadlineAt.Equal(deadline), "a refused transition must not move the window")

	// Renewal, pause and a new commercial snapshot do not change closure.
	grantCommercialRight(t, f.app, f.sharedSubject, 2, 100, true)
	grantCommercialRight(t, f.app, f.sharedSubject, 3, 100, false)
	stillClosed := f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
	require.Equal(t, repo.ClosureOpen, stillClosed.Closure.State)
	require.True(t, stillClosed.Closure.DeadlineAt.Equal(deadline), "commercial activity must not move the window")

	// The owner can cancel and retry the cancellation safely.
	cancelled := f.ownerClosure(t, "DELETE", f.shared, f.first, http.StatusOK)
	require.NotNil(t, cancelled.Closure)
	require.Equal(t, repo.ClosureCancelled, cancelled.Closure.State)
	require.NotNil(t, cancelled.Closure.CancelledAt)
	repeatedCancel := f.ownerClosure(t, "DELETE", f.shared, f.first, http.StatusOK)
	require.Equal(t, repo.ClosureCancelled, repeatedCancel.Closure.State)
	require.True(t, repeatedCancel.Closure.CancelledAt.Equal(*cancelled.Closure.CancelledAt))

	// Access still follows current commercial rights, now active again.
	grantCommercialRight(t, f.app, f.sharedSubject, 4, 100, true)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)

	// A cancelled collection may be closed again with a new revision.
	reclosed := f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
	require.Equal(t, repo.ClosureOpen, reclosed.Closure.State)
	require.Greater(t, reclosed.Closure.Revision, revision+1)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)

	// The other collection and its owner keep working.
	f.request("GET", "/api/v1/entities", f.otherOwner, f.second, "", http.StatusOK)
	f.ownerClosure(t, "POST", f.otherOwner, f.second, http.StatusOK)
	f.request("GET", "/api/v1/entities", f.otherOwner, f.second, "", http.StatusForbidden)
}

// TestCloudOwnerClosesAfterOperatorCancellationWithoutClosure covers the
// stored revision that remains after an operator cancels a collection that had
// no closure. The owner's close must continue that stream instead of becoming
// a stale no-op.
func TestCloudOwnerClosesAfterOperatorCancellationWithoutClosure(t *testing.T) {
	f := newCloudIsolationFixture(t)
	f.request("DELETE", "/api/service/v1/collections/"+f.first.String()+"/closure",
		testCloudServiceToken, uuid.Nil, `{"revision":2}`, http.StatusOK)

	closed := f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
	require.NotNil(t, closed.Closure)
	require.Equal(t, repo.ClosureOpen, closed.Closure.State)
	require.Equal(t, int64(3), closed.Closure.Revision)
}

// TestCloudOwnerClosureWindowAndEarlyDeletionClampTransitions checks the two
// irreversible outcomes: an ended window and the owner's explicit early
// deletion. After either, closure cannot be cancelled or started again and
// ready archives stop downloading; the sweep finalizes without an operator.
func TestCloudOwnerClosureWindowAndEarlyDeletionClampTransitions(t *testing.T) {
	t.Run("window ended", func(t *testing.T) {
		f := newCloudIsolationFixture(t)
		f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
		_, err := f.app.db.Group.UpdateOneID(f.first).
			SetClosureDeadlineAt(time.Now().Add(-time.Minute).UTC()).
			Save(context.Background())
		require.NoError(t, err)

		f.ownerClosure(t, "DELETE", f.shared, f.first, http.StatusConflict)
		f.ownerClosure(t, "POST", f.shared, f.first, http.StatusConflict)
		f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)

		require.NoError(t, f.app.services.Group.RunCollectionDeletionSweep(context.Background()))
		_, err = f.app.db.Group.Get(context.Background(), f.first)
		require.Error(t, err)
		createHostedCollectionHTTP(t, f.router, f.shared, "After owner window", http.StatusCreated)
		f.request("GET", "/api/v1/entities", f.otherOwner, f.second, "", http.StatusOK)
		require.NoError(t, f.app.services.Group.RunCollectionDeletionSweep(context.Background()),
			"a repeated sweep after cleanup is safe")
	})

	t.Run("early deletion confirmed", func(t *testing.T) {
		f := newCloudIsolationFixture(t)
		f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
		ready, err := f.app.repos.Exports.Create(context.Background(), f.first)
		require.NoError(t, err)
		artifact := f.first.String() + "/exports/" + ready.ID.String() + ".zip"
		writeCollectionBlob(t, f, artifact)
		require.NoError(t, f.app.repos.Exports.SetCompleted(context.Background(), f.first, ready.ID, artifact, 4))

		f.request("POST", "/api/v1/groups/deletion-confirmation", f.shared, f.first, "", http.StatusOK)

		f.ownerClosure(t, "DELETE", f.shared, f.first, http.StatusConflict)
		f.ownerClosure(t, "POST", f.shared, f.first, http.StatusConflict)
		f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
		f.request("POST", "/api/v1/group/exports", f.shared, f.first, "", http.StatusForbidden)
		f.request("GET", "/api/v1/group/exports/"+ready.ID.String()+"/download", f.shared, f.first, "", http.StatusForbidden)

		require.NoError(t, f.app.services.Group.RunCollectionDeletionSweep(context.Background()))
		_, err = f.app.db.Group.Get(context.Background(), f.first)
		require.Error(t, err)
		require.False(t, collectionBlobExists(t, f, artifact))
		createHostedCollectionHTTP(t, f.router, f.shared, "After owner deletion", http.StatusCreated)
		f.request("GET", "/api/v1/entities", f.otherOwner, f.second, "", http.StatusOK)
	})
}

// TestCloudOwnerClosesCollectionWithoutActiveCommercialRights keeps collection
// management independent of subscription activity: a paused owner can still
// start closure, and the closure uses the same export window.
func TestCloudOwnerClosesCollectionWithoutActiveCommercialRights(t *testing.T) {
	f := newCloudIsolationFixture(t)
	grantCommercialRight(t, f.app, f.sharedSubject, 2, 100, false)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)

	closed := f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
	require.NotNil(t, closed.Closure)
	require.Equal(t, repo.ClosureOpen, closed.Closure.State)
	require.True(t, closed.Closure.DeadlineAt.Equal(closed.Closure.NotifiedAt.AddDate(0, 0, repo.CollectionClosureWindowDays)))

	cancelled := f.ownerClosure(t, "DELETE", f.shared, f.first, http.StatusOK)
	require.Equal(t, repo.ClosureCancelled, cancelled.Closure.State)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
}

// TestCloudOwnerClosureJournalReplaysAfterOlderCopy proves a restored working
// copy cannot reopen an owner-closed or owner-cancelled collection and keeps
// the original notification deadline.
func TestCloudOwnerClosureJournalReplaysAfterOlderCopy(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)

	closed := f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
	require.Equal(t, repo.ClosureOpen, closed.Closure.State)
	notified := *closed.Closure.NotifiedAt
	deadline := *closed.Closure.DeadlineAt

	// Simulate restoring a working copy taken before the owner's closure.
	_, err := f.app.db.Sql().Exec(`UPDATE groups SET closure_requested_at = NULL,
		closure_notified_at = NULL, closure_deadline_at = NULL,
		closure_cancelled_at = NULL, closure_revision = 0 WHERE id = ?`, f.first.String())
	require.NoError(t, err)

	restarted := f.revocationServer(db, 2)
	restarted.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
	closure := closureFromCollections(t, restarted.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK))
	require.NotNil(t, closure)
	require.Equal(t, repo.ClosureOpen, closure.State)
	require.True(t, notified.Equal(*closure.NotifiedAt))
	require.True(t, deadline.Equal(*closure.DeadlineAt), "the replay must keep the original owner notification deadline")

	// Cancel, then restore a copy taken before the cancellation.
	cancelled := restarted.ownerClosure(t, "DELETE", restarted.shared, restarted.first, http.StatusOK)
	require.Equal(t, repo.ClosureCancelled, cancelled.Closure.State)
	_, err = restarted.app.db.Sql().Exec(`UPDATE groups SET closure_cancelled_at = NULL,
		closure_revision = 1 WHERE id = ?`, restarted.first.String())
	require.NoError(t, err)

	recovered := restarted.revocationServer(db, 3)
	recovered.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)
	closure = closureFromCollections(t, recovered.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK))
	require.NotNil(t, closure)
	require.Equal(t, repo.ClosureCancelled, closure.State)
	require.True(t, deadline.Equal(*closure.DeadlineAt))
}

// TestCloudOwnerClosureRetryAfterLostApply reuses the deterministic operation
// and revision: a committed journal entry whose local apply failed keeps the
// collection closed, and the owner's retry returns the original window instead
// of opening a new one.
func TestCloudOwnerClosureRetryAfterLostApply(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)

	_, err := f.app.db.Sql().Exec(`CREATE TRIGGER interrupt_closure BEFORE UPDATE OF closure_revision ON groups
		WHEN NEW.closure_revision > OLD.closure_revision
		BEGIN SELECT RAISE(ABORT, 'injected closure interruption'); END`)
	require.NoError(t, err)

	f.ownerClosure(t, "POST", f.shared, f.first, http.StatusServiceUnavailable)
	var recorded bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS (SELECT FROM collection_lifecycle
		WHERE collection_id = $1 AND kind = 'closure.close')`, f.first).Scan(&recorded))
	require.True(t, recorded, "the journal must hold the committed operation")
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusServiceUnavailable)

	_, err = f.app.db.Sql().Exec(`DROP TRIGGER interrupt_closure`)
	require.NoError(t, err)
	repaired := f.ownerClosure(t, "POST", f.shared, f.first, http.StatusOK)
	require.Equal(t, repo.ClosureOpen, repaired.Closure.State)
	require.Equal(t, int64(1), repaired.Closure.Revision)

	var notified, deadline time.Time
	require.NoError(t, db.QueryRow(`SELECT notified_at, deadline_at FROM collection_lifecycle
		WHERE collection_id = $1 AND kind = 'closure.close'`, f.first).Scan(&notified, &deadline))
	require.True(t, notified.Equal(*repaired.Closure.NotifiedAt))
	require.True(t, deadline.Equal(*repaired.Closure.DeadlineAt))
}
