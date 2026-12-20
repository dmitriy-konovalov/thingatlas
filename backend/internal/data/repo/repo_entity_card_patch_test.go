package repo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/types"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

func strPtr(v string) *string      { return &v }
func boolPtr(v bool) *bool         { return &v }
func floatPtr(v float64) *float64  { return &v }
func intPtr(v int) *int            { return &v }
func datePtr(v string) *types.Date { d := types.DateFromString(v); return &d }

func TestEntityRepository_Patch_FullCardFieldsSkipClearAndValidation(t *testing.T) {
	ctx := context.Background()
	e := useEntities(t, 1)[0]
	tag, err := tRepos.Tags.Create(ctx, tGroup.ID, TagCreate{Name: "card-full-" + fk.Str(6)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = tRepos.Tags.DeleteByGroup(context.Background(), tGroup.ID, tag.ID) })

	timeValue := time.Date(2024, 5, 6, 12, 30, 0, 0, time.UTC)
	err = tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{
		Name:             strPtr("Full Card"),
		Description:      strPtr("Full description"),
		Notes:            strPtr("Full notes"),
		Manufacturer:     strPtr("Full Maker"),
		ModelNumber:      strPtr("MODEL-1"),
		SerialNumber:     strPtr("SERIAL-1"),
		Archived:         boolPtr(true),
		Insured:          boolPtr(true),
		LifetimeWarranty: boolPtr(true),
		WarrantyExpires:  datePtr("2027-01-02"),
		WarrantyDetails:  strPtr("Warranty details"),
		PurchaseDate:     datePtr("2025-03-04"),
		PurchaseFrom:     strPtr("Shop"),
		PurchasePrice:    floatPtr(123.45),
		SoldDate:         datePtr("2026-06-07"),
		SoldTo:           strPtr("Buyer"),
		SoldPrice:        floatPtr(234.56),
		SoldNotes:        strPtr("Sold notes"),
		AssetID:          strPtr("000-123"),
		Quantity:         floatPtr(0),
		TagIDs:           []uuid.UUID{tag.ID},
		Fields: &EntityFieldPatchOps{
			Set: []EntityFieldSet{
				{Name: strPtr("Color"), Type: "text", TextValue: strPtr("Red")},
				{Name: strPtr("Count"), Type: "number", NumberValue: intPtr(7)},
				{Name: strPtr("Working"), Type: "boolean", BooleanValue: boolPtr(true)},
				{Name: strPtr("Checked"), Type: "time", TimeValue: &timeValue},
			},
		},
	})
	require.NoError(t, err)

	got, err := tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	assert.Equal(t, "Full Card", got.Name)
	assert.Equal(t, "Full description", got.Description)
	assert.Equal(t, "Full notes", got.Notes)
	assert.Equal(t, "Full Maker", got.Manufacturer)
	assert.Equal(t, "MODEL-1", got.ModelNumber)
	assert.Equal(t, "SERIAL-1", got.SerialNumber)
	assert.True(t, got.Archived)
	assert.True(t, got.Insured)
	assert.True(t, got.LifetimeWarranty)
	assert.Equal(t, "2027-01-02", got.WarrantyExpires.String())
	assert.Equal(t, "Warranty details", got.WarrantyDetails)
	assert.Equal(t, "2025-03-04", got.PurchaseDate.String())
	assert.Equal(t, "Shop", got.PurchaseFrom)
	assert.InDelta(t, 123.45, got.PurchasePrice, 0.0001)
	assert.Equal(t, "2026-06-07", got.SoldDate.String())
	assert.Equal(t, "Buyer", got.SoldTo)
	assert.InDelta(t, 234.56, got.SoldPrice, 0.0001)
	assert.Equal(t, "Sold notes", got.SoldNotes)
	assert.Equal(t, "000-123", got.AssetID.String())
	assert.InDelta(t, 0, got.Quantity, 0.0001)
	require.Len(t, got.Tags, 1)
	assert.Equal(t, tag.ID, got.Tags[0].ID)
	require.Len(t, got.Fields, 4)
	fieldsByName := map[string]EntityFieldData{}
	for _, f := range got.Fields {
		fieldsByName[f.Name] = f
	}
	assert.Equal(t, "Red", fieldsByName["Color"].TextValue)
	assert.Equal(t, 7, fieldsByName["Count"].NumberValue)
	assert.True(t, fieldsByName["Working"].BooleanValue)
	require.NotNil(t, fieldsByName["Checked"].TimeValue)
	assert.Equal(t, timeValue.Format(time.RFC3339), *fieldsByName["Checked"].TimeValue)

	// A patch that only changes one field leaves every other field intact.
	require.NoError(t, tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{Name: strPtr("Renamed")}))
	got, err = tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	assert.Equal(t, "Renamed", got.Name)
	assert.Equal(t, "Full description", got.Description)
	assert.Equal(t, "000-123", got.AssetID.String())
	assert.True(t, got.Insured)
	require.Len(t, got.Fields, 4)

	// Empty optional strings and dates clear; false applies; prices 0 apply.
	require.NoError(t, tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{
		Description:      strPtr(""),
		Notes:            strPtr(""),
		Manufacturer:     strPtr(""),
		ModelNumber:      strPtr(""),
		SerialNumber:     strPtr(""),
		Archived:         boolPtr(false),
		Insured:          boolPtr(false),
		LifetimeWarranty: boolPtr(false),
		WarrantyExpires:  datePtr(""),
		WarrantyDetails:  strPtr(""),
		PurchaseDate:     datePtr(""),
		PurchaseFrom:     strPtr(""),
		PurchasePrice:    floatPtr(0),
		SoldDate:         datePtr(""),
		SoldTo:           strPtr(""),
		SoldPrice:        floatPtr(0),
		SoldNotes:        strPtr(""),
		AssetID:          strPtr(""),
		Fields: &EntityFieldPatchOps{
			Set:    []EntityFieldSet{{Name: strPtr("Color"), Type: "text", TextValue: strPtr("")}},
			Remove: []EntityFieldRemove{{Name: strPtr("Working")}},
		},
	}))
	require.NoError(t, err)
	got, err = tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	assert.Equal(t, "Renamed", got.Name)
	assert.False(t, got.Archived)
	assert.False(t, got.Insured)
	assert.False(t, got.LifetimeWarranty)
	assert.Empty(t, got.Description)
	assert.Empty(t, got.ModelNumber)
	assert.Empty(t, got.SerialNumber)
	assert.Empty(t, got.WarrantyExpires.String())
	assert.Empty(t, got.PurchaseDate.String())
	assert.Empty(t, got.SoldDate.String())
	assert.Empty(t, got.AssetID.String())
	assert.InDelta(t, 0, got.PurchasePrice, 0.0001)
	fieldsByName = map[string]EntityFieldData{}
	for _, f := range got.Fields {
		fieldsByName[f.Name] = f
	}
	assert.Empty(t, fieldsByName["Color"].TextValue)
	_, hasWorking := fieldsByName["Working"]
	assert.False(t, hasWorking, "removed field must be gone")
	_, hasCount := fieldsByName["Count"]
	assert.True(t, hasCount, "unaddressed field must be preserved")

	// Validation refuses constrained values and changes nothing.
	before := got
	invalid := map[string]EntityPatch{
		"name":           {Name: strPtr("")},
		"model":          {ModelNumber: strPtr(strings.Repeat("x", 256))},
		"serial":         {SerialNumber: strPtr(strings.Repeat("x", 256))},
		"sold notes":     {SoldNotes: strPtr(strings.Repeat("x", 1001))},
		"warranty":       {WarrantyDetails: strPtr(strings.Repeat("x", 1001))},
		"purchase price": {PurchasePrice: floatPtr(-1)},
		"sold price":     {SoldPrice: floatPtr(-1)},
		"asset id":       {AssetID: strPtr("not-an-asset")},
		"field type":     {Fields: &EntityFieldPatchOps{Set: []EntityFieldSet{{Name: strPtr("Count"), Type: "text", TextValue: strPtr("bad")}}}},
		"field conflict": {Fields: &EntityFieldPatchOps{
			Set:    []EntityFieldSet{{Name: strPtr("Count"), Type: "number", NumberValue: intPtr(1)}},
			Remove: []EntityFieldRemove{{Name: strPtr("Count")}},
		}},
	}
	for name, patch := range invalid {
		t.Run(name, func(t *testing.T) {
			err := tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, patch)
			require.Error(t, err)
			assert.True(t, validate.IsFieldError(err), "expected field error, got %T: %v", err, err)
		})
	}
	after, err := tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	assert.Equal(t, before.Name, after.Name)
	assert.Equal(t, before.ModelNumber, after.ModelNumber)
	assert.InDelta(t, before.PurchasePrice, after.PurchasePrice, 0.0001)
	assert.Equal(t, before.AssetID, after.AssetID)
	require.Len(t, after.Fields, len(before.Fields))
}

func TestEntityRepository_Patch_AmbiguousAndIDAddressedFields(t *testing.T) {
	ctx := context.Background()
	e := useEntities(t, 1)[0]
	_, err := tRepos.Entities.UpdateByGroup(ctx, tGroup.ID, EntityUpdate{
		ID:   e.ID,
		Name: e.Name,
		Fields: []EntityFieldData{
			{Name: "Duplicate", Type: "text", TextValue: "one"},
			{Name: "Duplicate", Type: "text", TextValue: "two"},
		},
		EntityTypeID: e.EntityType.ID,
	})
	require.NoError(t, err)
	got, err := tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	require.Len(t, got.Fields, 2)

	err = tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{
		Fields: &EntityFieldPatchOps{Set: []EntityFieldSet{{Name: strPtr("Duplicate"), Type: "text", TextValue: strPtr("changed")}}},
	})
	require.Error(t, err)
	assert.True(t, validate.IsFieldError(err))

	// Addressing by unique field ID updates only that field.
	firstID := got.Fields[0].ID
	require.NoError(t, tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{
		Fields: &EntityFieldPatchOps{Set: []EntityFieldSet{{ID: &firstID, Type: "text", TextValue: strPtr("by-id")}}},
	}))
	after, err := tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	byID := map[uuid.UUID]EntityFieldData{}
	for _, f := range after.Fields {
		byID[f.ID] = f
	}
	assert.Equal(t, "by-id", byID[firstID].TextValue)
	assert.Equal(t, "two", byID[got.Fields[1].ID].TextValue)

	// Removing by ID removes only that field.
	require.NoError(t, tRepos.Entities.Patch(ctx, tGroup.ID, e.ID, EntityPatch{
		Fields: &EntityFieldPatchOps{Remove: []EntityFieldRemove{{ID: &firstID}}},
	}))
	after, err = tRepos.Entities.GetOneByGroup(ctx, tGroup.ID, e.ID)
	require.NoError(t, err)
	require.Len(t, after.Fields, 1)
	assert.Equal(t, got.Fields[1].ID, after.Fields[0].ID)
}

func TestEntityRepository_Patch_RelationsAndCycles(t *testing.T) {
	ctx := context.Background()
	f := newLocationFixture(t, "card-patch-relations")
	parent, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Product", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	child, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Part", EntityTypeID: f.itemType, ParentID: parent.ID,
	})
	require.NoError(t, err)
	require.NotNil(t, child.Location)
	assert.Equal(t, f.attic.ID, child.Location.ID)

	// Override change: location stays under parent item but names another location.
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, child.ID, EntityPatch{LocationID: f.basement.ID}))
	after, err := tRepos.Entities.GetOneByGroup(ctx, f.gid, child.ID)
	require.NoError(t, err)
	require.NotNil(t, after.LocationID)
	assert.Equal(t, f.basement.ID, *after.LocationID)
	require.NotNil(t, after.Parent)
	assert.Equal(t, parent.ID, after.Parent.ID)

	// Clear override: back to inheriting from the parent item.
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, child.ID, EntityPatch{ClearLocation: true}))
	after, err = tRepos.Entities.GetOneByGroup(ctx, f.gid, child.ID)
	require.NoError(t, err)
	assert.Nil(t, after.LocationID)
	require.NotNil(t, after.Location)
	assert.Equal(t, f.attic.ID, after.Location.ID)
	require.NotNil(t, after.Parent)
	assert.Equal(t, parent.ID, after.Parent.ID)

	// Move under a location clears the override and changes parent.
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, child.ID, EntityPatch{LocationID: f.basement.ID}))
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, child.ID, EntityPatch{ParentID: f.basement.ID}))
	after, err = tRepos.Entities.GetOneByGroup(ctx, f.gid, child.ID)
	require.NoError(t, err)
	assert.Nil(t, after.LocationID)
	require.NotNil(t, after.Parent)
	assert.Equal(t, f.basement.ID, after.Parent.ID)

	// Clear parent detaches the entity and its location override.
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, child.ID, EntityPatch{ParentID: parent.ID, LocationID: f.basement.ID}))
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, child.ID, EntityPatch{ClearParent: true}))
	after, err = tRepos.Entities.GetOneByGroup(ctx, f.gid, child.ID)
	require.NoError(t, err)
	assert.Nil(t, after.Parent)
	assert.Nil(t, after.LocationID)
	assert.Nil(t, after.Location)

	// Self and descendant parent changes are refused without changing anything.
	err = tRepos.Entities.Patch(ctx, f.gid, parent.ID, EntityPatch{ParentID: parent.ID})
	require.Error(t, err)
	assert.True(t, validate.IsFieldError(err))
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, child.ID, EntityPatch{ParentID: parent.ID}))
	// child is now under parent; parent cannot move under child.
	err = tRepos.Entities.Patch(ctx, f.gid, parent.ID, EntityPatch{ParentID: child.ID})
	require.Error(t, err)
	assert.True(t, validate.IsFieldError(err))
	parentAfter, err := tRepos.Entities.GetOneByGroup(ctx, f.gid, parent.ID)
	require.NoError(t, err)
	require.NotNil(t, parentAfter.Parent)
	assert.Equal(t, f.attic.ID, parentAfter.Parent.ID)

	// Conflicting relation instructions are refused.
	err = tRepos.Entities.Patch(ctx, f.gid, child.ID, EntityPatch{ClearParent: true, ParentID: parent.ID})
	require.Error(t, err)
	assert.True(t, validate.IsFieldError(err))
}

func TestEntityRepository_Patch_ConcurrentOppositeMovesStayAcyclic(t *testing.T) {
	ctx := context.Background()
	f := newLocationFixture(t, "card-patch-concurrent-cycle")
	a, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{Name: "A", EntityTypeID: f.itemType, ParentID: f.attic.ID})
	require.NoError(t, err)
	b, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{Name: "B", EntityTypeID: f.itemType, ParentID: f.attic.ID})
	require.NoError(t, err)

	results := make(chan error, 2)
	go func() {
		results <- tRepos.Entities.Patch(ctx, f.gid, a.ID, EntityPatch{ParentID: b.ID})
	}()
	go func() {
		results <- tRepos.Entities.Patch(ctx, f.gid, b.ID, EntityPatch{ParentID: a.ID})
	}()
	errs := []error{<-results, <-results}
	successes := 0
	for _, err := range errs {
		if err == nil {
			successes++
		} else {
			assert.True(t, validate.IsFieldError(err), "cycle refusal must be a field error: %v", err)
		}
	}
	assert.Equal(t, 1, successes, "exactly one concurrent move must win")

	// The resulting tree must be acyclic: walking both parent chains terminates.
	parentOf := func(id uuid.UUID) uuid.UUID {
		parent, err := tClient.Entity.Query().Where(entity.ID(id)).QueryParent().OnlyID(ctx)
		if err != nil {
			return uuid.Nil
		}
		return parent
	}
	for _, start := range []uuid.UUID{a.ID, b.ID} {
		seen := map[uuid.UUID]bool{}
		cur := start
		for steps := 0; steps < 10 && cur != uuid.Nil; steps++ {
			require.False(t, seen[cur], "cycle detected at %s", cur)
			seen[cur] = true
			cur = parentOf(cur)
		}
		assert.Equal(t, uuid.Nil, cur)
	}
}

func TestEntityRepository_Patch_ChildrenStayAttachedAndFollowParent(t *testing.T) {
	ctx := context.Background()
	f := newLocationFixture(t, "card-patch-children")
	parent, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Container", EntityTypeID: f.itemType, ParentID: f.attic.ID,
	})
	require.NoError(t, err)
	inheriting, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Inheriting Child", EntityTypeID: f.itemType, ParentID: parent.ID,
	})
	require.NoError(t, err)
	overridden, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Overridden Child", EntityTypeID: f.itemType, ParentID: parent.ID, LocationID: f.basement.ID,
	})
	require.NoError(t, err)

	// Moving the parent moves only its own placement; children keep their
	// parent and overrides, while inheriting children follow by ancestry.
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, parent.ID, EntityPatch{ParentID: f.basement.ID}))
	childAfter, err := tRepos.Entities.GetOneByGroup(ctx, f.gid, inheriting.ID)
	require.NoError(t, err)
	require.NotNil(t, childAfter.Parent)
	assert.Equal(t, parent.ID, childAfter.Parent.ID)
	require.NotNil(t, childAfter.Location)
	assert.Equal(t, f.basement.ID, childAfter.Location.ID)

	overrideAfter, err := tRepos.Entities.GetOneByGroup(ctx, f.gid, overridden.ID)
	require.NoError(t, err)
	require.NotNil(t, overrideAfter.Parent)
	assert.Equal(t, parent.ID, overrideAfter.Parent.ID)
	require.NotNil(t, overrideAfter.LocationID)
	assert.Equal(t, f.basement.ID, *overrideAfter.LocationID)

	// Clearing the parent does not detach children from it.
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, parent.ID, EntityPatch{ClearParent: true}))
	childAfter, err = tRepos.Entities.GetOneByGroup(ctx, f.gid, inheriting.ID)
	require.NoError(t, err)
	require.NotNil(t, childAfter.Parent)
	assert.Equal(t, parent.ID, childAfter.Parent.ID)

	// Changing a location's type to an item leaves its child links and
	// location overrides untouched.
	locationParent, err := tRepos.Entities.CreateContainer(ctx, f.gid, EntityCreate{Name: "Changing Location", ParentID: f.attic.ID})
	require.NoError(t, err)
	locationChild, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{
		Name: "Location Parent Child", EntityTypeID: f.itemType, ParentID: locationParent.ID,
	})
	require.NoError(t, err)
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, locationParent.ID, EntityPatch{EntityTypeID: f.itemType}))
	childAfter, err = tRepos.Entities.GetOneByGroup(ctx, f.gid, locationChild.ID)
	require.NoError(t, err)
	require.NotNil(t, childAfter.Parent)
	assert.Equal(t, locationParent.ID, childAfter.Parent.ID)
	require.NotNil(t, childAfter.Location)
	assert.Equal(t, f.attic.ID, childAfter.Location.ID)
}

func TestEntityRepository_ReadAndBatchSelectorsShareArchiveAndPlacementPredicates(t *testing.T) {
	ctx := context.Background()
	f := newLocationFixture(t, "selector-shared")
	subLocation, err := tRepos.Entities.CreateContainer(ctx, f.gid, EntityCreate{Name: "Attic Shelf", ParentID: f.attic.ID})
	require.NoError(t, err)
	parentItem, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{Name: "Parent Item", EntityTypeID: f.itemType, ParentID: f.attic.ID})
	require.NoError(t, err)
	directItem, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{Name: "Direct Item", EntityTypeID: f.itemType, ParentID: f.attic.ID})
	require.NoError(t, err)
	nestedOverride, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{Name: "Nested Item Override", EntityTypeID: f.itemType, ParentID: parentItem.ID, LocationID: f.basement.ID})
	require.NoError(t, err)
	nestedInherited, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{Name: "Nested Item Inherited", EntityTypeID: f.itemType, ParentID: parentItem.ID})
	require.NoError(t, err)
	subLocationItem, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{Name: "Shelf Item", EntityTypeID: f.itemType, ParentID: subLocation.ID})
	require.NoError(t, err)
	archivedItem, err := tRepos.Entities.Create(ctx, f.gid, EntityCreate{Name: "Archived Item", EntityTypeID: f.itemType, ParentID: f.attic.ID})
	require.NoError(t, err)
	require.NoError(t, tRepos.Entities.Patch(ctx, f.gid, archivedItem.ID, EntityPatch{Archived: boolPtr(true)}))

	queryIDs := func(q EntityQuery) map[uuid.UUID]bool {
		t.Helper()
		q.Page = -1
		res, err := tRepos.Entities.QueryByGroup(ctx, f.gid, q)
		require.NoError(t, err)
		out := map[uuid.UUID]bool{}
		for _, item := range res.Items {
			out[item.ID] = true
		}
		return out
	}
	batchIDs := func(filter *EntityBatchFilter) map[uuid.UUID]bool {
		t.Helper()
		tx, err := tClient.Tx(ctx)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		ids, err := tRepos.Entities.selectBatchEntityIDs(ctx, tx, f.gid, EntityBatchRequest{Filter: filter})
		require.NoError(t, err)
		out := map[uuid.UUID]bool{}
		for _, id := range ids {
			out[id] = true
		}
		return out
	}

	activeItems := map[uuid.UUID]bool{parentItem.ID: true, directItem.ID: true, nestedOverride.ID: true, nestedInherited.ID: true, subLocationItem.ID: true}
	allItems := map[uuid.UUID]bool{parentItem.ID: true, directItem.ID: true, nestedOverride.ID: true, nestedInherited.ID: true, subLocationItem.ID: true, archivedItem.ID: true}
	assert.Equal(t, activeItems, queryIDs(EntityQuery{IsLocation: boolPtr(false)}))
	assert.Equal(t, activeItems, batchIDs(&EntityBatchFilter{Q: "Item"}))
	assert.Equal(t, map[uuid.UUID]bool{archivedItem.ID: true}, queryIDs(EntityQuery{IsLocation: boolPtr(false), ArchiveMode: "archived"}))
	assert.Equal(t, map[uuid.UUID]bool{archivedItem.ID: true}, batchIDs(&EntityBatchFilter{Q: "Item", ArchiveMode: "archived"}))
	assert.Equal(t, allItems, queryIDs(EntityQuery{IsLocation: boolPtr(false), ArchiveMode: "all"}))
	assert.Equal(t, allItems, batchIDs(&EntityBatchFilter{Q: "Item", ArchiveMode: "all"}))

	// Direct parent differs from effective location and from location subtree.
	assert.Equal(t, map[uuid.UUID]bool{nestedOverride.ID: true, nestedInherited.ID: true}, queryIDs(EntityQuery{IsLocation: boolPtr(false), DirectParentIDs: []uuid.UUID{parentItem.ID}}))
	assert.Equal(t, map[uuid.UUID]bool{parentItem.ID: true, directItem.ID: true}, queryIDs(EntityQuery{IsLocation: boolPtr(false), ParentIDs: []uuid.UUID{f.attic.ID}}))
	assert.Equal(t, map[uuid.UUID]bool{parentItem.ID: true, directItem.ID: true, subLocationItem.ID: true}, queryIDs(EntityQuery{IsLocation: boolPtr(false), LocationSubtreeIDs: []uuid.UUID{f.attic.ID}}))
	assert.Equal(t, map[uuid.UUID]bool{nestedOverride.ID: true}, queryIDs(EntityQuery{IsLocation: boolPtr(false), ParentIDs: []uuid.UUID{f.basement.ID}}))

	// Batch filter uses exactly the same placement predicates.
	assert.Equal(t, map[uuid.UUID]bool{}, batchIDs(&EntityBatchFilter{Q: "Nested", DirectParentIDs: []uuid.UUID{f.attic.ID}}))
	assert.Equal(t, map[uuid.UUID]bool{nestedOverride.ID: true, nestedInherited.ID: true}, batchIDs(&EntityBatchFilter{Q: "Nested", DirectParentIDs: []uuid.UUID{parentItem.ID}}))
	assert.Equal(t, map[uuid.UUID]bool{parentItem.ID: true, directItem.ID: true}, batchIDs(&EntityBatchFilter{Q: "Item", LocationIDs: []uuid.UUID{f.attic.ID}}))
	assert.Equal(t, map[uuid.UUID]bool{parentItem.ID: true, directItem.ID: true, subLocationItem.ID: true}, batchIDs(&EntityBatchFilter{Q: "Item", LocationSubtreeIDs: []uuid.UUID{f.attic.ID}}))
	assert.Equal(t, map[uuid.UUID]bool{nestedOverride.ID: true}, batchIDs(&EntityBatchFilter{Q: "Item", LocationIDs: []uuid.UUID{f.basement.ID}}))
}
