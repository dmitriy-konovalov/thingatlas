package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
)

type hostedPreparationHTTPResponse struct {
	CollectionID    uuid.UUID `json:"collectionId"`
	Name            string    `json:"name"`
	InvitationID    uuid.UUID `json:"invitationId"`
	Token           string    `json:"token"`
	AlreadyPrepared bool      `json:"alreadyPrepared"`
}

func (f *cloudIsolationFixture) prepareCollection(operationID uuid.UUID, name, subject string, status int) hostedPreparationHTTPResponse {
	f.t.Helper()
	body := fmt.Sprintf(`{"operationId":%q,"name":%q,"identity":{"iss":%q,"sub":%q}}`,
		operationID, name, testCloudIssuer, subject)
	response := f.request("POST", "/api/service/v1/collections", testCloudServiceToken, uuid.Nil, body, status)
	var parsed hostedPreparationHTTPResponse
	if response.Code == http.StatusCreated || response.Code == http.StatusOK {
		require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &parsed))
	}
	return parsed
}

func ownerMemberships(t *testing.T, f *cloudIsolationFixture, collectionID uuid.UUID) int {
	t.Helper()
	count, err := f.app.db.UserGroup.Query().
		Where(usergroup.GroupID(collectionID), usergroup.RoleEQ(usergroup.RoleOwner)).
		Count(context.Background())
	require.NoError(t, err)
	return count
}

// TestHostedPreparationReservesConfirmsAndReissues covers the operator flow:
// a preparation reserves one place, an exact retry does not create a second
// one, reissuing replaces the old link, and confirmation creates exactly one
// owner membership without a new place.
func TestHostedPreparationReservesConfirmsAndReissues(t *testing.T) {
	f := newCloudIsolationFixture(t)
	grantCommercialRight(t, f.app, f.sharedSubject, 2, 2, true) // f.first already occupies one place.

	body := fmt.Sprintf(`{"operationId":%q,"name":"Prepared household","identity":{"iss":%q,"sub":%q}}`,
		uuid.New(), testCloudIssuer, f.sharedSubject)
	f.request("POST", "/api/service/v1/collections", f.shared, uuid.Nil, body, http.StatusUnauthorized)
	f.request("POST", "/api/service/v1/collections", testCloudCommercialToken, uuid.Nil, body, http.StatusUnauthorized)

	operationID := uuid.New()
	first := f.prepareCollection(operationID, "Prepared household", f.sharedSubject, http.StatusCreated)
	require.NotEqual(t, uuid.Nil, first.CollectionID)
	require.NotEqual(t, f.first, first.CollectionID)
	require.NotEmpty(t, first.Token)
	require.False(t, first.AlreadyPrepared)
	preparedGroup, err := f.app.db.Group.Get(context.Background(), first.CollectionID)
	require.NoError(t, err)
	require.Equal(t, "rub", preparedGroup.Currency, "an operator preparation starts in RUB")

	// The prepared collection is not usable before its owner confirms.
	f.request("GET", "/api/v1/entities", f.shared, first.CollectionID, "", http.StatusForbidden)

	retry := f.prepareCollection(operationID, "Prepared household", f.sharedSubject, http.StatusOK)
	require.True(t, retry.AlreadyPrepared)
	require.Equal(t, first.CollectionID, retry.CollectionID)
	require.Empty(t, retry.Token, "an exact retry must not replace the delivered link")
	retriedGroup, err := f.app.db.Group.Get(context.Background(), first.CollectionID)
	require.NoError(t, err)
	require.Equal(t, "rub", retriedGroup.Currency, "an exact retry must keep the currency")

	// An explicit reissue replaces the old link; the old one no longer works.
	reissued := f.request("POST", "/api/service/v1/collections/"+first.CollectionID.String()+"/preparation-invitation",
		testCloudServiceToken, uuid.Nil, "", http.StatusOK)
	var replacement hostedPreparationHTTPResponse
	require.NoError(t, json.Unmarshal(reissued.Body.Bytes(), &replacement))
	require.NotEmpty(t, replacement.Token)
	require.NotEqual(t, first.InvitationID, replacement.InvitationID)
	f.request("POST", "/api/v1/groups/invitations/"+first.InvitationID.String()+"/confirm", f.shared, uuid.Nil, "", http.StatusForbidden)
	f.request("POST", "/api/v1/groups/invitations/"+replacement.InvitationID.String()+"/confirm", f.shared, uuid.Nil, "", http.StatusOK)

	collections := f.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK)
	require.Contains(t, collections.Body.String(), first.CollectionID.String())
	f.request("GET", "/api/v1/entities", f.shared, first.CollectionID, "", http.StatusOK)
	require.Equal(t, 1, ownerMemberships(t, f, first.CollectionID))
	confirmedGroup, err := f.app.db.Group.Get(context.Background(), first.CollectionID)
	require.NoError(t, err)
	require.Equal(t, "rub", confirmedGroup.Currency, "confirmation must not reset the currency")

	// The second place is occupied; another preparation needs a new place.
	f.prepareCollection(uuid.New(), "No place", f.sharedSubject, http.StatusConflict)
	// An unknown addressee has no fresh right and reserves nothing either.
	f.prepareCollection(uuid.New(), "Unknown addressee", uuid.NewString(), http.StatusConflict)
}

// TestHostedPreparationConfirmationNeedsCurrentRightAndMatchingKey checks that
// another identity cannot claim the preparation, a pause refuses confirmation
// without consuming the link, and a restored right confirms without a second
// place, even after a downgrade.
func TestHostedPreparationConfirmationNeedsCurrentRightAndMatchingKey(t *testing.T) {
	f := newCloudIsolationFixture(t)
	subject := uuid.NewString()
	grantCommercialRight(t, f.app, subject, 1, 1, true)
	prepared := f.prepareCollection(uuid.New(), "Owner prepared", subject, http.StatusCreated)

	// A different hosted identity cannot claim the prepared collection, and
	// the automatic member-invitation acceptance path never confirms it.
	f.request("POST", "/api/v1/groups/invitations/"+prepared.InvitationID.String()+"/confirm", f.shared, uuid.Nil, "", http.StatusForbidden)
	f.request("POST", "/api/v1/groups/invitations/"+prepared.Token, f.shared, uuid.Nil, "", http.StatusForbidden)

	user, err := f.app.repos.Users.CreateHostedProfile(context.Background(), "Prepared Owner",
		uuid.NewString()+"@example.test", testCloudIssuer, subject)
	require.NoError(t, err)
	token := loginHosted(t, f.app, user)

	// The preparation and a later self-service creation share one allowance.
	f.request("POST", "/api/v1/groups", token, uuid.Nil, `{"name":"Self service"}`, http.StatusForbidden)

	// Pause the commercial right: confirmation is refused and the link stays.
	grantCommercialRight(t, f.app, subject, 2, 1, false)
	f.request("POST", "/api/v1/groups/invitations/"+prepared.InvitationID.String()+"/confirm", token, uuid.Nil, "", http.StatusForbidden)
	invitation, err := f.app.db.GroupInvitationToken.Get(context.Background(), prepared.InvitationID)
	require.NoError(t, err)
	require.Equal(t, 1, invitation.Uses, "a paused confirmation must not consume the link")

	// Restore the right and downgrade the slots. Confirmation converts the
	// existing reservation and does not require a new free place.
	grantCommercialRight(t, f.app, subject, 3, 0, true)
	f.request("POST", "/api/v1/groups/invitations/"+prepared.InvitationID.String()+"/confirm", token, uuid.Nil, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", token, prepared.CollectionID, "", http.StatusOK)
	require.Equal(t, 1, ownerMemberships(t, f, prepared.CollectionID))
}

// TestHostedPreparationConcurrentConfirmation proves that two confirmations of
// one preparation create one owner membership.
func TestHostedPreparationConcurrentConfirmation(t *testing.T) {
	f := newCloudIsolationFixture(t)
	f.app.db.Sql().SetMaxOpenConns(1)
	subject := uuid.NewString()
	grantCommercialRight(t, f.app, subject, 1, 1, true)
	prepared := f.prepareCollection(uuid.New(), "Concurrent preparation", subject, http.StatusCreated)
	user, err := f.app.repos.Users.CreateHostedProfile(context.Background(), "Concurrent Owner",
		uuid.NewString()+"@example.test", testCloudIssuer, subject)
	require.NoError(t, err)
	token := loginHosted(t, f.app, user)

	var wg sync.WaitGroup
	statuses := make(chan int, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			request := httptest.NewRequest("POST",
				"https://pilot.example.test/api/v1/groups/invitations/"+prepared.InvitationID.String()+"/confirm",
				http.NoBody)
			request.Header.Set("Authorization", "Bearer "+token)
			response := httptest.NewRecorder()
			f.router.ServeHTTP(response, request)
			statuses <- response.Code
		}()
	}
	wg.Wait()
	close(statuses)
	successes := 0
	for status := range statuses {
		if status == http.StatusOK {
			successes++
		}
	}
	require.Equal(t, 1, successes, "only one concurrent confirmation may succeed")
	require.Equal(t, 1, ownerMemberships(t, f, prepared.CollectionID))
}

// TestHostedPreparationLinkExpiryAndReuse checks that an expired link is
// refused without cancelling the preparation, and a used link creates no
// second ownership.
func TestHostedPreparationLinkExpiryAndReuse(t *testing.T) {
	f := newCloudIsolationFixture(t)
	subject := uuid.NewString()
	grantCommercialRight(t, f.app, subject, 1, 1, true)
	prepared := f.prepareCollection(uuid.New(), "Expiring preparation", subject, http.StatusCreated)
	user, err := f.app.repos.Users.CreateHostedProfile(context.Background(), "Expiring Owner",
		uuid.NewString()+"@example.test", testCloudIssuer, subject)
	require.NoError(t, err)
	token := loginHosted(t, f.app, user)

	require.NoError(t, f.app.db.GroupInvitationToken.UpdateOneID(prepared.InvitationID).
		SetExpiresAt(time.Now().Add(-time.Minute)).Exec(context.Background()))
	f.request("POST", "/api/v1/groups/invitations/"+prepared.InvitationID.String()+"/confirm", token, uuid.Nil, "", http.StatusForbidden)
	invitation, err := f.app.db.GroupInvitationToken.Get(context.Background(), prepared.InvitationID)
	require.NoError(t, err)
	require.Equal(t, 1, invitation.Uses, "an expired link must not consume the preparation")

	// The preparation itself survives expiry: restoring the link's time makes
	// it work again.
	require.NoError(t, f.app.db.GroupInvitationToken.UpdateOneID(prepared.InvitationID).
		SetExpiresAt(time.Now().Add(time.Hour)).Exec(context.Background()))
	f.request("POST", "/api/v1/groups/invitations/"+prepared.InvitationID.String()+"/confirm", token, uuid.Nil, "", http.StatusOK)
	require.Equal(t, 1, ownerMemberships(t, f, prepared.CollectionID))
	f.request("POST", "/api/v1/groups/invitations/"+prepared.InvitationID.String()+"/confirm", token, uuid.Nil, "", http.StatusForbidden)

	// A disabled right cannot reserve a place.
	disabledSubject := uuid.NewString()
	grantCommercialRight(t, f.app, disabledSubject, 1, 1, false)
	f.prepareCollection(uuid.New(), "No right", disabledSubject, http.StatusConflict)
	var count int
	require.NoError(t, f.app.db.Sql().QueryRow(
		`SELECT count(*) FROM groups WHERE provisioning_subject = ?`, disabledSubject).Scan(&count))
	require.Zero(t, count)
}

// TestHostedPreparationCancelOnlyReleasesItsPlace verifies explicit cancel
// frees the reservation, while closure and link expiry alone do not.
func TestHostedPreparationCancelOnlyReleasesItsPlace(t *testing.T) {
	f := newCloudIsolationFixture(t)
	grantCommercialRight(t, f.app, f.sharedSubject, 2, 2, true)

	operationID := uuid.New()
	prepared := f.prepareCollection(operationID, "Cancel me", f.sharedSubject, http.StatusCreated)
	f.prepareCollection(uuid.New(), "No place", f.sharedSubject, http.StatusConflict)

	// Pausing and resuming the commercial right does not free the place either.
	grantCommercialRight(t, f.app, f.sharedSubject, 3, 2, false)
	grantCommercialRight(t, f.app, f.sharedSubject, 4, 2, true)
	f.prepareCollection(uuid.New(), "Pause keeps place", f.sharedSubject, http.StatusConflict)

	// Closing the prepared collection does not free its place.
	closurePath := "/api/service/v1/collections/" + prepared.CollectionID.String() + "/closure"
	f.request("PUT", closurePath, testCloudServiceToken, uuid.Nil,
		fmt.Sprintf(`{"revision":1,"notifiedAt":%q}`, time.Now().UTC().Format(time.RFC3339)), http.StatusOK)
	f.prepareCollection(uuid.New(), "Still no place", f.sharedSubject, http.StatusConflict)

	f.request("DELETE", "/api/service/v1/collections/"+prepared.CollectionID.String()+"/preparation",
		testCloudServiceToken, uuid.Nil, "", http.StatusNoContent)
	// The place is free again, even though the cancelled collection's closure
	// was never explicitly withdrawn.
	f.prepareCollection(uuid.New(), "Place now free", f.sharedSubject, http.StatusCreated)
}
