package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func closureFromCollections(t *testing.T, response *httptest.ResponseRecorder) *repo.GroupClosure {
	t.Helper()
	var groups []struct {
		ID      uuid.UUID          `json:"id"`
		Closure *repo.GroupClosure `json:"closure"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &groups))
	for _, group := range groups {
		if group.Closure != nil {
			return group.Closure
		}
	}
	return nil
}

// TestHostedClosureJournalReplaysAfterOlderCopy covers the recovery guarantee:
// a confirmed close and its cancellation are restored from the journal with
// the originally notified deadline, not a new one.
func TestHostedClosureJournalReplaysAfterOlderCopy(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	path := "/api/service/v1/collections/" + f.first.String() + "/closure"
	notified := time.Now().UTC().Truncate(time.Second)

	f.request("PUT", path, testCloudServiceToken, uuid.Nil,
		fmt.Sprintf(`{"revision":1,"notifiedAt":%q}`, notified.Format(time.RFC3339)), http.StatusOK)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)

	// Simulate restoring a working copy taken before the confirmed close.
	_, err := f.app.db.Sql().Exec(`UPDATE groups SET closure_requested_at = NULL,
		closure_notified_at = NULL, closure_deadline_at = NULL,
		closure_cancelled_at = NULL, closure_revision = 0 WHERE id = ?`, f.first.String())
	require.NoError(t, err)

	restarted := f.revocationServer(db, 2)
	restarted.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
	closure := closureFromCollections(t, restarted.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK))
	require.NotNil(t, closure)
	require.Equal(t, int64(1), closure.Revision)
	require.True(t, notified.AddDate(0, 0, repo.CollectionClosureWindowDays).Equal(*closure.DeadlineAt),
		"the replay must keep the original notification deadline")

	// Cancel and then restore a copy taken before the cancellation.
	restarted.request("DELETE", path, testCloudServiceToken, uuid.Nil, `{"revision":2}`, http.StatusOK)
	restarted.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)
	_, err = restarted.app.db.Sql().Exec(`UPDATE groups SET closure_cancelled_at = NULL,
		closure_revision = 1 WHERE id = ?`, f.first.String())
	require.NoError(t, err)

	recovered := restarted.revocationServer(db, 3)
	recovered.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)
	closure = closureFromCollections(t, recovered.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK))
	require.NotNil(t, closure)
	require.Equal(t, repo.ClosureCancelled, closure.State)
	require.True(t, notified.AddDate(0, 0, repo.CollectionClosureWindowDays).Equal(*closure.DeadlineAt))
}

// TestHostedClosureJournalFailureKeepsCollectionClosed checks the partial
// failure rule: once the journal has the operation, a local apply failure must
// not restore ordinary access, and the next access repairs the state.
func TestHostedClosureJournalFailureKeepsCollectionClosed(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	path := "/api/service/v1/collections/" + f.first.String() + "/closure"
	notified := time.Now().UTC().Truncate(time.Second)
	body := fmt.Sprintf(`{"revision":1,"notifiedAt":%q}`, notified.Format(time.RFC3339))

	_, err := f.app.db.Sql().Exec(`CREATE TRIGGER interrupt_closure BEFORE UPDATE OF closure_revision ON groups
		WHEN NEW.closure_revision > OLD.closure_revision
		BEGIN SELECT RAISE(ABORT, 'injected closure interruption'); END`)
	require.NoError(t, err)

	f.request("PUT", path, testCloudServiceToken, uuid.Nil, body, http.StatusServiceUnavailable)
	var recorded bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS (SELECT FROM collection_lifecycle
		WHERE collection_id = $1 AND kind = 'closure.close')`, f.first).Scan(&recorded))
	require.True(t, recorded, "the journal must hold the committed operation")
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusServiceUnavailable)

	_, err = f.app.db.Sql().Exec(`DROP TRIGGER interrupt_closure`)
	require.NoError(t, err)
	// The next read repairs the committed operation and then denies ordinary
	// access because the closure is active.
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
	f.request("PUT", path, testCloudServiceToken, uuid.Nil, body, http.StatusOK)
}

// TestLifecycleJournalUnavailableClosesAccess verifies that collection access
// cannot be authorized when the lifecycle stream cannot be read.
func TestLifecycleJournalUnavailableClosesAccess(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	notified := time.Now().UTC().Truncate(time.Second)
	path := "/api/service/v1/collections/" + f.first.String() + "/closure"
	f.request("PUT", path, testCloudServiceToken, uuid.Nil,
		fmt.Sprintf(`{"revision":1,"notifiedAt":%q}`, notified.Format(time.RFC3339)), http.StatusOK)

	require.NoError(t, db.Close())
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusServiceUnavailable)
	f.request("GET", "/api/v1/entities", f.otherOwner, f.second, "", http.StatusServiceUnavailable)
}

// TestInvitationJournalFailureKeepsAcceptanceClosed covers the partial failure
// rule for invitation use: once the journal has the use, a local apply failure
// denies access until the next access repairs the membership.
func TestInvitationJournalFailureKeepsAcceptanceClosed(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	recipient, recipientSubject := newHostedProfile(t, f.app)
	recipientToken := loginHosted(t, f.app, recipient)
	created := f.request("POST", "/api/v1/groups/invitations", f.otherOwner, f.second,
		fmt.Sprintf(`{"uses":1,"expiresAt":%q,"recipientIssuer":%q,"recipientSubject":%q}`,
			time.Now().Add(time.Hour).UTC().Format(time.RFC3339), testCloudIssuer, recipientSubject), http.StatusCreated)
	var invitation struct{ Token string }
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &invitation))

	_, err := f.app.db.Sql().Exec(`CREATE TRIGGER interrupt_invitation_use BEFORE INSERT ON user_groups
		WHEN NEW.role = 'user'
		BEGIN SELECT RAISE(ABORT, 'injected invitation use interruption'); END`)
	require.NoError(t, err)
	f.request("POST", "/api/v1/groups/invitations/"+invitation.Token, recipientToken, uuid.Nil, "", http.StatusServiceUnavailable)
	var recorded bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS (SELECT FROM collection_lifecycle
		WHERE collection_id = $1 AND kind = 'invitation.use')`, f.second).Scan(&recorded))
	require.True(t, recorded)

	_, err = f.app.db.Sql().Exec(`DROP TRIGGER interrupt_invitation_use`)
	require.NoError(t, err)
	// Startup replay applies the committed use and restores the membership.
	restarted := f.revocationServer(db, 2)
	restarted.request("GET", "/api/v1/entities", recipientToken, f.second, "", http.StatusOK)
	restarted.request("POST", "/api/v1/groups/invitations/"+invitation.Token, recipientToken, uuid.Nil, "", http.StatusForbidden)
}

// TestPreparationCancellationIsJournaled records the explicit cancellation so a
// restore cannot resurrect the reservation.
func TestPreparationCancellationIsJournaled(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	grantCommercialRight(t, f.app, f.sharedSubject, 2, 2, true)
	prepared := f.prepareCollection(uuid.New(), "Cancel journaled", f.sharedSubject, http.StatusCreated)
	f.request("DELETE", "/api/service/v1/collections/"+prepared.CollectionID.String()+"/preparation",
		testCloudServiceToken, uuid.Nil, "", http.StatusNoContent)

	var recorded bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS (SELECT FROM collection_lifecycle
		WHERE collection_id = $1 AND kind = 'preparation.cancel')`, prepared.CollectionID).Scan(&recorded))
	require.True(t, recorded)

	// Simulate an older copy that still has the prepared collection. The
	// journal replay removes it again instead of resurrecting the place.
	_, err := f.app.db.Sql().Exec(`INSERT INTO groups
		(id, name, created_at, updated_at, hosted, provisioning_operation_id,
		 provisioning_issuer, provisioning_subject, provisioning_prepared_at)
		VALUES (?, 'resurrected preparation', datetime('now'), datetime('now'), 1, ?, ?, ?, datetime('now'))`,
		prepared.CollectionID.String(), uuid.NewString(), testCloudIssuer, f.sharedSubject)
	require.NoError(t, err)
	restarted := f.revocationServer(db, 2)
	_, err = restarted.app.db.Group.Get(context.Background(), prepared.CollectionID)
	require.Error(t, err)

	// The place is free for a new preparation.
	restarted.prepareCollection(uuid.New(), "After cancel", f.sharedSubject, http.StatusCreated)
}

// TestPreparationJournalReplaysOwnerConfirmation restores the owner membership
// and confirmed preparation from the journal after an older copy.
func TestPreparationJournalReplaysOwnerConfirmation(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	grantCommercialRight(t, f.app, f.sharedSubject, 2, 2, true)
	prepared := f.prepareCollection(uuid.New(), "Journal prepared", f.sharedSubject, http.StatusCreated)
	f.request("POST", "/api/v1/groups/invitations/"+prepared.InvitationID.String()+"/confirm", f.shared, uuid.Nil, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", f.shared, prepared.CollectionID, "", http.StatusOK)

	_, err := f.app.db.Sql().Exec(`DELETE FROM user_groups WHERE user_id = ? AND group_id = ?`,
		f.sharedID, prepared.CollectionID.String())
	require.NoError(t, err)
	_, err = f.app.db.Sql().Exec(`UPDATE groups SET preparation_confirmed_at = NULL WHERE id = ?`,
		prepared.CollectionID.String())
	require.NoError(t, err)
	_, err = f.app.db.Sql().Exec(`UPDATE group_invitation_tokens SET uses = 1 WHERE id = ?`,
		prepared.InvitationID.String())
	require.NoError(t, err)

	restarted := f.revocationServer(db, 2)
	restarted.request("GET", "/api/v1/entities", f.shared, prepared.CollectionID, "", http.StatusOK)
	confirmed, err := restarted.app.db.Group.Get(context.Background(), prepared.CollectionID)
	require.NoError(t, err)
	require.NotNil(t, confirmed.PreparationConfirmedAt)
	require.Equal(t, 1, ownerMemberships(t, restarted, prepared.CollectionID))
}

// TestAddressedInvitationJournalReplaysUseAndRevocation covers both one-time
// invitation guarantees on an older working copy.
func TestAddressedInvitationJournalReplaysUseAndRevocation(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)

	// Use: accept an addressed member invitation, then rewind the working copy.
	recipient, recipientSubject := newHostedProfile(t, f.app)
	recipientToken := loginHosted(t, f.app, recipient)
	created := f.request("POST", "/api/v1/groups/invitations", f.otherOwner, f.second,
		fmt.Sprintf(`{"uses":1,"expiresAt":%q,"recipientIssuer":%q,"recipientSubject":%q}`,
			time.Now().Add(time.Hour).UTC().Format(time.RFC3339), testCloudIssuer, recipientSubject), http.StatusCreated)
	var invitation struct {
		ID    uuid.UUID `json:"id"`
		Token string    `json:"token"`
	}
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &invitation))
	f.request("POST", "/api/v1/groups/invitations/"+invitation.Token, recipientToken, uuid.Nil, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", recipientToken, f.second, "", http.StatusOK)

	_, err := f.app.db.Sql().Exec(`DELETE FROM user_groups WHERE user_id = ? AND group_id = ?`,
		recipient.ID, f.second.String())
	require.NoError(t, err)
	_, err = f.app.db.Sql().Exec(`UPDATE group_invitation_tokens SET uses = 1, revoked_at = NULL WHERE id = ?`,
		invitation.ID.String())
	require.NoError(t, err)

	restarted := f.revocationServer(db, 2)
	restarted.request("GET", "/api/v1/entities", recipientToken, f.second, "", http.StatusOK)
	used, err := restarted.app.db.GroupInvitationToken.Get(context.Background(), invitation.ID)
	require.NoError(t, err)
	require.Zero(t, used.Uses, "a committed use must consume the link again")
	restarted.request("POST", "/api/v1/groups/invitations/"+invitation.Token, recipientToken, uuid.Nil, "", http.StatusForbidden)

	// Revoke: remove the revoked marker on a copy and verify replay restores it.
	replacement := restarted.request("POST", "/api/v1/groups/invitations", f.otherOwner, f.second,
		fmt.Sprintf(`{"uses":1,"expiresAt":%q,"recipientIssuer":%q,"recipientSubject":%q}`,
			time.Now().Add(time.Hour).UTC().Format(time.RFC3339), testCloudIssuer, recipientSubject), http.StatusCreated)
	var revoked struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(t, json.Unmarshal(replacement.Body.Bytes(), &revoked))
	restarted.request("DELETE", "/api/v1/groups/invitations/"+revoked.ID.String(),
		f.otherOwner, f.second, "", http.StatusNoContent)
	_, err = restarted.app.db.Sql().Exec(`UPDATE group_invitation_tokens SET revoked_at = NULL WHERE id = ?`,
		revoked.ID.String())
	require.NoError(t, err)

	recovered := restarted.revocationServer(db, 3)
	stillRevoked, err := recovered.app.db.GroupInvitationToken.Get(context.Background(), revoked.ID)
	require.NoError(t, err)
	require.NotNil(t, stillRevoked.RevokedAt)
}

// TestHostedEarlyDeletionConfirmationIsJournaledFromTheOwnerRoute covers the
// owner path, which reads through the verified-collection middleware and then
// records with the exclusive issuance fence. Holding the read fence across the
// handler would make the record wait on itself; the journal operation must
// instead be recorded before the response and survive an older restore.
func TestHostedEarlyDeletionConfirmationIsJournaledFromTheOwnerRoute(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	path := "/api/service/v1/collections/" + f.first.String() + "/closure"
	notified := time.Now().UTC().Truncate(time.Second)
	f.request("PUT", path, testCloudServiceToken, uuid.Nil,
		fmt.Sprintf(`{"revision":1,"notifiedAt":%q}`, notified.Format(time.RFC3339)), http.StatusOK)

	// Before the fix this waited for the read fence the same request held.
	f.request("POST", "/api/v1/groups/deletion-confirmation", f.shared, f.first, "", http.StatusOK)

	// Simulate a working copy taken before the owner's confirmation. The
	// journal replay must keep the final ban, so the collection stays closed
	// and the startup cleanup removes its rows.
	_, err := f.app.db.Sql().Exec(`UPDATE groups SET deletion_confirmed_at = NULL WHERE id = ?`, f.first.String())
	require.NoError(t, err)
	recovered := f.revocationServer(db, 2)
	recovered.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusForbidden)
}

// TestReplayedInvitationUseCannotReviveARemovedMembership covers the restore
// ordering between the two journal streams. A backup taken before the invitee
// accepted and before they were removed must end with the removal applied:
// the lifecycle acceptance replay runs first, then the revocation stream
// removes that exact membership incarnation.
func TestReplayedInvitationUseCannotReviveARemovedMembership(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)

	var membershipID uuid.UUID
	require.NoError(t, f.app.db.Sql().QueryRow(
		`SELECT membership_id FROM user_groups WHERE user_id = ? AND group_id = ?`,
		f.sharedID, f.second,
	).Scan(&membershipID))
	require.NotEqual(t, uuid.Nil, membershipID)

	removed := f.revoke(uuid.New(), f.sharedID)
	require.Equal(t, http.StatusNoContent, removed.Code, removed.Body.String())

	// Simulate the older working copy: the membership row is back, the journal
	// still has the acceptance and the later removal.
	_, err := f.app.db.UserGroup.Create().
		SetUserID(f.sharedID).
		SetGroupID(f.second).
		SetRole(usergroup.RoleUser).
		SetMembershipID(membershipID).
		Save(f.t.Context())
	require.NoError(t, err)

	recovered := f.revocationServer(db, 2)
	collections := recovered.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK)
	require.NotContains(t, collections.Body.String(), f.second.String(),
		"a replayed invitation acceptance must not revive a removed membership")
	require.Contains(t, collections.Body.String(), f.first.String())
}
