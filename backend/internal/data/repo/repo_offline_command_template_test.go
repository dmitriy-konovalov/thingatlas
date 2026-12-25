package repo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
)

func templateCreatePayload(
	t *testing.T,
	fixture offlineCommandFixture,
	templateID uuid.UUID,
	name string,
	tagID uuid.UUID,
	locationID *uuid.UUID,
	fields []map[string]any,
) map[string]any {
	t.Helper()
	payload := map[string]any{
		testCollectionField:       fixture.group.ID.String(),
		testTemplateIDField:       templateID.String(),
		"name":                    name,
		testDescriptionField:      "template description",
		"notes":                   "template notes",
		"defaultQuantity":         2,
		"defaultInsured":          true,
		"defaultName":             name + " item",
		"defaultDescription":      "item description",
		"defaultManufacturer":     "Maker",
		"defaultModelNumber":      "M-1",
		"defaultLifetimeWarranty": true,
		"defaultWarrantyDetails":  "warranty details",
		"defaultLocationId":       nil,
		"defaultTagIds":           []string{tagID.String()},
		"includeWarrantyFields":   false,
		"includePurchaseFields":   false,
		"includeSoldFields":       false,
		"fields":                  fields,
	}
	if locationID != nil {
		payload["defaultLocationId"] = locationID.String()
	}
	return payload
}

func templateCreateFields() []map[string]any {
	return []map[string]any{
		{
			"id": uuid.NewString(), "type": "text", "name": testVoltageName,
			testTextValueField: "18 V", testNumberValueField: 0, testBooleanValueField: false, testTimeValueField: nil,
		},
		{
			"id": uuid.NewString(), "type": "number", "name": "Cycles",
			testTextValueField: "", testNumberValueField: 12, testBooleanValueField: false, testTimeValueField: nil,
		},
	}
}

func templateRecordFromResult(t *testing.T, result OfflineCommandResult, templateID uuid.UUID) OfflineSnapshotTemplate {
	t.Helper()
	require.NotNil(t, result.Records)
	for _, template := range result.Records.Templates {
		if template.ID == templateID {
			return template
		}
	}
	t.Fatalf("template %s not found in command result", templateID)
	return OfflineSnapshotTemplate{}
}

func TestOfflineCommandTemplateFlowSQLite(t *testing.T) {
	_, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineCommandTemplateFlow(t, repos)
}

func TestOfflineCommandTemplateFlowPostgres(t *testing.T) {
	_, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineCommandTemplateFlow(t, repos)
}

//nolint:gocyclo // end-to-end template command flow deliberately checks every branch
func runOfflineCommandTemplateFlow(t *testing.T, repos *AllRepos) {
	ctx := context.Background()
	fixture := seedOfflineCommandFixture(t, repos, "templates")
	templateID := uuid.New()
	fields := templateCreateFields()
	createEnvelope := parseOfflineCommandForTest(t, uuid.New(), "template.create", fixture.epoch, fixture.membership,
		templateCreatePayload(t, fixture, templateID, "Drill template", fixture.tag.ID, &fixture.location.ID, fields), nil)
	created := runOfflineCommand(t, repos, fixture, createEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(created), string(created.Body))
	createdResult := decodeOfflineCommandResult(t, created)
	assert.Equal(t, offlineCommandStatusApplied, createdResult.Status)
	createdTemplate := templateRecordFromResult(t, createdResult, templateID)
	assert.Equal(t, "Drill template", createdTemplate.Name)
	assert.InDelta(t, 2.0, createdTemplate.DefaultQuantity, 1e-9)
	require.NotNil(t, createdTemplate.DefaultLocationID)
	assert.Equal(t, fixture.location.ID, *createdTemplate.DefaultLocationID)
	assert.Equal(t, []uuid.UUID{fixture.tag.ID}, createdTemplate.DefaultTagIDs)
	require.Len(t, createdTemplate.Fields, 2)
	assert.Contains(t, createdTemplate.Version, "ver_")
	foundNumber := false
	for _, field := range createdTemplate.Fields {
		if field.Name == "Cycles" {
			foundNumber = true
			assert.Equal(t, "number", field.Type)
			assert.Equal(t, 12, field.NumberValue)
		}
	}
	assert.True(t, foundNumber)

	// Exact replay returns one recorded result and never creates a second template.
	replay := runOfflineCommand(t, repos, fixture, createEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(replay), string(replay.Body))
	assert.Equal(t, created.Body, replay.Body)
	templateRows, err := repos.Entities.db.EntityTemplate.Query().All(ctx)
	require.NoError(t, err)
	assert.Len(t, templateRows, 1)
	_, err = repos.Entities.db.EntityTemplate.Query().Where(entitytemplate.ID(templateID)).Only(ctx)
	require.NoError(t, err)

	// Same ID with different content is refused without overwriting.
	changedEnvelope := parseOfflineCommandForTest(t, createEnvelope.CommandID, "template.create", fixture.epoch, fixture.membership,
		templateCreatePayload(t, fixture, templateID, "Changed template", fixture.tag.ID, &fixture.location.ID, fields), nil)
	changed := runOfflineCommand(t, repos, fixture, changedEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(changed), string(changed.Body))
	assert.Equal(t, "command_id_conflict", decodeOfflineCommandResult(t, changed).Code)

	// Duplicate field ID in a create is rejected without an effect.
	dupQualityID := uuid.New()
	dupTemplateID := uuid.New()
	dupFields := []map[string]any{
		{"id": dupQualityID.String(), "type": "text", "name": "A", testTextValueField: "a", testNumberValueField: 0, testBooleanValueField: false, testTimeValueField: nil},
		{"id": dupQualityID.String(), "type": "text", "name": "B", testTextValueField: "b", testNumberValueField: 0, testBooleanValueField: false, testTimeValueField: nil},
	}
	dupEnvelope := parseOfflineCommandForTest(t, uuid.New(), "template.create", fixture.epoch, fixture.membership,
		templateCreatePayload(t, fixture, dupTemplateID, "Duplicate field", fixture.tag.ID, nil, dupFields), nil)
	dupResponse := runOfflineCommand(t, repos, fixture, dupEnvelope, OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(dupResponse), string(dupResponse.Body))
	assert.Equal(t, "rejected", decodeOfflineCommandResult(t, dupResponse).Status)

	// A foreign default tag/location is refused explicitly without leaking data.
	foreignGroup, err := repos.Groups.GroupCreate(ctx, "Template foreign collection", uuid.Nil)
	require.NoError(t, err)
	foreignTag, err := repos.Tags.Create(ctx, foreignGroup.ID, TagCreate{Name: "Foreign tag"})
	require.NoError(t, err)
	foreignLocationType, err := repos.EntityTypes.GetDefault(ctx, foreignGroup.ID, true)
	require.NoError(t, err)
	foreignLocation, err := repos.Entities.Create(ctx, foreignGroup.ID, EntityCreate{
		Name: "Foreign location", EntityTypeID: foreignLocationType.ID,
	})
	require.NoError(t, err)
	foreignTagPayload := templateCreatePayload(t, fixture, uuid.New(), "Foreign tag template", foreignTag.ID, nil, nil)
	foreignTagResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.create", fixture.epoch, fixture.membership, foreignTagPayload, nil),
		OfflineCommandOptions{}))
	assert.Equal(t, "conflict", foreignTagResult.Status)
	assert.Equal(t, "dependency_missing", foreignTagResult.Code)
	assert.Equal(t, foreignTag.ID, (*foreignTagResult.Conflicts)[0].RecordID)
	foreignTemplate, err := repos.EntityTemplates.Create(ctx, foreignGroup.ID, EntityTemplateCreate{
		Name:   "Foreign template",
		Fields: []TemplateField{{Type: "text", Name: "Foreign field", TextValue: "secret"}},
	})
	require.NoError(t, err)
	require.Len(t, foreignTemplate.Fields, 1)
	foreignTemplateID := foreignTemplate.ID
	foreignCreateTemplatePayload := templateCreatePayload(t, fixture, foreignTemplateID, "Collides with foreign template", fixture.tag.ID, nil, nil)
	foreignTemplateConflict := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.create", fixture.epoch, fixture.membership, foreignCreateTemplatePayload, nil),
		OfflineCommandOptions{}))
	assert.Equal(t, "conflict", foreignTemplateConflict.Status)
	assert.Equal(t, "record_id_conflict", foreignTemplateConflict.Code)
	require.NotNil(t, foreignTemplateConflict.Current)
	assert.Empty(t, foreignTemplateConflict.Current.Templates)
	foreignFieldID := *foreignTemplate.Fields[0].ID
	foreignFieldPayload := templateCreatePayload(t, fixture, uuid.New(), "Collides with foreign field", fixture.tag.ID, nil, []map[string]any{{
		"id": foreignFieldID.String(), "type": "text", "name": "Foreign field collision",
		testTextValueField: "x", testNumberValueField: 0, testBooleanValueField: false, testTimeValueField: nil,
	}})
	foreignFieldConflict := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.create", fixture.epoch, fixture.membership, foreignFieldPayload, nil),
		OfflineCommandOptions{}))
	assert.Equal(t, "conflict", foreignFieldConflict.Status)
	assert.Equal(t, "record_id_conflict", foreignFieldConflict.Code)
	require.NotNil(t, foreignFieldConflict.Conflicts)
	require.Len(t, *foreignFieldConflict.Conflicts, 1)
	assert.Equal(t, foreignFieldID, (*foreignFieldConflict.Conflicts)[0].RecordID)
	foreignTemplateStill, err := repos.EntityTemplates.GetOne(ctx, foreignGroup.ID, foreignTemplateID)
	require.NoError(t, err)
	assert.Equal(t, "Foreign template", foreignTemplateStill.Name)

	foreignLocationPayload := templateCreatePayload(t, fixture, uuid.New(), "Foreign location template", fixture.tag.ID, &foreignLocation.ID, nil)
	foreignLocationResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.create", fixture.epoch, fixture.membership, foreignLocationPayload, nil),
		OfflineCommandOptions{}))
	assert.Equal(t, "dependency_missing", foreignLocationResult.Code)

	// Template update requires the full aggregate version. An online edit wins
	// and the stale local update returns the complete current template.
	onlineName := "Online edited template"
	_, err = repos.EntityTemplates.Update(ctx, fixture.group.ID, EntityTemplateUpdate{
		ID: templateID, Name: onlineName, Fields: []TemplateField{{Type: "text", Name: "Online field", TextValue: "online"}},
	})
	require.NoError(t, err)
	onlineSnapshot, err := repos.Entities.OfflineSnapshotWithWrite(ctx, fixture.group.ID, fixture.user.ID, fixture.epoch)
	require.NoError(t, err)
	onlineCurrent := findOfflineSnapshotTemplate(onlineSnapshot, templateID)
	require.NotNil(t, onlineCurrent)
	assert.Equal(t, onlineName, onlineCurrent.Name)
	staleUpdatePayload := templateCreatePayload(t, fixture, templateID, "Stale local template", fixture.tag.ID, &fixture.location.ID, fields)
	staleUpdatePayload[testExpectedVersionField] = createdTemplate.Version
	staleUpdate := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.update", fixture.epoch, fixture.membership, staleUpdatePayload, nil),
		OfflineCommandOptions{}))
	assert.Equal(t, "conflict", staleUpdate.Status)
	assert.Equal(t, "precondition_conflict", staleUpdate.Code)
	require.NotNil(t, staleUpdate.Current)
	require.Len(t, staleUpdate.Current.Templates, 1)
	assert.Equal(t, onlineName, staleUpdate.Current.Templates[0].Name)
	assert.Equal(t, onlineCurrent.Version, staleUpdate.Current.Templates[0].Version)

	// An explicit update based on the current version can remove a field and
	// clear defaults; omitted fields are deleted intentionally.
	var firstFieldID string
	for _, field := range onlineCurrent.Fields {
		firstFieldID = field.ID.String()
		break
	}
	require.NotEmpty(t, firstFieldID)
	newFieldID := uuid.NewString()
	updatePayload := map[string]any{
		testCollectionField:       fixture.group.ID.String(),
		testTemplateIDField:       templateID.String(),
		testExpectedVersionField:  onlineCurrent.Version,
		"name":                    "Merged template",
		testDescriptionField:      "",
		"notes":                   "",
		"defaultQuantity":         1,
		"defaultInsured":          false,
		"defaultName":             "Merged item",
		"defaultDescription":      "",
		"defaultManufacturer":     "",
		"defaultModelNumber":      "",
		"defaultLifetimeWarranty": false,
		"defaultWarrantyDetails":  "",
		"defaultLocationId":       nil,
		"defaultTagIds":           []string{},
		"includeWarrantyFields":   false,
		"includePurchaseFields":   false,
		"includeSoldFields":       false,
		"fields": []map[string]any{{
			"id": newFieldID, "type": "text", "name": "New field",
			testTextValueField: "new", testNumberValueField: 0, testBooleanValueField: false, testTimeValueField: nil,
		}},
	}
	updatedResponse := runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.update", fixture.epoch, fixture.membership, updatePayload, nil),
		OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(updatedResponse), string(updatedResponse.Body))
	updatedResult := decodeOfflineCommandResult(t, updatedResponse)
	updatedSnapshotTemplate := templateRecordFromResult(t, updatedResult, templateID)
	assert.Equal(t, "Merged template", updatedSnapshotTemplate.Name)
	assert.Nil(t, updatedSnapshotTemplate.DefaultLocationID)
	assert.Empty(t, updatedSnapshotTemplate.DefaultTagIDs)
	require.Len(t, updatedSnapshotTemplate.Fields, 1)
	assert.Equal(t, newFieldID, updatedSnapshotTemplate.Fields[0].ID.String())
	assert.NotEqual(t, onlineCurrent.Version, updatedSnapshotTemplate.Version)

	// Repeating the same update payload is unchanged with complete records.
	unchangedResponse := runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.update", fixture.epoch, fixture.membership, updatePayload, nil),
		OfflineCommandOptions{})
	require.Equal(t, 409, offlineResponseHTTPStatus(unchangedResponse), "expectedVersion is now stale")
	unchangedPayload := map[string]any{}
	for key, value := range updatePayload {
		unchangedPayload[key] = value
	}
	unchangedPayload[testExpectedVersionField] = updatedSnapshotTemplate.Version
	unchanged := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.update", fixture.epoch, fixture.membership, unchangedPayload, nil),
		OfflineCommandOptions{}))
	assert.Equal(t, offlineCommandStatusUnchanged, unchanged.Status)
	require.NotNil(t, unchanged.Records)
	assert.Len(t, unchanged.Records.Templates, 1)

	// Creating an entity from a local template copies its fields, defaults,
	// location, type and tags; the contract carries the template basis and the
	// exact values the user took at creation time.
	createdForBasisID := uuid.New()
	basisCreate := parseOfflineCommandForTest(t, uuid.New(), "template.create", fixture.epoch, fixture.membership,
		templateCreatePayload(t, fixture, createdForBasisID, "Basis template", fixture.tag.ID, &fixture.location.ID, templateCreateFields()), nil)
	basisCreated := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture, basisCreate, OfflineCommandOptions{}))
	require.Equal(t, offlineCommandStatusApplied, basisCreated.Status)
	basisTemplate := templateRecordFromResult(t, basisCreated, createdForBasisID)
	entityID := uuid.New()
	createFromTemplatePayload := map[string]any{
		testCollectionField:    fixture.group.ID.String(),
		testEntityIDField:      entityID.String(),
		testTemplateIDField:    basisTemplate.ID.String(),
		testTemplateVerField:   basisTemplate.Version,
		testTemplateBasisField: basisTemplate,
		testValuesField: map[string]any{
			"name":                "Cordless drill spare",
			testDescriptionField:  "18 V",
			testQuantityField:     3,
			testParentIDField:     fixture.location.ID.String(),
			locationField:         nil,
			testEntityTypeIDField: fixture.itemType.ID.String(),
			testTagIDsField:       []string{fixture.tag.ID.String()},
		},
	}
	fromTemplateEnvelope := parseOfflineCommandForTest(t, uuid.New(), "entity.createFromTemplate", fixture.epoch, fixture.membership, createFromTemplatePayload, nil)
	fromTemplateResponse := runOfflineCommand(t, repos, fixture, fromTemplateEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(fromTemplateResponse), string(fromTemplateResponse.Body))
	fromTemplateResult := decodeOfflineCommandResult(t, fromTemplateResponse)
	assert.Equal(t, offlineCommandStatusApplied, fromTemplateResult.Status)
	require.NotNil(t, fromTemplateResult.Records)
	var createdEntity *OfflineSnapshotEntity
	for i := range fromTemplateResult.Records.Entities {
		if fromTemplateResult.Records.Entities[i].ID == entityID {
			createdEntity = &fromTemplateResult.Records.Entities[i]
		}
	}
	require.NotNil(t, createdEntity)
	assert.Equal(t, "Cordless drill spare", createdEntity.Name)
	assert.InDelta(t, 3.0, createdEntity.Quantity, 1e-9)
	assert.True(t, createdEntity.Insured)
	assert.Equal(t, "Maker", createdEntity.Manufacturer)
	assert.Equal(t, "M-1", createdEntity.ModelNumber)
	assert.True(t, createdEntity.LifetimeWarranty)
	assert.NotEmpty(t, createdEntity.AssetID)
	assert.NotEmpty(t, createdEntity.Version)
	require.NotNil(t, createdEntity.ParentID)
	assert.Equal(t, fixture.location.ID, *createdEntity.ParentID)
	require.NotNil(t, createdEntity.EntityTypeID)
	assert.Equal(t, fixture.itemType.ID, *createdEntity.EntityTypeID)
	assert.Equal(t, []uuid.UUID{fixture.tag.ID}, createdEntity.TagIDs)
	require.Len(t, createdEntity.Fields, 2)
	for _, field := range createdEntity.Fields {
		switch field.Name {
		case testVoltageName:
			assert.Equal(t, "text", field.Type)
			assert.Equal(t, "18 V", field.TextValue)
		case "Cycles":
			assert.Equal(t, "number", field.Type)
			assert.Equal(t, 12, field.NumberValue)
		}
	}

	// Replaying the create-from-template command returns the recorded result
	// and never creates a second entity.
	fromTemplateReplay := runOfflineCommand(t, repos, fixture, fromTemplateEnvelope, OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(fromTemplateReplay), string(fromTemplateReplay.Body))
	assert.Equal(t, fromTemplateResponse.Body, fromTemplateReplay.Body)
	countEntities, err := repos.Entities.db.Entity.Query().Where(entity.NameEQ("Cordless drill spare")).Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, countEntities)

	// An online template edit after the basis was taken causes an explicit
	// template_changed conflict and no entity is created.
	newBasisName := "Basis template edited online"
	_, err = repos.EntityTemplates.Update(ctx, fixture.group.ID, EntityTemplateUpdate{
		ID: basisTemplate.ID, Name: newBasisName, Fields: []TemplateField{},
	})
	require.NoError(t, err)
	staleEntityID := uuid.New()
	staleFromTemplatePayload := map[string]any{
		testCollectionField:    fixture.group.ID.String(),
		testEntityIDField:      staleEntityID.String(),
		testTemplateIDField:    basisTemplate.ID.String(),
		testTemplateVerField:   basisTemplate.Version,
		testTemplateBasisField: basisTemplate,
		testValuesField: map[string]any{
			"name": "Should not exist", testDescriptionField: "", testQuantityField: 1,
			testParentIDField: fixture.location.ID.String(), locationField: nil,
			testEntityTypeIDField: fixture.itemType.ID.String(), testTagIDsField: []string{fixture.tag.ID.String()},
		},
	}
	staleFromTemplate := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.createFromTemplate", fixture.epoch, fixture.membership, staleFromTemplatePayload, nil),
		OfflineCommandOptions{}))
	assert.Equal(t, "conflict", staleFromTemplate.Status)
	assert.Equal(t, "precondition_conflict", staleFromTemplate.Code)
	assert.Equal(t, "template_changed", staleFromTemplate.Reason)
	require.NotNil(t, staleFromTemplate.Current)
	require.Len(t, staleFromTemplate.Current.Templates, 1)
	assert.Equal(t, newBasisName, staleFromTemplate.Current.Templates[0].Name)
	exists, err := repos.Entities.db.Entity.Query().Where(entity.ID(staleEntityID)).Exist(ctx)
	require.NoError(t, err)
	assert.False(t, exists)

	// Missing tag/type dependencies and foreign template IDs are explicit
	// dependency conflicts with no partial create.
	missingTagID := uuid.New()
	missingTagPayload := map[string]any{
		testCollectionField:    fixture.group.ID.String(),
		testEntityIDField:      uuid.NewString(),
		testTemplateIDField:    basisTemplate.ID.String(),
		testTemplateVerField:   staleFromTemplate.Current.Templates[0].Version,
		testTemplateBasisField: staleFromTemplate.Current.Templates[0],
		testValuesField: map[string]any{
			"name": "Missing tag item", testDescriptionField: "", testQuantityField: 1,
			testParentIDField: fixture.location.ID.String(), locationField: nil,
			testEntityTypeIDField: fixture.itemType.ID.String(), testTagIDsField: []string{missingTagID.String()},
		},
	}
	missingTagResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.createFromTemplate", fixture.epoch, fixture.membership, missingTagPayload, nil),
		OfflineCommandOptions{}))
	assert.Equal(t, "dependency_missing", missingTagResult.Code, "reason=%s", missingTagResult.Reason)
	require.NotNil(t, missingTagResult.Conflicts)
	assert.Equal(t, missingTagID, (*missingTagResult.Conflicts)[0].RecordID)
	missingTemplateID := uuid.New()
	missingBasis := basisTemplate
	missingBasis.ID = missingTemplateID
	missingTypePayload := map[string]any{
		testCollectionField:    fixture.group.ID.String(),
		testEntityIDField:      uuid.NewString(),
		testTemplateIDField:    basisTemplate.ID.String(),
		testTemplateVerField:   staleFromTemplate.Current.Templates[0].Version,
		testTemplateBasisField: staleFromTemplate.Current.Templates[0],
		testValuesField: map[string]any{
			"name": "Missing type item", testDescriptionField: "", testQuantityField: 1,
			testParentIDField: fixture.location.ID.String(), locationField: nil,
			testEntityTypeIDField: uuid.NewString(), testTagIDsField: []string{fixture.tag.ID.String()},
		},
	}
	missingTypeResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.createFromTemplate", fixture.epoch, fixture.membership, missingTypePayload, nil),
		OfflineCommandOptions{}))
	assert.Equal(t, "dependency_missing", missingTypeResult.Code)
	require.NotNil(t, missingTypeResult.Conflicts)
	assert.Equal(t, "entity_type_missing", missingTypeResult.Reason)
	foreignTemplatePayload := map[string]any{
		testCollectionField:    fixture.group.ID.String(),
		testEntityIDField:      uuid.NewString(),
		testTemplateIDField:    missingTemplateID.String(),
		testTemplateVerField:   basisTemplate.Version,
		testTemplateBasisField: missingBasis,
		testValuesField:        map[string]any{"name": "Foreign template item", testQuantityField: 1},
	}
	foreignTemplateResult := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "entity.createFromTemplate", fixture.epoch, fixture.membership, foreignTemplatePayload, nil),
		OfflineCommandOptions{}))
	assert.Equal(t, "dependency_missing", foreignTemplateResult.Code)

	// Deleting a template clears entity-type default references and returns
	// the updated referencing type with a new version.
	deleteTemplateID := uuid.New()
	deleteCreated := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.create", fixture.epoch, fixture.membership,
			templateCreatePayload(t, fixture, deleteTemplateID, "Delete me", fixture.tag.ID, nil, nil), nil),
		OfflineCommandOptions{}))
	deleteTemplate := templateRecordFromResult(t, deleteCreated, deleteTemplateID)
	_, err = repos.EntityTypes.Update(ctx, fixture.group.ID, EntityTypeUpdate{
		ID: fixture.itemType.ID, Name: fixture.itemType.Name, IsLocation: false,
		DefaultTemplateID: &deleteTemplate.ID,
	})
	require.NoError(t, err)
	beforeDeleteSnapshot, err := repos.Entities.OfflineSnapshotWithWrite(ctx, fixture.group.ID, fixture.user.ID, fixture.epoch)
	require.NoError(t, err)
	beforeDeleteType := findTemplateSnapshotEntityType(beforeDeleteSnapshot, fixture.itemType.ID)
	require.NotNil(t, beforeDeleteType)
	deleteResponse := runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.delete", fixture.epoch, fixture.membership, map[string]any{
			testCollectionField:      fixture.group.ID.String(),
			testTemplateIDField:      deleteTemplateID.String(),
			testExpectedVersionField: deleteTemplate.Version,
		}, nil), OfflineCommandOptions{})
	require.Equal(t, 200, offlineResponseHTTPStatus(deleteResponse), string(deleteResponse.Body))
	deleteResult := decodeOfflineCommandResult(t, deleteResponse)
	assert.Equal(t, offlineCommandStatusApplied, deleteResult.Status)
	require.NotNil(t, deleteResult.Removed)
	assert.Equal(t, []uuid.UUID{deleteTemplateID}, deleteResult.Removed.Templates)
	require.NotNil(t, deleteResult.Records)
	var updatedType *OfflineSnapshotEntityType
	for i := range deleteResult.Records.EntityTypes {
		if deleteResult.Records.EntityTypes[i].ID == fixture.itemType.ID {
			updatedType = &deleteResult.Records.EntityTypes[i]
		}
	}
	require.NotNil(t, updatedType)
	assert.Nil(t, updatedType.DefaultTemplateID)
	assert.NotEqual(t, beforeDeleteType.Version, updatedType.Version)
	reload, err := repos.Entities.db.EntityType.Query().
		Where(entitytype.ID(fixture.itemType.ID)).
		WithDefaultTemplate().
		Only(ctx)
	require.NoError(t, err)
	assert.Nil(t, reload.Edges.DefaultTemplate)
	deleteAgain := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.delete", fixture.epoch, fixture.membership, map[string]any{
			testCollectionField:      fixture.group.ID.String(),
			testTemplateIDField:      deleteTemplateID.String(),
			testExpectedVersionField: deleteTemplate.Version,
		}, nil), OfflineCommandOptions{}))
	assert.Equal(t, "conflict", deleteAgain.Status)
	assert.Equal(t, "record_missing", deleteAgain.Code)

	// Timestamps/time fields are preserved as normalized RFC 3339 UTC values.
	timeTemplateID := uuid.New()
	timeFieldTime := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC).Format(time.RFC3339)
	timeCreated := decodeOfflineCommandResult(t, runOfflineCommand(t, repos, fixture,
		parseOfflineCommandForTest(t, uuid.New(), "template.create", fixture.epoch, fixture.membership,
			templateCreatePayload(t, fixture, timeTemplateID, "Time template", fixture.tag.ID, nil, []map[string]any{{
				"id": uuid.NewString(), "type": "time", "name": "Checked",
				testTextValueField: "", testNumberValueField: 0, testBooleanValueField: false, testTimeValueField: timeFieldTime,
			}}), nil), OfflineCommandOptions{}))
	timeTemplate := templateRecordFromResult(t, timeCreated, timeTemplateID)
	require.Len(t, timeTemplate.Fields, 1)
	require.NotNil(t, timeTemplate.Fields[0].TimeValue)
	assert.Equal(t, timeFieldTime, *timeTemplate.Fields[0].TimeValue)
}

func findTemplateSnapshotEntityType(snapshot OfflineCollectionSnapshot, id uuid.UUID) *OfflineSnapshotEntityType {
	for i := range snapshot.EntityTypes {
		if snapshot.EntityTypes[i].ID == id {
			return &snapshot.EntityTypes[i]
		}
	}
	return nil
}
