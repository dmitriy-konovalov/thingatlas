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

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

// cloudMembershipFixture exercises the hosted service contract and ordinary
// user endpoints for multiple collections owned by one commercial snapshot and
// member invitations. The auth-test account acts as the owner.
type cloudMembershipFixture struct {
	t        *testing.T
	app      *app
	router   *chi.Mux
	existing string
	subject  string
}

func newCloudMembershipFixture(t *testing.T) *cloudMembershipFixture {
	t.Helper()
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantCommercialRight(t, a, subject, 1, 10, true)

	return &cloudMembershipFixture{t: t, app: a, router: router, existing: session.Raw, subject: subject}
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

func (f *cloudMembershipFixture) activity(collection uuid.UUID, revision int, active bool) {
	f.t.Helper()
	setOwnerRights(f.t, f.app, collection, int64(revision), active)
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

// invite issues a pre-addressing-era invitation directly through the
// repository. New hosted invitations require a recipient (covered by the
// addressed invitation tests); this fixture keeps exercising the still valid
// acceptance behavior of links issued before that rule.
func (f *cloudMembershipFixture) invite(collection uuid.UUID, expiresAt time.Time) membershipInvitation {
	f.t.Helper()
	raw := hasher.GenerateToken()
	created, err := f.app.repos.Groups.InvitationCreate(context.Background(), collection, repo.GroupInvitationCreate{
		Token:     raw.Hash,
		ExpiresAt: expiresAt,
		Uses:      1,
	})
	require.NoError(f.t, err)
	require.NotEqual(f.t, uuid.Nil, created.ID)
	return membershipInvitation{ID: created.ID, Token: raw.Raw, ExpiresAt: created.ExpiresAt}
}

func (f *cloudMembershipFixture) invitations(collection uuid.UUID, token string) []membershipInvitation {
	f.t.Helper()
	response := f.request("GET", "/api/v1/groups/invitations", token, collection, "", http.StatusOK)
	var invitations []membershipInvitation
	require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &invitations))
	return invitations
}

func (f *cloudMembershipFixture) collections(token string) map[uuid.UUID]string {
	f.t.Helper()
	response := f.request("GET", "/api/v1/groups/all", token, uuid.Nil, "", http.StatusOK)
	var collections []struct {
		ID               uuid.UUID `json:"id"`
		CommercialStatus string    `json:"commercialStatus"`
	}
	require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &collections))
	result := make(map[uuid.UUID]string, len(collections))
	for _, collection := range collections {
		result[collection.ID] = collection.CommercialStatus
	}
	return result
}

// TestCloudAdditionalCollectionsAndMemberInvitations covers a hosted owner
// creating several collections under one snapshot and member invitations for
// new and existing accounts while the owner's scope changes.
func TestCloudAdditionalCollectionsAndMemberInvitations(t *testing.T) {
	f := newCloudMembershipFixture(t)
	const password = "a-good-password"
	const existingEmail = "auth-test@example.com"

	first := createHostedCollectionHTTP(t, f.router, f.existing, "Shared household", http.StatusCreated)
	second := createHostedCollectionHTTP(t, f.router, f.existing, "Second household", http.StatusCreated)

	collections := f.collections(f.existing)
	require.Equal(t, "active", collections[first])
	require.Equal(t, "active", collections[second], "one snapshot covers every owned collection")
	f.request("GET", "/api/v1/entities", f.existing, first, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", f.existing, second, "", http.StatusOK)

	// Member invitations work for new and existing accounts.
	existingInvite := f.invite(second, time.Now().Add(48*time.Hour))
	f.register("Existing", existingEmail, password, existingInvite.Token, http.StatusConflict)
	f.register("New member", "new-member@example.test", password, existingInvite.Token, http.StatusNoContent)
	newMember := f.login("new-member@example.test", password)
	joined := f.collections(newMember)
	require.Len(t, joined, 1, "joining by invitation must not create a collection")
	require.Equal(t, "active", joined[second])

	pending := f.invite(second, time.Now().Add(72*time.Hour))
	f.register("Member", "member@example.test", password, pending.Token, http.StatusNoContent)
	member := f.login("member@example.test", password)
	f.request("GET", "/api/v1/entities", member, second, "", http.StatusOK)

	// Invitation and membership management remain with the owner.
	f.request("POST", "/api/v1/groups/invitations", member, second, `{"uses":1}`, http.StatusForbidden)
	ownerInvite := f.invite(second, time.Now().Add(48*time.Hour))
	f.request("DELETE", "/api/v1/groups/invitations/"+ownerInvite.ID.String(), member, second, "", http.StatusForbidden)
	f.request("DELETE", "/api/v1/groups/members/"+f.userID(f.existing).String(), member, second, "", http.StatusForbidden)

	// A signed-in non-member can still use the collection they joined, but not
	// the other collection.
	outsiderInvite := f.invite(first, time.Now().Add(24*time.Hour))
	f.register("Outsider", "outsider@example.test", password, outsiderInvite.Token, http.StatusNoContent)
	outsider := f.login("outsider@example.test", password)
	f.request("GET", "/api/v1/entities", outsider, first, "", http.StatusOK)

	// Disabling the owner's scope closes ordinary access for every owned
	// collection and for guests, but not management or revocation.
	pending = f.invite(second, time.Now().Add(96*time.Hour))
	unusable := f.invite(second, time.Now().Add(96*time.Hour))
	f.activity(second, 2, false)

	f.request("POST", "/api/v1/groups/invitations", f.existing, second, `{"uses":1}`, http.StatusForbidden)
	f.register("Blocked", "blocked@example.test", password, unusable.Token, http.StatusForbidden)
	f.request("POST", "/api/v1/groups/invitations/"+pending.Token, outsider, uuid.Nil, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", f.existing, first, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", f.existing, second, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", member, second, "", http.StatusForbidden)

	invitations := f.invitations(second, f.existing)
	require.Contains(t, invitationIDs(invitations), pending.ID)
	f.request("DELETE", "/api/v1/groups/invitations/"+unusable.ID.String(), f.existing, second, "", http.StatusNoContent)
	f.request("DELETE", "/api/v1/groups/members/"+f.userID(member).String(), f.existing, second, "", http.StatusNoContent)
	f.request("GET", "/api/v1/users/self", f.existing, uuid.Nil, "", http.StatusOK)

	// Reopening the owner's scope restores current memberships and keeps the
	// invitation terms. The removed membership stays revoked.
	f.activity(second, 3, true)
	f.request("GET", "/api/v1/entities", member, second, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", newMember, second, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", outsider, first, "", http.StatusOK)

	invitations = f.invitations(second, f.existing)
	var renewed *membershipInvitation
	for i := range invitations {
		if invitations[i].ID == pending.ID {
			renewed = &invitations[i]
		}
	}
	require.NotNil(t, renewed, "the non-revoked invitation must survive the closed scope")
	require.True(t, renewed.ExpiresAt.Equal(pending.ExpiresAt),
		"closing the scope must not change the original invitation expiry")

	f.request("POST", "/api/v1/groups/invitations/"+pending.Token, outsider, uuid.Nil, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", outsider, second, "", http.StatusOK)

	rejoined := f.invite(second, time.Now().Add(24*time.Hour))
	f.request("POST", "/api/v1/groups/invitations/"+rejoined.Token, member, uuid.Nil, "", http.StatusOK)
	f.request("GET", "/api/v1/entities", member, second, "", http.StatusOK)
}

func invitationIDs(invitations []membershipInvitation) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(invitations))
	for _, invitation := range invitations {
		ids = append(ids, invitation.ID)
	}
	return ids
}
