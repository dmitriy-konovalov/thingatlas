package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

const mcpBatchPath = "/api/internal/mcp/v1/entities/batch"

type mcpBatchFixture struct {
	a        *app
	public   http.Handler
	internal http.Handler
	session  string
	profile  repo.UserOut
	subject  string
	alpha    uuid.UUID
	beta     uuid.UUID
	writeKey createdAppKey
	readKey  createdAppKey
	clock    *testClock
}

func newMCPBatchFixture(t *testing.T) *mcpBatchFixture {
	t.Helper()
	a, public, session := newCloudTestApp(t)
	internal := newMCPInternalForTest(a, public)
	profile, err := a.services.User.GetSelf(context.Background(), session.Raw)
	require.NoError(t, err)
	subject := hostedIdentityFor(t, a, profile.ID)
	grantMCPRights(t, a, subject, 1)
	alpha := createHostedCollectionHTTP(t, public, session.Raw, "MCP batch alpha", http.StatusCreated)
	beta := createHostedCollectionHTTP(t, public, session.Raw, "MCP batch beta", http.StatusCreated)
	clock := newTestClock()
	newAppKeyStatus(t, a, clock, time.Minute)
	writeKey := createAppKey(t, public, session.Raw,
		fmt.Sprintf(`{"name":"Batch write","collections":[{"collectionId":%q,"access":"write"}]}`, alpha),
		http.StatusCreated)
	readKey := createAppKey(t, public, session.Raw,
		fmt.Sprintf(`{"name":"Batch read","collections":[{"collectionId":%q,"access":"read"}]}`, alpha),
		http.StatusCreated)
	return &mcpBatchFixture{
		a: a, public: public, internal: internal, session: session.Raw,
		profile: profile, subject: subject, alpha: alpha, beta: beta,
		writeKey: writeKey, readKey: readKey, clock: clock,
	}
}

func seedBatchTag(t *testing.T, f *mcpBatchFixture, gid uuid.UUID, name string, parent ...uuid.UUID) repo.TagOut {
	t.Helper()
	create := repo.TagCreate{Name: name}
	if len(parent) > 0 {
		create.ParentID = parent[0]
	}
	tag, err := f.a.repos.Tags.Create(context.Background(), gid, create)
	require.NoError(t, err)
	return tag
}

func seedBatchEntity(t *testing.T, f *mcpBatchFixture, gid uuid.UUID, name, manufacturer, description, notes string, archived bool, entityTypeID uuid.UUID, parentID uuid.UUID, tagIDs ...uuid.UUID) repo.EntityOut {
	t.Helper()
	e, err := f.a.repos.Entities.Create(context.Background(), gid, repo.EntityCreate{
		Name:         name,
		Description:  description,
		Manufacturer: manufacturer,
		EntityTypeID: entityTypeID,
		ParentID:     parentID,
		TagIDs:       tagIDs,
	})
	require.NoError(t, err)
	patch := repo.EntityPatch{}
	if notes != "" {
		patch.Notes = &notes
	}
	if archived {
		value := true
		patch.Archived = &value
	}
	if patch.Notes != nil || patch.Archived != nil {
		require.NoError(t, f.a.repos.Entities.Patch(context.Background(), gid, e.ID, patch))
	}
	return e
}

func seedBatchBulkEntities(t *testing.T, f *mcpBatchFixture, gid uuid.UUID, count int, namePrefix string) {
	t.Helper()
	ctx := context.Background()
	et, err := f.a.repos.EntityTypes.GetDefault(ctx, gid, false)
	require.NoError(t, err)
	builders := make([]*ent.EntityCreate, 0, count)
	for i := 0; i < count; i++ {
		builders = append(builders, f.a.db.Entity.Create().
			SetName(fmt.Sprintf("%s %04d", namePrefix, i)).
			SetManufacturer("Bulk Old").
			SetGroupID(gid).
			SetEntityTypeID(et.ID))
	}
	_, err = f.a.db.Entity.CreateBulk(builders...).Save(ctx)
	require.NoError(t, err)
}

func batchJSON(t *testing.T, request repo.EntityBatchRequest) string {
	t.Helper()
	raw, err := json.Marshal(request)
	require.NoError(t, err)
	return string(raw)
}

func decodeBatchResult(t *testing.T, body []byte) repo.EntityBatchResult {
	t.Helper()
	var result repo.EntityBatchResult
	require.NoError(t, json.Unmarshal(body, &result))
	return result
}

func mcpBatchCall(t *testing.T, f *mcpBatchFixture, token, body string, status int) []byte {
	t.Helper()
	response := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, token, uuid.Nil, testCloudMCPChannelToken, body, status)
	return response.Body.Bytes()
}

func tagIDSet(out repo.EntityOut) map[uuid.UUID]bool {
	result := make(map[uuid.UUID]bool, len(out.Tags))
	for _, tag := range out.Tags {
		result[tag.ID] = true
	}
	return result
}

func getBatchEntity(t *testing.T, f *mcpBatchFixture, gid, id uuid.UUID) repo.EntityOut {
	t.Helper()
	out, err := f.a.repos.Entities.GetOneByGroup(context.Background(), gid, id)
	require.NoError(t, err)
	return out
}

func TestCloudMCPBatchEntitiesByIDsAppliesAtomicallyAndReplays(t *testing.T) {
	f := newMCPBatchFixture(t)
	red := seedBatchTag(t, f, f.alpha, "Batch Red")
	blue := seedBatchTag(t, f, f.alpha, "Batch Blue")
	green := seedBatchTag(t, f, f.alpha, "Batch Green")

	one := seedBatchEntity(t, f, f.alpha, "One", "Old Maker", "desc one", "notes one", false, uuid.Nil, uuid.Nil, red.ID, blue.ID)
	two := seedBatchEntity(t, f, f.alpha, "Two", "Old Maker", "desc two", "notes two", true, uuid.Nil, uuid.Nil, blue.ID)
	three := seedBatchEntity(t, f, f.alpha, "Three", "Acme", "desc three", "notes three", true, uuid.Nil, uuid.Nil, blue.ID, green.ID)

	commandID := uuid.New()
	request := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    commandID,
		EntityIDs:    []uuid.UUID{one.ID, two.ID, three.ID},
		Patch: repo.EntityBatchPatch{
			Manufacturer: ptrString("Acme"),
			Archived:     ptrBool(true),
			Tags:         &repo.EntityBatchTagOps{Add: []uuid.UUID{green.ID}, Remove: []uuid.UUID{red.ID}},
		},
	}
	body := batchJSON(t, request)
	result := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, body, http.StatusOK))
	assert.False(t, result.Preview)
	assert.Equal(t, 3, result.Matched)
	assert.Equal(t, 2, result.Changed)
	assert.Equal(t, 1, result.Unchanged)

	gotOne := getBatchEntity(t, f, f.alpha, one.ID)
	assert.Equal(t, "Acme", gotOne.Manufacturer)
	assert.True(t, gotOne.Archived)
	assert.Equal(t, "desc one", gotOne.Description)
	assert.Equal(t, "notes one", gotOne.Notes)
	assert.Equal(t, map[uuid.UUID]bool{blue.ID: true, green.ID: true}, tagIDSet(gotOne))

	gotTwo := getBatchEntity(t, f, f.alpha, two.ID)
	assert.Equal(t, "Acme", gotTwo.Manufacturer)
	assert.True(t, gotTwo.Archived)
	assert.Equal(t, "desc two", gotTwo.Description)
	assert.Equal(t, "notes two", gotTwo.Notes)
	assert.Equal(t, map[uuid.UUID]bool{blue.ID: true, green.ID: true}, tagIDSet(gotTwo))

	gotThree := getBatchEntity(t, f, f.alpha, three.ID)
	assert.Equal(t, "Acme", gotThree.Manufacturer)
	assert.True(t, gotThree.Archived)
	assert.Equal(t, map[uuid.UUID]bool{blue.ID: true, green.ID: true}, tagIDSet(gotThree))

	// An exact replay returns the recorded result and does not repeat the
	// write. A later independent edit stays intact after the replay.
	later := "Changed Later"
	require.NoError(t, f.a.repos.Entities.Patch(context.Background(), f.alpha, one.ID, repo.EntityPatch{Manufacturer: &later}))
	replayed := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, body, http.StatusOK))
	assert.Equal(t, result, replayed)
	assert.Equal(t, "Changed Later", getBatchEntity(t, f, f.alpha, one.ID).Manufacturer)

	// Changed content with the same identifier is a conflict and writes
	// nothing.
	conflict := request
	conflict.Patch.Manufacturer = ptrString("Other Maker")
	conflictResponse := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, conflict), http.StatusConflict)
	assert.Equal(t, "command_conflict", responseCode(t, conflictResponse))
	assert.Equal(t, "Changed Later", getBatchEntity(t, f, f.alpha, one.ID).Manufacturer)
	assert.Equal(t, map[uuid.UUID]bool{blue.ID: true, green.ID: true}, tagIDSet(getBatchEntity(t, f, f.alpha, one.ID)))

	// A new command identifier runs the same content again: the later edit is
	// applied back to the requested value while the other two items stay
	// unchanged.
	repeat := request
	repeat.CommandID = uuid.New()
	repeatResult := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, repeat), http.StatusOK))
	assert.Equal(t, 3, repeatResult.Matched)
	assert.Equal(t, 1, repeatResult.Changed)
	assert.Equal(t, 2, repeatResult.Unchanged)
	assert.Equal(t, "Acme", getBatchEntity(t, f, f.alpha, one.ID).Manufacturer)

	// Current collection access is rechecked on replay: an owned-collections
	// scope that no longer permits the collection refuses the recorded result.
	now := time.Now().UTC()
	recordMCPCommercialSnapshot(t, f.a, f.subject, 2,
		repo.CommercialDisabled, repo.CommercialEnabled, []string{"mcp"},
		now.Add(-time.Minute), now.Add(time.Hour), now)
	lostAccess := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, repeat), http.StatusForbidden)
	assert.Equal(t, "app_key_forbidden", responseCode(t, lostAccess))
	recordMCPCommercialSnapshot(t, f.a, f.subject, 3,
		repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
		now.Add(-time.Minute), now.Add(time.Hour), now)

	// A revoked key cannot recover the recorded result either.
	cloudJSONRequest(t, f.public, http.MethodDelete, "/api/v1/users/self/app-keys/"+f.writeKey.ID.String(), f.session, uuid.Nil, "", http.StatusNoContent)
	revoked := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, repeat), http.StatusUnauthorized)
	assert.Equal(t, "invalid_app_key", responseCode(t, revoked))
}

func TestCloudMCPBatchEntitiesRefusalsAreAtomicAndIsolated(t *testing.T) {
	f := newMCPBatchFixture(t)
	alphaTag := seedBatchTag(t, f, f.alpha, "Alpha Tag")
	betaTag := seedBatchTag(t, f, f.beta, "Beta Secret Tag")
	alphaEntity := seedBatchEntity(t, f, f.alpha, "Alpha Batch Item", "Alpha Old", "alpha desc", "alpha notes", false, uuid.Nil, uuid.Nil, alphaTag.ID)
	betaEntity := seedBatchEntity(t, f, f.beta, "Beta Secret Item", "Beta Old", "beta desc", "beta notes", false, uuid.Nil, uuid.Nil, betaTag.ID)

	checkUnchanged := func() {
		t.Helper()
		got := getBatchEntity(t, f, f.alpha, alphaEntity.ID)
		assert.Equal(t, "Alpha Old", got.Manufacturer)
		assert.False(t, got.Archived)
		assert.Equal(t, "alpha desc", got.Description)
		assert.Equal(t, map[uuid.UUID]bool{alphaTag.ID: true}, tagIDSet(got))
	}

	// One invalid/foreign entity ID rolls back the whole batch and does not
	// reveal foreign collection data.
	invalidIDBody := batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{alphaEntity.ID, betaEntity.ID},
		Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Changed")},
	})
	invalidID := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, invalidIDBody, http.StatusNotFound)
	assert.Equal(t, "not_found", responseCode(t, invalidID))
	assert.NotContains(t, invalidID.Body.String(), "Beta Secret Item")
	checkUnchanged()

	missingIDBody := batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{alphaEntity.ID, uuid.New()},
		Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Changed")},
	})
	missing := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, missingIDBody, http.StatusNotFound)
	assert.Equal(t, "not_found", responseCode(t, missing))
	checkUnchanged()

	// A tag from another collection is refused before any write.
	foreignTagBody := batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{alphaEntity.ID},
		Patch:        repo.EntityBatchPatch{Tags: &repo.EntityBatchTagOps{Add: []uuid.UUID{betaTag.ID}}},
	})
	foreignTag := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, foreignTagBody, http.StatusNotFound)
	assert.Equal(t, "not_found", responseCode(t, foreignTag))
	assert.NotContains(t, foreignTag.Body.String(), "Beta Secret Tag")
	checkUnchanged()

	// A read-only App key cannot run a batch write.
	readOnlyBody := batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{alphaEntity.ID},
		Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Changed")},
	})
	readOnly := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.readKey.Token, uuid.Nil, testCloudMCPChannelToken, readOnlyBody, http.StatusForbidden)
	assert.Equal(t, "app_key_forbidden", responseCode(t, readOnly))
	checkUnchanged()

	// A collection outside the key's permission set does not reveal its data.
	foreignCollectionBody := batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.beta,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{betaEntity.ID},
		Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Changed")},
	})
	foreignCollection := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, foreignCollectionBody, http.StatusForbidden)
	assert.Equal(t, "app_key_forbidden", responseCode(t, foreignCollection))
	assert.NotContains(t, foreignCollection.Body.String(), "Beta Secret Item")
	unchangedBeta := getBatchEntity(t, f, f.beta, betaEntity.ID)
	assert.Equal(t, "Beta Old", unchangedBeta.Manufacturer)

	// A closed restore write gate refuses the batch before any write.
	require.NoError(t, f.a.services.Restore.Start(context.Background(), "mcp-batch-restore", time.Now().UTC().Add(-time.Hour)))
	now := time.Now().UTC()
	recordMCPCommercialSnapshot(t, f.a, f.subject, 2,
		repo.CommercialEnabled, repo.CommercialEnabled, []string{"mcp"},
		now.Add(-time.Minute), now.Add(time.Hour), now)
	restoredProfile, err := f.a.repos.Users.GetOneID(context.Background(), f.profile.ID)
	require.NoError(t, err)
	restoredSession := loginHosted(t, f.a, restoredProfile)
	restoreReadKey := createAppKey(t, f.public, restoredSession,
		fmt.Sprintf(`{"name":"Batch restore read","collections":[{"collectionId":%q,"access":"read"}]}`, f.alpha),
		http.StatusCreated)
	restoreKey := createAppKey(t, f.public, restoredSession,
		fmt.Sprintf(`{"name":"Batch restore write","collections":[{"collectionId":%q,"access":"write"}]}`, f.alpha),
		http.StatusCreated)
	restoreBody := batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{alphaEntity.ID},
		Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Changed")},
	})
	readDuringRestore := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, restoreReadKey.Token, uuid.Nil, testCloudMCPChannelToken, restoreBody, http.StatusForbidden)
	assert.Equal(t, "app_key_forbidden", responseCode(t, readDuringRestore))
	closed := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, restoreKey.Token, uuid.Nil, testCloudMCPChannelToken, restoreBody, http.StatusServiceUnavailable)
	assert.Equal(t, "restore_writes_closed", responseCode(t, closed))
	checkUnchanged()
}

func TestCloudMCPBatchEntitiesValidation(t *testing.T) {
	f := newMCPBatchFixture(t)
	entity := seedBatchEntity(t, f, f.alpha, "Validated Item", "Maker", "", "", false, uuid.Nil, uuid.Nil)
	tag := seedBatchTag(t, f, f.alpha, "Validated Tag")
	command := uuid.New()
	patch := repo.EntityBatchPatch{Manufacturer: ptrString("Changed")}

	invalidBodies := []string{
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"patch":{"manufacturer":"Changed"}}`, f.alpha, command),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"entityIds":[%q],"filter":{"q":"x"},"patch":{"manufacturer":"Changed"}}`, f.alpha, command, entity.ID),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"entityIds":[],"patch":{"manufacturer":"Changed"}}`, f.alpha, command),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"entityIds":[%q],"patch":{}}`, f.alpha, command, entity.ID),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"entityIds":[%q],"patch":{"tags":{"add":[%q],"remove":[%q]}}}`, f.alpha, command, entity.ID, tag.ID, tag.ID),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"filter":{},"patch":{"manufacturer":"Changed"}}`, f.alpha, command),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"filter":{"includeArchived":true},"patch":{"manufacturer":"Changed"}}`, f.alpha, command),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"filter":{"q":"   "},"patch":{"manufacturer":"Changed"}}`, f.alpha, command),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"filter":{"q":"\"\""},"patch":{"manufacturer":"Changed"}}`, f.alpha, command),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"filter":{"tagIds":[%q],"matchAllTags":true,"negateTags":true},"patch":{"manufacturer":"Changed"}}`, f.alpha, command, tag.ID),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"entityIds":[%q],"patch":{"manufacturer":"Changed"},"unexpected":true}`, f.alpha, command, entity.ID),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"entityIds":[%q],"patch":{"manufacturer":"Changed"}}`, f.alpha, command, strings.ToUpper(entity.ID.String())),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"entityIds":[%q],"patch":{"manufacturer":"Changed"}}`, f.alpha, command, strings.ReplaceAll(entity.ID.String(), "-", "")),
		fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"entityIds":[%q],"patch":{"manufacturer":"Changed"}}`, strings.ReplaceAll(f.alpha.String(), "-", ""), command, entity.ID),
		fmt.Sprintf(`{"collectionId":%q,"entityIds":[%q],"patch":{"manufacturer":"Changed"}}`, f.alpha, entity.ID),
		fmt.Sprintf(`{"commandId":%q,"entityIds":[%q],"patch":{"manufacturer":"Changed"}}`, command, entity.ID),
	}
	for i, body := range invalidBodies {
		response := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, body, http.StatusBadRequest)
		assert.Equal(t, "invalid_params", responseCode(t, response), "case %d", i)
	}

	// The private request body has an explicit 1 MiB ceiling.
	hugeBody := fmt.Sprintf(`{"collectionId":%q,"commandId":%q,"entityIds":[%q],"patch":{"manufacturer":%q}}`,
		f.alpha, uuid.New(), entity.ID, strings.Repeat("x", 1<<20))
	huge := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, hugeBody, http.StatusRequestEntityTooLarge)
	assert.Equal(t, "payload_too_large", responseCode(t, huge))

	// Field validation reuses the partial PATCH card rules and leaves items
	// untouched.
	tooLong := strings.Repeat("x", 256)
	validationBody := batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{entity.ID},
		Patch:        repo.EntityBatchPatch{Manufacturer: &tooLong},
	})
	validation := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, validationBody, http.StatusUnprocessableEntity)
	assert.Equal(t, "validation_failed", responseCode(t, validation))
	assert.Equal(t, "Maker", getBatchEntity(t, f, f.alpha, entity.ID).Manufacturer)

	// Public listeners never expose the private batch endpoint.
	publicResponse := mcpTestRequest(t, f.public, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken,
		batchJSON(t, repo.EntityBatchRequest{CollectionID: f.alpha, CommandID: command, EntityIDs: []uuid.UUID{entity.ID}, Patch: patch}),
		http.StatusNotFound)
	_ = publicResponse
}

func TestCloudMCPBatchEntitiesFilterPreviewAndHardLimit(t *testing.T) {
	f := newMCPBatchFixture(t)
	parentTag := seedBatchTag(t, f, f.alpha, "Batch Parent")
	childTag := seedBatchTag(t, f, f.alpha, "Batch Child", parentTag.ID)
	extraTag := seedBatchTag(t, f, f.alpha, "Batch Extra")
	greenTag := seedBatchTag(t, f, f.alpha, "Batch Green Filter")
	gadgetType, err := f.a.repos.EntityTypes.Create(context.Background(), f.alpha, repo.EntityTypeCreate{Name: "Batch Gadget"})
	require.NoError(t, err)
	roomOne, err := f.a.repos.Entities.CreateContainer(context.Background(), f.alpha, repo.EntityCreate{Name: "Camera Room One"})
	require.NoError(t, err)
	roomTwo, err := f.a.repos.Entities.CreateContainer(context.Background(), f.alpha, repo.EntityCreate{Name: "Room Two"})
	require.NoError(t, err)
	locationNamedCamera, err := f.a.repos.Entities.CreateContainer(context.Background(), f.alpha, repo.EntityCreate{Name: "Camera Cabinet"})
	require.NoError(t, err)

	gadgetOne := seedBatchEntity(t, f, f.alpha, "Camera Alpha", "Old", "d1", "n1", false, gadgetType.ID, roomOne.ID, childTag.ID, extraTag.ID)
	itemOtherType := seedBatchEntity(t, f, f.alpha, "Camera Item Type", "Old", "d2", "n2", false, uuid.Nil, roomOne.ID, childTag.ID)
	archivedGadget := seedBatchEntity(t, f, f.alpha, "Camera Archived", "Old", "d3", "n3", true, gadgetType.ID, roomOne.ID, childTag.ID)
	otherRoomGadget := seedBatchEntity(t, f, f.alpha, "Camera Other Room", "Old", "d4", "n4", false, gadgetType.ID, roomTwo.ID, childTag.ID)

	// Nested location semantics follow the core effective-location predicate:
	// an item under another item matches only through its explicit location
	// override, not by walking item ancestors to a location.
	nestedWithOverride, err := f.a.repos.Entities.Create(context.Background(), f.alpha, repo.EntityCreate{
		Name: "Camera Nested Override", Manufacturer: "Old", ParentID: gadgetOne.ID, LocationID: roomTwo.ID,
	})
	require.NoError(t, err)
	nestedInherited := seedBatchEntity(t, f, f.alpha, "Camera Nested Inherited", "Old", "d6", "n6", false, uuid.Nil, gadgetOne.ID, childTag.ID)

	filter := &repo.EntityBatchFilter{
		Q:               "Camera",
		EntityTypeIDs:   []uuid.UUID{gadgetType.ID},
		LocationIDs:     []uuid.UUID{roomOne.ID},
		TagIDs:          []uuid.UUID{parentTag.ID},
		IncludeArchived: true,
	}

	// The default excludes archived items while still expanding descendant
	// tags and selecting only non-location items of the chosen type.
	defaultPreviewFilter := *filter
	defaultPreviewFilter.IncludeArchived = false
	defaultPreview := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		Preview:      true,
		Filter:       &defaultPreviewFilter,
		Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Preview Only")},
	}), http.StatusOK))
	assert.True(t, defaultPreview.Preview)
	assert.Equal(t, 1, defaultPreview.Matched)
	require.Len(t, defaultPreview.EntityIDs, 1)
	assert.Equal(t, gadgetOne.ID, defaultPreview.EntityIDs[0])

	locationOverridePreview := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		Preview:      true,
		Filter: &repo.EntityBatchFilter{
			Q:           "Camera",
			LocationIDs: []uuid.UUID{roomTwo.ID},
		},
		Patch: repo.EntityBatchPatch{Manufacturer: ptrString("Preview Only")},
	}), http.StatusOK))
	assert.Equal(t, 2, locationOverridePreview.Matched)
	assert.ElementsMatch(t, []uuid.UUID{otherRoomGadget.ID, nestedWithOverride.ID}, locationOverridePreview.EntityIDs)
	assert.NotContains(t, locationOverridePreview.EntityIDs, nestedInherited.ID)

	matchAllPreview := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		Preview:      true,
		Filter: &repo.EntityBatchFilter{
			Q:               "Camera",
			EntityTypeIDs:   []uuid.UUID{gadgetType.ID},
			LocationIDs:     []uuid.UUID{roomOne.ID},
			TagIDs:          []uuid.UUID{parentTag.ID, extraTag.ID},
			MatchAllTags:    true,
			IncludeArchived: true,
		},
		Patch: repo.EntityBatchPatch{Manufacturer: ptrString("Preview Only")},
	}), http.StatusOK))
	assert.Equal(t, 1, matchAllPreview.Matched)
	assert.Equal(t, []uuid.UUID{gadgetOne.ID}, matchAllPreview.EntityIDs)

	negatePreview := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		Preview:      true,
		Filter: &repo.EntityBatchFilter{
			Q:               "Camera",
			EntityTypeIDs:   []uuid.UUID{gadgetType.ID},
			LocationIDs:     []uuid.UUID{roomOne.ID},
			TagIDs:          []uuid.UUID{extraTag.ID},
			NegateTags:      true,
			IncludeArchived: true,
		},
		Patch: repo.EntityBatchPatch{Manufacturer: ptrString("Preview Only")},
	}), http.StatusOK))
	assert.Equal(t, 1, negatePreview.Matched)
	assert.Equal(t, []uuid.UUID{archivedGadget.ID}, negatePreview.EntityIDs)

	command := uuid.New()
	request := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    command,
		Filter:       filter,
		Patch: repo.EntityBatchPatch{
			Manufacturer: ptrString("Filtered"),
			Archived:     ptrBool(false),
			Tags:         &repo.EntityBatchTagOps{Add: []uuid.UUID{greenTag.ID}},
		},
	}
	result := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, request), http.StatusOK))
	assert.False(t, result.Preview)
	assert.Equal(t, 2, result.Matched)
	assert.Equal(t, 2, result.Changed)
	assert.Equal(t, 0, result.Unchanged)

	for _, id := range []uuid.UUID{gadgetOne.ID, archivedGadget.ID} {
		got := getBatchEntity(t, f, f.alpha, id)
		assert.Equal(t, "Filtered", got.Manufacturer)
		assert.False(t, got.Archived)
		expectedTags := map[uuid.UUID]bool{childTag.ID: true, greenTag.ID: true}
		if id == gadgetOne.ID {
			expectedTags[extraTag.ID] = true
		}
		assert.Equal(t, expectedTags, tagIDSet(got))
	}
	assert.Equal(t, "Old", getBatchEntity(t, f, f.alpha, itemOtherType.ID).Manufacturer)
	assert.Equal(t, "Old", getBatchEntity(t, f, f.alpha, otherRoomGadget.ID).Manufacturer)
	assert.Equal(t, "Camera Cabinet", getBatchEntity(t, f, f.alpha, locationNamedCamera.ID).Name)
	assert.Equal(t, "Old", getBatchEntity(t, f, f.alpha, nestedWithOverride.ID).Manufacturer)
	assert.Equal(t, "Old", getBatchEntity(t, f, f.alpha, nestedInherited.ID).Manufacturer)

	// A preview freezes the exact set. A later matching entity is not added
	// when the previewed command is applied.
	previewCommand := uuid.New()
	previewPatch := repo.EntityBatchPatch{Manufacturer: ptrString("Preview Applied")}
	previewRequest := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    previewCommand,
		Preview:      true,
		Filter:       filter,
		Patch:        previewPatch,
	}
	preview := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, previewRequest), http.StatusOK))
	assert.True(t, preview.Preview)
	assert.False(t, preview.ConfirmationRequired)
	assert.Equal(t, 2, preview.Matched)
	require.Len(t, preview.EntityIDs, 2)

	newMatch := seedBatchEntity(t, f, f.alpha, "Camera New Match", "Old", "d5", "n5", false, gadgetType.ID, roomOne.ID, childTag.ID)
	// An unrelated concurrent edit between preview and apply is preserved.
	concurrentDescription := "Edited after preview"
	require.NoError(t, f.a.repos.Entities.Patch(context.Background(), f.alpha, gadgetOne.ID, repo.EntityPatch{Description: &concurrentDescription}))
	previewRequest.Preview = false
	applied := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, previewRequest), http.StatusOK))
	assert.False(t, applied.Preview)
	assert.Equal(t, 2, applied.Matched)
	assert.Equal(t, 2, applied.Changed)
	assert.Equal(t, "Preview Applied", getBatchEntity(t, f, f.alpha, gadgetOne.ID).Manufacturer)
	assert.Equal(t, concurrentDescription, getBatchEntity(t, f, f.alpha, gadgetOne.ID).Description)
	assert.Equal(t, "Preview Applied", getBatchEntity(t, f, f.alpha, archivedGadget.ID).Manufacturer)
	assert.Equal(t, "Old", getBatchEntity(t, f, f.alpha, newMatch.ID).Manufacturer)

	// A filter above the hard ceiling is refused without truncation, and a
	// filter above the confirmation threshold needs a preview first.
	limitFixture := newMCPBatchFixture(t)
	seedBatchBulkEntities(t, limitFixture, limitFixture.alpha, 101, "Bulk Confirm")
	confirmFilter := &repo.EntityBatchFilter{Q: "Bulk Confirm"}
	confirmRequest := repo.EntityBatchRequest{
		CollectionID: limitFixture.alpha,
		CommandID:    uuid.New(),
		Filter:       confirmFilter,
		Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Bulk New")},
	}
	confirmRequired := mcpTestRequest(t, limitFixture.internal, http.MethodPost, mcpBatchPath, limitFixture.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, confirmRequest), http.StatusConflict)
	assert.Equal(t, "batch_confirmation_required", responseCode(t, confirmRequired))
	assertBulkManufacturer(t, limitFixture, 101, "Bulk Old")

	previewConfirm := confirmRequest
	previewConfirm.Preview = true
	previewResult := decodeBatchResult(t, mcpBatchCall(t, limitFixture, limitFixture.writeKey.Token, batchJSON(t, previewConfirm), http.StatusOK))
	assert.True(t, previewResult.ConfirmationRequired)
	assert.Equal(t, 101, previewResult.Matched)
	require.Len(t, previewResult.EntityIDs, 101)
	previewConfirm.Preview = false
	appliedConfirm := decodeBatchResult(t, mcpBatchCall(t, limitFixture, limitFixture.writeKey.Token, batchJSON(t, previewConfirm), http.StatusOK))
	assert.Equal(t, 101, appliedConfirm.Matched)
	assert.Equal(t, 101, appliedConfirm.Changed)
	assertBulkManufacturer(t, limitFixture, 101, "Bulk New")

	hardFixture := newMCPBatchFixture(t)
	seedBatchBulkEntities(t, hardFixture, hardFixture.alpha, repo.EntityBatchMaxEntities+1, "Bulk Too Large")
	hardFilter := &repo.EntityBatchFilter{Q: "Bulk Too Large"}
	hardPreview := mcpTestRequest(t, hardFixture.internal, http.MethodPost, mcpBatchPath, hardFixture.writeKey.Token, uuid.Nil, testCloudMCPChannelToken,
		batchJSON(t, repo.EntityBatchRequest{
			CollectionID: hardFixture.alpha,
			CommandID:    uuid.New(),
			Preview:      true,
			Filter:       hardFilter,
			Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Bulk New")},
		}), http.StatusUnprocessableEntity)
	assert.Equal(t, "batch_too_large", responseCode(t, hardPreview))

	tooManyIDs := make([]uuid.UUID, repo.EntityBatchMaxEntities+1)
	for i := range tooManyIDs {
		tooManyIDs[i] = uuid.New()
	}
	hardIDs := mcpTestRequest(t, hardFixture.internal, http.MethodPost, mcpBatchPath, hardFixture.writeKey.Token, uuid.Nil, testCloudMCPChannelToken,
		batchJSON(t, repo.EntityBatchRequest{
			CollectionID: hardFixture.alpha,
			CommandID:    uuid.New(),
			EntityIDs:    tooManyIDs,
			Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Bulk New")},
		}), http.StatusUnprocessableEntity)
	assert.Equal(t, "batch_too_large", responseCode(t, hardIDs))
	assertBulkManufacturer(t, hardFixture, repo.EntityBatchMaxEntities+1, "Bulk Old")
}

func assertBulkManufacturer(t *testing.T, f *mcpBatchFixture, count int, expected string) {
	t.Helper()
	n, err := f.a.db.Entity.Query().Where(entity.ManufacturerEQ(expected)).Count(context.Background())
	require.NoError(t, err)
	require.Equal(t, count, n)
}

type failingResponseWriter struct {
	header http.Header
}

func (w *failingResponseWriter) Header() http.Header { return w.header }
func (w *failingResponseWriter) WriteHeader(int)     {}
func (w *failingResponseWriter) Write([]byte) (int, error) {
	return 0, fmt.Errorf("connection reset after commit")
}

func TestCloudMCPBatchEntitiesResponseLossAfterCommitReplays(t *testing.T) {
	f := newMCPBatchFixture(t)
	entity := seedBatchEntity(t, f, f.alpha, "Lost Response Item", "Old", "", "", false, uuid.Nil, uuid.Nil)
	body := batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{entity.ID},
		Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Committed")},
	})

	request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+mcpBatchPath, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+f.writeKey.Token)
	request.Header.Set("X-ThingAtlas-MCP-Channel-Token", testCloudMCPChannelToken)
	f.internal.ServeHTTP(&failingResponseWriter{header: make(http.Header)}, request)
	assert.Equal(t, "Committed", getBatchEntity(t, f, f.alpha, entity.ID).Manufacturer)

	// The mutation already committed even though the response was lost. An
	// unrelated later edit stays intact and the replay returns the recorded
	// result without repeating the write.
	require.NoError(t, f.a.repos.Entities.Patch(context.Background(), f.alpha, entity.ID, repo.EntityPatch{Description: ptrString("Later edit")}))
	replayed := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, body, http.StatusOK))
	assert.Equal(t, 1, replayed.Matched)
	assert.Equal(t, 1, replayed.Changed)
	assert.Equal(t, "Committed", getBatchEntity(t, f, f.alpha, entity.ID).Manufacturer)
	assert.Equal(t, "Later edit", getBatchEntity(t, f, f.alpha, entity.ID).Description)
}

func TestCloudMCPBatchEntitiesConcurrentReplay(t *testing.T) {
	f := newMCPBatchFixture(t)
	tag := seedBatchTag(t, f, f.alpha, "Concurrent Tag")
	one := seedBatchEntity(t, f, f.alpha, "Concurrent One", "Old", "", "", false, uuid.Nil, uuid.Nil, tag.ID)
	two := seedBatchEntity(t, f, f.alpha, "Concurrent Two", "Old", "", "", false, uuid.Nil, uuid.Nil, tag.ID)
	body := batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{one.ID, two.ID},
		Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Concurrent New")},
	})

	type outcome struct {
		status int
		body   []byte
	}
	outcomes := make([]outcome, 2)
	var wg sync.WaitGroup
	for i := range outcomes {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			request := httptest.NewRequest(http.MethodPost, "https://pilot.example.test"+mcpBatchPath, strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+f.writeKey.Token)
			request.Header.Set("X-ThingAtlas-MCP-Channel-Token", testCloudMCPChannelToken)
			response := httptest.NewRecorder()
			f.internal.ServeHTTP(response, request)
			outcomes[index] = outcome{status: response.Code, body: response.Body.Bytes()}
		}(i)
	}
	wg.Wait()
	for i, got := range outcomes {
		require.Equal(t, http.StatusOK, got.status, "call %d: %s", i, string(got.body))
		result := decodeBatchResult(t, got.body)
		assert.Equal(t, 2, result.Matched)
		assert.Equal(t, 2, result.Changed)
	}
	assert.Equal(t, "Concurrent New", getBatchEntity(t, f, f.alpha, one.ID).Manufacturer)
	assert.Equal(t, "Concurrent New", getBatchEntity(t, f, f.alpha, two.ID).Manufacturer)
}

func ptrString(value string) *string { return &value }
func ptrBool(value bool) *bool       { return &value }
