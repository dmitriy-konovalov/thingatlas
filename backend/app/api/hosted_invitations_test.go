package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

const (
	invitationOwnerSubject = "addressed-invitation-owner"
	invitationOwnerEmail   = "owner@example.test"
)

type invitationFixture struct {
	t          *testing.T
	app        *hostedOIDCTestApp
	ownerToken string
	collection uuid.UUID
	subject    string
	email      string
}

func newInvitationFixture(t *testing.T) *invitationFixture {
	t.Helper()
	h := newHostedOIDCTestApp(t)
	h.conf.Cloud.InstanceID = testCloudInstanceID

	ownerClaims := map[string]interface{}{
		"sub":            invitationOwnerSubject,
		hostedEmailClaim: invitationOwnerEmail,
	}
	ownerResponse := h.login(t, ownerClaims)
	require.Equal(t, http.StatusFound, ownerResponse.Code)
	ownerToken := authTokenFrom(ownerResponse)
	require.NotEmpty(t, ownerToken)

	grantInvitationCommercialRight(t, h.app, invitationOwnerSubject, 1, 10, true)
	collection := createHostedCollectionHTTP(t, h.router, ownerToken, "Invitation household", http.StatusCreated)

	return &invitationFixture{
		t:          t,
		app:        h,
		ownerToken: ownerToken,
		collection: collection,
		subject:    invitationOwnerSubject,
		email:      invitationOwnerEmail,
	}
}

func grantInvitationCommercialRight(t *testing.T, a *app, subject string, revision, slots int64, active bool) {
	t.Helper()
	grantInvitationCommercialRightWithGuests(t, a, subject, revision, slots, nil, active)
}

func grantInvitationCommercialRightWithGuests(t *testing.T, a *app, subject string, revision, slots int64, guests *int64, active bool) {
	t.Helper()
	now := time.Now()
	status := repo.CommercialEnabled
	if !active {
		status = repo.CommercialDisabled
	}
	guestMarker := "none"
	if guests != nil {
		guestMarker = fmt.Sprintf("%d", *guests)
	}
	_, _, err := a.repos.Commercial.RecordCommercialSnapshot(context.Background(), repo.CommercialSnapshot{
		InstanceID:           testCloudInstanceID,
		Issuer:               a.conf.OIDC.IssuerURL,
		Subject:              subject,
		Version:              1,
		Revision:             revision,
		IssuedAt:             now.Add(-time.Minute),
		ExpiresAt:            now.Add(time.Hour),
		ReceivedAt:           now,
		OwnedStatus:          status,
		PersonalStatus:       repo.CommercialEnabled,
		CollectionSlots:      slots,
		ItemsLimit:           1000,
		AttachmentBytesLimit: 1 << 30,
		GuestsLimit:          guests,
		CanonicalContent:     fmt.Sprintf("%s|%d|%d|%t|%s", subject, revision, slots, active, guestMarker),
	})
	require.NoError(t, err)
}

func (f *invitationFixture) createInvitation(recipientEmail, recipientIssuer, recipientSubject string) membershipInvitation {
	f.t.Helper()
	return f.createInvitationIn(f.collection, recipientEmail, recipientIssuer, recipientSubject)
}

func (f *invitationFixture) createInvitationIn(collection uuid.UUID, recipientEmail, recipientIssuer, recipientSubject string) membershipInvitation {
	f.t.Helper()
	expires := time.Now().Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339)
	body := fmt.Sprintf(`{"expiresAt":%q,"recipientEmail":%q,"recipientIssuer":%q,"recipientSubject":%q}`,
		expires, recipientEmail, recipientIssuer, recipientSubject)
	request := httptest.NewRequest(http.MethodPost, hostedTestOrigin+"/api/v1/groups/invitations", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+f.ownerToken)
	request.Header.Set("X-Tenant", collection.String())
	response := httptest.NewRecorder()
	f.app.router.ServeHTTP(response, request)
	require.Equal(f.t, http.StatusCreated, response.Code, response.Body.String())
	var invitation membershipInvitation
	require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &invitation))
	require.NotEmpty(f.t, invitation.Token)
	return invitation
}

func (f *invitationFixture) accept(id uuid.UUID, token string) *httptest.ResponseRecorder {
	f.t.Helper()
	request := httptest.NewRequest(http.MethodPost,
		hostedTestOrigin+"/api/v1/groups/invitations/"+id.String()+"/accept", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	f.app.router.ServeHTTP(response, request)
	return response
}

func (f *invitationFixture) collections(token string) []uuid.UUID {
	f.t.Helper()
	request := httptest.NewRequest(http.MethodGet, hostedTestOrigin+"/api/v1/groups/all", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	f.app.router.ServeHTTP(response, request)
	require.Equal(f.t, http.StatusOK, response.Code, response.Body.String())
	var collections []struct {
		ID uuid.UUID `json:"id"`
	}
	require.NoError(f.t, json.Unmarshal(response.Body.Bytes(), &collections))
	ids := make([]uuid.UUID, 0, len(collections))
	for _, collection := range collections {
		ids = append(ids, collection.ID)
	}
	return ids
}

// loginThroughInvitation follows the public open link into a direct OIDC
// transaction (no cabinet round trip) and returns the callback response.
func (f *invitationFixture) loginThroughInvitation(token string, claims map[string]interface{}) *httptest.ResponseRecorder {
	f.t.Helper()
	f.app.provider.setClaims(claims)
	open := httptest.NewRequest(http.MethodGet,
		hostedTestOrigin+"/api/v1/groups/invitations/continue?token="+url.QueryEscape(token), nil)
	openResponse := f.app.serve(open)
	require.Equal(f.t, http.StatusFound, openResponse.Code, openResponse.Body.String())
	return f.finishOIDC(openResponse)
}

func (f *invitationFixture) finishOIDC(initResponse *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	f.t.Helper()
	authURL, err := url.Parse(initResponse.Header().Get("Location"))
	require.NoError(f.t, err)
	require.NotEmpty(f.t, authURL.String())

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	authResponse, err := client.Get(authURL.String())
	require.NoError(f.t, err)
	defer func() { _ = authResponse.Body.Close() }()
	require.Equal(f.t, http.StatusFound, authResponse.StatusCode)

	callbackURL, err := url.Parse(authResponse.Header.Get("Location"))
	require.NoError(f.t, err)
	callback := httptest.NewRequest(http.MethodGet, hostedTestOrigin+callbackURL.RequestURI(), nil)
	for _, cookie := range initResponse.Result().Cookies() {
		callback.AddCookie(cookie)
	}
	return f.app.serve(callback)
}

func TestHostedInvitationCreationRequiresRecipient(t *testing.T) {
	f := newInvitationFixture(t)
	request := httptest.NewRequest(http.MethodPost, hostedTestOrigin+"/api/v1/groups/invitations",
		strings.NewReader(`{"uses":1,"expiresAt":"`+time.Now().Add(24*time.Hour).UTC().Format(time.RFC3339)+`"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+f.ownerToken)
	request.Header.Set("X-Tenant", f.collection.String())
	response := f.app.serve(request)
	assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
}

func TestHostedInvitationRejectsOwnerRole(t *testing.T) {
	f := newInvitationFixture(t)
	body := fmt.Sprintf(`{"expiresAt":%q,"recipientEmail":"member@example.test","role":"owner"}`,
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	request := httptest.NewRequest(http.MethodPost, hostedTestOrigin+"/api/v1/groups/invitations", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+f.ownerToken)
	request.Header.Set("X-Tenant", f.collection.String())
	response := f.app.serve(request)
	assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
}

func TestAddressedInvitationByEmailAfterSSO(t *testing.T) {
	f := newInvitationFixture(t)
	recipientSubject := "invitation-recipient"
	recipientEmail := "recipient@example.test"
	invitation := f.createInvitation(recipientEmail, "", "")

	// A different verified address in the same identity cannot accept.
	wrong := f.loginThroughInvitation(invitation.Token, map[string]interface{}{
		"sub":            recipientSubject,
		hostedEmailClaim: "other@example.test",
	})
	require.Equal(t, http.StatusFound, wrong.Code)
	require.Contains(t, wrong.Header().Get("Location"), "/home?invitation="+invitation.ID.String())
	wrongToken := authTokenFrom(wrong)
	require.NotEmpty(t, wrongToken)
	assert.Equal(t, http.StatusForbidden, f.accept(invitation.ID, wrongToken).Code)
	assert.Empty(t, f.collections(wrongToken), "a wrong email must not grant membership")

	// The eligible address accepts the original invitation.
	accepted := f.loginThroughInvitation(invitation.Token, map[string]interface{}{
		"sub":            recipientSubject,
		hostedEmailClaim: recipientEmail,
	})
	require.Equal(t, http.StatusFound, accepted.Code)
	require.Contains(t, accepted.Header().Get("Location"), "/home?invitation="+invitation.ID.String())
	recipientToken := authTokenFrom(accepted)
	require.NotEmpty(t, recipientToken)

	response := f.accept(invitation.ID, recipientToken)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, []uuid.UUID{f.collection}, f.collections(recipientToken))

	// The link is one-use: a repeated acceptance cannot create a second membership.
	require.NotEqual(t, http.StatusOK, f.accept(invitation.ID, recipientToken).Code)

	// Revoking the already used link never removes the membership.
	deleteRequest := httptest.NewRequest(http.MethodDelete,
		hostedTestOrigin+"/api/v1/groups/invitations/"+invitation.ID.String(), nil)
	deleteRequest.Header.Set("Authorization", "Bearer "+f.ownerToken)
	deleteRequest.Header.Set("X-Tenant", f.collection.String())
	require.Equal(t, http.StatusNoContent, f.app.serve(deleteRequest).Code)
	assert.Contains(t, f.collections(recipientToken), f.collection)
}

func TestAddressedInvitationByStableKey(t *testing.T) {
	f := newInvitationFixture(t)
	recipientSubject := "invitation-key-recipient"
	recipientEmail := "key-recipient@example.test"
	invitation := f.createInvitation("", f.app.provider.issuer, recipientSubject)

	// The exact key accepts even after the verified email changes.
	accepted := f.loginThroughInvitation(invitation.Token, map[string]interface{}{
		"sub":            recipientSubject,
		hostedEmailClaim: "changed-address@example.test",
	})
	require.Equal(t, http.StatusFound, accepted.Code)
	recipientToken := authTokenFrom(accepted)
	require.NotEmpty(t, recipientToken)
	assert.Equal(t, http.StatusOK, f.accept(invitation.ID, recipientToken).Code)

	// A different key with the same email cannot accept a new invitation for
	// the first key.
	other := f.createInvitation("", f.app.provider.issuer, recipientSubject)
	otherLogin := f.loginThroughInvitation(other.Token, map[string]interface{}{
		"sub":            "different-invitation-key",
		hostedEmailClaim: recipientEmail,
	})
	require.Equal(t, http.StatusFound, otherLogin.Code)
	otherToken := authTokenFrom(otherLogin)
	require.NotEmpty(t, otherToken)
	assert.Equal(t, http.StatusForbidden, f.accept(other.ID, otherToken).Code)
}

func TestInvitationContinuationIsBrowserBoundAndOneUse(t *testing.T) {
	f := newInvitationFixture(t)
	f.app.conf.OIDC.CabinetRegistrationURL = "https://cabinet.example.test/register"
	f.app.conf.OIDC.InvitationResumeURL = hostedTestOrigin + "/api/v1/groups/invitations/resume"
	invitation := f.createInvitation("continuation@example.test", "", "")

	open := httptest.NewRequest(http.MethodGet,
		hostedTestOrigin+"/api/v1/groups/invitations/continue?token="+url.QueryEscape(invitation.Token), nil)
	openResponse := f.app.serve(open)
	require.Equal(t, http.StatusFound, openResponse.Code)
	cabinetURL, err := url.Parse(openResponse.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "cabinet.example.test", cabinetURL.Host)
	handle := cabinetURL.Query().Get("continuation")
	require.NotEmpty(t, handle)
	require.NotContains(t, cabinetURL.String(), invitation.Token, "the raw invitation credential must not reach the cabinet")

	var continuationCookie *http.Cookie
	for _, cookie := range openResponse.Result().Cookies() {
		if cookie.Name == "hb.invite.continuation" {
			continuationCookie = cookie
		}
	}
	require.NotNil(t, continuationCookie)

	// Missing or mismatched browser cookies cannot use the handle.
	missing := httptest.NewRequest(http.MethodGet,
		hostedTestOrigin+"/api/v1/groups/invitations/resume?continuation="+url.QueryEscape(handle), nil)
	assert.Equal(t, http.StatusForbidden, f.app.serve(missing).Code)

	otherBrowser := httptest.NewRequest(http.MethodGet,
		hostedTestOrigin+"/api/v1/groups/invitations/resume?continuation="+url.QueryEscape(handle), nil)
	otherBrowser.AddCookie(&http.Cookie{Name: "hb.invite.continuation", Value: "wrong-browser"})
	assert.Equal(t, http.StatusForbidden, f.app.serve(otherBrowser).Code)

	resume := httptest.NewRequest(http.MethodGet,
		hostedTestOrigin+"/api/v1/groups/invitations/resume?continuation="+url.QueryEscape(handle), nil)
	resume.AddCookie(continuationCookie)
	f.app.provider.setClaims(map[string]interface{}{
		"sub":            "continuation-recipient",
		hostedEmailClaim: "continuation@example.test",
	})
	resumeResponse := f.app.serve(resume)
	require.Equal(t, http.StatusFound, resumeResponse.Code, resumeResponse.Body.String())
	accepted := f.finishOIDC(resumeResponse)
	require.Equal(t, http.StatusFound, accepted.Code, accepted.Body.String())
	token := authTokenFrom(accepted)
	require.NotEmpty(t, token)
	require.Equal(t, http.StatusOK, f.accept(invitation.ID, token).Code)

	// A replayed continuation cannot start a second transaction.
	replay := httptest.NewRequest(http.MethodGet,
		hostedTestOrigin+"/api/v1/groups/invitations/resume?continuation="+url.QueryEscape(handle), nil)
	replay.AddCookie(continuationCookie)
	assert.Equal(t, http.StatusForbidden, f.app.serve(replay).Code)
}

func TestReissueRevokesPreviousInvitationAtomically(t *testing.T) {
	f := newInvitationFixture(t)
	first := f.createInvitation("reissue@example.test", "", "")
	second := f.createInvitation("reissue@example.test", "", "")
	require.NotEqual(t, first.Token, second.Token)

	openOld := httptest.NewRequest(http.MethodGet,
		hostedTestOrigin+"/api/v1/groups/invitations/continue?token="+url.QueryEscape(first.Token), nil)
	assert.Equal(t, http.StatusForbidden, f.app.serve(openOld).Code, "the replaced link must not open")

	openNew := httptest.NewRequest(http.MethodGet,
		hostedTestOrigin+"/api/v1/groups/invitations/continue?token="+url.QueryEscape(second.Token), nil)
	assert.Equal(t, http.StatusFound, f.app.serve(openNew).Code)

	list := httptest.NewRequest(http.MethodGet, hostedTestOrigin+"/api/v1/groups/invitations", nil)
	list.Header.Set("Authorization", "Bearer "+f.ownerToken)
	list.Header.Set("X-Tenant", f.collection.String())
	listResponse := f.app.serve(list)
	require.Equal(t, http.StatusOK, listResponse.Code, listResponse.Body.String())
	var invitations []membershipInvitation
	require.NoError(t, json.Unmarshal(listResponse.Body.Bytes(), &invitations))
	ids := make([]uuid.UUID, 0, len(invitations))
	for _, invitation := range invitations {
		ids = append(ids, invitation.ID)
	}
	assert.Contains(t, ids, second.ID)
	assert.NotContains(t, ids, first.ID, "a reissued invitation is no longer listed")
}

func TestExpiredInvitationDoesNotGrantMembership(t *testing.T) {
	f := newInvitationFixture(t)
	recipientSubject := "expired-recipient"
	rawToken := strings.Repeat("e", 26)
	_, err := f.app.repos.Groups.InvitationCreate(context.Background(), f.collection, repo.GroupInvitationCreate{
		Token:            hasher.HashToken(rawToken),
		ExpiresAt:        time.Now().Add(-time.Minute),
		Uses:             1,
		RecipientIssuer:  f.app.provider.issuer,
		RecipientSubject: recipientSubject,
		Role:             "user",
	})
	require.NoError(t, err)

	open := httptest.NewRequest(http.MethodGet,
		hostedTestOrigin+"/api/v1/groups/invitations/continue?token="+url.QueryEscape(rawToken), nil)
	assert.Equal(t, http.StatusForbidden, f.app.serve(open).Code, "an expired link cannot be opened")

	login := f.app.login(t, map[string]interface{}{
		"sub":            recipientSubject,
		hostedEmailClaim: "expired@example.test",
	})
	require.Equal(t, http.StatusFound, login.Code)
	token := authTokenFrom(login)
	require.NotEmpty(t, token)

	accept := httptest.NewRequest(http.MethodPost,
		hostedTestOrigin+"/api/v1/groups/invitations/"+rawToken, nil)
	accept.Header.Set("Authorization", "Bearer "+token)
	assert.Equal(t, http.StatusForbidden, f.app.serve(accept).Code, "an expired token must not grant membership")
	assert.Empty(t, f.collections(token))
}

func TestConcurrentAcceptCreatesOneMembership(t *testing.T) {
	f := newInvitationFixture(t)
	invitation := f.createInvitation("", f.app.provider.issuer, "concurrent-recipient")
	login := f.loginThroughInvitation(invitation.Token, map[string]interface{}{
		"sub":            "concurrent-recipient",
		hostedEmailClaim: "concurrent@example.test",
	})
	require.Equal(t, http.StatusFound, login.Code)
	token := authTokenFrom(login)
	require.NotEmpty(t, token)

	const attempts = 2
	statuses := make([]int, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			statuses[index] = f.accept(invitation.ID, token).Code
		}(i)
	}
	wg.Wait()

	successes := 0
	for _, status := range statuses {
		if status == http.StatusOK {
			successes++
		}
	}
	assert.Equal(t, 1, successes, "exactly one concurrent acceptance may succeed")
	assert.Contains(t, f.collections(token), f.collection)
}

func TestRevokedSessionCannotAcceptBetweenReturnAndAcceptance(t *testing.T) {
	f := newInvitationFixture(t)
	invitation := f.createInvitation("revoked-session@example.test", "", "")
	login := f.loginThroughInvitation(invitation.Token, map[string]interface{}{
		"sub":            "revoked-session-recipient",
		hostedEmailClaim: "revoked-session@example.test",
	})
	require.Equal(t, http.StatusFound, login.Code)
	token := authTokenFrom(login)
	require.NotEmpty(t, token)

	f.app.provider.revokeSubject("revoked-session-recipient")
	response := f.accept(invitation.ID, token)
	assert.Equal(t, http.StatusUnauthorized, response.Code)

	profile, err := f.app.repos.Users.GetOneOIDC(context.Background(), f.app.provider.issuer, "revoked-session-recipient")
	require.NoError(t, err)
	member, err := f.app.repos.Groups.IsMember(context.Background(), f.collection, profile.ID)
	require.NoError(t, err)
	assert.False(t, member, "a revoked session must not grant membership")
}

func TestInvitationAcceptanceRespectsOwnerGuestLimit(t *testing.T) {
	f := newInvitationFixture(t)
	second := createHostedCollectionHTTP(t, f.app.router, f.ownerToken, "Second household", http.StatusCreated)
	limit := int64(1)
	grantInvitationCommercialRightWithGuests(t, f.app.app, invitationOwnerSubject, 2, 10, &limit, true)

	join := func(subject, email string, collection uuid.UUID) (membershipInvitation, string) {
		invitation := f.createInvitationIn(collection, "", f.app.provider.issuer, subject)
		login := f.loginThroughInvitation(invitation.Token, map[string]interface{}{
			"sub":            subject,
			hostedEmailClaim: email,
		})
		require.Equal(t, http.StatusFound, login.Code, login.Body.String())
		require.Contains(t, login.Header().Get("Location"), "/home?invitation="+invitation.ID.String())
		token := authTokenFrom(login)
		require.NotEmpty(t, token)
		return invitation, token
	}

	// The first distinct guest takes the single place.
	firstInvitation, firstToken := join("guest-limit-first", "first@example.test", f.collection)
	require.Equal(t, http.StatusOK, f.accept(firstInvitation.ID, firstToken).Code)

	// A second distinct guest is refused with the stable code the interface
	// maps to a localized message.
	secondInvitation, secondToken := join("guest-limit-second", "second@example.test", second)
	refused := f.accept(secondInvitation.ID, secondToken)
	require.Equal(t, http.StatusForbidden, refused.Code, refused.Body.String())
	message, code := growthErrorBody(t, refused)
	require.Equal(t, "commercial usage limit reached", message)
	require.Equal(t, "guestLimitReached", code)

	// The refusal did not consume the link. Revoking the first guest's last
	// membership frees the place for the same invitation.
	firstProfile, err := f.app.repos.Users.GetOneOIDC(context.Background(), f.app.provider.issuer, "guest-limit-first")
	require.NoError(t, err)
	membershipID, err := f.app.repos.Groups.RevocableMembership(context.Background(), f.collection, firstProfile.ID)
	require.NoError(t, err)
	require.NoError(t, f.app.repos.Groups.ApplyMembershipRevocation(
		context.Background(), f.collection, firstProfile.ID, membershipID))
	require.Equal(t, http.StatusOK, f.accept(secondInvitation.ID, secondToken).Code,
		"a refused invitation must stay usable after a place is freed")
}

func TestInactiveCollectionRefusesAcceptanceButAllowsRevocation(t *testing.T) {
	f := newInvitationFixture(t)
	invitation := f.createInvitation("", f.app.provider.issuer, "inactive-recipient")
	login := f.loginThroughInvitation(invitation.Token, map[string]interface{}{
		"sub":            "inactive-recipient",
		hostedEmailClaim: "inactive@example.test",
	})
	require.Equal(t, http.StatusFound, login.Code)
	token := authTokenFrom(login)
	require.NotEmpty(t, token)

	grantInvitationCommercialRight(t, f.app.app, invitationOwnerSubject, 2, 10, false)
	assert.Equal(t, http.StatusForbidden, f.accept(invitation.ID, token).Code)

	deleteRequest := httptest.NewRequest(http.MethodDelete,
		hostedTestOrigin+"/api/v1/groups/invitations/"+invitation.ID.String(), nil)
	deleteRequest.Header.Set("Authorization", "Bearer "+f.ownerToken)
	deleteRequest.Header.Set("X-Tenant", f.collection.String())
	assert.Equal(t, http.StatusNoContent, f.app.serve(deleteRequest).Code,
		"the owner may revoke an unused invitation while ordinary access is suspended")
}
