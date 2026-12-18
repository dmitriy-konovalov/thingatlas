package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
)

func subscriptionBillingResponse(t *testing.T, instanceID, state, periodEnd string) string {
	t.Helper()
	return fmt.Sprintf(`{
		"instanceId": %q,
		"plan": {
			"planId": "11111111-1111-4111-8111-111111111111",
			"planVersionId": "22222222-2222-4222-8222-222222222222",
			"revision": 4,
			"name": "Home",
			"description": "Home plan",
			"priceKopecks": 19900,
			"limits": {"items": 5000, "attachmentBytes": 1073741824, "collectionSlots": 3, "guests": null},
			"trial": false
		},
		"state": %q,
		"currentPeriodEndsAt": %q
	}`, instanceID, state, periodEnd)
}

func TestCloudAppKeySubscriptionReadAndDependencyErrors(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantCommercialRight(t, a, subject, 1, 5, true)
	collection := createHostedCollectionHTTP(t, router, session.Raw, "Household", http.StatusCreated)
	clock := newTestClock()
	newAppKeyStatus(t, a, clock, time.Minute)
	key := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Billing","collections":[{"collectionId":%q,"access":"read"}]}`, collection), http.StatusCreated)

	var mode atomic.Int32
	var gotMethod, gotPath, gotAuth, gotIss, gotSub string
	var extraMember bool
	billing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		extraMember = len(body) != 2
		gotIss, _ = body["iss"].(string)
		gotSub, _ = body["sub"].(string)
		switch mode.Load() {
		case 1:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"subscription_not_found"}`))
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"subscription_unavailable"}`))
		case 3:
			_, _ = w.Write([]byte(subscriptionBillingResponse(t, uuid.NewString(), "active", "2027-01-05T12:00:00.000Z")))
		case 4:
			_, _ = w.Write([]byte(`{`))
		default:
			_, _ = w.Write([]byte(subscriptionBillingResponse(t, testCloudInstanceID, "paused", "2027-01-05T12:00:00.000Z")))
		}
	}))
	t.Cleanup(billing.Close)
	a.services.Subscription = services.NewSubscriptionService(services.SubscriptionSettings{
		URL:        billing.URL + "/api/service/v1/current-subscription",
		Token:      "billing-subscription-token",
		InstanceID: testCloudInstanceID,
	})

	response := cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self/subscription", key.Token, uuid.Nil, "", http.StatusOK)
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/api/service/v1/current-subscription", gotPath)
	assert.Equal(t, "Bearer billing-subscription-token", gotAuth)
	assert.Equal(t, testCloudIssuer, gotIss)
	assert.Equal(t, subject, gotSub)
	assert.False(t, extraMember, "only the exact identity pair is forwarded, never the App key")
	assert.NotContains(t, response.Body.String(), key.Token)
	assert.NotContains(t, response.Body.String(), "instanceId")
	assert.NotContains(t, response.Body.String(), "payment")
	var body struct {
		Item struct {
			Plan struct {
				Name          string `json:"name"`
				Revision      int64  `json:"revision"`
				PriceKopecks  int64  `json:"priceKopecks"`
				PlanVersionID string `json:"planVersionId"`
			} `json:"plan"`
			State               string    `json:"state"`
			CurrentPeriodEndsAt time.Time `json:"currentPeriodEndsAt"`
		} `json:"item"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.Equal(t, "Home", body.Item.Plan.Name)
	assert.Equal(t, int64(4), body.Item.Plan.Revision)
	assert.Equal(t, int64(19900), body.Item.Plan.PriceKopecks)
	assert.Equal(t, "paused", body.Item.State)
	assert.Equal(t, "2027-01-05T12:00:00Z", body.Item.CurrentPeriodEndsAt.UTC().Format(time.RFC3339))

	// Unassigned plan and dependency failures stay distinguishable.
	mode.Store(1)
	unassigned := cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self/subscription", key.Token, uuid.Nil, "", http.StatusNotFound)
	require.Contains(t, unassigned.Body.String(), `"code":"subscription_not_found"`)
	mode.Store(2)
	unavailable := cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self/subscription", key.Token, uuid.Nil, "", http.StatusServiceUnavailable)
	require.Contains(t, unavailable.Body.String(), `"code":"subscription_unavailable"`)
	for _, badMode := range []int32{3, 4} {
		mode.Store(badMode)
		bad := cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self/subscription", key.Token, uuid.Nil, "", http.StatusServiceUnavailable)
		require.Contains(t, bad.Body.String(), `"code":"subscription_unavailable"`)
	}

	// These three account reads remain available when the owner has lost
	// ordinary access to every selected collection.
	mode.Store(0)
	grantCommercialRight(t, a, subject, 2, 5, false)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/entities", key.Token, collection, "", http.StatusForbidden)
	allAfterPause := cloudJSONRequest(t, router, http.MethodGet, "/api/v1/groups/all", key.Token, uuid.Nil, "", http.StatusOK)
	require.NotContains(t, allAfterPause.Body.String(), collection.String(),
		"a collection the owner can no longer use is omitted from /groups/all")
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self", key.Token, uuid.Nil, "", http.StatusOK)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self/commercial-usage", key.Token, uuid.Nil, "", http.StatusOK)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self/subscription", key.Token, uuid.Nil, "", http.StatusOK)
}

func TestCloudSubscriptionUnconfiguredIsUnavailable(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantCommercialRight(t, a, subject, 1, 5, true)
	collection := createHostedCollectionHTTP(t, router, session.Raw, "Household", http.StatusCreated)
	clock := newTestClock()
	newAppKeyStatus(t, a, clock, time.Minute)
	key := createAppKey(t, router, session.Raw,
		fmt.Sprintf(`{"name":"Billing","collections":[{"collectionId":%q,"access":"read"}]}`, collection), http.StatusCreated)

	response := cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self/subscription", key.Token, uuid.Nil, "", http.StatusServiceUnavailable)
	require.Contains(t, response.Body.String(), `"code":"subscription_unavailable"`)
	// A partial configuration leaves the read unavailable via wireHostedClients.
	a.conf.Cloud.SubscriptionURL = "https://billing.example.test/api/service/v1/current-subscription"
	a.conf.Cloud.SubscriptionToken = ""
	a.services.Subscription = nil
	a.wireHostedClients()
	require.Nil(t, a.services.Subscription)
}

func TestSelfHostHasNoSubscriptionEndpoint(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	cloudJSONRequest(t, router, http.MethodGet, "/api/v1/users/self/subscription", session.Raw, uuid.Nil, "", http.StatusNotFound)
}

func TestCloudSubscriptionConfigWiring(t *testing.T) {
	a, _, _ := newCloudTestApp(t)
	a.conf.Cloud.SubscriptionURL = "https://billing.example.test/api/service/v1/current-subscription"
	a.conf.Cloud.SubscriptionToken = "billing-subscription-token-0123456789abcdef"
	a.services.Subscription = nil
	a.wireHostedClients()
	require.NotNil(t, a.services.Subscription)

	a.conf.Cloud.HostedAccountStatusURL = "https://portal.example.test/api/service/v1/hosted-account/status"
	a.conf.Cloud.HostedAccountStatusToken = "hosted-account-status-token-0123456789abcdef"
	a.conf.Cloud.HostedAccountStatusLeaseSeconds = 60
	a.services.AppKeys.AccountStatus = nil
	a.wireHostedClients()
	require.NotNil(t, a.services.AppKeys.AccountStatus)
}
