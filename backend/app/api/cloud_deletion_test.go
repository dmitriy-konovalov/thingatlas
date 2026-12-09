package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"gocloud.dev/blob"
)

type collectionDeletionHTTP struct {
	CollectionID uuid.UUID                  `json:"collectionId"`
	Deletion     repo.CollectionDeletionOut `json:"deletion"`
}

type accountDeletionHTTP struct {
	Identity struct {
		Iss string `json:"iss"`
		Sub string `json:"sub"`
	} `json:"identity"`
	Deletion repo.AccountDeletionOut `json:"deletion"`
}

func (f *cloudIsolationFixture) closeExpired(t *testing.T, collection uuid.UUID) {
	t.Helper()
	notified := time.Now().AddDate(0, 0, -(repo.CollectionClosureWindowDays + 1)).UTC().Truncate(time.Second)
	f.request("PUT", "/api/service/v1/collections/"+collection.String()+"/closure", testCloudServiceToken, uuid.Nil,
		fmt.Sprintf(`{"revision":1,"notifiedAt":%q}`, notified.Format(time.RFC3339)), http.StatusOK)
}

func (f *cloudIsolationFixture) closeOpen(t *testing.T, collection uuid.UUID) {
	t.Helper()
	notified := time.Now().UTC().Truncate(time.Second)
	f.request("PUT", "/api/service/v1/collections/"+collection.String()+"/closure", testCloudServiceToken, uuid.Nil,
		fmt.Sprintf(`{"revision":1,"notifiedAt":%q}`, notified.Format(time.RFC3339)), http.StatusOK)
}

func (f *cloudIsolationFixture) finalize(t *testing.T, collection, operation uuid.UUID, status int) collectionDeletionHTTP {
	t.Helper()
	response := f.request("PUT", "/api/service/v1/collections/"+collection.String()+"/deletion",
		testCloudServiceToken, uuid.Nil, fmt.Sprintf(`{"operationId":%q}`, operation), status)
	var parsed collectionDeletionHTTP
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &parsed))
	return parsed
}

func (f *cloudIsolationFixture) accountDeletion(t *testing.T, operation uuid.UUID, subject string, identityDeleted bool, status int) accountDeletionHTTP {
	t.Helper()
	body := fmt.Sprintf(`{"operationId":%q,"identity":{"iss":%q,"sub":%q},"identityDeleted":%t}`,
		operation, testCloudIssuer, subject, identityDeleted)
	response := f.request("PUT", "/api/service/v1/accounts/deletion", testCloudServiceToken, uuid.Nil, body, status)
	var parsed accountDeletionHTTP
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &parsed))
	return parsed
}

func collectionEntityCount(t *testing.T, f *cloudIsolationFixture, gid uuid.UUID) int {
	t.Helper()
	var count int
	require.NoError(t, f.app.db.Sql().QueryRow(
		`SELECT count(*) FROM entities WHERE group_entities = ?`, gid.String()).Scan(&count))
	return count
}

func writeCollectionBlob(t *testing.T, f *cloudIsolationFixture, key string) {
	t.Helper()
	bucket, err := blob.OpenBucket(context.Background(), f.app.repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	require.NoError(t, bucket.WriteAll(context.Background(), f.app.repos.Attachments.GetFullPath(key), []byte("data"), nil))
}

func collectionBlobExists(t *testing.T, f *cloudIsolationFixture, key string) bool {
	t.Helper()
	bucket, err := blob.OpenBucket(context.Background(), f.app.repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	exists, err := bucket.Exists(context.Background(), f.app.repos.Attachments.GetFullPath(key))
	require.NoError(t, err)
	return exists
}

// TestCloudCollectionFinalDeletionAfterWindow removes the working rows, files
// and archives after the export window, frees the owner's place and leaves the
// other collection intact.
func TestCloudCollectionFinalDeletionAfterWindow(t *testing.T) {
	f := newCloudIsolationFixture(t)
	entityID := f.create("/api/v1/entities", f.shared, f.first, fmt.Sprintf(`{"name":"Gone camera","entityTypeId":%q}`,
		f.create("/api/v1/entity-types", f.shared, f.first, `{"name":"Camera"}`)))
	secondType := f.create("/api/v1/entity-types", f.otherOwner, f.second, `{"name":"Kept"}`)
	f.create("/api/v1/entities", f.otherOwner, f.second, fmt.Sprintf(`{"name":"Kept item","entityTypeId":%q}`, secondType))

	export, err := f.app.repos.Exports.Create(context.Background(), f.first)
	require.NoError(t, err)
	writeCollectionBlob(t, f, f.first.String()+"/documents/orphan.bin")
	writeCollectionBlob(t, f, f.first.String()+"/exports/"+export.ID.String()+".zip")
	f.closeExpired(t, f.first)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)

	operation := uuid.New()
	out := f.finalize(t, f.first, operation, http.StatusOK)
	require.Equal(t, repo.CollectionDeletionCompleted, out.Deletion.Status)
	require.Equal(t, repo.CollectionDeletionWindowEnded, out.Deletion.Reason)
	require.NotEqual(t, uuid.Nil, entityID)

	require.Zero(t, collectionEntityCount(t, f, f.first))
	var exports int
	require.NoError(t, f.app.db.Sql().QueryRow(`SELECT count(*) FROM exports WHERE group_id = ?`, f.first.String()).Scan(&exports))
	require.Zero(t, exports, "a queued export must not survive the deleted collection")
	require.False(t, collectionBlobExists(t, f, f.first.String()+"/documents/orphan.bin"))
	require.False(t, collectionBlobExists(t, f, f.first.String()+"/exports/"+export.ID.String()+".zip"))

	// The owner's place is free again, and the other collection still works.
	replacement := createHostedCollectionHTTP(t, f.router, f.shared, "After deletion", http.StatusCreated)
	f.request("GET", "/api/v1/entities", f.otherOwner, f.second, "", http.StatusOK)

	// The exact retry resolves to the same operation. A different ID for the
	// same collection also resolves to that operation; only an ID reused for
	// another collection conflicts.
	retry := f.finalize(t, f.first, operation, http.StatusOK)
	require.Equal(t, repo.CollectionDeletionCompleted, retry.Deletion.Status)
	other := f.finalize(t, f.first, uuid.New(), http.StatusOK)
	require.Equal(t, operation, other.Deletion.OperationID)
	f.finalize(t, replacement, operation, http.StatusConflict)
}

// TestCloudCollectionFinalDeletionRequiresOwnerOrWindow refuses an early
// deletion until the owner explicitly gives up the rest of the window, then
// closes every path immediately.
func TestCloudCollectionFinalDeletionRequiresOwnerOrWindow(t *testing.T) {
	f := newCloudIsolationFixture(t)
	f.closeOpen(t, f.first)
	ready, err := f.app.repos.Exports.Create(context.Background(), f.first)
	require.NoError(t, err)
	artifact := f.first.String() + "/exports/" + ready.ID.String() + ".zip"
	writeCollectionBlob(t, f, artifact)
	require.NoError(t, f.app.repos.Exports.SetCompleted(context.Background(), f.first, ready.ID, artifact, 4))
	operation := uuid.New()
	f.finalize(t, f.first, operation, http.StatusConflict)

	confirmed := f.request("POST", "/api/v1/groups/deletion-confirmation", f.shared, f.first, "", http.StatusOK)
	var confirmation struct {
		CollectionID uuid.UUID `json:"collectionId"`
		ConfirmedAt  time.Time `json:"confirmedAt"`
	}
	require.NoError(t, json.Unmarshal(confirmed.Body.Bytes(), &confirmation))
	require.Equal(t, f.first, confirmation.CollectionID)
	require.False(t, confirmation.ConfirmedAt.IsZero())

	// Access and ready archives close immediately, before the operator acts.
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
	f.request("POST", "/api/v1/group/exports", f.shared, f.first, "", http.StatusForbidden)
	f.request("GET", "/api/v1/group/exports/"+ready.ID.String()+"/download", f.shared, f.first, "", http.StatusForbidden)

	out := f.finalize(t, f.first, operation, http.StatusOK)
	require.Equal(t, repo.CollectionDeletionCompleted, out.Deletion.Status)
	require.Equal(t, repo.CollectionDeletionOwnerConfirmed, out.Deletion.Reason)
}

// TestCloudAccountDeletionBlocksPreparationConfirmation checks the parallel
// creation/confirmation ban while the operator procedure is in progress.
func TestCloudAccountDeletionBlocksPreparationConfirmation(t *testing.T) {
	f := newCloudIsolationFixture(t)
	grantCommercialRight(t, f.app, f.sharedSubject, 2, 2, true)
	prepared := f.prepareCollection(uuid.New(), "Confirm blocked", f.sharedSubject, http.StatusCreated)

	_, err := f.app.repos.Commercial.RecordAccountDeletionRequest(
		context.Background(), uuid.New(), testCloudIssuer, f.sharedSubject, time.Now().UTC())
	require.NoError(t, err)

	f.request("POST", "/api/v1/groups/invitations/"+prepared.InvitationID.String()+"/confirm",
		f.shared, uuid.Nil, "", http.StatusForbidden)
	f.request("POST", "/api/v1/groups", f.shared, uuid.Nil, `{"name":"Blocked"}`, http.StatusForbidden)
	f.request("POST", "/api/service/v1/collections", testCloudServiceToken, uuid.Nil,
		fmt.Sprintf(`{"operationId":%q,"name":"Blocked","identity":{"iss":%q,"sub":%q}}`,
			uuid.New(), testCloudIssuer, f.sharedSubject), http.StatusForbidden)
}

// TestCloudCollectionDeletionSweepFinalizesWithoutOperator verifies the
// 24-hour cleanup bound: an expired window or an owner's early confirmation is
// finalized by the background sweep even if the operator never calls.
func TestCloudCollectionDeletionSweepFinalizesWithoutOperator(t *testing.T) {
	f := newCloudIsolationFixture(t)
	f.create("/api/v1/entities", f.shared, f.first, fmt.Sprintf(`{"name":"Sweep item","entityTypeId":%q}`,
		f.create("/api/v1/entity-types", f.shared, f.first, `{"name":"Sweep type"}`)))
	writeCollectionBlob(t, f, f.first.String()+"/documents/sweep.bin")
	f.closeExpired(t, f.first)
	require.NoError(t, f.app.services.Group.RunCollectionDeletionSweep(context.Background()))
	_, err := f.app.db.Group.Get(context.Background(), f.first)
	require.Error(t, err)
	require.False(t, collectionBlobExists(t, f, f.first.String()+"/documents/sweep.bin"))
	record, err := f.app.repos.Groups.CollectionDeletionByCollection(context.Background(), f.first)
	require.NoError(t, err)
	require.Equal(t, repo.CollectionDeletionCompleted, record.Status)
	require.Equal(t, repo.CollectionDeletionWindowEnded, record.Reason)

	early := newCloudIsolationFixture(t)
	early.closeOpen(t, early.first)
	early.request("POST", "/api/v1/groups/deletion-confirmation", early.shared, early.first, "", http.StatusOK)
	require.NoError(t, early.app.services.Group.RunCollectionDeletionSweep(context.Background()))
	_, err = early.app.db.Group.Get(context.Background(), early.first)
	require.Error(t, err)
	record, err = early.app.repos.Groups.CollectionDeletionByCollection(context.Background(), early.first)
	require.NoError(t, err)
	require.Equal(t, repo.CollectionDeletionOwnerConfirmed, record.Reason)
}

// TestCloudCollectionDeletionRetriesAfterPartialCleanup keeps the ban durable
// while cleanup fails, shows the retryable state, and lets both the automatic
// sweep and the operator finish the same operation.
func TestCloudCollectionDeletionRetriesAfterPartialCleanup(t *testing.T) {
	f := newCloudIsolationFixture(t)
	f.closeExpired(t, f.first)
	_, err := f.app.db.Sql().Exec(`CREATE TRIGGER interrupt_group_delete BEFORE DELETE ON groups
		BEGIN SELECT RAISE(ABORT, 'injected deletion interruption'); END`)
	require.NoError(t, err)

	operation := uuid.New()
	response := f.request("PUT", "/api/service/v1/collections/"+f.first.String()+"/deletion",
		testCloudServiceToken, uuid.Nil, fmt.Sprintf(`{"operationId":%q}`, operation), http.StatusAccepted)
	var pending collectionDeletionHTTP
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &pending))
	require.Equal(t, repo.CollectionDeletionRetryRequired, pending.Deletion.Status)
	require.NotEmpty(t, pending.Deletion.LastError)
	// The ban is already in force even though cleanup failed.
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)

	_, err = f.app.db.Sql().Exec(`DROP TRIGGER interrupt_group_delete`)
	require.NoError(t, err)
	require.NoError(t, f.app.services.Group.RunCollectionDeletionSweep(context.Background()))
	record, err := f.app.repos.Groups.CollectionDeletionByOperation(context.Background(), operation)
	require.NoError(t, err)
	require.Equal(t, repo.CollectionDeletionCompleted, record.Status)
	_, err = f.app.db.Group.Get(context.Background(), f.first)
	require.Error(t, err)
}

// TestCloudCollectionDeletionRejectsNonOperatorCredentials checks that user,
// owner and commercial credentials cannot run the operator procedure.
func TestCloudCollectionDeletionRejectsNonOperatorCredentials(t *testing.T) {
	f := newCloudIsolationFixture(t)
	f.closeExpired(t, f.first)
	body := fmt.Sprintf(`{"operationId":%q}`, uuid.New())
	for _, credential := range []string{"", f.shared, f.otherOwner, testCloudCommercialToken} {
		f.request("PUT", "/api/service/v1/collections/"+f.first.String()+"/deletion",
			credential, uuid.Nil, body, http.StatusUnauthorized)
	}
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
}

// TestCloudAccountDeletionOrderAndRetry removes own collections first, then
// the external identity, then the local profile and memberships. The other
// collection and its owner remain intact.
func TestCloudAccountDeletionOrderAndRetry(t *testing.T) {
	f := newCloudIsolationFixture(t)
	grantCommercialRight(t, f.app, f.sharedSubject, 2, 2, true)
	prepared := f.prepareCollection(uuid.New(), "Prepared while deleting", f.sharedSubject, http.StatusCreated)
	secondType := f.create("/api/v1/entity-types", f.otherOwner, f.second, `{"name":"Survives"}`)
	f.create("/api/v1/entities", f.otherOwner, f.second, fmt.Sprintf(`{"name":"Survives item","entityTypeId":%q}`, secondType))

	operation := uuid.New()
	out := f.accountDeletion(t, operation, f.sharedSubject, false, http.StatusOK)
	require.Equal(t, repo.AccountDeletionCollectionsPending, out.Deletion.Status)
	require.Equal(t, f.sharedSubject, out.Identity.Sub)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
	groups := f.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK)
	require.Contains(t, groups.Body.String(), `"state":"open"`)

	// The preparation is cancelled and its place is free; a new one is refused
	// while the account deletion is in progress.
	_, err := f.app.db.Group.Get(context.Background(), prepared.CollectionID)
	require.Error(t, err)
	prepBody := fmt.Sprintf(`{"operationId":%q,"name":"Blocked","identity":{"iss":%q,"sub":%q}}`,
		uuid.New(), testCloudIssuer, f.sharedSubject)
	f.request("POST", "/api/service/v1/collections", testCloudServiceToken, uuid.Nil, prepBody, http.StatusForbidden)
	f.request("POST", "/api/v1/groups", f.shared, uuid.Nil, `{"name":"Blocked collection"}`, http.StatusForbidden)

	// The member collection is untouched until the local profile is removed.
	f.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusOK)

	// The external identity must not be reported deleted while an own
	// collection still exists.
	order := f.request("PUT", "/api/service/v1/accounts/deletion", testCloudServiceToken, uuid.Nil,
		fmt.Sprintf(`{"operationId":%q,"identity":{"iss":%q,"sub":%q},"identityDeleted":true}`,
			operation, testCloudIssuer, f.sharedSubject), http.StatusConflict)
	require.Contains(t, order.Body.String(), "collectionsPending")

	// Early deletion of the own collection is the owner's explicit decision.
	f.request("POST", "/api/v1/groups/deletion-confirmation", f.shared, f.first, "", http.StatusOK)
	f.finalize(t, f.first, uuid.New(), http.StatusOK)

	// A failure after the provider identity was removed leaves the same
	// operation retryable instead of half-deleting the account.
	_, err = f.app.db.Sql().Exec(`CREATE TRIGGER interrupt_user_delete BEFORE DELETE ON users
		BEGIN SELECT RAISE(ABORT, 'injected account deletion interruption'); END`)
	require.NoError(t, err)
	failed := f.accountDeletion(t, operation, f.sharedSubject, true, http.StatusServiceUnavailable)
	require.Equal(t, repo.AccountDeletionIdentityPending, failed.Deletion.Status)
	require.NotEmpty(t, failed.Deletion.LastError)
	require.NotNil(t, failed.Deletion.IdentityDeletedAt)
	_, err = f.app.db.Sql().Exec(`DROP TRIGGER interrupt_user_delete`)
	require.NoError(t, err)

	out = f.accountDeletion(t, operation, f.sharedSubject, true, http.StatusOK)
	require.Equal(t, repo.AccountDeletionCompleted, out.Deletion.Status)

	// The old session is gone, the profile and its membership are gone, and
	// the other owner still has the shared collection.
	f.request("GET", "/api/v1/users/self", f.shared, uuid.Nil, "", http.StatusUnauthorized)
	f.request("GET", "/api/v1/entities", f.otherOwner, f.second, "", http.StatusOK)
	members := f.request("GET", "/api/v1/groups/members", f.otherOwner, f.second, "", http.StatusOK)
	require.NotContains(t, members.Body.String(), f.sharedID.String())

	// An exact retry resolves to the completed operation; a different
	// operation for the same identity conflicts.
	retry := f.accountDeletion(t, operation, f.sharedSubject, true, http.StatusOK)
	require.Equal(t, repo.AccountDeletionCompleted, retry.Deletion.Status)
	f.accountDeletion(t, uuid.New(), f.sharedSubject, false, http.StatusConflict)
}
