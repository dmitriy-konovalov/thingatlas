package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	tIdentityTokenPath     = "/token"
	tIdentityUserSub       = "user-1"
	tIdentityTestEmail     = "owner@example.test"
	tIdentityAccessKey     = "access_token"
	tIdentityTokenValue    = "service-token"
	tIdentityExpiresKey    = "expires_in"
	tIdentityFieldID       = "id"
	tIdentityFieldEmail    = "email"
	tIdentityFieldVerified = "emailVerified"
)

func newIdentityReadTestClient(t *testing.T, handler http.HandlerFunc) (*IdentityReadClient, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := NewIdentityReadClient(IdentityReadSettings{
		Issuer:       "https://identity.example.test/realms/thingatlas",
		TokenURL:     server.URL + tIdentityTokenPath,
		UsersURL:     server.URL + "/admin/realms/thingatlas/users",
		ClientID:     "thingatlas-reader",
		ClientSecret: "reader-secret",
		Timeout:      2 * time.Second,
	})
	return client, server
}

func TestIdentityReadClientReadsCurrentVerifiedEmailBySubject(t *testing.T) {
	var tokenCalls atomic.Int32
	email := "first@example.test"
	client, _ := newIdentityReadTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case tIdentityTokenPath:
			if user, pass, ok := r.BasicAuth(); !ok || user != "thingatlas-reader" || pass != "reader-secret" {
				http.Error(w, "bad client", http.StatusUnauthorized)
				return
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse token form: %v", err)
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if got := r.Form.Get("grant_type"); got != "client_credentials" {
				t.Errorf("grant_type = %q, want client_credentials", got)
			}
			tokenCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{tIdentityAccessKey: tIdentityTokenValue, tIdentityExpiresKey: 300})
		case "/admin/realms/thingatlas/users/user-1":
			if r.Header.Get("Authorization") != "Bearer "+tIdentityTokenValue {
				http.Error(w, "bad token", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				tIdentityFieldID:       tIdentityUserSub,
				tIdentityFieldEmail:    email,
				tIdentityFieldVerified: true,
			})
		default:
			http.NotFound(w, r)
		}
	})

	contact, err := client.ReadCurrentEmail(context.Background(), "https://identity.example.test/realms/thingatlas", tIdentityUserSub)
	require.NoError(t, err)
	assert.Equal(t, "first@example.test", contact.Email)
	assert.True(t, contact.EmailVerified)

	// A verified email change is observed immediately on the next send without
	// any cached recipient.
	email = "changed@example.test"
	contact, err = client.ReadCurrentEmail(context.Background(), "https://identity.example.test/realms/thingatlas", tIdentityUserSub)
	require.NoError(t, err)
	assert.Equal(t, "changed@example.test", contact.Email)
	assert.Equal(t, int32(1), tokenCalls.Load(), "the service token is cached in memory while valid")
}

func TestIdentityReadClientRejectsUnverifiedOrMissingEmail(t *testing.T) {
	for name, payload := range map[string]map[string]any{
		"unverified":    {"id": "user-1", "email": "owner@example.test", "emailVerified": false},
		"missing flag":  {"id": "user-1", "email": "owner@example.test"},
		"empty email":   {"id": "user-1", "email": "", "emailVerified": true},
		"invalid email": {"id": "user-1", "email": "not a recipient", "emailVerified": true},
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := newIdentityReadTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tIdentityTokenPath {
					_ = json.NewEncoder(w).Encode(map[string]any{tIdentityAccessKey: tIdentityTokenValue, tIdentityExpiresKey: 300})
					return
				}
				_ = json.NewEncoder(w).Encode(payload)
			})
			_, err := client.ReadCurrentEmail(context.Background(), "https://identity.example.test/realms/thingatlas", tIdentityUserSub)
			require.ErrorIs(t, err, ErrIdentityReadUnverified)
		})
	}
}

func TestIdentityReadClientFailsClosedWhenSourceUnavailable(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"token failure": func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "down", http.StatusServiceUnavailable)
		},
		"lookup failure": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == tIdentityTokenPath {
				_ = json.NewEncoder(w).Encode(map[string]any{tIdentityAccessKey: tIdentityTokenValue, tIdentityExpiresKey: 300})
				return
			}
			http.Error(w, "down", http.StatusServiceUnavailable)
		},
		"malformed response": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == tIdentityTokenPath {
				_ = json.NewEncoder(w).Encode(map[string]any{tIdentityAccessKey: tIdentityTokenValue, tIdentityExpiresKey: 300})
				return
			}
			_, _ = w.Write([]byte("{"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := newIdentityReadTestClient(t, handler)
			_, err := client.ReadCurrentEmail(context.Background(), "https://identity.example.test/realms/thingatlas", tIdentityUserSub)
			require.ErrorIs(t, err, ErrIdentityReadUnavailable)
		})
	}
}

func TestIdentityReadClientMatchesExactIssuerAndSubject(t *testing.T) {
	var calls atomic.Int32
	client, _ := newIdentityReadTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.NotFound(w, r)
	})

	_, err := client.ReadCurrentEmail(context.Background(), "https://other.example.test/realms/thingatlas", "user-1")
	require.ErrorIs(t, err, ErrIdentityReadIssuerMismatch)
	assert.Zero(t, calls.Load())

	client, _ = newIdentityReadTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == tIdentityTokenPath {
			_ = json.NewEncoder(w).Encode(map[string]any{tIdentityAccessKey: tIdentityTokenValue, tIdentityExpiresKey: 300})
			return
		}
		if strings.HasSuffix(r.URL.Path, "/other-subject") {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			tIdentityFieldID:       "returned-different-id",
			tIdentityFieldEmail:    tIdentityTestEmail,
			tIdentityFieldVerified: true,
		})
	})
	_, err = client.ReadCurrentEmail(context.Background(), "https://identity.example.test/realms/thingatlas", tIdentityUserSub)
	require.ErrorIs(t, err, ErrIdentityReadMissing)
}
