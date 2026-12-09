package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

// TestCollectionDeletionJournalKeepsBanAfterOlderCopy checks that the durable
// ban survives a working copy taken before the deletion. A replay marks the
// collection closed and the startup sweep removes the restored rows again.
func TestCollectionDeletionJournalKeepsBanAfterOlderCopy(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	f.create("/api/v1/entities", f.shared, f.first, fmt.Sprintf(`{"name":"Journal item","entityTypeId":%q}`,
		f.create("/api/v1/entity-types", f.shared, f.first, `{"name":"Journal type"}`)))
	f.closeExpired(t, f.first)
	writeCollectionBlob(t, f, f.first.String()+"/documents/journal.bin")

	_, err := f.app.db.Sql().Exec(`CREATE TRIGGER interrupt_group_delete BEFORE DELETE ON groups
		BEGIN SELECT RAISE(ABORT, 'injected journal cleanup interruption'); END`)
	require.NoError(t, err)

	operation := uuid.New()
	response := f.request("PUT", "/api/service/v1/collections/"+f.first.String()+"/deletion",
		testCloudServiceToken, uuid.Nil, fmt.Sprintf(`{"operationId":%q}`, operation), http.StatusAccepted)
	var pending collectionDeletionHTTP
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &pending))
	require.Equal(t, repo.CollectionDeletionRetryRequired, pending.Deletion.Status)

	var recorded bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS (SELECT FROM collection_lifecycle
		WHERE collection_id = $1 AND kind = 'collection.delete' AND reason = 'window-ended')`,
		f.first).Scan(&recorded))
	require.True(t, recorded, "the final ban must be durable before the response")
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)

	_, err = f.app.db.Sql().Exec(`DROP TRIGGER interrupt_group_delete`)
	require.NoError(t, err)
	// The failed cleanup left the collection row behind, like a working copy
	// taken before the deletion. Startup replay must ban it again and the
	// sweep must remove it without reopening service.
	restarted := f.revocationServer(db, 2)
	_, err = restarted.app.db.Group.Get(context.Background(), f.first)
	require.Error(t, err, "replay and the sweep remove the restored collection")
	require.False(t, collectionBlobExists(t, restarted, f.first.String()+"/documents/journal.bin"))

	recorder := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "https://pilot.example.test/api/v1/entities", nil)
	r.Header.Set("Authorization", "Bearer "+f.shared)
	r.Header.Set("X-Tenant", f.first.String())
	restarted.router.ServeHTTP(recorder, r)
	require.NotEqual(t, http.StatusOK, recorder.Code, "a replay must never restore service access")

	// The exact operation still resolves after the restart.
	retry := restarted.finalize(t, f.first, operation, http.StatusOK)
	require.Equal(t, repo.CollectionDeletionCompleted, retry.Deletion.Status)
}
