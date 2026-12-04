package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
	"github.com/sysadminsmedia/homebox/backend/pkgs/hasher"
)

func TestCloudProvisioningThroughHTTP(t *testing.T) {
	a, user := newAuthTestApp(t)
	a.bus = eventbus.New()
	router := chi.NewRouter()
	a.mountRoutes(router, errchain.New(mid.Errors(zerolog.Nop())), a.repos)

	request := func(method, path, token, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://pilot.example.test"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, "%s %s: %s", method, path, w.Body.String())
		return w
	}

	const prepare = "/api/service/v1/collections"
	const payload = `{"operationId":"test-household","name":"First household","ownerEmail":"owner@example.test"}`
	request("POST", prepare, user.Raw, payload, http.StatusNotFound)
	hasher.SetAPIKeyPepper([]byte("thingatlas_test_api_key_pepper_32bytes"))
	keyResponse := request("POST", "/api/v1/users/self/api-keys", user.Raw, `{"name":"Self-hosted key"}`, http.StatusCreated)
	var apiKey struct{ Token string }
	require.NoError(t, json.Unmarshal(keyResponse.Body.Bytes(), &apiKey))
	require.NotEmpty(t, apiKey.Token)
	request("GET", "/api/v1/users/self", apiKey.Token, "", http.StatusOK)

	const serviceToken = "thingatlas_test_operator_secret_32bytes"
	a.conf.Cloud.Enabled = true
	a.conf.Cloud.ServiceToken = serviceToken
	a.conf.Options.AllowLocalLogin = true
	a.conf.Options.Hostname = "https://pilot.example.test"
	router = chi.NewRouter()
	a.mountRoutes(router, errchain.New(mid.Errors(zerolog.Nop())), a.repos)

	plain := httptest.NewRequest("POST", "http://pilot.example.test"+prepare, strings.NewReader(payload))
	plain.Header.Set("Authorization", "Bearer "+serviceToken)
	plain.Header.Set("X-Forwarded-Proto", "https")
	plainResponse := httptest.NewRecorder()
	router.ServeHTTP(plainResponse, plain)
	require.Equal(t, http.StatusForbidden, plainResponse.Code)

	request("POST", prepare, "", payload, http.StatusUnauthorized)
	request("POST", prepare, user.Raw, payload, http.StatusUnauthorized)
	request("POST", prepare, apiKey.Token, payload, http.StatusUnauthorized)
	request("GET", "/api/v1/users/self", apiKey.Token, "", http.StatusUnauthorized)
	request("GET", "/api/v1/users/self", serviceToken, "", http.StatusUnauthorized)
	request("POST", prepare, serviceToken, `{"operationId":"missing-owner"}`, http.StatusBadRequest)
	request("POST", "/api/v1/groups", user.Raw, `{"name":"Unmanaged"}`, http.StatusMethodNotAllowed)
	request("POST", "/api/v1/users/register", "", `{"name":"Uninvited","email":"uninvited@example.test","password":"long-password"}`, http.StatusForbidden)
	var inviteToken string
	deliveries := 0
	a.deliverOwnerInvitation = func(email, token string) error {
		require.Equal(t, "owner@example.test", email)
		deliveries++
		if deliveries == 1 {
			inviteToken = token
			return errors.New("SMTP unavailable")
		}
		require.Equal(t, inviteToken, token, "an interrupted delivery should resend the same invitation")
		return nil
	}
	request("POST", prepare, serviceToken, payload, http.StatusServiceUnavailable)
	firstAcknowledgement := request("POST", prepare, serviceToken, payload, http.StatusOK)
	// The operator retries without using the first response.
	prepared := request("POST", prepare, serviceToken, payload, http.StatusOK)
	require.Equal(t, 2, deliveries, "an acknowledged prepare retry must not resend the invitation")
	require.JSONEq(t, firstAcknowledgement.Body.String(), prepared.Body.String())
	var result struct {
		CollectionID string `json:"collectionId"`
	}
	require.NoError(t, json.Unmarshal(prepared.Body.Bytes(), &result))
	require.NotEmpty(t, result.CollectionID)
	require.NotEmpty(t, inviteToken)
	request("POST", prepare, serviceToken, strings.Replace(payload, "First household", "Other household", 1), http.StatusConflict)

	const password = "a-good-password"
	register := func(email string, status int) {
		body, err := json.Marshal(map[string]string{
			"name": "Owner", "email": email, "password": password, "token": inviteToken,
		})
		require.NoError(t, err)
		request("POST", "/api/v1/users/register", "", string(body), status)
	}
	register("someone-else@example.test", http.StatusForbidden)
	register("owner@example.test", http.StatusNoContent)
	register("owner@example.test", http.StatusForbidden)
	login := request("POST", "/api/v1/users/login", "", `{"username":"owner@example.test","password":"`+password+`"}`, http.StatusOK)
	var session struct{ Token, AttachmentToken string }
	require.NoError(t, json.Unmarshal(login.Body.Bytes(), &session))
	token := strings.TrimPrefix(session.Token, "Bearer ")
	require.NotEmpty(t, token)
	groups := request("GET", "/api/v1/groups/all", token, "", http.StatusOK)
	require.Contains(t, groups.Body.String(), `"subscriptionActivity":"unconfirmed"`)
	request("GET", "/api/v1/entities", token, "", http.StatusForbidden)

	activity := prepare + "/" + result.CollectionID + "/activity"
	request("PUT", prepare+"/00000000-0000-0000-0000-000000000001/activity", serviceToken, `{"revision":1,"active":true}`, http.StatusNotFound)
	request("PUT", activity, serviceToken, `{"revision":1}`, http.StatusBadRequest)
	request("PUT", activity, token, `{"revision":1,"active":true}`, http.StatusUnauthorized)
	accepted := request("PUT", activity, serviceToken, `{"revision":2,"active":true}`, http.StatusOK)
	require.JSONEq(t, `{"revision":2,"active":true}`, accepted.Body.String())
	request("GET", "/api/v1/entities", token, "", http.StatusOK)
	request("PUT", activity, serviceToken, `{"revision":2,"active":true}`, http.StatusOK)
	request("PUT", activity, serviceToken, `{"revision":2,"active":false}`, http.StatusConflict)
	stale := request("PUT", activity, serviceToken, `{"revision":1,"active":false}`, http.StatusOK)
	require.JSONEq(t, `{"revision":2,"active":true}`, stale.Body.String())
	request("GET", "/api/v1/entities", token, "", http.StatusOK)

	memberInvite := request("POST", "/api/v1/groups/invitations", token, `{"uses":2}`, http.StatusCreated)
	var member struct{ Token string }
	require.NoError(t, json.Unmarshal(memberInvite.Body.Bytes(), &member))
	require.NotEmpty(t, member.Token)
	memberPath := "/api/v1/groups/invitations/" + member.Token
	memberRegistration := `{"name":"Member","email":"member@example.test","password":"long-password","token":"` + member.Token + `"}`

	request("PUT", activity, serviceToken, `{"revision":3,"active":false}`, http.StatusOK) // Response lost.
	request("GET", "/api/v1/entities", token, "", http.StatusForbidden)
	request("POST", memberPath, user.Raw, "", http.StatusForbidden)
	request("POST", "/api/v1/users/register", "", memberRegistration, http.StatusForbidden)
	request("GET", "/api/v1/group/exports", token, "", http.StatusOK)
	request("GET", "/api/v1/entities/00000000-0000-0000-0000-000000000001/attachments/00000000-0000-0000-0000-000000000002?access_token="+session.AttachmentToken, "", "", http.StatusForbidden)
	request("PUT", activity, serviceToken, `{"revision":3,"active":false}`, http.StatusOK)
	groups = request("GET", "/api/v1/groups/all", token, "", http.StatusOK)
	require.Contains(t, groups.Body.String(), `"subscriptionActivity":"inactive"`)
	request("GET", "/api/v1/users/self", token, "", http.StatusOK)
	request("PUT", activity, serviceToken, `{"revision":4,"active":true}`, http.StatusOK)
	request("GET", "/api/v1/entities", token, "", http.StatusOK)
	request("POST", memberPath, user.Raw, "", http.StatusOK)
	request("POST", "/api/v1/users/register", "", memberRegistration, http.StatusNoContent)
	request("DELETE", "/api/v1/users/self", token, "", http.StatusConflict)
	memberLogin := request("POST", "/api/v1/users/login", "", `{"username":"member@example.test","password":"long-password"}`, http.StatusOK)
	var memberAuth struct{ Token string }
	require.NoError(t, json.Unmarshal(memberLogin.Body.Bytes(), &memberAuth))
	memberSession := strings.TrimPrefix(memberAuth.Token, "Bearer ")
	require.NotEmpty(t, memberSession)
	request("GET", "/api/v1/entities", memberSession, "", http.StatusOK)

	// Inactivity leaves export access to the owner only. A regular member
	// must not list, start, or download an export, while the owner can.
	request("PUT", activity, serviceToken, `{"revision":5,"active":false}`, http.StatusOK)
	request("GET", "/api/v1/group/exports", token, "", http.StatusOK)
	request("GET", "/api/v1/group/exports", memberSession, "", http.StatusForbidden)
	request("POST", "/api/v1/group/exports", memberSession, "", http.StatusForbidden)
	started := request("POST", "/api/v1/group/exports", token, "", http.StatusAccepted)
	var exportRow struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(started.Body.Bytes(), &exportRow))
	require.NotEmpty(t, exportRow.ID)
	request("GET", "/api/v1/group/exports/"+exportRow.ID+"/download", memberSession, "", http.StatusForbidden)
	request("GET", "/api/v1/group/exports/"+exportRow.ID+"/download", token, "", http.StatusConflict)
	request("DELETE", "/api/v1/group/exports/"+exportRow.ID, token, "", http.StatusNoContent)

	request("PUT", activity, serviceToken, `{"revision":6,"active":true}`, http.StatusOK)
	request("GET", "/api/v1/group/exports", memberSession, "", http.StatusOK)
	request("POST", "/api/v1/group/exports", memberSession, "", http.StatusAccepted)
	request("POST", "/api/v1/group/exports", memberSession, "", http.StatusConflict)
	request("DELETE", "/api/v1/users/self", memberSession, "", http.StatusNoContent)
	request("GET", "/api/v1/users/self", memberSession, "", http.StatusUnauthorized)
	request("GET", "/api/v1/entities", token, "", http.StatusOK)

	a.deliverOwnerInvitation = func(_, newToken string) error {
		inviteToken = newToken
		return nil
	}
	request("POST", prepare, serviceToken, strings.Replace(payload, "test-household", "another-household", 1), http.StatusOK)
	register("owner@example.test", http.StatusConflict)
	acceptBody, err := json.Marshal(map[string]string{"token": inviteToken})
	require.NoError(t, err)
	request("POST", "/api/v1/groups/owner-invitations/accept", user.Raw, string(acceptBody), http.StatusForbidden)
	request("POST", "/api/v1/groups/owner-invitations/accept", token, string(acceptBody), http.StatusOK)
	request("POST", "/api/v1/groups/owner-invitations/accept", token, string(acceptBody), http.StatusForbidden)
}
