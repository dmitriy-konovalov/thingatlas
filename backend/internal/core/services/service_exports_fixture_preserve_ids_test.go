package services

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	entdialect "entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gocloud.dev/blob"

	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
	"github.com/sysadminsmedia/homebox/backend/internal/testutil/homeboxfixture"
)

const tagsGroupColumn = "group_tags"

// TestImportHomeBoxV0271FixturePreservesIDs replays the synthetic fixture with
// preserveIds=true and verifies that every table with a primary key keeps its
// archive UUID while group/user columns and attachment paths are still
// rewritten, and that every FK (including deferred/self/thumbnail links)
// resolves to the original value.
func TestImportHomeBoxV0271FixturePreservesIDs(t *testing.T) {
	runSQLiteFixtureImportMode(t, "fixture-preserve-ids-", true)
}

// TestImportHomeBoxV0271FixtureRegeneratesIDs covers the default preserveIds=
// false mode: every imported row receives a fresh UUID and still references
// the imported rows in its collection.
func TestImportHomeBoxV0271FixtureRegeneratesIDs(t *testing.T) {
	runSQLiteFixtureImportMode(t, "fixture-regenerate-ids-", false)
}

func runSQLiteFixtureImportMode(t *testing.T, groupPrefix string, preserveIDs bool) {
	t.Helper()
	ctx := context.Background()
	dst, err := tRepos.Groups.GroupCreate(ctx, groupPrefix+fk.Str(6), uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, wipeGroup(ctx, tClient.Sql(), "sqlite3", dst.ID))
	})

	importHomeBoxFixtureForTest(t, ctx, tRepos, tSvc.Exports, dst.ID, tUser.ID, "sqlite3", preserveIDs)
	assertHomeBoxFixtureImported(t, ctx, tClient.Sql(), "sqlite3", tRepos, dst.ID, tUser.ID, preserveIDs)
}

// TestPostgresImportHomeBoxV0271FixturePreserveIDs runs the same fixture checks
// on PostgreSQL. Each mode gets its own disposable database and is opt-in via
// TEST_POSTGRES_URL, matching the other PostgreSQL test suites.
func TestPostgresImportHomeBoxV0271FixturePreserveIDs(t *testing.T) {
	for _, tc := range []struct {
		name        string
		preserveIDs bool
	}{
		{name: "preserve IDs", preserveIDs: true},
		{name: "regenerate IDs", preserveIDs: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client, repos, svc := newPostgresImportTestEnv(t)

			dst := createImportSandboxGroup(t, ctx, client.Sql(), "postgres", repos, "pg-fixture-import-")
			user := createPostgresImportUser(t, ctx, repos, dst)

			importHomeBoxFixtureForTest(t, ctx, repos, svc, dst, user.ID, "postgres", tc.preserveIDs)
			assertHomeBoxFixtureImported(t, ctx, client.Sql(), "postgres", repos, dst, user.ID, tc.preserveIDs)
		})
	}
}

func newPostgresImportTestEnv(t *testing.T) (*ent.Client, *repo.AllRepos, *ExportService) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping PostgreSQL import check")
	}

	cfg, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	root := stdlib.OpenDB(*cfg)
	name := "import_preserve_ids_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	identifier := pgx.Identifier{name}.Sanitize()
	_, err = root.ExecContext(t.Context(), "CREATE DATABASE "+identifier)
	require.NoError(t, err)

	cfg.Database = name
	db := stdlib.OpenDB(*cfg)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(entdialect.Postgres, db)))
	require.NoError(t, client.Schema.Create(t.Context()))
	t.Cleanup(func() {
		_ = client.Close()
		_, _ = root.Exec("DROP DATABASE " + identifier + " WITH (FORCE)")
		_ = root.Close()
	})

	storage := config.Storage{
		PrefixPath: "/",
		ConnString: "file://" + t.TempDir(),
	}
	repos := repo.New(client, tbus, storage, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	svc := New(repos,
		WithExportPlumbing(tbus, client, storage, "mem://{{ .Topic }}", "postgres"),
	).Exports
	return client, repos, svc
}

func importHomeBoxFixtureForTest(
	t *testing.T,
	ctx context.Context,
	repos *repo.AllRepos,
	svc *ExportService,
	gid, userID uuid.UUID,
	dialect string,
	preserveIDs bool,
) {
	t.Helper()
	archive, err := homeboxfixture.Bytes()
	require.NoError(t, err)
	_, finished := runStagedImport(t, ctx, repos, svc, gid, userID, archive, preserveIDs)
	require.Equal(t, "completed", finished.Status, "fixture import failed on %s: %s", dialect, finished.Error)
}

func loadHomeBoxFixtureTables(t *testing.T) (map[string][]map[string]any, map[string][]byte) {
	t.Helper()
	entries, err := homeboxfixture.Entries()
	require.NoError(t, err)
	tables := make(map[string][]map[string]any, len(exportTables))
	for _, spec := range exportTables {
		data, ok := entries[spec.name+".json"]
		if !ok {
			continue
		}
		var rows []map[string]any
		require.NoError(t, json.Unmarshal(data, &rows))
		tables[spec.name] = rows
	}
	return tables, entries
}

func assertHomeBoxFixtureImported(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	repos *repo.AllRepos,
	gid, userID uuid.UUID,
	preserveIDs bool,
) {
	t.Helper()
	fixtureTables, entries := loadHomeBoxFixtureTables(t)
	actualIDsByTable := assertFixtureRowsAndRelations(t, ctx, db, dialect, gid, userID, preserveIDs, fixtureTables)
	assertFixtureImportedHistory(t, ctx, db, dialect, repos, gid, userID, actualIDsByTable)
	assertFixtureTemplateDefaultTags(t, ctx, db, dialect, gid, preserveIDs, fixtureTables, actualIDsByTable)
	assertFixtureTagEntities(t, ctx, db, dialect, gid, preserveIDs, fixtureTables, actualIDsByTable)
	assertFixtureAttachments(t, ctx, db, dialect, repos, gid, preserveIDs, fixtureTables, entries)
}

// assertFixtureImportedHistory checks that importing the old HomeBox fixture
// (which has no entity_history_events.json) synthesizes exactly one imported
// event per entity, attributed to the importing user with source "import".
func assertFixtureImportedHistory(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	repos *repo.AllRepos,
	gid, userID uuid.UUID,
	actualIDsByTable map[string]map[string]struct{},
) {
	t.Helper()
	user, err := repos.Users.GetOneID(ctx, userID)
	require.NoError(t, err)

	entityRows := queryImportScopedRows(t, ctx, db, dialect, gid, tableSpecByExportName(t, entitiesTable))
	entityNames := make(map[string]string, len(entityRows))
	for _, row := range entityRows {
		entityNames[importValueString(row["id"])] = importValueString(row["name"])
	}
	require.Len(t, entityNames, len(actualIDsByTable[entitiesTable]),
		"every imported fixture entity must be present")

	historyRows := queryImportScopedRows(t, ctx, db, dialect, gid, tableSpecByExportName(t, "entity_history_events"))
	require.Len(t, historyRows, len(entityNames),
		"old archive import must synthesize one imported event per entity")

	seenEntities := make(map[string]struct{}, len(historyRows))
	for _, row := range historyRows {
		entityID := importValueString(row["entity_id"])
		_, ok := entityNames[entityID]
		assert.True(t, ok, "imported history entity_id %q must reference an imported entity", entityID)
		_, duplicate := seenEntities[entityID]
		assert.False(t, duplicate, "entity %s must have exactly one synthesized imported event", entityID)
		seenEntities[entityID] = struct{}{}

		assert.Equal(t, gid.String(), importValueString(row["group_id"]))
		assert.Equal(t, string(repo.HistoryKindImported), importValueString(row["kind"]))
		assert.Equal(t, string(repo.HistorySourceImport), importValueString(row["source"]))
		assert.Equal(t, string(repo.HistoryActorUser), importValueString(row["actor_kind"]))
		assert.Equal(t, userID.String(), importValueString(row["actor_user_id"]))
		assert.Equal(t, user.Name, importValueString(row["actor_name"]))
		assert.Empty(t, importValueString(row["app_key_id"]))

		var payload map[string]any
		require.NoError(t, json.Unmarshal([]byte(importValueString(row["payload"])), &payload))
		for _, key := range []string{historyLocationKey, historyParentKey} {
			value, present := payload[key]
			require.True(t, present, "imported payload must carry %q", key)
			if value == nil {
				continue
			}
			ref, ok := value.(map[string]any)
			require.True(t, ok, "imported payload %q must be a named ref or null", key)
			refID, _ := ref["id"].(string)
			refName, _ := ref["name"].(string)
			assert.Equal(t, entityNames[refID], refName,
				"imported payload %q must snapshot an imported entity", key)
		}
	}
}

func assertFixtureTemplateDefaultTags(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	gid uuid.UUID,
	preserveIDs bool,
	fixtureTables map[string][]map[string]any,
	actualIDsByTable map[string]map[string]struct{},
) {
	t.Helper()
	templates := queryImportScopedRows(t, ctx, db, dialect, gid, tableSpecByExportName(t, "entity_templates"))
	require.Len(t, templates, len(fixtureTables["entity_templates"]))
	require.Len(t, templates, 1, "fixture assertion expects a single template")
	actualByID := make(map[string]map[string]any, len(templates))
	for _, row := range templates {
		actualByID[importValueString(row["id"])] = row
	}
	for _, fixtureRow := range fixtureTables["entity_templates"] {
		fixtureID := importValueString(fixtureRow["id"])
		var actual map[string]any
		if preserveIDs {
			var ok bool
			actual, ok = actualByID[fixtureID]
			require.True(t, ok, "template %s must keep its archive id", fixtureID)
		} else {
			actual = templates[0]
		}
		actualTagIDs := importUUIDList(t, actual["default_tag_ids"])
		require.NotEmpty(t, actualTagIDs, "template default_tag_ids must be imported")
		for _, tagID := range actualTagIDs {
			assert.Contains(t, actualIDsByTable["tags"], tagID,
				"template default_tag_ids must reference a tag in the destination collection")
		}
		if preserveIDs {
			expectedTagIDs := importUUIDList(t, fixtureRow["default_tag_ids"])
			assert.ElementsMatch(t, expectedTagIDs, actualTagIDs,
				"preserveIds=true must keep the original tag IDs in default_tag_ids")
		} else {
			fixtureTagIDs := importUUIDList(t, fixtureRow["default_tag_ids"])
			for _, tagID := range actualTagIDs {
				assert.NotContains(t, fixtureTagIDs, tagID,
					"default mode must remap default_tag_ids to new tag IDs")
			}
		}
	}
}

func importUUIDList(t *testing.T, value any) []string {
	t.Helper()
	var raw []byte
	switch v := value.(type) {
	case string:
		raw = []byte(v)
	case []byte:
		raw = v
	default:
		t.Fatalf("expected JSON-encoded UUID array, got %T", value)
	}
	var out []string
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func assertFixtureRowsAndRelations(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	gid, userID uuid.UUID,
	preserveIDs bool,
	fixtureTables map[string][]map[string]any,
) map[string]map[string]struct{} {
	t.Helper()
	actualIDsByTable := make(map[string]map[string]struct{}, len(exportTables))
	for _, spec := range exportTables {
		fixtureRows := fixtureTables[spec.name]
		if spec.name == "entity_history_events" && len(fixtureRows) == 0 {
			// The HomeBox v0.27.1 fixture predates entity history; import
			// synthesizes one imported event per entity instead of restoring
			// archive rows. assertFixtureImportedHistory checks them.
			continue
		}
		actualRows := queryImportScopedRows(t, ctx, db, dialect, gid, spec)
		require.Len(t, actualRows, len(fixtureRows), "%s row count", spec.name)
		if spec.pkCol == "" {
			continue
		}

		actualByID := make(map[string]map[string]any, len(actualRows))
		actualIDs := make(map[string]struct{}, len(actualRows))
		for _, actual := range actualRows {
			id := importValueString(actual[spec.pkCol])
			require.NotEmpty(t, id, "%s.%s must not be empty", spec.name, spec.pkCol)
			_, parseErr := uuid.Parse(id)
			require.NoError(t, parseErr, "%s.%s must be a UUID, got %q", spec.name, spec.pkCol, id)
			_, duplicate := actualByID[id]
			require.False(t, duplicate, "%s has duplicate id %s", spec.name, id)
			actualByID[id] = actual
			actualIDs[id] = struct{}{}
		}
		actualIDsByTable[spec.name] = actualIDs

		fixtureIDs := make(map[string]struct{}, len(fixtureRows))
		for _, fixtureRow := range fixtureRows {
			fixtureID := importValueString(fixtureRow[spec.pkCol])
			fixtureIDs[fixtureID] = struct{}{}
			if !preserveIDs {
				continue
			}

			actual, ok := actualByID[fixtureID]
			require.True(t, ok, "%s must keep archive id %s", spec.name, fixtureID)
			assertFixtureRowRelations(t, spec, gid, userID, fixtureRow, actual)
		}
		if preserveIDs {
			assert.Equal(t, fixtureIDs, actualIDs, "%s must preserve every archive primary key", spec.name)
		} else {
			for fixtureID := range fixtureIDs {
				assert.NotContains(t, actualIDs, fixtureID, "%s must not keep archive id %s", spec.name, fixtureID)
			}
		}
	}
	return actualIDsByTable
}

func assertFixtureRowRelations(t *testing.T, spec tableSpec, gid, userID uuid.UUID, fixtureRow, actual map[string]any) {
	t.Helper()
	for _, col := range spec.groupCols {
		assert.Equal(t, gid.String(), importValueString(actual[col]),
			"%s.%s must be rewritten to the destination collection", spec.name, col)
	}
	for _, col := range spec.userCols {
		assert.Equal(t, userID.String(), importValueString(actual[col]),
			"%s.%s must be rewritten to the importing user", spec.name, col)
	}
	for col := range spec.fkCols {
		assert.Equal(t, importValueString(fixtureRow[col]), importValueString(actual[col]),
			"%s.%s must keep the source FK value", spec.name, col)
	}
	for col := range spec.deferCols {
		assert.Equal(t, importValueString(fixtureRow[col]), importValueString(actual[col]),
			"%s.%s must resolve the deferred FK to the source value", spec.name, col)
	}
}

func assertFixtureTagEntities(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	gid uuid.UUID,
	preserveIDs bool,
	fixtureTables map[string][]map[string]any,
	actualIDsByTable map[string]map[string]struct{},
) {
	t.Helper()
	tagEntities := queryImportScopedRows(t, ctx, db, dialect, gid, tableSpecByExportName(t, "tag_entities"))
	if preserveIDs {
		assert.ElementsMatch(t, importRelationPairs(fixtureTables["tag_entities"]), importRelationPairs(tagEntities),
			"tag_entities links must survive unchanged")
		return
	}
	for _, actual := range tagEntities {
		assert.Contains(t, actualIDsByTable["tags"], importValueString(actual["tag_id"]))
		assert.Contains(t, actualIDsByTable[entitiesTable], importValueString(actual["entity_id"]))
	}
}

func assertFixtureAttachments(
	t *testing.T,
	ctx context.Context,
	db *sql.DB,
	dialect string,
	repos *repo.AllRepos,
	gid uuid.UUID,
	preserveIDs bool,
	fixtureTables map[string][]map[string]any,
	entries map[string][]byte,
) {
	t.Helper()
	attachments := queryImportScopedRows(t, ctx, db, dialect, gid, tableSpecByExportName(t, "attachments"))
	attachmentsByID := make(map[string]map[string]any, len(attachments))
	attachmentsByPath := make(map[string]map[string]any, len(attachments))
	for _, actual := range attachments {
		attachmentsByID[importValueString(actual["id"])] = actual
		attachmentsByPath[importValueString(actual["path"])] = actual
	}
	bucket, err := blob.OpenBucket(ctx, repos.Attachments.GetConnString())
	require.NoError(t, err)
	defer func() { _ = bucket.Close() }()
	expectedSizes, expectedTotal := fixtureAttachmentSizes(t)
	for _, fixtureRow := range fixtureTables["attachments"] {
		fixtureID := importValueString(fixtureRow["id"])
		fixtureTitle := importValueString(fixtureRow["title"])
		fixturePath := importValueString(fixtureRow["path"])
		expectedPath := strings.Replace(fixturePath, homeboxfixture.GroupID+"/", gid.String()+"/", 1)
		var actual map[string]any
		if preserveIDs {
			actual = attachmentsByID[fixtureID]
			require.NotNil(t, actual, "attachment %s must keep its archive id", fixtureID)
		} else {
			actual = attachmentsByPath[expectedPath]
			require.NotNil(t, actual, "attachment path %s must be inserted", expectedPath)
		}
		assert.Equal(t, expectedPath, importValueString(actual["path"]),
			"attachment path must be rewritten to the destination collection")
		stored, err := bucket.ReadAll(ctx, repos.Attachments.GetFullPath(expectedPath))
		require.NoError(t, err, "attachment blob for %s must be restored", fixtureID)
		assert.Equal(t, entries["attachments/"+fixtureID], stored)
		expectedSize, ok := expectedSizes[fixtureTitle]
		require.True(t, ok, "fixture attachment %q missing from expected sizes", fixtureTitle)
		assert.Equal(t, expectedSize, importValueInt64(t, actual["size_bytes"]),
			"attachment %s size_bytes must match restored blob", fixtureID)
	}

	var groupAttachmentBytes int64
	err = db.QueryRowContext(ctx,
		"SELECT attachment_bytes FROM groups WHERE id = "+placeholder(dialect, 1), gid.String()).
		Scan(&groupAttachmentBytes)
	require.NoError(t, err)
	assert.Equal(t, expectedTotal, groupAttachmentBytes,
		"groups.attachment_bytes must match unique restored blob paths including thumbnails")
}

func importValueInt64(t *testing.T, v any) int64 {
	t.Helper()
	n, err := strconv.ParseInt(importValueString(v), 10, 64)
	require.NoError(t, err, "value %v must be an integer", v)
	return n
}

func tableSpecByExportName(t *testing.T, name string) tableSpec {
	t.Helper()
	for _, spec := range exportTables {
		if spec.name == name {
			return spec
		}
	}
	t.Fatalf("export table %q not found", name)
	return tableSpec{}
}

func queryImportScopedRows(t *testing.T, ctx context.Context, db *sql.DB, dialect string, gid uuid.UUID, spec tableSpec) []map[string]any {
	t.Helper()
	q := "SELECT * FROM " + quoteIdent(dialect, spec.name)
	var args []any
	if spec.scope != "" {
		q += " WHERE " + rebindPlaceholders(spec.scope, dialect)
		for i := 0; i < strings.Count(spec.scope, "?"); i++ {
			args = append(args, gid.String())
		}
	}
	rows, err := db.QueryContext(ctx, q, args...)
	require.NoError(t, err)
	return scanImportRows(t, rows)
}

// scanImportRows reads every row as a column map, closing rows before
// returning. SQLite drivers may hand back []byte for text columns; normalize
// those to strings so callers get stable values across engines.
func scanImportRows(t *testing.T, rows *sql.Rows) []map[string]any {
	t.Helper()
	defer func() { _ = rows.Close() }()

	columns, err := rows.Columns()
	require.NoError(t, err)
	out := make([]map[string]any, 0)
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		require.NoError(t, rows.Scan(pointers...))
		row := make(map[string]any, len(columns))
		for i, column := range columns {
			switch value := values[i].(type) {
			case []byte:
				row[column] = string(value)
			default:
				row[column] = value
			}
		}
		out = append(out, row)
	}
	require.NoError(t, rows.Err())
	return out
}

func importValueString(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

type tagEntityRelation struct {
	tagID    string
	entityID string
}

func importRelationPairs(rows []map[string]any) []tagEntityRelation {
	pairs := make([]tagEntityRelation, 0, len(rows))
	for _, row := range rows {
		pairs = append(pairs, tagEntityRelation{
			tagID:    importValueString(row["tag_id"]),
			entityID: importValueString(row["entity_id"]),
		})
	}
	return pairs
}

func TestRemapImportRowPreserveIDs(t *testing.T) {
	gid := uuid.New()
	userID := uuid.New()
	srcGID := uuid.New()
	spec := tableSpec{
		name:      "tags",
		pkCol:     "id",
		groupCols: []string{tagsGroupColumn},
	}
	remapFK := func(_ string, v any) (any, error) { return v, nil }

	t.Run("preserve valid UUID and identity mapping", func(t *testing.T) {
		oldID := uuid.NewString()
		row := map[string]any{"id": oldID, tagsGroupColumn: srcGID.String()}
		var mappedOld, mappedNew string
		newID, err := remapImportRow(row, spec, gid, userID, srcGID, true, remapFK,
			func(table, oldID, newID string) {
				assert.Equal(t, "tags", table)
				mappedOld, mappedNew = oldID, newID
			})
		require.NoError(t, err)
		assert.Equal(t, oldID, newID)
		assert.Equal(t, oldID, row["id"])
		assert.Equal(t, gid.String(), row[tagsGroupColumn])
		assert.Equal(t, oldID, mappedOld)
		assert.Equal(t, oldID, mappedNew)
	})

	t.Run("preserve canonicalizes non-canonical UUID and maps both forms", func(t *testing.T) {
		canonical := uuid.NewString()
		row := map[string]any{"id": strings.ToUpper(canonical), tagsGroupColumn: srcGID.String()}
		mappings := make(map[string]string)
		newID, err := remapImportRow(row, spec, gid, userID, srcGID, true, remapFK,
			func(_ string, oldID, newID string) { mappings[oldID] = newID })
		require.NoError(t, err)
		assert.Equal(t, canonical, newID)
		assert.Equal(t, canonical, row["id"])
		assert.Equal(t, canonical, mappings[strings.ToUpper(canonical)])
		assert.Equal(t, canonical, mappings[canonical])
	})

	t.Run("preserve rejects invalid UUID", func(t *testing.T) {
		row := map[string]any{"id": "not-a-uuid", tagsGroupColumn: srcGID.String()}
		_, err := remapImportRow(row, spec, gid, userID, srcGID, true, remapFK,
			func(string, string, string) {})
		require.ErrorContains(t, err, "not a valid UUID")
	})

	t.Run("preserve rejects missing primary key", func(t *testing.T) {
		row := map[string]any{tagsGroupColumn: srcGID.String()}
		_, err := remapImportRow(row, spec, gid, userID, srcGID, true, remapFK,
			func(string, string, string) {})
		require.ErrorContains(t, err, "is missing")
	})

	t.Run("default mode generates a new UUID", func(t *testing.T) {
		oldID := uuid.NewString()
		row := map[string]any{"id": oldID, tagsGroupColumn: srcGID.String()}
		var mappedOld, mappedNew string
		newID, err := remapImportRow(row, spec, gid, userID, srcGID, false, remapFK,
			func(table, oldID, newID string) {
				assert.Equal(t, "tags", table)
				mappedOld, mappedNew = oldID, newID
			})
		require.NoError(t, err)
		assert.NotEqual(t, oldID, newID)
		_, err = uuid.Parse(newID)
		require.NoError(t, err)
		assert.Equal(t, newID, row["id"])
		assert.Equal(t, oldID, mappedOld)
		assert.Equal(t, newID, mappedNew)
	})
}

func TestLookupRemappedIDResolvesCanonicalRepresentation(t *testing.T) {
	id := uuid.NewString()
	idMap := map[string]map[string]string{"tags": {id: id}}

	got, ok := lookupRemappedID(idMap, "tags", strings.ToUpper(id))
	require.True(t, ok)
	assert.Equal(t, id, got)

	_, ok = lookupRemappedID(idMap, "tags", "not-a-uuid")
	assert.False(t, ok)
	_, ok = lookupRemappedID(idMap, "missing", id)
	assert.False(t, ok)
}
