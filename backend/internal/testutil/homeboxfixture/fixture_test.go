package homeboxfixture

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var requiredTables = []string{
	"entity_types",
	"entity_templates",
	"template_fields",
	"tags",
	"entities",
	"entity_fields",
	"maintenance_entries",
	"attachments",
	"tag_entities",
	"notifiers",
}

type fixtureManifest struct {
	SchemaVersion int            `json:"schemaVersion"`
	ExportedAt    time.Time      `json:"exportedAt"`
	GroupID       string         `json:"groupId"`
	Counts        map[string]int `json:"counts"`
}

func decodeTable(t *testing.T, entries map[string][]byte, table string) []map[string]any {
	t.Helper()
	data, ok := entries[table+".json"]
	require.True(t, ok, "missing %s.json", table)
	var rows []map[string]any
	require.NoError(t, json.Unmarshal(data, &rows), "decode %s.json", table)
	return rows
}

func rowID(t *testing.T, row map[string]any) string {
	t.Helper()
	id, ok := row["id"].(string)
	require.True(t, ok && id != "", "row has no string id: %#v", row)
	return id
}

func rowsByID(t *testing.T, rows []map[string]any) map[string]map[string]any {
	t.Helper()
	out := make(map[string]map[string]any, len(rows))
	for _, row := range rows {
		id := rowID(t, row)
		require.NotContains(t, out, id, "duplicate id %s", id)
		out[id] = row
	}
	return out
}

func stringValue(t *testing.T, row map[string]any, column string) string {
	t.Helper()
	value, ok := row[column].(string)
	require.True(t, ok, "column %q is not a string in %#v", column, row)
	return value
}

func truthy(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case float64:
		return v != 0
	case json.Number:
		f, err := v.Float64()
		return err == nil && f != 0
	default:
		return false
	}
}

func TestFixtureArchiveIntegrity(t *testing.T) {
	entries, err := Entries()
	require.NoError(t, err)

	zr, err := Open()
	require.NoError(t, err)
	require.Len(t, zr.File, len(requiredTables)+1+3, "archive must hold manifest, tables and three attachment blobs")

	manifestData, err := ReadFile("manifest.json")
	require.NoError(t, err, "manifest.json must exist")
	var manifest fixtureManifest
	require.NoError(t, json.Unmarshal(manifestData, &manifest))
	var manifestFields map[string]any
	require.NoError(t, json.Unmarshal(manifestData, &manifestFields))
	assert.Equal(t, SchemaVersion, manifest.SchemaVersion)
	assert.Equal(t, GroupID, manifest.GroupID)
	assert.NotContains(t, manifestFields, "homeboxVersion", "upstream v0.27.1 manifests omit homeboxVersion")
	assert.Equal(t, time.Date(2026, 1, 15, 12, 30, 0, 0, time.UTC), manifest.ExportedAt)
	assert.ElementsMatch(t, requiredTables, mapKeys(manifest.Counts))
	assert.Equal(t, entries["manifest.json"], manifestData)

	tableRows := make(map[string][]map[string]any, len(requiredTables))
	for _, table := range requiredTables {
		rows := decodeTable(t, entries, table)
		tableRows[table] = rows
		assert.Len(t, rows, manifest.Counts[table], "manifest count for %s", table)
	}

	attachments := tableRows["attachments"]
	require.NotEmpty(t, attachments)
	blobNames := make(map[string][]byte)
	for name, data := range entries {
		if strings.HasPrefix(name, "attachments/") {
			blobNames[strings.TrimPrefix(name, "attachments/")] = data
		}
	}
	assert.Len(t, blobNames, len(attachments))

	types := make(map[string]int)
	entityIDs := rowsByID(t, tableRows["entities"])
	for _, row := range attachments {
		id := rowID(t, row)
		assert.NotContains(t, row, "size_bytes", "HomeBox v0.27.1 attachments.json must not have size_bytes")
		for _, column := range []string{"created_at", "updated_at", "type", "primary", "title", "path", "mime_type", "entity_attachments", "attachment_thumbnail"} {
			assert.Contains(t, row, column, "attachment %s missing column %s", id, column)
		}
		path := stringValue(t, row, "path")
		assert.True(t, strings.HasPrefix(path, GroupID+"/documents/"), "attachment path %q must live under the synthetic group prefix", path)
		typ := stringValue(t, row, "type")
		types[typ]++
		assert.NotEmpty(t, stringValue(t, row, "title"))
		assert.NotEmpty(t, stringValue(t, row, "mime_type"))

		blob, ok := blobNames[id]
		require.True(t, ok, "attachment %s has no blob entry", id)
		assert.NotEmpty(t, blob)
		assert.Equal(t, stringValue(t, row, "mime_type"), http.DetectContentType(blob), "attachment %s mime type must match its blob", id)

		if typ == "thumbnail" {
			assert.Nil(t, row["entity_attachments"], "thumbnail must be linked only through its parent attachment")
			assert.NotContains(t, entityIDs, id, "thumbnail must not be imported as an entity")
		} else {
			entityID, ok := row["entity_attachments"].(string)
			require.True(t, ok && entityID != "", "attachment %s must reference an entity", id)
			assert.Contains(t, entityIDs, entityID)
		}
	}

	assert.Equal(t, 1, types["photo"])
	assert.Equal(t, 1, types["attachment"])
	assert.Equal(t, 1, types["thumbnail"])

	var photo, thumbnail map[string]any
	for _, row := range attachments {
		switch stringValue(t, row, "type") {
		case "photo":
			photo = row
		case "thumbnail":
			thumbnail = row
		}
	}
	require.NotNil(t, photo)
	require.NotNil(t, thumbnail)
	thumbnailID, ok := photo["attachment_thumbnail"].(string)
	require.True(t, ok && thumbnailID != "", "photo attachment must link a thumbnail")
	assert.Equal(t, rowID(t, thumbnail), thumbnailID)
	parentID, ok := thumbnail["attachment_thumbnail"].(string)
	require.True(t, ok && parentID != "", "thumbnail attachment must link back to its parent photo")
	assert.Equal(t, rowID(t, photo), parentID)
	assert.True(t, truthy(photo["primary"]))
	for _, row := range attachments {
		if stringValue(t, row, "type") == "attachment" {
			assert.Nil(t, row["attachment_thumbnail"])
		}
	}
}

func TestFixtureCoversImportScenarios(t *testing.T) {
	entries, err := Entries()
	require.NoError(t, err)

	entityTypes := rowsByID(t, decodeTable(t, entries, "entity_types"))
	require.Len(t, entityTypes, 2)
	var locationType, itemType map[string]any
	for _, row := range entityTypes {
		if truthy(row["is_location"]) {
			locationType = row
		} else {
			itemType = row
		}
	}
	require.NotNil(t, locationType, "fixture needs a location entity type")
	require.NotNil(t, itemType, "fixture needs an item entity type")
	assert.Equal(t, "global.location", stringValue(t, locationType, "name"))
	assert.Equal(t, "global.item", stringValue(t, itemType, "name"))

	templates := rowsByID(t, decodeTable(t, entries, "entity_templates"))
	require.Len(t, templates, 1)
	var templateID string
	var template map[string]any
	for id, row := range templates {
		templateID, template = id, row
	}
	assert.Equal(t, templateID, itemType["entity_type_default_template"], "item type default template must reference the template")

	entities := rowsByID(t, decodeTable(t, entries, "entities"))
	require.GreaterOrEqual(t, len(entities), 4)
	var home, garage, drill, battery map[string]any
	for _, row := range entities {
		switch stringValue(t, row, "name") {
		case "Home":
			home = row
		case "Garage":
			garage = row
		case "Cordless Drill":
			drill = row
		case "Battery Pack":
			battery = row
		}
	}
	require.NotNil(t, home)
	require.NotNil(t, garage)
	require.NotNil(t, drill)
	require.NotNil(t, battery)

	assert.Equal(t, rowID(t, locationType), home["entity_type_entities"])
	assert.Equal(t, rowID(t, locationType), garage["entity_type_entities"])
	assert.Equal(t, rowID(t, itemType), drill["entity_type_entities"])
	assert.Equal(t, rowID(t, itemType), battery["entity_type_entities"])
	assert.Nil(t, home["entity_children"])
	assert.Equal(t, rowID(t, home), garage["entity_children"], "nested location must point at its parent location")
	assert.Equal(t, rowID(t, garage), drill["entity_children"], "item must point at its parent location")
	assert.Equal(t, rowID(t, drill), battery["entity_children"], "child item must point at its parent item")
	assert.Equal(t, rowID(t, home), battery["entity_location_entities"], "child item must exercise the location override")

	assert.Equal(t, rowID(t, garage), template["entity_template_location"], "template must reference a default location")
	assert.Contains(t, entities, stringValue(t, template, "entity_template_location"))

	rawDefaultTags, ok := template["default_tag_ids"].(string)
	require.True(t, ok, "default_tag_ids is a JSON-encoded string in HomeBox exports")
	var defaultTagIDs []string
	require.NoError(t, json.Unmarshal([]byte(rawDefaultTags), &defaultTagIDs))
	require.NotEmpty(t, defaultTagIDs)

	tags := rowsByID(t, decodeTable(t, entries, "tags"))
	require.Len(t, tags, 2)
	var parentTag, childTag map[string]any
	for _, row := range tags {
		switch stringValue(t, row, "name") {
		case "Tools":
			parentTag = row
		case "Power Tools":
			childTag = row
		}
	}
	require.NotNil(t, parentTag)
	require.NotNil(t, childTag)
	assert.Nil(t, parentTag["tag_children"])
	assert.Equal(t, rowID(t, parentTag), childTag["tag_children"], "child tag must point at its parent tag")
	for _, tagID := range defaultTagIDs {
		assert.Contains(t, tags, tagID, "template default_tag_ids must reference fixture tags")
	}
	assert.Contains(t, defaultTagIDs, rowID(t, parentTag))
	assert.Contains(t, defaultTagIDs, rowID(t, childTag))

	templateFields := decodeTable(t, entries, "template_fields")
	require.NotEmpty(t, templateFields)
	for _, row := range templateFields {
		assert.Equal(t, templateID, row["entity_template_fields"])
	}
	assert.Equal(t, 1, countFieldType(templateFields, "text"))
	assert.Equal(t, 1, countFieldType(templateFields, "number"))

	tagEntities := decodeTable(t, entries, "tag_entities")
	require.NotEmpty(t, tagEntities)
	linkedTagIDs := make(map[string]struct{})
	for _, row := range tagEntities {
		tagID := stringValue(t, row, "tag_id")
		entityID := stringValue(t, row, "entity_id")
		assert.Contains(t, tags, tagID)
		assert.Contains(t, entities, entityID)
		linkedTagIDs[tagID] = struct{}{}
	}
	assert.Contains(t, linkedTagIDs, rowID(t, parentTag))
	assert.Contains(t, linkedTagIDs, rowID(t, childTag))

	entityFields := decodeTable(t, entries, "entity_fields")
	require.NotEmpty(t, entityFields)
	assert.Equal(t, 1, countFieldType(entityFields, "text"))
	for _, row := range entityFields {
		assert.Contains(t, entities, stringValue(t, row, "entity_fields"))
	}

	maintenanceEntries := decodeTable(t, entries, "maintenance_entries")
	require.NotEmpty(t, maintenanceEntries)
	for _, row := range maintenanceEntries {
		assert.Contains(t, entities, stringValue(t, row, "entity_id"))
		assert.NotEmpty(t, stringValue(t, row, "name"))
	}
}

func TestFixtureHasNoPersonalData(t *testing.T) {
	entries, err := Entries()
	require.NoError(t, err)

	rawForbidden := []string{
		"/Users/",
		`\Users\`,
	}
	textForbidden := append([]string{"@"}, rawForbidden...)
	for name, data := range entries {
		for _, marker := range rawForbidden {
			assert.NotContains(t, string(data), marker, "fixture entry %s must not contain %q", name, marker)
		}
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		var value any
		require.NoError(t, json.Unmarshal(data, &value), "decode %s", name)
		assertSyntheticJSON(t, name, value, textForbidden)
	}

	notifiers := decodeTable(t, entries, "notifiers")
	require.Len(t, notifiers, 1)
	assert.Equal(t, "https://example.invalid/synthetic-hook", notifiers[0]["url"])
}

func assertSyntheticJSON(t *testing.T, name string, value any, forbidden []string) {
	t.Helper()
	switch v := value.(type) {
	case string:
		for _, marker := range forbidden {
			assert.NotContains(t, v, marker, "fixture entry %s must not contain %q", name, marker)
		}
		if strings.HasPrefix(v, "[") || strings.HasPrefix(v, "{") {
			var nested any
			if err := json.Unmarshal([]byte(v), &nested); err == nil {
				assertSyntheticJSON(t, name, nested, forbidden)
			}
		}
	case []any:
		for _, item := range v {
			assertSyntheticJSON(t, name, item, forbidden)
		}
	case map[string]any:
		for _, item := range v {
			assertSyntheticJSON(t, name, item, forbidden)
		}
	}
}

func countFieldType(rows []map[string]any, fieldType string) int {
	count := 0
	for _, row := range rows {
		if row["type"] == fieldType {
			count++
		}
	}
	return count
}

func mapKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}
