package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func recordCommercial(t *testing.T, router http.Handler, body string) commercialAck {
	t.Helper()
	response := deliverCommercial(t, router, testCloudCommercialToken, body, http.StatusOK)
	var ack commercialAck
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &ack))
	return ack
}

// TestCloudCommercialRightChangesReachEveryOwnerCollection covers one HTTP
// revision transition affecting every collection of one owner and its members
// while another owner keeps working. Pause, resume, owner exceptions and the
// member's lack of them are checked together.
func TestCloudCommercialRightChangesReachEveryOwnerCollection(t *testing.T) {
	f := newCloudMembershipFixture(t)
	const password = "a-good-password"

	first := createHostedCollectionHTTP(t, f.router, f.existing, "First household", http.StatusCreated)
	second := createHostedCollectionHTTP(t, f.router, f.existing, "Second household", http.StatusCreated)

	firstInvite := f.invite(first, f.existing, time.Now().Add(24*time.Hour))
	f.register("Member", "member@example.test", password, firstInvite.Token, http.StatusNoContent)
	member := f.login("member@example.test", password)
	secondInvite := f.invite(second, f.existing, time.Now().Add(24*time.Hour))
	f.request("POST", "/api/v1/groups/invitations/"+secondInvite.Token, member, uuid.Nil, "", http.StatusOK)
	pending := f.invite(second, f.existing, time.Now().Add(24*time.Hour))

	otherUser, otherSubject := newHostedProfile(t, f.app)
	grantCommercialRight(t, f.app, otherSubject, 1, 10, true)
	otherToken := loginHosted(t, f.app, otherUser)
	otherCollection := createHostedCollectionHTTP(t, f.router, otherToken, "Other household", http.StatusCreated)

	f.request("GET", "/api/v1/entities", f.existing, first, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", f.existing, second, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", member, first, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", member, second, "", http.StatusOK)

	now := time.Now().UTC().Truncate(time.Second)
	paused := recordCommercial(t, f.router,
		ownedStatusBody(snapshotBody(testCloudInstanceID, f.subject, 2, 10, now.Add(-time.Minute), now.Add(30*time.Minute)), "disabled"))
	require.Equal(t, "recorded", paused.Delivery)
	require.Equal(t, "applied", paused.Application)
	require.Equal(t, "disabled", paused.Scopes.OwnedCollections)
	require.Equal(t, "enabled", paused.Scopes.PersonalCapabilities)

	// The change applies immediately to both collections and to their member.
	f.request("GET", "/api/v1/entities", f.existing, first, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", f.existing, second, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", member, first, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", member, second, "", http.StatusForbidden)
	// The session outlives the commercial pause.
	f.request("GET", "/api/v1/users/self", f.existing, uuid.Nil, "", http.StatusOK)
	f.request("GET", "/api/v1/users/self", member, uuid.Nil, "", http.StatusOK)
	// Another owner's collection is unaffected.
	f.request("GET", "/api/v1/entities", otherToken, otherCollection, "", http.StatusOK)

	// A member gets no owner exceptions while the owned scope is closed.
	f.request("POST", "/api/v1/groups/invitations", member, first, `{"uses":1}`, http.StatusForbidden)
	f.request("POST", "/api/v1/group/exports", member, first, "", http.StatusForbidden)
	f.request("DELETE", "/api/v1/groups/invitations/"+pending.ID.String(), member, second, "", http.StatusForbidden)
	f.request("DELETE", "/api/v1/groups/members/"+f.userID(member).String(), member, second, "", http.StatusForbidden)
	// The owner keeps management, revocation and the basic export.
	f.request("DELETE", "/api/v1/groups/invitations/"+pending.ID.String(), f.existing, second, "", http.StatusNoContent)
	f.request("DELETE", "/api/v1/groups/members/"+f.userID(member).String(), f.existing, second, "", http.StatusNoContent)
	f.request("POST", "/api/v1/group/exports", f.existing, first, "", http.StatusAccepted)

	resumed := recordCommercial(t, f.router,
		snapshotBody(testCloudInstanceID, f.subject, 3, 10, now.Add(-time.Minute), now.Add(30*time.Minute)))
	require.Equal(t, "recorded", resumed.Delivery)
	require.Equal(t, "enabled", resumed.Scopes.OwnedCollections)

	f.request("GET", "/api/v1/entities", f.existing, first, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", f.existing, second, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", member, first, "", http.StatusOK)
	// A membership removed while closed is not restored by the new revision.
	f.request("GET", "/api/v1/entities", member, second, "", http.StatusForbidden)
}

// TestCloudCommercialSnapshotExpiryAndReplay covers the exclusive expiresAt
// boundary, expiry of an already fresh snapshot without a newer delivery, and
// the rule that a replay or an old revision does not extend or restore access.
func TestCloudCommercialSnapshotExpiryAndReplay(t *testing.T) {
	f := newCloudMembershipFixture(t)
	collection := createHostedCollectionHTTP(t, f.router, f.existing, "Expiring household", http.StatusCreated)
	now := time.Now().UTC().Truncate(time.Second)

	// issuedAt < expiresAt == now is already at the exclusive end: a valid
	// delivery is recorded but grants nothing, without waiting.
	boundary := recordCommercial(t, f.router,
		snapshotBody(testCloudInstanceID, f.subject, 2, 10, now.Add(-time.Second), now))
	require.Equal(t, "recorded", boundary.Delivery)
	require.Equal(t, "enabled", boundary.Scopes.OwnedCollections)
	f.request("GET", "/api/v1/entities", f.existing, collection, "", http.StatusForbidden)

	// A short-lived fresh revision is usable until its exclusive end, then
	// closes access locally without another delivery.
	freshNow := time.Now().UTC().Truncate(time.Second)
	freshEnd := freshNow.Add(2 * time.Second)
	fresh := recordCommercial(t, f.router,
		snapshotBody(testCloudInstanceID, f.subject, 3, 10, freshNow, freshEnd))
	require.Equal(t, "recorded", fresh.Delivery)
	f.request("GET", "/api/v1/entities", f.existing, collection, "", http.StatusOK)

	// The delivery and the check share whole-second timestamps; wait just past
	// the recorded end so this stays reproducible without a long sleep.
	time.Sleep(time.Until(freshEnd) + 150*time.Millisecond)
	f.request("GET", "/api/v1/entities", f.existing, collection, "", http.StatusForbidden)
	f.request("GET", "/api/v1/users/self", f.existing, uuid.Nil, "", http.StatusOK)

	// An exact replay of the expired revision does not move expiresAt.
	replayed := recordCommercial(t, f.router,
		snapshotBody(testCloudInstanceID, f.subject, 3, 10, freshNow, freshEnd))
	require.Equal(t, "replay", replayed.Delivery)
	f.request("GET", "/api/v1/entities", f.existing, collection, "", http.StatusForbidden)

	// A later, already expired revision is recorded to supersede revision 3
	// but grants nothing.
	lateNow := time.Now().UTC().Truncate(time.Second)
	late := recordCommercial(t, f.router,
		snapshotBody(testCloudInstanceID, f.subject, 4, 10, lateNow.Add(-time.Minute), lateNow))
	require.Equal(t, "recorded", late.Delivery)
	f.request("GET", "/api/v1/entities", f.existing, collection, "", http.StatusForbidden)

	// A delayed old revision reports the recorded revision and cannot restore
	// access under its own interval.
	staleNow := time.Now().UTC().Truncate(time.Second)
	stale := recordCommercial(t, f.router,
		snapshotBody(testCloudInstanceID, f.subject, 3, 10, staleNow, staleNow.Add(30*time.Minute)))
	require.Equal(t, "stale", stale.Delivery)
	require.Equal(t, int64(4), stale.Revision)
	f.request("GET", "/api/v1/entities", f.existing, collection, "", http.StatusForbidden)
}

// TestCloudCommercialPartialApplicationKeepsIndependentScope verifies that an
// unsupported personal scope leaves the owned scope and ordinary access in
// effect, and reports the mixed result over HTTP.
func TestCloudCommercialPartialApplicationKeepsIndependentScope(t *testing.T) {
	f := newCloudMembershipFixture(t)
	collection := createHostedCollectionHTTP(t, f.router, f.existing, "Partial household", http.StatusCreated)
	now := time.Now().UTC().Truncate(time.Second)

	// An unknown mandatory personal restriction closes only that scope.
	personalRestricted := strings.Replace(
		snapshotBody(testCloudInstanceID, f.subject, 2, 10, now.Add(-time.Minute), now.Add(30*time.Minute)),
		`"status": "enabled",
			"features": ["mcp", "example-optional-channel"],
			"requiredRestrictions": {}`,
		`"status": "enabled",
			"features": ["mcp", "example-optional-channel"],
			"requiredRestrictions": {"exampleMandatory": true}`, 1)
	ack := recordCommercial(t, f.router, personalRestricted)
	require.Equal(t, "partiallyApplied", ack.Application)
	require.Equal(t, "enabled", ack.Scopes.OwnedCollections)
	require.Equal(t, "unsupported", ack.Scopes.PersonalCapabilities)

	// The owned scope's application result still holds: access and a free
	// collection place remain available.
	f.request("GET", "/api/v1/entities", f.existing, collection, "", http.StatusOK)
	createHostedCollectionHTTP(t, f.router, f.existing, "Still allowed", http.StatusCreated)

	// An unknown optional feature alone is understood and grants nothing; it
	// does not close the scope or cause partial application.
	optional := strings.Replace(
		snapshotBody(testCloudInstanceID, f.subject, 3, 10, now.Add(-time.Minute), now.Add(30*time.Minute)),
		`"features": ["mcp", "example-optional-channel"]`,
		`"features": ["mcp", "unknown-optional"]`, 1)
	ack = recordCommercial(t, f.router, optional)
	require.Equal(t, "applied", ack.Application)
	require.Equal(t, "enabled", ack.Scopes.PersonalCapabilities)

	// An unknown mandatory owned limit closes the owned scope while the
	// personal scope keeps its own result.
	ownedRestricted := strings.Replace(
		snapshotBody(testCloudInstanceID, f.subject, 4, 10, now.Add(-time.Minute), now.Add(30*time.Minute)),
		`"limits": {"items": 5000, "attachmentBytes": 3221225472}`,
		`"limits": {"items": 5000, "attachmentBytes": 3221225472, "exampleLabels": 20}`, 1)
	ack = recordCommercial(t, f.router, ownedRestricted)
	require.Equal(t, "partiallyApplied", ack.Application)
	require.Equal(t, "unsupported", ack.Scopes.OwnedCollections)
	require.Equal(t, "enabled", ack.Scopes.PersonalCapabilities)
	f.request("GET", "/api/v1/entities", f.existing, collection, "", http.StatusForbidden)
}
