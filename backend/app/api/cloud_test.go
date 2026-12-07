package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
)

const commercialCodeInvalidSnapshot = "invalidSnapshot"

type commercialAck struct {
	Version     int64  `json:"version"`
	InstanceID  string `json:"instanceId"`
	Revision    int64  `json:"revision"`
	ExpiresAt   string `json:"expiresAt"`
	Delivery    string `json:"delivery"`
	Application string `json:"application"`
	Scopes      struct {
		OwnedCollections     string `json:"ownedCollections"`
		PersonalCapabilities string `json:"personalCapabilities"`
	} `json:"scopes"`
}

func TestCloudCommercialSnapshotDelivery(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)

	now := time.Now().UTC().Truncate(time.Second)
	valid := snapshotBody(testCloudInstanceID, subject, 1, 1, now.Add(-time.Minute), now.Add(30*time.Minute))

	plain := httptest.NewRequest(http.MethodPut, "http://pilot.example.test/api/service/v1/commercial-snapshots", strings.NewReader(valid))
	plain.Header.Set("Authorization", "Bearer "+testCloudCommercialToken)
	plainResponse := httptest.NewRecorder()
	router.ServeHTTP(plainResponse, plain)
	require.Equal(t, http.StatusForbidden, plainResponse.Code)
	require.JSONEq(t, `{"code":"forbidden"}`, plainResponse.Body.String())

	for _, credential := range []string{"", session.Raw, testCloudServiceToken} {
		response := deliverCommercial(t, router, credential, valid, http.StatusUnauthorized)
		require.JSONEq(t, `{"code":"invalidCredential"}`, response.Body.String())
	}

	for name, test := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"malformed JSON":  {`{`, http.StatusBadRequest, commercialCodeInvalidSnapshot},
		"missing version": {strings.Replace(valid, `"version": 1,`, "", 1), http.StatusBadRequest, commercialCodeInvalidSnapshot},
		"future issuedAt": {
			snapshotBody(testCloudInstanceID, subject, 1, 1, now.Add(30*time.Minute), now.Add(2*time.Hour)),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"zero-length interval": {
			snapshotBody(testCloudInstanceID, subject, 1, 1, now, now),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"interval too long": {
			snapshotBody(testCloudInstanceID, subject, 1, 1, now, now.Add(2*time.Hour)),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"uppercase instance": {
			snapshotBody(strings.ToUpper(testCloudInstanceID), subject, 1, 1, now.Add(-time.Minute), now.Add(30*time.Minute)),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"issuer query": {
			strings.Replace(valid, testCloudIssuer, testCloudIssuer+"?x=1", 1),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"duplicate feature": {
			strings.Replace(valid, `"features": ["mcp", "example-optional-channel"]`, `"features": ["mcp", "mcp"]`, 1),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"duplicate member": {
			strings.Replace(valid, `"revision": 1,`, `"revision": 1, "revision": 1,`, 1),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"metadata must be object": {
			strings.Replace(valid, `"revision": 1,`, `"revision": 1, "metadata": null,`, 1),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"unknown member": {
			strings.Replace(valid, `"personalCapabilities": {`, `"unknown": true, "personalCapabilities": {`, 1),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"case-sensitive member": {
			strings.Replace(valid, `"status": "enabled",
			"features": [],
			"requiredRestrictions": {},
			"collectionSlots"`, `"Status": "enabled",
			"features": [],
			"requiredRestrictions": {},
			"collectionSlots"`, 1),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"missing scope": {
			strings.Replace(valid, `"personalCapabilities": {`, `"personalCapabilitiesX": {`, 1),
			http.StatusBadRequest, commercialCodeInvalidSnapshot,
		},
		"unsupported version": {
			strings.Replace(valid, `"version": 1`, `"version": 2`, 1),
			http.StatusUnprocessableEntity, "unsupportedVersion",
		},
		"other instance": {
			snapshotBody(uuid.NewString(), subject, 1, 1, now.Add(-time.Minute), now.Add(30*time.Minute)),
			http.StatusForbidden, "forbidden",
		},
	} {
		t.Run(name, func(t *testing.T) {
			response := deliverCommercial(t, router, testCloudCommercialToken, test.body, test.status)
			var body struct {
				Code string `json:"code"`
			}
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
			require.Equal(t, test.code, body.Code)
		})
	}

	recorded := deliverCommercial(t, router, testCloudCommercialToken, valid, http.StatusOK)
	var ack commercialAck
	require.NoError(t, json.Unmarshal(recorded.Body.Bytes(), &ack))
	require.Equal(t, "recorded", ack.Delivery)
	require.Equal(t, "applied", ack.Application)
	require.Equal(t, int64(1), ack.Revision)
	require.Equal(t, "enabled", ack.Scopes.OwnedCollections)

	replayed := deliverCommercial(t, router, testCloudCommercialToken, valid, http.StatusOK)
	require.NoError(t, json.Unmarshal(replayed.Body.Bytes(), &ack))
	require.Equal(t, "replay", ack.Delivery)
	require.Equal(t, int64(1), ack.Revision)

	// A higher revision replaces both scopes; an unknown mandatory owned limit
	// closes only the owned scope and reports partial application.
	partial := strings.Replace(
		snapshotBody(testCloudInstanceID, subject, 2, 3, now.Add(-time.Minute), now.Add(30*time.Minute)),
		`"attachmentBytes": 3221225472`, `"attachmentBytes": 3221225472, "exampleLabels": 20`, 1)
	response := deliverCommercial(t, router, testCloudCommercialToken, partial, http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &ack))
	require.Equal(t, "recorded", ack.Delivery)
	require.Equal(t, "partiallyApplied", ack.Application)
	require.Equal(t, "unsupported", ack.Scopes.OwnedCollections)
	require.Equal(t, "enabled", ack.Scopes.PersonalCapabilities)
	require.Equal(t, int64(2), ack.Revision)

	// Same revision with different content conflicts and leaves revision 2.
	conflict := strings.Replace(partial, `"collectionSlots": 3`, `"collectionSlots": 4`, 1)
	conflictResponse := deliverCommercial(t, router, testCloudCommercialToken, conflict, http.StatusConflict)
	var errorBody struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(conflictResponse.Body.Bytes(), &errorBody))
	require.Equal(t, "revisionConflict", errorBody.Code)

	stale := deliverCommercial(t, router, testCloudCommercialToken, valid, http.StatusOK)
	require.NoError(t, json.Unmarshal(stale.Body.Bytes(), &ack))
	require.Equal(t, "stale", ack.Delivery)
	require.Equal(t, int64(2), ack.Revision, "a stale response reports the recorded revision")
	require.Equal(t, "unsupported", ack.Scopes.OwnedCollections)

	// The exact retry of the recorded revision still replays after a newer
	// delivery was rejected, and the record is unchanged.
	retried := deliverCommercial(t, router, testCloudCommercialToken, partial, http.StatusOK)
	require.NoError(t, json.Unmarshal(retried.Body.Bytes(), &ack))
	require.Equal(t, "replay", ack.Delivery)
	require.Equal(t, int64(2), ack.Revision)

	// Unknown mandatory restrictions and unknown statuses close only the
	// affected scope; the other scope is still applied.
	restrictedSubject := uuid.NewString()
	restricted := strings.Replace(
		snapshotBody(testCloudInstanceID, restrictedSubject, 1, 1, now.Add(-time.Minute), now.Add(30*time.Minute)),
		`"requiredRestrictions": {},
			"collectionSlots"`,
		`"requiredRestrictions": {"exampleMandatory": true},
			"collectionSlots"`, 1)
	response = deliverCommercial(t, router, testCloudCommercialToken, restricted, http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &ack))
	require.Equal(t, "partiallyApplied", ack.Application)
	require.Equal(t, "unsupported", ack.Scopes.OwnedCollections)
	require.Equal(t, "enabled", ack.Scopes.PersonalCapabilities)

	unknownStatus := strings.Replace(
		snapshotBody(testCloudInstanceID, restrictedSubject, 2, 1, now.Add(-time.Minute), now.Add(30*time.Minute)),
		`"status": "enabled",
			"features": [],
			"requiredRestrictions": {},
			"collectionSlots"`,
		`"status": "paused",
			"features": [],
			"requiredRestrictions": {},
			"collectionSlots"`, 1)
	response = deliverCommercial(t, router, testCloudCommercialToken, unknownStatus, http.StatusOK)
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &ack))
	require.Equal(t, "recorded", ack.Delivery)
	require.Equal(t, int64(2), ack.Revision)
	require.Equal(t, "partiallyApplied", ack.Application)
	require.Equal(t, "unsupported", ack.Scopes.OwnedCollections)
}

func TestCloudCollectionCreationFollowsSnapshot(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	now := time.Now().UTC().Truncate(time.Second)

	createHostedCollectionHTTP(t, router, session.Raw, "Before snapshot", http.StatusForbidden)

	valid := snapshotBody(testCloudInstanceID, subject, 1, 1, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, valid, http.StatusOK)

	collection := createHostedCollectionHTTP(t, router, session.Raw, "First household", http.StatusCreated)
	createHostedCollectionHTTP(t, router, session.Raw, "Beyond slots", http.StatusForbidden)

	// Ordinary access is open while the owner's scope is fresh.
	entityRequest := func(token string, collectionID uuid.UUID, status int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://pilot.example.test/api/v1/entities", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Tenant", collectionID.String())
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, w.Body.String())
	}
	entityRequest(session.Raw, collection, http.StatusOK)

	// A signed-in owner with no snapshot cannot create a collection.
	other, otherSubject := newHostedProfile(t, a)
	otherToken := loginHosted(t, a, other)
	createHostedCollectionHTTP(t, router, otherToken, "No snapshot", http.StatusForbidden)
	grantCommercialRight(t, a, otherSubject, 1, 1, true)
	otherCollection := createHostedCollectionHTTP(t, router, otherToken, "Other household", http.StatusCreated)
	entityRequest(otherToken, otherCollection, http.StatusOK)

	// Expiry closes ordinary access and creation for this owner only. A
	// snapshot delivered after its expiry is still recorded but grants nothing.
	expired := snapshotBody(testCloudInstanceID, subject, 2, 2, now.Add(-2*time.Hour), now.Add(-time.Hour))
	deliverCommercial(t, router, testCloudCommercialToken, expired, http.StatusOK)
	entityRequest(session.Raw, collection, http.StatusForbidden)
	createHostedCollectionHTTP(t, router, session.Raw, "After expiry", http.StatusForbidden)
	entityRequest(otherToken, otherCollection, http.StatusOK)

	// Retrying the same expired revision does not extend the interval.
	deliverCommercial(t, router, testCloudCommercialToken, expired, http.StatusOK)
	entityRequest(session.Raw, collection, http.StatusForbidden)

	// A fresh higher revision reopens ordinary access, and the existing
	// collection occupies a place again.
	fresh := snapshotBody(testCloudInstanceID, subject, 3, 1, now.Add(-time.Minute), now.Add(30*time.Minute))
	deliverCommercial(t, router, testCloudCommercialToken, fresh, http.StatusOK)
	entityRequest(session.Raw, collection, http.StatusOK)
	createHostedCollectionHTTP(t, router, session.Raw, "No place", http.StatusForbidden)
}

func TestCloudSnapshotDeliveredBeforeFirstSignIn(t *testing.T) {
	a, router, _ := newCloudTestApp(t)
	subject := uuid.NewString()
	now := time.Now().UTC().Truncate(time.Second)
	deliverCommercial(t, router, testCloudCommercialToken,
		snapshotBody(testCloudInstanceID, subject, 1, 2, now.Add(-time.Minute), now.Add(30*time.Minute)), http.StatusOK)

	_, err := a.repos.Users.GetOneOIDC(context.Background(), testCloudIssuer, subject)
	require.True(t, ent.IsNotFound(err), "delivery before first sign-in must not create a profile")

	user, err := a.repos.Users.CreateHostedProfile(context.Background(), "Early Owner", uuid.NewString()+"@example.test", testCloudIssuer, subject)
	require.NoError(t, err)
	token := loginHosted(t, a, user)
	collection := createHostedCollectionHTTP(t, router, token, "First sign-in", http.StatusCreated)
	require.NotEqual(t, uuid.Nil, collection)

	// A delivery for another identity does not change this owner's rights.
	otherSubject := uuid.NewString()
	disabled := strings.Replace(
		snapshotBody(testCloudInstanceID, otherSubject, 1, 1, now.Add(-time.Minute), now.Add(30*time.Minute)),
		`"status": "enabled",
			"features": [],
			"requiredRestrictions": {},
			"collectionSlots"`,
		`"status": "disabled",
			"features": [],
			"requiredRestrictions": {},
			"collectionSlots"`, 1)
	deliverCommercial(t, router, testCloudCommercialToken, disabled, http.StatusOK)
	createHostedCollectionHTTP(t, router, token, "Second household", http.StatusCreated)
}

func TestSelfHostedCollectionCreationRemainsAutonomous(t *testing.T) {
	a, _, session := newCloudTestApp(t)
	a.conf.Cloud.Enabled = false
	router := newRouterForTest(a)
	createHostedCollectionHTTP(t, router, session.Raw, "Self-hosted", http.StatusCreated)
}
