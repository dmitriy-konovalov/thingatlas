package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
)

// cloudMembershipFixture exercises the service contract and ordinary user
// endpoints for additional collections and member invitations. The auth-test
// account from newAuthTestApp acts as an already existing user.
type cloudMembershipFixture struct {
	t          *testing.T
	app        *app
	router     *chi.Mux
	existing   string
	invitation map[string]string
}

func newCloudMembershipFixture(t *testing.T) *cloudMembershipFixture {
	t.Helper()
	a, existing := newAuthTestApp(t)
	a.bus = eventbus.New()
	a.conf.Cloud.Enabled = true
	a.conf.Cloud.ServiceToken = "thingatlas_test_membership_operator_secret"
	a.conf.Options.AllowLocalLogin = true
	a.conf.Options.Hostname = "https://pilot.example.test"

	f := &cloudMembershipFixture{
		t: t, app: a, existing: existing.Raw, invitation: map[string]string{},
	}
	a.deliverOwnerInvitation = func(email, token string) error {
		f.invitation[email] = token
		return nil
	}

	f.router = chi.NewRouter()
	a.mountRoutes(f.router, errchain.New(mid.Errors(zerolog.Nop())), a.repos)
	return f
}

func (f *cloudMembershipFixture) request(method, path, token string, collection uuid.UUID, body string, status int) *httptest.ResponseRecorder {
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

func (f *cloudMembershipFixture) prepare(operation, name, email string) uuid.UUID {
	f.t.Helper()
	body := fmt.Sprintf(`{"operationId":%q,"name":%q,"ownerEmail":%q}`, operation, name, email)
	response := f.request("POST", "/api/service/v1/collections", f.app.conf.Cloud.ServiceToken, uuid.Nil, body, http.StatusOK)
	var prepared struct {
		CollectionID uuid.UUID `json:"collectionId"`
	}
	require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &prepared))
	require.NotEqual(f.t, uuid.Nil, prepared.CollectionID)
	require.NotEmpty(f.t, f.invitation[email])
	return prepared.CollectionID
}

func (f *cloudMembershipFixture) activity(collection uuid.UUID, revision int, active bool) {
	f.t.Helper()
	f.request("PUT", "/api/service/v1/collections/"+collection.String()+"/activity",
		f.app.conf.Cloud.ServiceToken, uuid.Nil,
		fmt.Sprintf(`{"revision":%d,"active":%t}`, revision, active), http.StatusOK)
}

func (f *cloudMembershipFixture) login(email, password string) string {
	f.t.Helper()
	response := f.request("POST", "/api/v1/users/login", "", uuid.Nil,
		fmt.Sprintf(`{"username":%q,"password":%q}`, email, password), http.StatusOK)
	return readSessionToken(f.t, response)
}

func (f *cloudMembershipFixture) register(name, email, password, token string, status int) {
	f.t.Helper()
	f.request("POST", "/api/v1/users/register", "", uuid.Nil, fmt.Sprintf(
		`{"name":%q,"email":%q,"password":%q,"token":%q}`, name, email, password, token,
	), status)
}

func (f *cloudMembershipFixture) userID(token string) uuid.UUID {
	f.t.Helper()
	response := f.request("GET", "/api/v1/users/self", token, uuid.Nil, "", http.StatusOK)
	var profile struct {
		Item struct {
			ID uuid.UUID `json:"id"`
		} `json:"item"`
	}
	require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &profile))
	require.NotEqual(f.t, uuid.Nil, profile.Item.ID)
	return profile.Item.ID
}

type membershipInvitation struct {
	ID        uuid.UUID `json:"id"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (f *cloudMembershipFixture) invite(collection uuid.UUID, token string, expiresAt time.Time) membershipInvitation {
	f.t.Helper()
	body := fmt.Sprintf(`{"uses":1,"expiresAt":%q}`, expiresAt.UTC().Format(time.RFC3339))
	response := f.request("POST", "/api/v1/groups/invitations", token, collection, body, http.StatusCreated)
	var invitation membershipInvitation
	require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &invitation))
	require.NotEqual(f.t, uuid.Nil, invitation.ID)
	require.NotEmpty(f.t, invitation.Token)
	return invitation
}

func (f *cloudMembershipFixture) invitations(collection uuid.UUID, token string) []membershipInvitation {
	f.t.Helper()
	response := f.request("GET", "/api/v1/groups/invitations", token, collection, "", http.StatusOK)
	var invitations []membershipInvitation
	require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &invitations))
	return invitations
}

type membershipCollection struct {
	ID                   uuid.UUID `json:"id"`
	SubscriptionActivity string    `json:"subscriptionActivity"`
}

func (f *cloudMembershipFixture) collections(token string) map[uuid.UUID]string {
	f.t.Helper()
	response := f.request("GET", "/api/v1/groups/all", token, uuid.Nil, "", http.StatusOK)
	var collections []membershipCollection
	require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &collections))
	result := make(map[uuid.UUID]string, len(collections))
	for _, collection := range collections {
		result[collection.ID] = collection.SubscriptionActivity
	}
	return result
}

// TestCloudAdditionalCollectionsAndMemberInvitations covers issue #11: an
// existing account owning a second collection, ordinary member invitations for
// new and existing accounts, invitation and membership behaviour while a
// collection is inactive, and the state that remains after reactivation.
func TestCloudAdditionalCollectionsAndMemberInvitations(t *testing.T) {
	f := newCloudMembershipFixture(t)
	const password = "a-good-password"
	const existingEmail = "auth-test@example.com"

	var first, second uuid.UUID
	var outsider string
	f.t.Run("an existing account owns additional collections independently", func(t *testing.T) {
		first = f.prepare("membership-first", "Shared household", existingEmail)
		ownerToken := f.invitation[existingEmail]
		f.request("POST", "/api/v1/groups/owner-invitations/accept", f.existing, uuid.Nil,
			fmt.Sprintf(`{"token":%q}`, ownerToken), http.StatusOK)
		// The owner invitation is one-time even for an existing account.
		f.request("POST", "/api/v1/groups/owner-invitations/accept", f.existing, uuid.Nil,
			fmt.Sprintf(`{"token":%q}`, ownerToken), http.StatusForbidden)

		second = f.prepare("membership-second", "Second household", existingEmail)
		require.Equal(t, second, f.prepare("membership-second", "Second household", existingEmail),
			"a repeated prepare must return the same collection")
		f.request("POST", "/api/v1/groups/owner-invitations/accept", f.existing, uuid.Nil,
			fmt.Sprintf(`{"token":%q}`, f.invitation[existingEmail]), http.StatusOK)

		// Paying for the first collection must not activate the second one.
		f.activity(first, 1, true)
		collections := f.collections(f.existing)
		require.Equal(t, "active", collections[first])
		require.Equal(t, "unconfirmed", collections[second])
		f.request("GET", "/api/v1/entities", f.existing, first, "", http.StatusOK)
		f.request("GET", "/api/v1/entities", f.existing, second, "", http.StatusForbidden)

		// The second collection opens only through its own activity revision.
		f.activity(second, 1, true)
		f.request("GET", "/api/v1/entities", f.existing, second, "", http.StatusOK)
	})

	f.t.Run("member invitations work for new and existing accounts", func(t *testing.T) {
		// An existing account registering with a member invitation is told to
		// sign in instead, and the invitation is not consumed.
		existingInvite := f.invite(second, f.existing, time.Now().Add(48*time.Hour))
		f.register("Existing", existingEmail, password, existingInvite.Token, http.StatusConflict)
		f.register("New member", "new-member@example.test", password, existingInvite.Token, http.StatusNoContent)
		joined := f.collections(f.login("new-member@example.test", password))
		require.Len(t, joined, 1, "joining by invitation must not create a collection")
		require.Equal(t, "active", joined[second])

		pending := f.invite(second, f.existing, time.Now().Add(72*time.Hour))
		f.register("Member", "member@example.test", password, pending.Token, http.StatusNoContent)
		member := f.login("member@example.test", password)
		f.request("GET", "/api/v1/entities", member, second, "", http.StatusOK)

		// Invitation and membership management remain with the owner.
		f.request("POST", "/api/v1/groups/invitations", member, second, `{"uses":1}`, http.StatusForbidden)
		ownerInvite := f.invite(second, f.existing, time.Now().Add(48*time.Hour))
		f.request("DELETE", "/api/v1/groups/invitations/"+ownerInvite.ID.String(), member, second, "", http.StatusForbidden)
		f.request("DELETE", "/api/v1/groups/members/"+f.userID(f.existing).String(), member, second, "", http.StatusForbidden)

		// An existing account that is signed in but does not belong to the
		// second collection, for the inactive acceptance check below.
		outsiderInvite := f.invite(first, f.existing, time.Now().Add(24*time.Hour))
		f.register("Outsider", "outsider@example.test", password, outsiderInvite.Token, http.StatusNoContent)
		outsider = f.login("outsider@example.test", password)
		f.request("GET", "/api/v1/entities", outsider, first, "", http.StatusOK)
	})

	var pending membershipInvitation
	member := ""
	f.t.Run("an inactive collection blocks invitations but not revocation", func(t *testing.T) {
		pending = f.invite(second, f.existing, time.Now().Add(96*time.Hour))
		unusable := f.invite(second, f.existing, time.Now().Add(96*time.Hour))

		member = f.login("member@example.test", password)
		f.activity(second, 2, false)

		f.request("POST", "/api/v1/groups/invitations", f.existing, second, `{"uses":1}`, http.StatusForbidden)
		f.register("Blocked", "blocked@example.test", password, unusable.Token, http.StatusForbidden)
		// A signed-in non-member is refused only because the collection is
		// inactive, not because it is already a member.
		f.request("POST", "/api/v1/groups/invitations/"+pending.Token, outsider, uuid.Nil, "", http.StatusForbidden)

		// The owner keeps access to management and can revoke while inactive.
		invitations := f.invitations(second, f.existing)
		require.Contains(t, invitationIDs(invitations), pending.ID)
		f.request("DELETE", "/api/v1/groups/invitations/"+unusable.ID.String(), f.existing, second, "", http.StatusNoContent)
		f.request("DELETE", "/api/v1/groups/members/"+f.userID(member).String(), f.existing, second, "", http.StatusNoContent)
		f.request("GET", "/api/v1/users/self", f.existing, uuid.Nil, "", http.StatusOK)

		// Another active collection is unaffected by this one being inactive.
		f.request("GET", "/api/v1/entities", f.existing, first, "", http.StatusOK)
		f.request("GET", "/api/v1/entities", f.existing, second, "", http.StatusForbidden)
	})

	f.t.Run("reactivation keeps current membership and original invitation terms", func(t *testing.T) {
		f.activity(second, 3, true)

		// The removed membership stays revoked.
		f.request("GET", "/api/v1/entities", member, second, "", http.StatusForbidden)
		// A current membership works again.
		f.request("GET", "/api/v1/entities", f.login("new-member@example.test", password), second, "", http.StatusOK)

		// Inactivity did not extend or otherwise change the invitation.
		invitations := f.invitations(second, f.existing)
		var renewed *membershipInvitation
		for i := range invitations {
			if invitations[i].ID == pending.ID {
				renewed = &invitations[i]
			}
		}
		require.NotNil(t, renewed, "the non-revoked invitation must survive inactivity")
		require.True(t, renewed.ExpiresAt.Equal(pending.ExpiresAt),
			"inactivity must not change the original invitation expiry")

		// The non-revoked invitation can be used by the existing account after
		// reactivation, proving the blocked attempt did not consume it.
		f.request("POST", "/api/v1/groups/invitations/"+pending.Token, outsider, uuid.Nil, "", http.StatusOK)
		f.request("GET", "/api/v1/entities", outsider, second, "", http.StatusOK)

		// Revoked membership is not restored, but an explicit new invitation
		// still works for the existing account.
		rejoined := f.invite(second, f.existing, time.Now().Add(24*time.Hour))
		f.request("POST", "/api/v1/groups/invitations/"+rejoined.Token, member, uuid.Nil, "", http.StatusOK)
		f.request("GET", "/api/v1/entities", member, second, "", http.StatusOK)
	})
}

func invitationIDs(invitations []membershipInvitation) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(invitations))
	for _, invitation := range invitations {
		ids = append(ids, invitation.ID)
	}
	return ids
}
