# HomeBox v0.27.1 export fixture

`homebox-v0.27.1-export.zip` is a synthetic collection export matching
upstream HomeBox `v0.27.1` (`schemaVersion: 1`). It contains only generated
names, UUIDs, URLs (`example.invalid`) and small generated blobs; no real
archive or personal data is used.

The archive covers every table exported by HomeBox v0.27.1:

- `entity_types` (location and item types, one with a default template)
- `entity_templates` with `template_fields` and `default_tag_ids`
- `tags` with a parent/child link (`tag_children`) and `tag_entities`
- `entities` with nested locations/items (`entity_children`), a location
  override (`entity_location_entities`) and two entity types
- `entity_fields` (custom fields)
- `maintenance_entries`
- `attachments` (`photo`, `attachment`, `thumbnail`, linked both ways through
  `attachment_thumbnail`; no `size_bytes`, as in v0.27.1) with matching
  `attachments/{id}` blobs
- `notifiers`

Rebuild the archive after changing `generate.go`:

```sh
cd backend/internal/testutil/homeboxfixture/testdata
go run generate.go
```

The package helper in `..` embeds the archive and exposes `Bytes`, `Open`,
`ReadFile`, `Entries` and `ReadTable` for import tests.
