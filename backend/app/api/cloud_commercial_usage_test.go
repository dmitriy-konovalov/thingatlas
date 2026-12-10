package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func commercialUsageRequest(
	t *testing.T,
	router http.Handler,
	method, path, token string,
	collection uuid.UUID,
	body string,
	status int,
) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "https://pilot.example.test"+path, bytes.NewReader([]byte(body)))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if collection != uuid.Nil {
		r.Header.Set("X-Tenant", collection.String())
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	require.Equal(t, status, w.Code, "%s %s: %s", method, path, w.Body.String())
	return w
}

func createUsageEntityHTTP(t *testing.T, router http.Handler, token string, collection uuid.UUID, name string, status int) uuid.UUID {
	t.Helper()
	response := commercialUsageRequest(t, router, http.MethodPost, "/api/v1/entities", token, collection,
		fmt.Sprintf(`{"name":%q}`, name), status)
	if status != http.StatusCreated {
		return uuid.Nil
	}
	var created struct{ ID uuid.UUID }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
	require.NotEqual(t, uuid.Nil, created.ID)
	return created.ID
}

func uploadUsageAttachment(t *testing.T, router http.Handler, token string, collection, item uuid.UUID, name, content string, status int) *httptest.ResponseRecorder {
	t.Helper()
	return uploadUsageAttachmentTyped(t, router, token, collection, item, name, content, "", status)
}

func uploadUsageAttachmentTyped(
	t *testing.T,
	router http.Handler,
	token string,
	collection, item uuid.UUID,
	name, content, attachmentType string,
	status int,
) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", name)
	require.NoError(t, err)
	_, err = part.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, form.WriteField("name", name))
	if attachmentType != "" {
		require.NoError(t, form.WriteField("type", attachmentType))
	}
	require.NoError(t, form.Close())

	r := httptest.NewRequest(http.MethodPost, "https://pilot.example.test/api/v1/entities/"+item.String()+"/attachments", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("X-Tenant", collection.String())
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	require.Equal(t, status, w.Code, w.Body.String())
	return w
}

func attachmentIDFromResponse(t *testing.T, response *httptest.ResponseRecorder) uuid.UUID {
	t.Helper()
	var item struct {
		Attachments []struct{ ID uuid.UUID }
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &item))
	require.Len(t, item.Attachments, 1)
	return item.Attachments[0].ID
}

func TestCloudOwnerItemLimitAppliesAcrossCollectionsAndSurvivesDowngrade(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)

	grantCommercialRightWithLimits(t, a, subject, 1, 2, 3, 1<<30, true)
	first := createHostedCollectionHTTP(t, router, session.Raw, "First household", http.StatusCreated)
	second := createHostedCollectionHTTP(t, router, session.Raw, "Second household", http.StatusCreated)

	source := createUsageEntityHTTP(t, router, session.Raw, first, "first item", http.StatusCreated)
	secondItem := createUsageEntityHTTP(t, router, session.Raw, second, "second item", http.StatusCreated)
	thirdItem := createUsageEntityHTTP(t, router, session.Raw, first, "third item", http.StatusCreated)
	createUsageEntityHTTP(t, router, session.Raw, second, "overflow item", http.StatusForbidden)

	// Copying a saved item is growth too.
	commercialUsageRequest(t, router, http.MethodPost,
		"/api/v1/entities/"+source.String()+"/duplicate", session.Raw, first,
		`{"copyAttachments":false}`, http.StatusForbidden)

	// A guest writes against the collection owner's allowance.
	guest, err := a.repos.Users.CreateHostedProfile(context.Background(), "Guest",
		uuid.NewString()+"@example.test", testCloudIssuer, uuid.NewString())
	require.NoError(t, err)
	_, err = a.db.UserGroup.Create().SetUserID(guest.ID).SetGroupID(first).SetRole(usergroup.RoleUser).Save(context.Background())
	require.NoError(t, err)
	guestToken := loginHosted(t, a, guest)
	createUsageEntityHTTP(t, router, guestToken, first, "guest item", http.StatusForbidden)

	// Converting a location into an item is growth and is refused as well.
	typesResponse := commercialUsageRequest(t, router, http.MethodGet, "/api/v1/entity-types", session.Raw, first, "", http.StatusOK)
	var types []struct {
		ID         uuid.UUID `json:"id"`
		IsLocation bool      `json:"isLocation"`
	}
	require.NoError(t, json.Unmarshal(typesResponse.Body.Bytes(), &types))
	var itemType, locationType uuid.UUID
	for _, candidate := range types {
		if candidate.IsLocation {
			locationType = candidate.ID
		} else if itemType == uuid.Nil {
			itemType = candidate.ID
		}
	}
	require.NotEqual(t, uuid.Nil, itemType)
	require.NotEqual(t, uuid.Nil, locationType)
	location := commercialUsageRequest(t, router, http.MethodPost, "/api/v1/entities", session.Raw, first,
		fmt.Sprintf(`{"name":"Shelf","entityTypeId":%q}`, locationType), http.StatusCreated)
	var locationBody struct{ ID uuid.UUID }
	require.NoError(t, json.Unmarshal(location.Body.Bytes(), &locationBody))
	converted := fmt.Sprintf(`{"name":"Shelf","entityTypeId":%q}`, itemType)
	commercialUsageRequest(t, router, http.MethodPut, "/api/v1/entities/"+locationBody.ID.String(),
		session.Raw, first, converted, http.StatusForbidden)
	commercialUsageRequest(t, router, http.MethodPatch, "/api/v1/entities/"+locationBody.ID.String(),
		session.Raw, first, fmt.Sprintf(`{"entityTypeId":%q}`, itemType), http.StatusForbidden)

	// A downgrade keeps the data and the collection while blocking growth.
	grantCommercialRightWithLimits(t, a, subject, 2, 2, 1, 1<<30, true)
	commercialUsageRequest(t, router, http.MethodGet, "/api/v1/entities/"+source.String(), session.Raw, first, "", http.StatusOK)
	commercialUsageRequest(t, router, http.MethodGet, "/api/v1/entities", session.Raw, first, "", http.StatusOK)
	createUsageEntityHTTP(t, router, session.Raw, second, "blocked by downgrade", http.StatusForbidden)

	// Allowed work continues while over the limit.
	export := commercialUsageRequest(t, router, http.MethodPost, "/api/v1/group/exports", session.Raw, first, "", http.StatusAccepted)
	require.NotEmpty(t, export.Body.String())

	// Deleting frees item places until usage is below the new limit.
	commercialUsageRequest(t, router, http.MethodDelete, "/api/v1/entities/"+source.String(), session.Raw, first, "", http.StatusNoContent)
	createUsageEntityHTTP(t, router, session.Raw, second, "still at limit", http.StatusForbidden)
	commercialUsageRequest(t, router, http.MethodDelete, "/api/v1/entities/"+secondItem.String(), session.Raw, second, "", http.StatusNoContent)
	createUsageEntityHTTP(t, router, session.Raw, second, "still at one", http.StatusForbidden)
	commercialUsageRequest(t, router, http.MethodDelete, "/api/v1/entities/"+thirdItem.String(), session.Raw, first, "", http.StatusNoContent)
	createUsageEntityHTTP(t, router, session.Raw, second, "after freeing", http.StatusCreated)
}

func TestCloudOwnerAttachmentLimitAppliesAcrossCollectionsAndSurvivesDowngrade(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)

	grantCommercialRightWithLimits(t, a, subject, 1, 2, 100, 12, true)
	first := createHostedCollectionHTTP(t, router, session.Raw, "First household", http.StatusCreated)
	second := createHostedCollectionHTTP(t, router, session.Raw, "Second household", http.StatusCreated)
	firstItem := createUsageEntityHTTP(t, router, session.Raw, first, "first item", http.StatusCreated)
	secondItem := createUsageEntityHTTP(t, router, session.Raw, second, "second item", http.StatusCreated)

	// A preview row is server-derived; a client cannot label an original as one
	// to keep it out of the commercial counter.
	uploadUsageAttachmentTyped(t, router, session.Raw, first, firstItem, "fake-thumb.webp", "thumb", "thumbnail", http.StatusUnprocessableEntity)
	firstState := commercialUsageRequest(t, router, http.MethodGet, "/api/v1/entities/"+firstItem.String(), session.Raw, first, "", http.StatusOK)
	var firstItemBody struct {
		Attachments []struct{ ID uuid.UUID }
	}
	require.NoError(t, json.Unmarshal(firstState.Body.Bytes(), &firstItemBody))
	require.Empty(t, firstItemBody.Attachments)

	firstUpload := uploadUsageAttachment(t, router, session.Raw, first, firstItem, "first.txt", "123456", http.StatusCreated)
	firstAttachment := attachmentIDFromResponse(t, firstUpload)
	commercialUsageRequest(t, router, http.MethodPut,
		"/api/v1/entities/"+firstItem.String()+"/attachments/"+firstAttachment.String(),
		session.Raw, first, `{"type":"thumbnail","title":"first.txt"}`, http.StatusUnprocessableEntity)

	// The same content in another collection counts again, exactly reaching
	// the combined twelve-byte allowance.
	secondUpload := uploadUsageAttachment(t, router, session.Raw, second, secondItem, "second.txt", "123456", http.StatusCreated)
	secondAttachment := attachmentIDFromResponse(t, secondUpload)
	uploadUsageAttachment(t, router, session.Raw, second, secondItem, "third.txt", "x", http.StatusForbidden)

	// A downgrade keeps the stored originals and blocks replacement growth.
	grantCommercialRightWithLimits(t, a, subject, 2, 2, 100, 7, true)
	uploadUsageAttachment(t, router, session.Raw, second, secondItem, "overflow.txt", "x", http.StatusForbidden)

	// Reads, exports and deletes continue while over the allowance.
	commercialUsageRequest(t, router, http.MethodGet,
		"/api/v1/entities/"+secondItem.String()+"/attachments/"+secondAttachment.String(),
		session.Raw, second, "", http.StatusOK)
	commercialUsageRequest(t, router, http.MethodPost, "/api/v1/group/exports", session.Raw, second, "", http.StatusAccepted)
	commercialUsageRequest(t, router, http.MethodDelete,
		"/api/v1/entities/"+secondItem.String()+"/attachments/"+secondAttachment.String(),
		session.Raw, second, "", http.StatusNoContent)

	uploadUsageAttachment(t, router, session.Raw, second, secondItem, "freed.txt", "z", http.StatusCreated)
}

func fetchCommercialUsageSummary(t *testing.T, router http.Handler, token string, collection uuid.UUID) repo.CommercialUsageSummary {
	t.Helper()
	response := commercialUsageRequest(t, router, http.MethodGet,
		"/api/v1/users/self/commercial-usage", token, collection, "", http.StatusOK)
	var body struct {
		Item repo.CommercialUsageSummary `json:"item"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body.Item
}

func TestCloudCommercialUsageSummaryIsOwnerWide(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)

	grantCommercialRightWithLimits(t, a, subject, 1, 3, 5, 12, true)
	first := createHostedCollectionHTTP(t, router, session.Raw, "First household", http.StatusCreated)
	second := createHostedCollectionHTTP(t, router, session.Raw, "Second household", http.StatusCreated)
	firstItem := createUsageEntityHTTP(t, router, session.Raw, first, "first item", http.StatusCreated)
	secondItem := createUsageEntityHTTP(t, router, session.Raw, second, "second item", http.StatusCreated)
	uploadUsageAttachment(t, router, session.Raw, first, firstItem, "first.txt", "123456", http.StatusCreated)
	uploadUsageAttachment(t, router, session.Raw, second, secondItem, "second.txt", "123456", http.StatusCreated)

	// The summary needs no selected collection and is the same whichever
	// collection the session currently has selected.
	ownerUsage := fetchCommercialUsageSummary(t, router, session.Raw, uuid.Nil)
	require.True(t, ownerUsage.LimitsActive)
	require.Equal(t, int64(2), ownerUsage.CollectionPlaces.Used)
	require.Equal(t, int64(2), ownerUsage.Items.Used)
	require.Equal(t, int64(12), ownerUsage.AttachmentBytes.Used)
	require.Equal(t, int64(3), *ownerUsage.CollectionPlaces.Limit)
	require.Equal(t, int64(5), *ownerUsage.Items.Limit)
	require.Equal(t, int64(12), *ownerUsage.AttachmentBytes.Limit)
	require.Equal(t, ownerUsage, fetchCommercialUsageSummary(t, router, session.Raw, first))

	// A member of the owner's collection sees only their own (empty) usage,
	// not the owner's limits or counters, even while selecting that collection.
	guest, err := a.repos.Users.CreateHostedProfile(context.Background(), "Guest",
		uuid.NewString()+"@example.test", testCloudIssuer, uuid.NewString())
	require.NoError(t, err)
	_, err = a.db.UserGroup.Create().SetUserID(guest.ID).SetGroupID(first).SetRole(usergroup.RoleUser).Save(context.Background())
	require.NoError(t, err)
	guestUsage := fetchCommercialUsageSummary(t, router, loginHosted(t, a, guest), first)
	require.False(t, guestUsage.LimitsActive)
	require.Zero(t, guestUsage.CollectionPlaces.Used)
	require.Zero(t, guestUsage.Items.Used)
	require.Zero(t, guestUsage.AttachmentBytes.Used)
	require.Nil(t, guestUsage.CollectionPlaces.Limit)
	require.Nil(t, guestUsage.Items.Limit)
	require.Nil(t, guestUsage.AttachmentBytes.Limit)

	// Without current rights the profile still shows actual usage, not stale
	// limits or invented zeroes.
	grantCommercialRightWithLimits(t, a, subject, 2, 3, 5, 12, false)
	inactive := fetchCommercialUsageSummary(t, router, session.Raw, uuid.Nil)
	require.False(t, inactive.LimitsActive)
	require.Equal(t, int64(2), inactive.CollectionPlaces.Used)
	require.Equal(t, int64(2), inactive.Items.Used)
	require.Equal(t, int64(12), inactive.AttachmentBytes.Used)
	require.Nil(t, inactive.CollectionPlaces.Limit)
	require.Nil(t, inactive.Items.Limit)
	require.Nil(t, inactive.AttachmentBytes.Limit)

	// A real zero limit is active and keeps the factual counters visible.
	grantCommercialRightWithLimits(t, a, subject, 3, 0, 0, 0, true)
	zero := fetchCommercialUsageSummary(t, router, session.Raw, uuid.Nil)
	require.True(t, zero.LimitsActive)
	require.Equal(t, int64(0), *zero.CollectionPlaces.Limit)
	require.Equal(t, int64(0), *zero.Items.Limit)
	require.Equal(t, int64(0), *zero.AttachmentBytes.Limit)
	require.Equal(t, int64(2), zero.CollectionPlaces.Used)
	require.Equal(t, int64(2), zero.Items.Used)
	require.Equal(t, int64(12), zero.AttachmentBytes.Used)
}

// TestCloudCommercialUsageSummaryReportsGuests covers the owner-wide guest
// counter and its limit states. Membership is inserted directly because
// acceptance and its allowance are covered by the invitation tests; the
// summary must count the same distinct people independent of the selected
// collection.
func TestCloudCommercialUsageSummaryReportsGuests(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)

	guestLimit := int64(3)
	grantCommercialRightWithGuests(t, a, subject, 1, 2, &guestLimit, true)
	first := createHostedCollectionHTTP(t, router, session.Raw, "First household", http.StatusCreated)
	second := createHostedCollectionHTTP(t, router, session.Raw, "Second household", http.StatusCreated)

	alice, err := a.repos.Users.CreateHostedProfile(context.Background(), "Alice",
		uuid.NewString()+"@example.test", testCloudIssuer, uuid.NewString())
	require.NoError(t, err)
	bob, err := a.repos.Users.CreateHostedProfile(context.Background(), "Bob",
		uuid.NewString()+"@example.test", testCloudIssuer, uuid.NewString())
	require.NoError(t, err)
	for _, membership := range []struct {
		user  uuid.UUID
		group uuid.UUID
	}{
		{alice.ID, first},
		{alice.ID, second},
		{bob.ID, first},
	} {
		_, err = a.db.UserGroup.Create().
			SetUserID(membership.user).
			SetGroupID(membership.group).
			SetRole(usergroup.RoleUser).
			Save(context.Background())
		require.NoError(t, err)
	}

	ownerUsage := fetchCommercialUsageSummary(t, router, session.Raw, uuid.Nil)
	require.True(t, ownerUsage.LimitsActive)
	require.Equal(t, int64(2), ownerUsage.Guests.Used, "one person in two collections counts once")
	require.NotNil(t, ownerUsage.Guests.Limit)
	require.Equal(t, guestLimit, *ownerUsage.Guests.Limit)
	require.Equal(t, ownerUsage, fetchCommercialUsageSummary(t, router, session.Raw, first))
	require.Equal(t, ownerUsage, fetchCommercialUsageSummary(t, router, session.Raw, second))

	// A member sees their own usage, not the owner's counters or allowance.
	guestUsage := fetchCommercialUsageSummary(t, router, loginHosted(t, a, alice), first)
	require.False(t, guestUsage.LimitsActive)
	require.Zero(t, guestUsage.Guests.Used)
	require.Nil(t, guestUsage.Guests.Limit)

	// Without current rights the factual guest count stays visible and the
	// limit is absent rather than a stale or invented zero.
	grantCommercialRightWithGuests(t, a, subject, 2, 2, &guestLimit, false)
	inactive := fetchCommercialUsageSummary(t, router, session.Raw, uuid.Nil)
	require.False(t, inactive.LimitsActive)
	require.Equal(t, int64(2), inactive.Guests.Used)
	require.Nil(t, inactive.Guests.Limit)

	// Zero is an active quota; over-limit usage is still reported.
	zeroLimit := int64(0)
	grantCommercialRightWithGuests(t, a, subject, 3, 2, &zeroLimit, true)
	zero := fetchCommercialUsageSummary(t, router, session.Raw, uuid.Nil)
	require.True(t, zero.LimitsActive)
	require.Equal(t, int64(2), zero.Guests.Used)
	require.NotNil(t, zero.Guests.Limit)
	require.Equal(t, int64(0), *zero.Guests.Limit)

	// Omitting the optional field means unlimited while the scope is active.
	grantCommercialRightWithGuests(t, a, subject, 4, 2, nil, true)
	unlimited := fetchCommercialUsageSummary(t, router, session.Raw, uuid.Nil)
	require.True(t, unlimited.LimitsActive)
	require.Equal(t, int64(2), unlimited.Guests.Used)
	require.Nil(t, unlimited.Guests.Limit)
}

func TestSelfHostHasNoCommercialUsageEndpoint(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	commercialUsageRequest(t, router, http.MethodGet,
		"/api/v1/users/self/commercial-usage", session.Raw, uuid.Nil, "", http.StatusNotFound)
}

func growthErrorBody(t *testing.T, response *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body.Error, body.Code
}

// TestCloudGrowthErrorsCarryStableCodes verifies the public contract the
// frontend maps to localized messages. The legacy error text must not change,
// and a missing place must stay distinguishable from an unusable scope.
func TestCloudGrowthErrorsCarryStableCodes(t *testing.T) {
	a, router, session := newCloudTestApp(t)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)

	grantCommercialRightWithLimits(t, a, subject, 1, 1, 1, 6, true)
	first := createHostedCollectionHTTP(t, router, session.Raw, "Only household", http.StatusCreated)

	overflowCollection := createHostedCollectionResponse(t, router, session.Raw, "Overflow household", http.StatusForbidden)
	message, code := growthErrorBody(t, overflowCollection)
	require.Equal(t, "no collection place is available for this owner", message)
	require.Equal(t, "collectionSlotLimitReached", code)

	item := createUsageEntityHTTP(t, router, session.Raw, first, "only item", http.StatusCreated)

	overflowItem := commercialUsageRequest(t, router, http.MethodPost, "/api/v1/entities", session.Raw, first,
		`{"name":"overflow item"}`, http.StatusForbidden)
	message, code = growthErrorBody(t, overflowItem)
	require.Equal(t, "commercial usage limit reached", message)
	require.Equal(t, "itemLimitReached", code)

	uploadUsageAttachment(t, router, session.Raw, first, item, "fits.txt", "123456", http.StatusCreated)
	overflowAttachment := uploadUsageAttachment(t, router, session.Raw, first, item, "overflow.txt", "x", http.StatusForbidden)
	message, code = growthErrorBody(t, overflowAttachment)
	require.Equal(t, "commercial usage limit reached", message)
	require.Equal(t, "attachmentLimitReached", code)

	// An expired scope is unavailable for ordinary work rather than exhausted.
	// Ordinary entity routes are blocked by their collection guard before the
	// growth check, so the code below covers hosted collection creation.
	grantCommercialRightWithLimitsAt(t, a, subject, 2, 1, 1, 6, true, time.Now().Add(-2*time.Hour))
	unavailableCollection := createHostedCollectionResponse(t, router, session.Raw, "After expiry", http.StatusForbidden)
	message, code = growthErrorBody(t, unavailableCollection)
	require.Equal(t, "collection is not available for ordinary use", message)
	require.Equal(t, "collectionUnavailable", code)
}
