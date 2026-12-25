package repo

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytemplate"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/templatefield"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/usergroup"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
)

type offlineBasisFixture struct {
	group         Group
	user          UserOut
	tag           TagOut
	location      EntityOut
	item          EntityOut
	itemType      EntityTypeSummary
	template      EntityTemplateOut
	maintenanceID uuid.UUID
	attachment    *ent.Attachment
}

func seedOfflineBasis(t *testing.T, client *ent.Client, repos *AllRepos, prefix string) *offlineBasisFixture {
	t.Helper()
	ctx := context.Background()

	group, err := repos.Groups.GroupCreate(ctx, "Write basis "+prefix, uuid.Nil)
	require.NoError(t, err)
	user, err := repos.Users.Create(ctx, UserCreate{
		Name:           "Basis owner",
		Email:          uuid.NewString() + "@example.test",
		DefaultGroupID: group.ID,
		IsOwner:        true,
	})
	require.NoError(t, err)

	tag, err := repos.Tags.Create(ctx, group.ID, TagCreate{Name: "Tools " + prefix, Description: "Hand tools"})
	require.NoError(t, err)

	locationType, err := repos.EntityTypes.GetDefault(ctx, group.ID, true)
	require.NoError(t, err)
	location, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
		Name:         "Workshop " + prefix,
		EntityTypeID: locationType.ID,
	})
	require.NoError(t, err)

	defaultName := "Cordless drill"
	defaultLocation := uuid.Nil
	_ = defaultLocation
	defaultTags := []uuid.UUID{tag.ID}
	template, err := repos.EntityTemplates.Create(ctx, group.ID, EntityTemplateCreate{
		Name:              "Drill template " + prefix,
		Description:       "A drill",
		Notes:             "Template notes",
		DefaultName:       &defaultName,
		DefaultLocationID: location.ID,
		DefaultTagIDs:     &defaultTags,
		Fields: []TemplateField{
			{Type: "text", Name: testVoltageName, TextValue: "18 V"},
		},
	})
	require.NoError(t, err)

	itemType, err := repos.EntityTypes.Create(ctx, group.ID, EntityTypeCreate{
		Name:              "Powered tool " + prefix,
		DefaultTemplateID: &template.ID,
	})
	require.NoError(t, err)

	item, err := repos.Entities.Create(ctx, group.ID, EntityCreate{
		Name:         "Cordless drill " + prefix,
		Description:  "18 V",
		ParentID:     location.ID,
		EntityTypeID: itemType.ID,
		Quantity:     2,
		TagIDs:       []uuid.UUID{tag.ID},
	})
	require.NoError(t, err)
	item, err = repos.Entities.UpdateByGroup(ctx, group.ID, EntityUpdate{
		ID:           item.ID,
		Name:         item.Name,
		Description:  item.Description,
		ParentID:     location.ID,
		EntityTypeID: itemType.ID,
		Quantity:     2,
		TagIDs:       []uuid.UUID{tag.ID},
		Fields: []EntityFieldData{
			{Name: testVoltageName, Type: "text", TextValue: "18 V"},
		},
	})
	require.NoError(t, err)

	maintenance, err := repos.MaintEntry.Create(ctx, group.ID, item.ID, MaintenanceEntryCreate{
		ScheduledDate: types.DateFromString("2027-01-15"),
		Name:          "Check battery",
		Description:   "",
		Cost:          0,
	})
	require.NoError(t, err)

	photo, err := repos.Attachments.Create(ctx, item.ID, ItemCreateAttachment{
		Title:   "drill.png",
		Content: bytes.NewReader(attachmentTestPNG(t, 7)),
	}, attachment.TypePhoto, true)
	require.NoError(t, err)

	return &offlineBasisFixture{
		group:         group,
		user:          user,
		tag:           tag,
		location:      location,
		item:          item,
		itemType:      itemType,
		template:      template,
		maintenanceID: maintenance.ID,
		attachment:    photo,
	}
}

func runOfflineWriteBasisSnapshot(t *testing.T, client *ent.Client, repos *AllRepos) {
	t.Helper()
	ctx := context.Background()
	f := seedOfflineBasis(t, client, repos, "A")

	foreign := seedOfflineBasis(t, client, repos, "ForeignSecret")

	snapshot, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)

	require.NotNil(t, snapshot.Write)
	assert.Equal(t, 1, snapshot.Write.ContractVersion)
	assert.GreaterOrEqual(t, snapshot.Write.StateRevision, int64(0))
	assert.Equal(t, "epoch_basis_test", snapshot.Write.InstanceEpoch)
	incarnation, ok, err := repos.Groups.OfflineMembershipIncarnation(ctx, f.group.ID, f.user.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.NotEmpty(t, incarnation)
	assert.Equal(t, incarnation, snapshot.Write.MembershipID)

	require.NotNil(t, snapshot.Tags)
	require.Len(t, snapshot.Tags, 1)
	assert.Contains(t, snapshot.Tags[0].Version, "ver_")
	assert.Equal(t, "Tools A", snapshot.Tags[0].Name)

	require.Len(t, snapshot.EntityTypes, 2) // default location plus custom item type
	var customType *OfflineSnapshotEntityType
	for i := range snapshot.EntityTypes {
		assert.Contains(t, snapshot.EntityTypes[i].Version, "ver_")
		if snapshot.EntityTypes[i].ID == f.itemType.ID {
			customType = &snapshot.EntityTypes[i]
		}
	}
	require.NotNil(t, customType)
	require.NotNil(t, customType.DefaultTemplateID)
	assert.Equal(t, f.template.ID, *customType.DefaultTemplateID)

	require.NotNil(t, snapshot.Templates)
	require.Len(t, snapshot.Templates, 1)
	assert.Contains(t, snapshot.Templates[0].Version, "ver_")
	assert.Equal(t, f.template.ID, snapshot.Templates[0].ID)
	assert.Equal(t, f.location.ID, *snapshot.Templates[0].DefaultLocationID)
	assert.Equal(t, []uuid.UUID{f.tag.ID}, snapshot.Templates[0].DefaultTagIDs)
	require.Len(t, snapshot.Templates[0].Fields, 1)
	assert.Equal(t, testVoltageName, snapshot.Templates[0].Fields[0].Name)

	require.NotNil(t, snapshot.MaintenanceEntries)
	require.Len(t, snapshot.MaintenanceEntries, 1)
	assert.Contains(t, snapshot.MaintenanceEntries[0].Version, "ver_")
	assert.Equal(t, f.item.ID, snapshot.MaintenanceEntries[0].EntityID)
	require.NotNil(t, snapshot.MaintenanceEntries[0].ScheduledDate)
	assert.Equal(t, "2027-01-15", *snapshot.MaintenanceEntries[0].ScheduledDate)
	assert.Nil(t, snapshot.MaintenanceEntries[0].CompletedDate)
	assert.Equal(t, "0", snapshot.MaintenanceEntries[0].Cost)

	var item *OfflineSnapshotEntity
	for i := range snapshot.Entities {
		assert.Contains(t, snapshot.Entities[i].Version, "ver_")
		if snapshot.Entities[i].ID == f.item.ID {
			item = &snapshot.Entities[i]
		}
	}
	require.NotNil(t, item)
	assert.Equal(t, f.item.ID, item.ID)
	require.Len(t, item.Attachments, 1)
	assert.Equal(t, f.attachment.ID, item.Attachments[0].ID)
	assert.Contains(t, item.Attachments[0].Version, "ver_")

	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	body := string(raw)
	assert.NotContains(t, body, foreign.group.ID.String())
	assert.NotContains(t, body, foreign.item.Name)
	assert.NotContains(t, body, foreign.template.ID.String())
	assert.NotContains(t, body, foreign.tag.ID.String())
	assert.NotContains(t, body, f.attachment.Path)

	// The plain snapshot repository method stays read-only (no write basis),
	// while still carrying the editable records and versions.
	readOnly, err := repos.Entities.OfflineSnapshot(ctx, f.group.ID)
	require.NoError(t, err)
	assert.Nil(t, readOnly.Write)
	assert.NotEmpty(t, readOnly.Tags)
	require.Len(t, readOnly.Templates, 1)
	require.Len(t, readOnly.MaintenanceEntries, 1)

	// Legacy memberships (NULL or nil UUID incarnation) map to a stable
	// non-empty token and still receive a valid write basis.
	_, err = client.UserGroup.Update().
		Where(usergroup.UserID(f.user.ID), usergroup.GroupID(f.group.ID)).
		ClearMembershipID().
		Save(ctx)
	require.NoError(t, err)
	legacy, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	require.NotNil(t, legacy.Write)
	assert.Equal(t, OfflineLegacyMembershipID, legacy.Write.MembershipID)
	assert.NotEmpty(t, legacy.Write.MembershipID)

	// A member removed and reinvited gets a new membership incarnation.
	_, err = client.UserGroup.Update().
		Where(usergroup.UserID(f.user.ID), usergroup.GroupID(f.group.ID)).
		SetMembershipID(uuid.New()).
		Save(ctx)
	require.NoError(t, err)
	reinvited, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	require.NotNil(t, reinvited.Write)
	assert.NotEqual(t, legacy.Write.MembershipID, reinvited.Write.MembershipID)
	assert.NotEmpty(t, reinvited.Write.MembershipID)

	// Relevant online changes bump stateRevision and the covered versions.
	before := reinvited
	require.NoError(t, repos.Entities.Patch(ctx, f.group.ID, f.item.ID, EntityPatch{
		Name: ptrString("Cordless drill 18 V"),
	}))
	afterEdit, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assert.Greater(t, afterEdit.Write.StateRevision, before.Write.StateRevision)
	assertVersionChanged(t, before, afterEdit, f.item.ID)
	assertVersionUnchanged(t, before, afterEdit, f.location.ID)

	// A template field change changes the template version (and stateRevision)
	// but not the unrelated entity version.
	beforeTemplate := afterEdit
	_, err = client.TemplateField.Update().
		Where(templatefield.HasEntityTemplateWith(entitytemplate.ID(f.template.ID))).
		SetTextValue("20 V").
		Save(ctx)
	require.NoError(t, err)
	afterTemplate, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assert.Greater(t, afterTemplate.Write.StateRevision, beforeTemplate.Write.StateRevision)
	assert.NotEqual(t, beforeTemplate.Templates[0].Version, afterTemplate.Templates[0].Version)
	assertVersionUnchanged(t, beforeTemplate, afterTemplate, f.item.ID)

	// Maintenance changes change the entry version and the parent entity
	// aggregate version.
	beforeMaintenance := afterTemplate
	_, err = repos.MaintEntry.Update(ctx, f.group.ID, f.maintenanceID, MaintenanceEntryUpdate{
		ScheduledDate: types.DateFromString("2027-02-01"),
		Name:          "Check battery",
		Description:   "",
		Cost:          0,
	})
	require.NoError(t, err)
	afterMaintenance, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assert.Greater(t, afterMaintenance.Write.StateRevision, beforeMaintenance.Write.StateRevision)
	assert.NotEqual(t, beforeMaintenance.MaintenanceEntries[0].Version, afterMaintenance.MaintenanceEntries[0].Version)
	assertVersionChanged(t, beforeMaintenance, afterMaintenance, f.item.ID)

	// Attachment metadata is covered by both the attachment and entity versions.
	beforeAttachment := afterMaintenance
	_, err = repos.Attachments.Update(ctx, f.group.ID, f.attachment.ID, &ItemAttachmentUpdate{
		Type:    attachment.TypeManual.String(),
		Title:   "renamed.png",
		Primary: false,
	})
	require.NoError(t, err)
	_, err = client.Attachment.UpdateOneID(f.attachment.ID).SetTitle("renamed.png").Save(ctx)
	require.NoError(t, err)
	afterAttachment, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assert.Greater(t, afterAttachment.Write.StateRevision, beforeAttachment.Write.StateRevision)
	assertVersionChanged(t, beforeAttachment, afterAttachment, f.item.ID)

	// Repacking a blob path changes storage only, not attachment metadata
	// versions or the parent entity aggregate version.
	beforePath := afterAttachment
	_, err = client.Attachment.UpdateOneID(f.attachment.ID).SetPath(f.attachment.Path + ".repacked").Save(ctx)
	require.NoError(t, err)
	afterPath, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assertVersionUnchanged(t, beforePath, afterPath, f.item.ID)

	// Tag changes bump the tag version.
	beforeTag := afterAttachment
	_, err = client.Tag.UpdateOneID(f.tag.ID).SetName("Hand tools").Save(ctx)
	require.NoError(t, err)
	afterTag, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assert.Greater(t, afterTag.Write.StateRevision, beforeTag.Write.StateRevision)
	assert.NotEqual(t, beforeTag.Tags[0].Version, afterTag.Tags[0].Version)

	// Creating a child entity changes the parent entity version through the
	// covered direct-child relation even though the parent row is untouched.
	beforeChild := afterTag
	_, err = repos.Entities.Create(ctx, f.group.ID, EntityCreate{
		Name:         "Drill bit",
		ParentID:     f.item.ID,
		EntityTypeID: f.itemType.ID,
	})
	require.NoError(t, err)
	afterChild, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assert.Greater(t, afterChild.Write.StateRevision, beforeChild.Write.StateRevision)
	assertVersionChanged(t, beforeChild, afterChild, f.item.ID)

	// A raw foreign parent reference is omitted from the snapshot output but
	// still changes the raw parentId covered by the record version.
	beforeForeignParent := afterChild
	execOfflineTestSQL(t, client,
		`UPDATE entities SET entity_children = ? WHERE id = ?`,
		`UPDATE entities SET entity_children = $1 WHERE id = $2`,
		foreign.item.ID, f.item.ID)
	afterForeignParent, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assertVersionChanged(t, beforeForeignParent, afterForeignParent, f.item.ID)
	assert.Nil(t, findSnapshotEntity(t, afterForeignParent, f.item.ID).ParentID)

	// A raw SQL update (the import channel writes rows directly) also bumps the
	// state revision and changes the covered version.
	beforeRaw := afterForeignParent
	execOfflineTestSQL(t, client,
		`UPDATE entities SET notes = ? WHERE id = ?`,
		`UPDATE entities SET notes = $1 WHERE id = $2`,
		"raw import", f.item.ID)
	afterRaw, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assert.Greater(t, afterRaw.Write.StateRevision, beforeRaw.Write.StateRevision)
	assertVersionChanged(t, beforeRaw, afterRaw, f.item.ID)

	// Group metadata covered by snapshots also bumps stateRevision.
	beforeGroup := afterRaw
	_, err = repos.Groups.GroupUpdate(ctx, f.group.ID, GroupUpdate{
		Name:               "Write basis A",
		Currency:           "usd",
		LegacyLabelOrigins: []string{"https://legacy.example.com"},
	})
	require.NoError(t, err)
	afterGroup, err := repos.Entities.OfflineSnapshotWithWrite(ctx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assert.Greater(t, afterGroup.Write.StateRevision, beforeGroup.Write.StateRevision)
	assert.Equal(t, []string{"https://legacy.example.com"}, afterGroup.Collection.LegacyLabelOrigins)

	// A version read and change run in one write transaction: the check sees
	// changes committed online before the transaction and the edit inside the
	// transaction changes the version again before commit.
	base := afterGroup
	tx, err := client.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	// Simulate an online REST/MCP/import edit committed before the command tx.
	require.NoError(t, repos.Entities.Patch(ctx, f.group.ID, f.item.ID, EntityPatch{
		Name: ptrString("Online edited before transaction"),
	}))
	insideBefore, err := repos.Entities.OfflineSnapshotTx(ctx, tx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assertVersionChanged(t, base, insideBefore, f.item.ID)

	_, err = tx.Entity.UpdateOneID(f.item.ID).SetNotes("transaction edit").Save(ctx)
	require.NoError(t, err)
	insideAfter, err := repos.Entities.OfflineSnapshotTx(ctx, tx, f.group.ID, f.user.ID, "epoch_basis_test")
	require.NoError(t, err)
	assertVersionChanged(t, insideBefore, insideAfter, f.item.ID)
}

func execOfflineTestSQL(t *testing.T, client *ent.Client, sqliteQuery, postgresQuery string, args ...any) {
	t.Helper()
	ctx := context.Background()
	if _, err := client.Sql().ExecContext(ctx, sqliteQuery, args...); err != nil {
		_, err = client.Sql().ExecContext(ctx, postgresQuery, args...)
		require.NoError(t, err)
	}
}

func ptrString(v string) *string { return &v }

func findSnapshotEntity(t *testing.T, snapshot OfflineCollectionSnapshot, id uuid.UUID) OfflineSnapshotEntity {
	t.Helper()
	for _, entity := range snapshot.Entities {
		if entity.ID == id {
			return entity
		}
	}
	t.Fatalf("entity %s not found in snapshot", id)
	return OfflineSnapshotEntity{}
}

func assertVersionChanged(t *testing.T, before, after OfflineCollectionSnapshot, entityID uuid.UUID) {
	t.Helper()
	assert.NotEqual(t, findSnapshotEntity(t, before, entityID).Version, findSnapshotEntity(t, after, entityID).Version)
}

func assertVersionUnchanged(t *testing.T, before, after OfflineCollectionSnapshot, entityID uuid.UUID) {
	t.Helper()
	assert.Equal(t, findSnapshotEntity(t, before, entityID).Version, findSnapshotEntity(t, after, entityID).Version)
}

func TestOfflineWriteBasisSnapshotSQLite(t *testing.T) {
	client, repos := newOfflineSnapshotSQLiteRepos(t)
	runOfflineWriteBasisSnapshot(t, client, repos)
}

func TestOfflineWriteBasisSnapshotPostgres(t *testing.T) {
	client, repos := newOfflineSnapshotPostgresRepos(t)
	runOfflineWriteBasisSnapshot(t, client, repos)
}
