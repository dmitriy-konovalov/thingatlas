package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

func seedEntityCustomField(t *testing.T, f *mcpBatchFixture, gid, entityID uuid.UUID, set ...repo.EntityFieldSet) {
	t.Helper()
	require.NoError(t, f.a.repos.Entities.Patch(context.Background(), gid, entityID, repo.EntityPatch{
		Fields: &repo.EntityFieldPatchOps{Set: set},
	}))
}

func entityFieldsByName(out repo.EntityOut) map[string]repo.EntityFieldData {
	fields := map[string]repo.EntityFieldData{}
	for _, field := range out.Fields {
		fields[field.Name] = field
	}
	return fields
}

func recordMCPCommercialSnapshotLimit(t *testing.T, f *mcpBatchFixture, revision, itemsLimit int64) {
	t.Helper()
	now := time.Now().UTC()
	_, _, err := f.a.repos.Commercial.RecordCommercialSnapshot(context.Background(), repo.CommercialSnapshot{
		InstanceID:           testCloudInstanceID,
		Issuer:               testCloudIssuer,
		Subject:              f.subject,
		Version:              1,
		Revision:             revision,
		IssuedAt:             now.Add(-time.Minute),
		ExpiresAt:            now.Add(time.Hour),
		ReceivedAt:           now,
		OwnedStatus:          repo.CommercialEnabled,
		PersonalStatus:       repo.CommercialEnabled,
		PersonalFeatures:     []string{"mcp"},
		CollectionSlots:      10,
		ItemsLimit:           itemsLimit,
		AttachmentBytesLimit: 1 << 30,
		CanonicalContent:     fmt.Sprintf("mcp-limit-test|%s|%d|%d", f.subject, revision, itemsLimit),
	})
	require.NoError(t, err)
}

func TestCloudMCPEntityPatchFullCardFieldsAndCustomFields(t *testing.T) {
	f := newMCPBatchFixture(t)
	room, err := f.a.repos.Entities.CreateContainer(context.Background(), f.alpha, repo.EntityCreate{Name: "Patch Room"})
	require.NoError(t, err)
	entity := seedBatchEntity(t, f, f.alpha, "Patch Full Item", "Old Maker", "old desc", "old notes", false, uuid.Nil, uuid.Nil)
	seedEntityCustomField(t, f, f.alpha, entity.ID,
		repo.EntityFieldSet{Name: ptrString("Keep"), Type: "text", TextValue: ptrString("keep me")})

	path := "/api/v1/entities/" + entity.ID.String()
	response := mcpTestRequest(t, f.internal, http.MethodPatch, path, f.writeKey.Token, f.alpha, testCloudMCPChannelToken, fmt.Sprintf(`{
		"name":"Patched Full",
		"description":"new desc",
		"notes":"new notes",
		"manufacturer":"New Maker",
		"modelNumber":"MODEL-77",
		"serialNumber":"SERIAL-88",
		"quantity":0,
		"archived":true,
		"insured":true,
		"lifetimeWarranty":true,
		"warrantyExpires":"2027-02-03",
		"warrantyDetails":"warranty details",
		"purchaseDate":"2025-04-05",
		"purchaseFrom":"Shop",
		"purchasePrice":12.5,
		"soldDate":"2026-05-06",
		"soldTo":"Buyer",
		"soldPrice":22.5,
		"soldNotes":"sold notes",
		"assetId":"000-321",
		"parentId":%q,
		"fields":{
			"set":[
				{"name":"Color","type":"text","textValue":"Blue"},
				{"name":"Count","type":"number","numberValue":0},
				{"name":"Checked","type":"boolean","booleanValue":false}
			]
		}
	}`, room.ID), http.StatusOK)
	var out repo.EntityOut
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &out))
	assert.Equal(t, "Patched Full", out.Name)
	assert.Equal(t, "MODEL-77", out.ModelNumber)
	assert.Equal(t, "SERIAL-88", out.SerialNumber)
	assert.True(t, out.Archived)
	assert.True(t, out.Insured)
	assert.True(t, out.LifetimeWarranty)
	assert.Equal(t, "2027-02-03", out.WarrantyExpires.String())
	assert.Equal(t, "2025-04-05", out.PurchaseDate.String())
	assert.Equal(t, "2026-05-06", out.SoldDate.String())
	assert.Equal(t, "000-321", out.AssetID.String())
	assert.InDelta(t, 0, out.Quantity, 0.0001)
	require.NotNil(t, out.Parent)
	assert.Equal(t, room.ID, out.Parent.ID)
	fields := entityFieldsByName(out)
	assert.Equal(t, "Blue", fields["Color"].TextValue)
	assert.Equal(t, 0, fields["Count"].NumberValue)
	assert.False(t, fields["Checked"].BooleanValue)
	assert.Equal(t, "keep me", fields["Keep"].TextValue)

	// Clear optional strings/dates, remove an addressed field and preserve the rest.
	response = mcpTestRequest(t, f.internal, http.MethodPatch, path, f.writeKey.Token, f.alpha, testCloudMCPChannelToken, `{
		"description":"",
		"notes":"",
		"manufacturer":"",
		"modelNumber":"",
		"serialNumber":"",
		"archived":false,
		"insured":false,
		"lifetimeWarranty":false,
		"warrantyExpires":"",
		"warrantyDetails":"",
		"purchaseDate":"",
		"purchaseFrom":"",
		"purchasePrice":0,
		"soldDate":"",
		"soldTo":"",
		"soldPrice":0,
		"soldNotes":"",
		"assetId":"",
		"fields":{"set":[{"name":"Color","type":"text","textValue":""}],"remove":[{"name":"Count"}]}
	}`, http.StatusOK)
	out = repo.EntityOut{}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &out))
	assert.Empty(t, out.Description)
	assert.Empty(t, out.ModelNumber)
	assert.False(t, out.Archived)
	assert.Empty(t, out.WarrantyExpires.String())
	assert.Empty(t, out.AssetID.String())
	assert.InDelta(t, 0, out.PurchasePrice, 0.0001)
	fields = entityFieldsByName(out)
	assert.Empty(t, fields["Color"].TextValue)
	_, hasCount := fields["Count"]
	assert.False(t, hasCount)
	assert.Equal(t, "keep me", fields["Keep"].TextValue)

	// Wrong field type and ambiguous relations return validation_failed and write nothing.
	invalid := mcpTestRequest(t, f.internal, http.MethodPatch, path, f.writeKey.Token, f.alpha, testCloudMCPChannelToken,
		`{"name":"Should Not Apply","fields":{"set":[{"name":"Color","type":"number","numberValue":1}]}}`, http.StatusUnprocessableEntity)
	assert.Equal(t, "validation_failed", responseCode(t, invalid))
	invalid = mcpTestRequest(t, f.internal, http.MethodPatch, path, f.writeKey.Token, f.alpha, testCloudMCPChannelToken,
		`{"name":"Should Not Apply","clearParent":true,"parentId":`+fmt.Sprintf("%q", room.ID)+`}`, http.StatusUnprocessableEntity)
	assert.Equal(t, "validation_failed", responseCode(t, invalid))
	assert.Equal(t, "Patched Full", getBatchEntity(t, f, f.alpha, entity.ID).Name)
}

func TestCloudMCPBatchEntitiesFullCardEditsByIDsAndFilter(t *testing.T) {
	f := newMCPBatchFixture(t)
	roomOne, err := f.a.repos.Entities.CreateContainer(context.Background(), f.alpha, repo.EntityCreate{Name: "Room One"})
	require.NoError(t, err)
	keepTag := seedBatchTag(t, f, f.alpha, "Keep Tag")
	removeTag := seedBatchTag(t, f, f.alpha, "Remove Tag")
	one := seedBatchEntity(t, f, f.alpha, "Batch Card One", "Old", "desc one", "notes one", false, uuid.Nil, uuid.Nil, keepTag.ID, removeTag.ID)
	two := seedBatchEntity(t, f, f.alpha, "Batch Card Two", "Old", "desc two", "notes two", false, uuid.Nil, uuid.Nil, keepTag.ID, removeTag.ID)
	for _, id := range []uuid.UUID{one.ID, two.ID} {
		seedEntityCustomField(t, f, f.alpha, id,
			repo.EntityFieldSet{Name: ptrString("Keep"), Type: "text", TextValue: ptrString("keep")},
			repo.EntityFieldSet{Name: ptrString("Legacy"), Type: "text", TextValue: ptrString("old")},
		)
	}

	request := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{one.ID, two.ID},
		Patch: repo.EntityBatchPatch{
			Description:      ptrString("batch description"),
			Manufacturer:     ptrString("Batch Maker"),
			ModelNumber:      ptrString("BATCH-MODEL"),
			SerialNumber:     ptrString("BATCH-SERIAL"),
			Archived:         ptrBool(true),
			Insured:          ptrBool(true),
			LifetimeWarranty: ptrBool(true),
			WarrantyExpires:  mustDatePtr("2028-03-04"),
			WarrantyDetails:  ptrString("batch warranty"),
			PurchaseDate:     mustDatePtr("2024-01-02"),
			PurchaseFrom:     ptrString("Batch Shop"),
			PurchasePrice:    ptrFloat(55.5),
			SoldDate:         mustDatePtr("2025-02-03"),
			SoldTo:           ptrString("Batch Buyer"),
			SoldPrice:        ptrFloat(66.5),
			SoldNotes:        ptrString("batch sold notes"),
			Quantity:         ptrFloat(0),
			ParentID:         roomOne.ID,
			Tags:             &repo.EntityBatchTagOps{Add: []uuid.UUID{keepTag.ID}, Remove: []uuid.UUID{removeTag.ID}},
			Fields: &repo.EntityFieldPatchOps{
				Set: []repo.EntityFieldSet{
					{Name: ptrString("Color"), Type: "text", TextValue: ptrString("Green")},
					{Name: ptrString("Counter"), Type: "number", NumberValue: ptrInt(0)},
				},
				Remove: []repo.EntityFieldRemove{{Name: ptrString("Legacy")}},
			},
		},
	}
	result := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, request), http.StatusOK))
	assert.Equal(t, 2, result.Matched)
	assert.Equal(t, 2, result.Changed)
	assert.Equal(t, 0, result.Unchanged)

	for _, id := range []uuid.UUID{one.ID, two.ID} {
		got := getBatchEntity(t, f, f.alpha, id)
		assert.Equal(t, "Batch Maker", got.Manufacturer)
		assert.Equal(t, "batch description", got.Description)
		assert.Equal(t, "BATCH-MODEL", got.ModelNumber)
		assert.Equal(t, "BATCH-SERIAL", got.SerialNumber)
		assert.True(t, got.Archived)
		assert.True(t, got.Insured)
		assert.True(t, got.LifetimeWarranty)
		assert.Equal(t, "2028-03-04", got.WarrantyExpires.String())
		assert.Equal(t, "batch warranty", got.WarrantyDetails)
		assert.Equal(t, "2024-01-02", got.PurchaseDate.String())
		assert.Equal(t, "Batch Shop", got.PurchaseFrom)
		assert.InDelta(t, 55.5, got.PurchasePrice, 0.0001)
		assert.Equal(t, "2025-02-03", got.SoldDate.String())
		assert.Equal(t, "Batch Buyer", got.SoldTo)
		assert.InDelta(t, 66.5, got.SoldPrice, 0.0001)
		assert.Equal(t, "batch sold notes", got.SoldNotes)
		assert.InDelta(t, 0, got.Quantity, 0.0001)
		require.NotNil(t, got.Parent)
		assert.Equal(t, roomOne.ID, got.Parent.ID)
		assert.Equal(t, map[uuid.UUID]bool{keepTag.ID: true}, tagIDSet(got))
		fields := entityFieldsByName(got)
		assert.Equal(t, "Green", fields["Color"].TextValue)
		assert.Equal(t, 0, fields["Counter"].NumberValue)
		assert.Equal(t, "keep", fields["Keep"].TextValue)
		_, legacy := fields["Legacy"]
		assert.False(t, legacy)
	}

	// The same full-card kind of edit also works through a filter, with the
	// explicit archived mode selecting only archived entities.
	filterRequest := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		Filter:       &repo.EntityBatchFilter{Q: "Batch Card", ArchiveMode: "archived"},
		Patch: repo.EntityBatchPatch{
			Description: ptrString("filtered description"),
			Archived:    ptrBool(false),
			Tags:        &repo.EntityBatchTagOps{Remove: []uuid.UUID{keepTag.ID}},
			Fields: &repo.EntityFieldPatchOps{
				Remove: []repo.EntityFieldRemove{{Name: ptrString("Color")}},
				Set:    []repo.EntityFieldSet{{Name: ptrString("Counter"), Type: "number", NumberValue: ptrInt(9)}},
			},
		},
	}
	filterResult := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, filterRequest), http.StatusOK))
	assert.Equal(t, 2, filterResult.Matched)
	assert.Equal(t, 2, filterResult.Changed)
	for _, id := range []uuid.UUID{one.ID, two.ID} {
		got := getBatchEntity(t, f, f.alpha, id)
		assert.Equal(t, "filtered description", got.Description)
		assert.False(t, got.Archived)
		assert.Empty(t, got.Tags)
		fields := entityFieldsByName(got)
		_, color := fields["Color"]
		assert.False(t, color)
		assert.Equal(t, 9, fields["Counter"].NumberValue)
		assert.Equal(t, "keep", fields["Keep"].TextValue)
	}
}

func TestCloudMCPBatchEntitiesFullCardConflictsRollBack(t *testing.T) {
	f := newMCPBatchFixture(t)
	room, err := f.a.repos.Entities.CreateContainer(context.Background(), f.alpha, repo.EntityCreate{Name: "Conflict Room"})
	require.NoError(t, err)
	betaRoom, err := f.a.repos.Entities.CreateContainer(context.Background(), f.beta, repo.EntityCreate{Name: "Beta Room"})
	require.NoError(t, err)
	a := seedBatchEntity(t, f, f.alpha, "Conflict A", "Old A", "", "", false, uuid.Nil, room.ID)
	b := seedBatchEntity(t, f, f.alpha, "Conflict B", "Old B", "", "", false, uuid.Nil, room.ID)
	seedEntityCustomField(t, f, f.alpha, a.ID, repo.EntityFieldSet{Name: ptrString("Code"), Type: "number", NumberValue: ptrInt(1)})
	seedEntityCustomField(t, f, f.alpha, b.ID, repo.EntityFieldSet{Name: ptrString("Code"), Type: "text", TextValue: ptrString("str")})

	checkUnchanged := func() {
		t.Helper()
		gotA := getBatchEntity(t, f, f.alpha, a.ID)
		gotB := getBatchEntity(t, f, f.alpha, b.ID)
		assert.Equal(t, "Old A", gotA.Manufacturer)
		assert.Equal(t, "Old B", gotB.Manufacturer)
		require.NotNil(t, gotA.Parent)
		assert.Equal(t, room.ID, gotA.Parent.ID)
		require.NotNil(t, gotB.Parent)
		assert.Equal(t, room.ID, gotB.Parent.ID)
		assert.Equal(t, 1, entityFieldsByName(gotA)["Code"].NumberValue)
		assert.Equal(t, "str", entityFieldsByName(gotB)["Code"].TextValue)
	}

	// Duplicate assetId across selected entities is a conflict.
	duplicateAsset := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{a.ID, b.ID},
		Patch:        repo.EntityBatchPatch{AssetID: ptrString("000-777"), Manufacturer: ptrString("Changed")},
	}
	response := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, duplicateAsset), http.StatusUnprocessableEntity)
	assert.Equal(t, "validation_failed", responseCode(t, response))
	checkUnchanged()

	// A batch parent change cannot create a cycle; the whole batch rolls back.
	cycle := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{a.ID, b.ID},
		Patch:        repo.EntityBatchPatch{ParentID: a.ID, Manufacturer: ptrString("Changed")},
	}
	response = mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, cycle), http.StatusUnprocessableEntity)
	assert.Equal(t, "validation_failed", responseCode(t, response))
	checkUnchanged()

	// A custom field type conflict on one selected entity rolls back all rows.
	fieldConflict := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{a.ID, b.ID},
		Patch: repo.EntityBatchPatch{
			Manufacturer: ptrString("Changed"),
			Fields:       &repo.EntityFieldPatchOps{Set: []repo.EntityFieldSet{{Name: ptrString("Code"), Type: "text", TextValue: ptrString("new")}}},
		},
	}
	response = mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, fieldConflict), http.StatusUnprocessableEntity)
	assert.Equal(t, "validation_failed", responseCode(t, response))
	checkUnchanged()

	// A foreign parent is refused without revealing or changing beta or alpha.
	foreignParent := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{a.ID},
		Patch:        repo.EntityBatchPatch{ParentID: betaRoom.ID, Manufacturer: ptrString("Changed")},
	}
	response = mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, foreignParent), http.StatusNotFound)
	assert.Equal(t, "not_found", responseCode(t, response))
	assert.NotContains(t, response.Body.String(), "Beta Room")
	checkUnchanged()

	foreignLocation := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{a.ID},
		Patch:        repo.EntityBatchPatch{LocationID: betaRoom.ID, Manufacturer: ptrString("Changed")},
	}
	response = mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, foreignLocation), http.StatusNotFound)
	assert.Equal(t, "not_found", responseCode(t, response))
	assert.NotContains(t, response.Body.String(), "Beta Room")
	checkUnchanged()

	// An unknown custom field ID is refused and writes nothing.
	unknownID := uuid.New()
	unknownField := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{a.ID, b.ID},
		Patch: repo.EntityBatchPatch{
			Manufacturer: ptrString("Changed"),
			Fields:       &repo.EntityFieldPatchOps{Remove: []repo.EntityFieldRemove{{ID: &unknownID}}},
		},
	}
	response = mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, unknownField), http.StatusUnprocessableEntity)
	assert.Equal(t, "validation_failed", responseCode(t, response))
	checkUnchanged()
}

func TestCloudMCPBatchEntitiesTypeChangeQuotaAcrossSelection(t *testing.T) {
	f := newMCPBatchFixture(t)
	itemType, err := f.a.repos.EntityTypes.GetDefault(context.Background(), f.alpha, false)
	require.NoError(t, err)
	first, err := f.a.repos.Entities.CreateContainer(context.Background(), f.alpha, repo.EntityCreate{Name: "Location One"})
	require.NoError(t, err)
	second, err := f.a.repos.Entities.CreateContainer(context.Background(), f.alpha, repo.EntityCreate{Name: "Location Two"})
	require.NoError(t, err)

	// Only one new item is allowed, so converting two locations atomically must
	// fail and leave both locations unchanged.
	recordMCPCommercialSnapshotLimit(t, f, 2, 1)
	body := batchJSON(t, repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{first.ID, second.ID},
		Patch:        repo.EntityBatchPatch{EntityTypeID: itemType.ID},
	})
	response := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, body, http.StatusForbidden)
	assert.Equal(t, "itemLimitReached", responseCode(t, response))
	afterFirst := getBatchEntity(t, f, f.alpha, first.ID)
	require.NotNil(t, afterFirst.EntityType)
	assert.True(t, afterFirst.EntityType.IsLocation)
	afterSecond := getBatchEntity(t, f, f.alpha, second.ID)
	require.NotNil(t, afterSecond.EntityType)
	assert.True(t, afterSecond.EntityType.IsLocation)

	// With room for both conversions the same command shape succeeds.
	recordMCPCommercialSnapshotLimit(t, f, 3, 2)
	retry := repo.EntityBatchRequest{
		CollectionID: f.alpha,
		CommandID:    uuid.New(),
		EntityIDs:    []uuid.UUID{first.ID, second.ID},
		Patch:        repo.EntityBatchPatch{EntityTypeID: itemType.ID},
	}
	result := decodeBatchResult(t, mcpBatchCall(t, f, f.writeKey.Token, batchJSON(t, retry), http.StatusOK))
	assert.Equal(t, 2, result.Changed)
	for _, id := range []uuid.UUID{first.ID, second.ID} {
		got := getBatchEntity(t, f, f.alpha, id)
		require.NotNil(t, got.EntityType)
		assert.False(t, got.EntityType.IsLocation)
	}
}

func TestCloudMCPBatchEntitiesRejectsInvalidArchiveModeAndNewFilterRefs(t *testing.T) {
	f := newMCPBatchFixture(t)
	entity := seedBatchEntity(t, f, f.alpha, "Archive Mode Item", "Old", "", "", false, uuid.Nil, uuid.Nil)
	betaEntity := seedBatchEntity(t, f, f.beta, "Beta Filter Item", "Old", "", "", false, uuid.Nil, uuid.Nil)

	cases := []struct {
		filter *repo.EntityBatchFilter
		status int
		code   string
	}{
		{filter: &repo.EntityBatchFilter{Q: "Archive", ArchiveMode: "only"}, status: http.StatusBadRequest, code: "invalid_params"},
		{filter: &repo.EntityBatchFilter{Q: "Archive", IncludeArchived: true, ArchiveMode: "active"}, status: http.StatusBadRequest, code: "invalid_params"},
		{filter: &repo.EntityBatchFilter{LocationSubtreeIDs: []uuid.UUID{entity.ID}}, status: http.StatusNotFound, code: "not_found"},
		{filter: &repo.EntityBatchFilter{DirectParentIDs: []uuid.UUID{betaEntity.ID}}, status: http.StatusNotFound, code: "not_found"},
	}
	for _, tc := range cases {
		request := repo.EntityBatchRequest{
			CollectionID: f.alpha,
			CommandID:    uuid.New(),
			Preview:      true,
			Filter:       tc.filter,
			Patch:        repo.EntityBatchPatch{Manufacturer: ptrString("Never")},
		}
		response := mcpTestRequest(t, f.internal, http.MethodPost, mcpBatchPath, f.writeKey.Token, uuid.Nil, testCloudMCPChannelToken, batchJSON(t, request), tc.status)
		assert.Equal(t, tc.code, responseCode(t, response))
	}
	assert.Equal(t, "Old", getBatchEntity(t, f, f.alpha, entity.ID).Manufacturer)
}

func ptrFloat(v float64) *float64 { return &v }
func ptrInt(v int) *int           { return &v }
func mustDatePtr(v string) *types.Date {
	d := types.DateFromString(v)
	return &d
}
