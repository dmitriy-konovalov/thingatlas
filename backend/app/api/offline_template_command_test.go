package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
)

func TestOnlineCreateItemFromTemplateAPI(t *testing.T) {
	a, session := newAuthTestApp(t)
	router := newRouterForTest(a)
	ctx := context.Background()
	profile, err := a.services.User.GetSelf(ctx, session.Raw)
	require.NoError(t, err)
	group, _ := seedOfflineCollection(t, a, "Online template", profile.ID)

	locationType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, true)
	require.NoError(t, err)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	location, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "Workshop", EntityTypeID: locationType.ID,
	})
	require.NoError(t, err)
	tag, err := a.repos.Tags.Create(ctx, group.ID, repo.TagCreate{Name: "Tools"})
	require.NoError(t, err)
	defaultName := "Online drill"
	defaultDescription := "from template"
	template, err := a.repos.EntityTemplates.Create(ctx, group.ID, repo.EntityTemplateCreate{
		Name:                    "Online template",
		DefaultName:             &defaultName,
		DefaultDescription:      &defaultDescription,
		DefaultQuantity:         templateTestPtrFloat(2),
		DefaultInsured:          true,
		DefaultManufacturer:     templateTestPtrString("Maker"),
		DefaultModelNumber:      templateTestPtrString("M-1"),
		DefaultLifetimeWarranty: true,
		DefaultWarrantyDetails:  templateTestPtrString("Lifetime"),
		DefaultLocationID:       location.ID,
		DefaultTagIDs:           &[]uuid.UUID{tag.ID},
		Fields: []repo.TemplateField{
			{Type: "text", Name: "Voltage", TextValue: "18 V"},
			{Type: "number", Name: "Cycles", NumberValue: 4},
		},
	})
	require.NoError(t, err)

	body := fmt.Sprintf(`{"name":"Online drill spare","description":"18 V","parentId":%q,"locationId":null,"entityTypeId":%q,"tagIds":[%q],"quantity":3}`,
		location.ID, itemType.ID, tag.ID)
	response := commercialUsageRequest(t, router, http.MethodPost, "/api/v1/templates/"+template.ID.String()+"/create-item",
		session.Raw, group.ID, body, http.StatusCreated)
	var created repo.EntityOut
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
	assert.Equal(t, "Online drill spare", created.Name)
	assert.Equal(t, "18 V", created.Description)
	assert.InDelta(t, 3.0, created.Quantity, 1e-9)
	assert.True(t, created.Insured)
	assert.Equal(t, "Maker", created.Manufacturer)
	assert.Equal(t, "M-1", created.ModelNumber)
	assert.True(t, created.LifetimeWarranty)
	assert.Equal(t, "Lifetime", created.WarrantyDetails)
	require.NotNil(t, created.Parent)
	assert.Equal(t, location.ID, created.Parent.ID)
	require.NotNil(t, created.EntityType)
	assert.Equal(t, itemType.ID, created.EntityType.ID)
	require.Len(t, created.Tags, 1)
	assert.Equal(t, tag.ID, created.Tags[0].ID)
	require.Len(t, created.Fields, 2)
	fields := map[string]repo.EntityFieldData{}
	for _, field := range created.Fields {
		fields[field.Name] = field
	}
	assert.Equal(t, "text", fields["Voltage"].Type)
	assert.Equal(t, "18 V", fields["Voltage"].TextValue)
	assert.Equal(t, "number", fields["Cycles"].Type)
	assert.Equal(t, 4, fields["Cycles"].NumberValue)
}

func templateTestPtrFloat(value float64) *float64 { return &value }
func templateTestPtrString(value string) *string  { return &value }

func TestOfflineTemplateCommandsAPI(t *testing.T) {
	a, token, router, group, _, snapshot, _ := selfHostOfflineFixture(t)
	ctx := context.Background()
	epoch := snapshot.Write.InstanceEpoch
	membership := snapshot.Write.MembershipID
	locationType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, true)
	require.NoError(t, err)
	location, err := a.repos.Entities.Create(ctx, group.ID, repo.EntityCreate{
		Name: "API workshop", EntityTypeID: locationType.ID,
	})
	require.NoError(t, err)
	itemType, err := a.repos.EntityTypes.GetDefault(ctx, group.ID, false)
	require.NoError(t, err)
	tag, err := a.repos.Tags.Create(ctx, group.ID, repo.TagCreate{Name: "API tools"})
	require.NoError(t, err)

	templateID := uuid.New()
	fieldID := uuid.New()
	templatePayload := map[string]any{
		"templateId":              templateID.String(),
		"name":                    "API template",
		"description":             "",
		"notes":                   "",
		"defaultQuantity":         1,
		"defaultInsured":          false,
		"defaultName":             "API item",
		"defaultDescription":      "",
		"defaultManufacturer":     "",
		"defaultModelNumber":      "",
		"defaultLifetimeWarranty": false,
		"defaultWarrantyDetails":  "",
		"defaultLocationId":       location.ID.String(),
		"defaultTagIds":           []string{tag.ID.String()},
		"includeWarrantyFields":   false,
		"includePurchaseFields":   false,
		"includeSoldFields":       false,
		"fields": []map[string]any{{
			"id": fieldID.String(), "type": "text", "name": "Voltage",
			"textValue": "18 V", "numberValue": 0, "booleanValue": false, "timeValue": nil,
		}},
	}
	createResponse := offlineCommandPOST(t, router, token, group.ID, offlineCommandBody(
		t, uuid.New(), group.ID, epoch, membership, "template.create", templatePayload,
		map[string]any{"templateIdAbsent": true},
	))
	require.Equal(t, http.StatusOK, createResponse.Code, createResponse.Body.String())
	createResult := decodeOfflineCommandAPIResult(t, createResponse)
	assert.Equal(t, "applied", createResult.Status)
	require.NotNil(t, createResult.Records)
	require.Len(t, createResult.Records.Templates, 1)
	createdTemplate := createResult.Records.Templates[0]
	assert.Equal(t, templateID, createdTemplate.ID)
	assert.NotEmpty(t, createdTemplate.Version)

	entityID := uuid.New()
	itemPayload := map[string]any{
		testCommandEntityIDField: entityID.String(),
		"templateId":             templateID.String(),
		"templateVersion":        createdTemplate.Version,
		"templateBasis":          createdTemplate,
		"values": map[string]any{
			"name": "API item spare", "description": "", "quantity": 2,
			"parentId": location.ID.String(), "locationId": nil,
			"entityTypeId": itemType.ID.String(), "tagIds": []string{tag.ID.String()},
		},
	}
	createItemBody := offlineCommandBody(t, uuid.New(), group.ID, epoch, membership, "entity.createFromTemplate", itemPayload,
		map[string]any{"entityIdAbsent": true, "templateVersionMatches": true})
	itemResponse := offlineCommandPOST(t, router, token, group.ID, createItemBody)
	require.Equal(t, http.StatusOK, itemResponse.Code, itemResponse.Body.String())
	itemResult := decodeOfflineCommandAPIResult(t, itemResponse)
	assert.Equal(t, "applied", itemResult.Status)
	require.NotNil(t, itemResult.Records)
	var createdItem *repo.OfflineSnapshotEntity
	for i := range itemResult.Records.Entities {
		if itemResult.Records.Entities[i].ID == entityID {
			createdItem = &itemResult.Records.Entities[i]
		}
	}
	require.NotNil(t, createdItem)
	assert.Equal(t, "API item spare", createdItem.Name)
	assert.NotEmpty(t, createdItem.AssetID)
	require.Len(t, createdItem.Fields, 1)
	assert.Equal(t, "Voltage", createdItem.Fields[0].Name)

	replay := offlineCommandPOST(t, router, token, group.ID, createItemBody)
	require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
	assert.Equal(t, itemResponse.Body.Bytes(), replay.Body.Bytes())
	count, err := a.db.Entity.Query().Where(entity.ID(entityID)).Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
}
