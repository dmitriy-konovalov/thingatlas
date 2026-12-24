// Command generate rebuilds the synthetic HomeBox v0.27.1 export fixture.
//
// Run it from this directory:
//
//	go run generate.go
//
// The generated archive contains only synthetic names, UUIDs, URLs and small
// generated blobs. It never reads or copies a real export archive.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"time"
)

const (
	outputName  = "homebox-v0.27.1-export.zip"
	fixtureTime = "2026-01-15T12:30:00Z"
)

const (
	groupID = "11111111-1111-4111-8111-111111111111"

	locationTypeID = "33333333-3333-4333-8333-000000000001"
	itemTypeID     = "33333333-3333-4333-8333-000000000002"

	templateID = "44444444-4444-4444-8444-000000000001"

	templateFieldNameID   = "55555555-5555-4555-8555-000000000001"
	templateFieldMonthsID = "55555555-5555-4555-8555-000000000002"

	parentTagID = "66666666-6666-4666-8666-000000000001"
	childTagID  = "66666666-6666-4666-8666-000000000002"

	homeLocationID   = "22222222-2222-4222-8222-000000000001"
	garageLocationID = "22222222-2222-4222-8222-000000000002"
	drillItemID      = "22222222-2222-4222-8222-000000000003"
	batteryItemID    = "22222222-2222-4222-8222-000000000004"

	voltageFieldID = "77777777-7777-4777-8777-000000000001"
	packCountField = "77777777-7777-4777-8777-000000000002"

	maintenanceID = "88888888-8888-4888-8888-000000000001"

	photoAttachmentID     = "99999999-9999-4999-8999-000000000001"
	manualAttachmentID    = "99999999-9999-4999-8999-000000000002"
	thumbnailAttachmentID = "99999999-9999-4999-8999-000000000003"

	notifierID = "aaaaaaaa-aaaa-4aaa-8aaa-000000000001"
	userID     = "bbbbbbbb-bbbb-4bbb-8bbb-000000000001"

	createdAt = "2026-01-10T08:00:00Z"
	updatedAt = "2026-01-15T12:30:00Z"
)

type exportEntry struct {
	name string
	data []byte
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	entries, err := buildEntries()
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, entry := range entries {
		header := &zip.FileHeader{
			Name:     entry.name,
			Method:   zip.Deflate,
			Modified: mustTime(fixtureTime),
		}
		w, err := zw.CreateHeader(header)
		if err != nil {
			return fmt.Errorf("create %s: %w", entry.name, err)
		}
		if _, err := w.Write(entry.data); err != nil {
			return fmt.Errorf("write %s: %w", entry.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("close zip: %w", err)
	}

	if err := os.WriteFile(filepath.Join(".", outputName), buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", outputName, err)
	}
	return nil
}

func buildEntries() ([]exportEntry, error) {
	photoPNG, err := syntheticPNG(8, 8, color.RGBA{R: 64, G: 120, B: 180, A: 255})
	if err != nil {
		return nil, err
	}
	thumbnailPNG, err := syntheticPNG(4, 4, color.RGBA{R: 96, G: 150, B: 200, A: 255})
	if err != nil {
		return nil, err
	}
	manualText := []byte("Synthetic cordless drill manual for the ThingAtlas import fixture.\n")

	tableRows := map[string][]map[string]any{
		"entity_types": {
			{
				"id":                           locationTypeID,
				"created_at":                   createdAt,
				"updated_at":                   updatedAt,
				"name":                         "Location",
				"description":                  "Synthetic location entity type",
				"is_location":                  1,
				"icon":                         "",
				"group_entity_types":           groupID,
				"entity_type_default_template": nil,
			},
			{
				"id":                           itemTypeID,
				"created_at":                   createdAt,
				"updated_at":                   updatedAt,
				"name":                         "Item",
				"description":                  "Synthetic item entity type",
				"is_location":                  0,
				"icon":                         "",
				"group_entity_types":           groupID,
				"entity_type_default_template": templateID,
			},
		},
		"entity_templates": {
			{
				"id":                        templateID,
				"created_at":                createdAt,
				"updated_at":                updatedAt,
				"name":                      "Power Tool Kit",
				"description":               "Synthetic template for cordless tools",
				"notes":                     "Template with default tags and template fields",
				"default_quantity":          1,
				"default_insured":           0,
				"default_name":              "Cordless Tool",
				"default_description":       "Synthetic tool created from a template",
				"default_manufacturer":      "Example Tools",
				"default_model_number":      "SYN-100",
				"default_lifetime_warranty": 0,
				"default_warranty_details":  "Synthetic warranty terms",
				"include_warranty_fields":   1,
				"include_purchase_fields":   1,
				"include_sold_fields":       0,
				"default_tag_ids":           mustJSONString([]string{parentTagID, childTagID}),
				"entity_template_location":  garageLocationID,
				"group_entity_templates":    groupID,
			},
		},
		"template_fields": {
			{
				"id":                     templateFieldNameID,
				"created_at":             createdAt,
				"updated_at":             updatedAt,
				"name":                   "Battery Voltage",
				"description":            "Synthetic template text field",
				"type":                   "text",
				"text_value":             "18V",
				"number_value":           nil,
				"boolean_value":          0,
				"time_value":             createdAt,
				"entity_template_fields": templateID,
			},
			{
				"id":                     templateFieldMonthsID,
				"created_at":             createdAt,
				"updated_at":             updatedAt,
				"name":                   "Warranty Months",
				"description":            "Synthetic template number field",
				"type":                   "number",
				"text_value":             nil,
				"number_value":           24,
				"boolean_value":          0,
				"time_value":             createdAt,
				"entity_template_fields": templateID,
			},
		},
		"tags": {
			{
				"id":           parentTagID,
				"created_at":   createdAt,
				"updated_at":   updatedAt,
				"name":         "Tools",
				"description":  "Synthetic parent tag",
				"color":        "#336699",
				"icon":         "mdi-wrench",
				"group_tags":   groupID,
				"tag_children": nil,
			},
			{
				"id":           childTagID,
				"created_at":   createdAt,
				"updated_at":   updatedAt,
				"name":         "Power Tools",
				"description":  "Synthetic child tag",
				"color":        "#339966",
				"icon":         "mdi-drill",
				"group_tags":   groupID,
				"tag_children": parentTagID,
			},
		},
		"entities": {
			entityRow(homeLocationID, "Home", "Synthetic top-level location", locationTypeID, "", "", false),
			entityRow(garageLocationID, "Garage", "Synthetic nested location", locationTypeID, homeLocationID, "", false),
			entityRow(drillItemID, "Cordless Drill", "Synthetic cordless drill", itemTypeID, garageLocationID, "", true),
			entityRow(batteryItemID, "Battery Pack", "Synthetic drill battery", itemTypeID, drillItemID, homeLocationID, false),
		},
		"entity_fields": {
			{
				"id":            voltageFieldID,
				"created_at":    createdAt,
				"updated_at":    updatedAt,
				"name":          "Voltage",
				"description":   "Synthetic battery voltage field",
				"type":          "text",
				"text_value":    "18V",
				"number_value":  nil,
				"boolean_value": 0,
				"time_value":    createdAt,
				"entity_fields": drillItemID,
			},
			{
				"id":            packCountField,
				"created_at":    createdAt,
				"updated_at":    updatedAt,
				"name":          "Pack Count",
				"description":   "Synthetic numeric custom field",
				"type":          "number",
				"text_value":    nil,
				"number_value":  2,
				"boolean_value": 0,
				"time_value":    createdAt,
				"entity_fields": batteryItemID,
			},
		},
		"maintenance_entries": {
			{
				"id":             maintenanceID,
				"created_at":     createdAt,
				"updated_at":     updatedAt,
				"date":           "2026-01-20T10:00:00Z",
				"scheduled_date": "0001-01-01T00:00:00Z",
				"name":           "Replace motor brushes",
				"description":    "Synthetic completed maintenance record",
				"cost":           15.5,
				"entity_id":      drillItemID,
			},
		},
		"attachments": {
			attachmentRow(photoAttachmentID, "photo", 1, "Cordless Drill Photo", "image/png", photoPNG, drillItemID, thumbnailAttachmentID),
			attachmentRow(manualAttachmentID, "attachment", 0, "Cordless Drill Manual", "text/plain; charset=utf-8", manualText, drillItemID, nil),
			attachmentRow(thumbnailAttachmentID, "thumbnail", 0, "Cordless Drill Photo Thumbnail", "image/png", thumbnailPNG, nil, photoAttachmentID),
		},
		"tag_entities": {
			{"tag_id": parentTagID, "entity_id": drillItemID},
			{"tag_id": childTagID, "entity_id": drillItemID},
			{"tag_id": childTagID, "entity_id": batteryItemID},
		},
		"notifiers": {
			{
				"id":         notifierID,
				"created_at": createdAt,
				"updated_at": updatedAt,
				"name":       "Synthetic webhook",
				"url":        "https://example.invalid/synthetic-hook",
				"is_active":  0,
				"group_id":   groupID,
				"user_id":    userID,
			},
		},
	}

	tableOrder := []string{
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

	counts := make(map[string]int, len(tableOrder))
	entries := make([]exportEntry, 0, len(tableOrder)+4)
	for _, table := range tableOrder {
		rows := tableRows[table]
		counts[table] = len(rows)
		data, err := json.Marshal(rows)
		if err != nil {
			return nil, fmt.Errorf("marshal %s: %w", table, err)
		}
		entries = append(entries, exportEntry{name: table + ".json", data: append(data, '\n')})
	}

	entries = append(entries,
		exportEntry{name: "attachments/" + photoAttachmentID, data: photoPNG},
		exportEntry{name: "attachments/" + manualAttachmentID, data: manualText},
		exportEntry{name: "attachments/" + thumbnailAttachmentID, data: thumbnailPNG},
	)

	manifestData, err := json.Marshal(map[string]any{
		"schemaVersion":  1,
		"exportedAt":     fixtureTime,
		"groupId":        groupID,
		"homeboxVersion": "v0.27.1",
		"counts":         counts,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal manifest: %w", err)
	}
	entries = append(entries, exportEntry{name: "manifest.json", data: append(manifestData, '\n')})
	return entries, nil
}

func entityRow(id, name, description, entityTypeID, parentID, locationOverrideID string, isDrill bool) map[string]any {
	var notes any
	var serialNumber any
	var manufacturer any
	var modelNumber any
	var warrantyDetails any
	var warrantyExpires any
	var purchaseDate any
	var purchaseFrom any
	var purchasePrice float64
	assetID := 0
	quantity := 1
	if isDrill {
		notes = "Synthetic drill notes"
		serialNumber = "SYN-SN-001"
		manufacturer = "Example Tools"
		modelNumber = "SYN-100"
		warrantyDetails = "Synthetic two-year warranty"
		warrantyExpires = "2028-12-01T00:00:00Z"
		purchaseDate = "2025-12-01T00:00:00Z"
		purchaseFrom = "Example Store"
		purchasePrice = 129.5
		assetID = 101
	}
	if id == batteryItemID {
		quantity = 2
		assetID = 102
		manufacturer = "Example Tools"
		modelNumber = "SYN-BAT-2"
	}

	var parent, locationOverride any
	if parentID != "" {
		parent = parentID
	}
	if locationOverrideID != "" {
		locationOverride = locationOverrideID
	}

	return map[string]any{
		"id":                          id,
		"created_at":                  createdAt,
		"updated_at":                  updatedAt,
		"name":                        name,
		"description":                 description,
		"import_ref":                  "",
		"notes":                       notes,
		"quantity":                    quantity,
		"insured":                     0,
		"archived":                    0,
		"asset_id":                    assetID,
		"sync_child_entity_locations": 0,
		"serial_number":               serialNumber,
		"model_number":                modelNumber,
		"manufacturer":                manufacturer,
		"lifetime_warranty":           0,
		"warranty_expires":            warrantyExpires,
		"warranty_details":            warrantyDetails,
		"purchase_date":               purchaseDate,
		"purchase_from":               purchaseFrom,
		"purchase_price":              purchasePrice,
		"sold_date":                   nil,
		"sold_to":                     nil,
		"sold_price":                  0,
		"sold_notes":                  nil,
		"group_entities":              groupID,
		"entity_type_entities":        entityTypeID,
		"entity_children":             parent,
		"entity_location_entities":    locationOverride,
	}
}

func attachmentRow(id, typ string, primary int, title, mimeType string, content []byte, entityID, thumbnailID any) map[string]any {
	// HomeBox v0.27.1 did not export size_bytes on attachment rows.
	hash := sha256.Sum256(content)
	var entity, thumbnail any
	if entityID != nil && entityID != "" {
		entity = entityID
	}
	if thumbnailID != nil {
		thumbnail = thumbnailID
	}
	return map[string]any{
		"id":                   id,
		"created_at":           createdAt,
		"updated_at":           updatedAt,
		"type":                 typ,
		"primary":              primary,
		"title":                title,
		"path":                 groupID + "/documents/" + hex.EncodeToString(hash[:]),
		"mime_type":            mimeType,
		"entity_attachments":   entity,
		"attachment_thumbnail": thumbnail,
	}
}

func syntheticPNG(width, height int, fill color.RGBA) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, fill)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode png: %w", err)
	}
	return buf.Bytes(), nil
}

func mustJSONString(values []string) string {
	data, err := json.Marshal(values)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func mustTime(value string) time.Time {
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}
