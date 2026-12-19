package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func TestCloudMCPEntityPatchPartialScalarFieldsPreserveOthers(t *testing.T) {
	a, public, session := newCloudTestApp(t)
	internal := newMCPInternalForTest(a, public)
	ctx := context.Background()

	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantMCPRights(t, a, subject, 1)
	collection := createHostedCollectionHTTP(t, public, session.Raw, "MCP patch household", http.StatusCreated)
	clock := newTestClock()
	newAppKeyStatus(t, a, clock, time.Minute)
	key := createAppKey(t, public, session.Raw,
		fmt.Sprintf(`{"name":"Patch","collections":[{"collectionId":%q,"access":"write"}]}`, collection),
		http.StatusCreated)

	firstTagResponse := cloudJSONRequest(t, public, http.MethodPost, "/api/v1/tags", session.Raw, collection,
		`{"name":"Electronics"}`, http.StatusCreated)
	var firstTag struct{ ID uuid.UUID }
	require.NoError(t, json.Unmarshal(firstTagResponse.Body.Bytes(), &firstTag))
	require.NotEqual(t, uuid.Nil, firstTag.ID)

	created := cloudJSONRequest(t, public, http.MethodPost, "/api/v1/entities", session.Raw, collection,
		fmt.Sprintf(`{"name":"Camera","description":"Body text","notes":"Note text","manufacturer":"Maker","quantity":2,"tagIds":[%q]}`,
			firstTag.ID),
		http.StatusCreated)
	var entity struct{ ID uuid.UUID }
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &entity))
	path := "/api/v1/entities/" + entity.ID.String()

	// Seed archived through the full PUT so the partial PATCH below has a
	// complete starting card to preserve.
	cloudJSONRequest(t, public, http.MethodPut, path, session.Raw, collection,
		fmt.Sprintf(`{"name":"Camera","description":"Body text","notes":"Note text","manufacturer":"Maker","quantity":2,"archived":true,"tagIds":[%q]}`,
			firstTag.ID),
		http.StatusOK)
	uploadUsageAttachment(t, public, session.Raw, collection, entity.ID, "manual.txt", "payload", http.StatusCreated)

	// A partial PATCH that only names the entity changes only that field.
	nameOnly := mcpTestRequest(t, internal, http.MethodPatch, path, key.Token, collection, testCloudMCPChannelToken,
		`{"name":"Camera Pro"}`, http.StatusOK)
	var out repoEntityPatchOut
	require.NoError(t, json.Unmarshal(nameOnly.Body.Bytes(), &out))
	assert.Equal(t, "Camera Pro", out.Name)
	assert.Equal(t, "Body text", out.Description)
	assert.Equal(t, "Note text", out.Notes)
	assert.Equal(t, "Maker", out.Manufacturer)
	assert.InDelta(t, 2, out.Quantity, 0.000001)
	assert.True(t, out.Archived)
	require.Len(t, out.Tags, 1)
	assert.Equal(t, firstTag.ID, out.Tags[0].ID)
	require.Len(t, out.Attachments, 1)

	// Non-empty optional strings replace the current value while omitted
	// fields remain untouched.
	updated := mcpTestRequest(t, internal, http.MethodPatch, path, key.Token, collection, testCloudMCPChannelToken,
		`{"description":"Updated body","notes":"Updated note","manufacturer":"New Maker"}`, http.StatusOK)
	require.NoError(t, json.Unmarshal(updated.Body.Bytes(), &out))
	assert.Equal(t, "Camera Pro", out.Name)
	assert.Equal(t, "Updated body", out.Description)
	assert.Equal(t, "Updated note", out.Notes)
	assert.Equal(t, "New Maker", out.Manufacturer)
	assert.True(t, out.Archived)
	assert.InDelta(t, 2, out.Quantity, 0.000001)
	require.Len(t, out.Tags, 1)
	assert.Equal(t, firstTag.ID, out.Tags[0].ID)
	require.Len(t, out.Attachments, 1)

	// Empty optional strings clear those fields; false applies to archived.
	cleared := mcpTestRequest(t, internal, http.MethodPatch, path, key.Token, collection, testCloudMCPChannelToken,
		`{"description":"","notes":"","manufacturer":"","archived":false}`, http.StatusOK)
	require.NoError(t, json.Unmarshal(cleared.Body.Bytes(), &out))
	assert.Equal(t, "Camera Pro", out.Name)
	assert.Empty(t, out.Description)
	assert.Empty(t, out.Notes)
	assert.Empty(t, out.Manufacturer)
	assert.False(t, out.Archived)
	assert.InDelta(t, 2, out.Quantity, 0.000001)
	require.Len(t, out.Tags, 1)
	assert.Equal(t, firstTag.ID, out.Tags[0].ID)
	require.Len(t, out.Attachments, 1)

	// Legacy arguments keep their semantics: quantity 0 is valid and tagIds
	// replaces the whole tag set, including clearing it with [].
	secondTagResponse := cloudJSONRequest(t, public, http.MethodPost, "/api/v1/tags", session.Raw, collection,
		`{"name":"Optics"}`, http.StatusCreated)
	var secondTag struct{ ID uuid.UUID }
	require.NoError(t, json.Unmarshal(secondTagResponse.Body.Bytes(), &secondTag))
	require.NotEqual(t, uuid.Nil, secondTag.ID)

	legacy := mcpTestRequest(t, internal, http.MethodPatch, path, key.Token, collection, testCloudMCPChannelToken,
		fmt.Sprintf(`{"quantity":0,"tagIds":[%q]}`, secondTag.ID), http.StatusOK)
	require.NoError(t, json.Unmarshal(legacy.Body.Bytes(), &out))
	assert.InDelta(t, 0, out.Quantity, 0.000001)
	require.Len(t, out.Tags, 1)
	assert.Equal(t, secondTag.ID, out.Tags[0].ID)
	assert.Equal(t, "Camera Pro", out.Name)
	require.Len(t, out.Attachments, 1)

	clearedTags := mcpTestRequest(t, internal, http.MethodPatch, path, key.Token, collection, testCloudMCPChannelToken,
		`{"tagIds":[]}`, http.StatusOK)
	require.NoError(t, json.Unmarshal(clearedTags.Body.Bytes(), &out))
	assert.Empty(t, out.Tags)
	assert.InDelta(t, 0, out.Quantity, 0.000001)

	// Invalid values are refused with the stable validation code and leave the
	// card untouched.
	for _, body := range []string{`{"name":""}`, fmt.Sprintf(`{"description":%q}`, strings.Repeat("x", 1001))} {
		invalid := mcpTestRequest(t, internal, http.MethodPatch, path, key.Token, collection, testCloudMCPChannelToken,
			body, http.StatusUnprocessableEntity)
		assert.Equal(t, "validation_failed", responseCode(t, invalid))
	}
	afterInvalid := mcpTestRequest(t, internal, http.MethodGet, path, key.Token, collection, testCloudMCPChannelToken,
		"", http.StatusOK)
	require.NoError(t, json.Unmarshal(afterInvalid.Body.Bytes(), &out))
	assert.Equal(t, "Camera Pro", out.Name)
	assert.Empty(t, out.Tags)
	assert.InDelta(t, 0, out.Quantity, 0.000001)

	// The existing PUT remains a full replacement and does not disturb
	// attachments.
	replaced := cloudJSONRequest(t, public, http.MethodPut, path, session.Raw, collection,
		`{"name":"Replaced","description":"New body"}`, http.StatusOK)
	var putOut repoEntityPatchOut
	require.NoError(t, json.Unmarshal(replaced.Body.Bytes(), &putOut))
	assert.Equal(t, "Replaced", putOut.Name)
	assert.Equal(t, "New body", putOut.Description)
	assert.Empty(t, putOut.Notes)
	assert.Empty(t, putOut.Manufacturer)
	assert.False(t, putOut.Archived)
	assert.InDelta(t, 0, putOut.Quantity, 0.000001)
	assert.Empty(t, putOut.Tags)
	require.Len(t, putOut.Attachments, 1)
}

func TestCloudMCPEntityPatchRefusals(t *testing.T) {
	a, public, session := newCloudTestApp(t)
	internal := newMCPInternalForTest(a, public)
	ctx := context.Background()

	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantMCPRights(t, a, subject, 1)
	alpha := createHostedCollectionHTTP(t, public, session.Raw, "MCP patch alpha", http.StatusCreated)
	beta := createHostedCollectionHTTP(t, public, session.Raw, "MCP patch beta", http.StatusCreated)
	clock := newTestClock()
	newAppKeyStatus(t, a, clock, time.Minute)

	writeKey := createAppKey(t, public, session.Raw,
		fmt.Sprintf(`{"name":"Patch write","collections":[{"collectionId":%q,"access":"write"}]}`, alpha),
		http.StatusCreated)
	readKey := createAppKey(t, public, session.Raw,
		fmt.Sprintf(`{"name":"Patch read","collections":[{"collectionId":%q,"access":"read"}]}`, alpha),
		http.StatusCreated)

	alphaEntity := createUsageEntityHTTP(t, public, session.Raw, alpha, "Alpha Camera", http.StatusCreated)
	betaEntity := createUsageEntityHTTP(t, public, session.Raw, beta, "Beta Camera", http.StatusCreated)
	alphaPath := "/api/v1/entities/" + alphaEntity.String()
	betaPath := "/api/v1/entities/" + betaEntity.String()

	readOnly := mcpTestRequest(t, internal, http.MethodPatch, alphaPath, readKey.Token, alpha, testCloudMCPChannelToken,
		`{"name":"Denied"}`, http.StatusForbidden)
	assert.Equal(t, "app_key_forbidden", responseCode(t, readOnly))

	foreign := mcpTestRequest(t, internal, http.MethodPatch, betaPath, writeKey.Token, alpha, testCloudMCPChannelToken,
		`{"name":"Cross collection"}`, http.StatusNotFound)
	assert.Equal(t, "not_found", responseCode(t, foreign))
	unchangedBeta, err := a.repos.Entities.GetOneByGroup(ctx, beta, betaEntity)
	require.NoError(t, err)
	assert.Equal(t, "Beta Camera", unchangedBeta.Name)

	require.NoError(t, a.services.Restore.Start(ctx, "mcp-patch-restore", time.Now().UTC().Add(-time.Hour)))
	// Restore preparation ends sessions and App keys; sign in again and deliver
	// a snapshot after the restore floor so the new key can reach the write gate.
	now := time.Now().UTC()
	recordMCPCommercialSnapshot(t, a, subject, 2,
		repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
		now.Add(-time.Minute), now.Add(time.Hour), now)
	restoredProfile, err := a.repos.Users.GetOneID(ctx, profile.ID)
	require.NoError(t, err)
	restoredSession := loginHosted(t, a, restoredProfile)
	restoreWriteKey := createAppKey(t, public, restoredSession,
		fmt.Sprintf(`{"name":"Patch restore write","collections":[{"collectionId":%q,"access":"write"}]}`, alpha),
		http.StatusCreated)
	closed := mcpTestRequest(t, internal, http.MethodPatch, alphaPath, restoreWriteKey.Token, alpha, testCloudMCPChannelToken,
		`{"name":"Blocked"}`, http.StatusServiceUnavailable)
	assert.Equal(t, "restore_writes_closed", responseCode(t, closed))
	unchangedAlpha, err := a.repos.Entities.GetOneByGroup(ctx, alpha, alphaEntity)
	require.NoError(t, err)
	assert.Equal(t, "Alpha Camera", unchangedAlpha.Name)
}

type repoEntityPatchOut struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	Notes        string    `json:"notes"`
	Manufacturer string    `json:"manufacturer"`
	Quantity     float64   `json:"quantity"`
	Archived     bool      `json:"archived"`
	Tags         []struct {
		ID uuid.UUID `json:"id"`
	} `json:"tags"`
	Attachments []struct {
		ID uuid.UUID `json:"id"`
	} `json:"attachments"`
}
