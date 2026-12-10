package repo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

// hostedUsageOwner creates a hosted profile with one recorded snapshot and
// returns the owner. Each test uses a fresh subject so snapshots cannot leak
// between cases.
func hostedUsageOwner(t *testing.T, items, attachmentBytes, slots int64) UserOut {
	t.Helper()
	owner, err := tRepos.Users.CreateHostedProfile(
		context.Background(), "Usage Owner", uuid.NewString()+"@example.test",
		testCloudIssuerForRepo, uuid.NewString(),
	)
	require.NoError(t, err)
	recordUsageSnapshot(t, tRepos, owner, 1, items, attachmentBytes, slots)
	return owner
}

func recordUsageSnapshot(t *testing.T, repos *AllRepos, owner UserOut, revision, items, attachmentBytes, slots int64) {
	t.Helper()
	require.NotNil(t, owner.OidcSubject)
	now := time.Now().UTC().Truncate(time.Second)
	_, _, err := repos.Commercial.RecordCommercialSnapshot(context.Background(), CommercialSnapshot{
		InstanceID:           "c303d421-421b-4c4a-964a-586ffb0ddb9a",
		Issuer:               testCloudIssuerForRepo,
		Subject:              *owner.OidcSubject,
		Version:              1,
		Revision:             revision,
		IssuedAt:             now.Add(-time.Minute),
		ExpiresAt:            now.Add(time.Hour),
		ReceivedAt:           now,
		OwnedStatus:          CommercialEnabled,
		PersonalStatus:       CommercialEnabled,
		CollectionSlots:      slots,
		ItemsLimit:           items,
		AttachmentBytesLimit: attachmentBytes,
		CanonicalContent:     uuid.NewString(),
	})
	require.NoError(t, err)
}

func hostedUsageGroup(t *testing.T, owner UserOut, name string) Group {
	t.Helper()
	group, err := tRepos.Groups.CreateHostedCollection(context.Background(), owner.ID, name)
	require.NoError(t, err)
	return group
}

func hostedItemType(t *testing.T, gid uuid.UUID) uuid.UUID {
	t.Helper()
	et, err := tRepos.EntityTypes.GetDefault(context.Background(), gid, false)
	require.NoError(t, err)
	return et.ID
}

func createUsageItem(t *testing.T, gid uuid.UUID, name string) (EntityOut, error) {
	t.Helper()
	return tRepos.Entities.Create(context.Background(), gid, EntityCreate{
		Name: name, EntityTypeID: hostedItemType(t, gid),
	})
}

func attachmentByTitle(t *testing.T, entityID uuid.UUID, title string) *ent.Attachment {
	t.Helper()
	row, err := tClient.Attachment.Query().
		Where(attachment.HasEntityWith(entity.ID(entityID)), attachment.TitleEQ(title)).
		Only(context.Background())
	require.NoError(t, err)
	return row
}

func TestCommercialLimitsLeaveSelfHostedCollectionsAutonomous(t *testing.T) {
	ctx := context.Background()
	collection, err := tRepos.Groups.GroupCreate(ctx, "self-host-"+uuid.NewString(), tUser.ID)
	require.NoError(t, err)
	item, err := tRepos.Entities.Create(ctx, collection.ID, EntityCreate{Name: "self-host item"})
	require.NoError(t, err)
	require.NoError(t, uploadText(t, tRepos.Attachments, item.ID, "self-host.txt", "123456"))
}

func TestCommercialItemLimitTracksAllOwnerCollections(t *testing.T) {
	owner := hostedUsageOwner(t, 3, 1<<30, 3)
	first := hostedUsageGroup(t, owner, "First")
	second := hostedUsageGroup(t, owner, "Second")

	firstItem, err := createUsageItem(t, first.ID, "first item")
	require.NoError(t, err)
	_, err = createUsageItem(t, second.ID, "second item")
	require.NoError(t, err)

	// Locations are not saved non-location records and do not consume the
	// owner's item allowance.
	_, err = tRepos.Entities.CreateContainer(context.Background(), first.ID, EntityCreate{Name: "Shelf"})
	require.NoError(t, err)

	_, err = createUsageItem(t, second.ID, "third item")
	require.NoError(t, err)

	_, err = createUsageItem(t, first.ID, "overflow")
	require.ErrorIs(t, err, ErrCommercialLimitExceeded)

	// Archiving keeps the record counted. Deleting releases the place.
	_, err = tClient.Entity.UpdateOneID(firstItem.ID).SetArchived(true).Save(context.Background())
	require.NoError(t, err)
	_, err = createUsageItem(t, second.ID, "still full")
	require.ErrorIs(t, err, ErrCommercialLimitExceeded)

	require.NoError(t, tRepos.Entities.Delete(context.Background(), firstItem.ID))
	_, err = createUsageItem(t, second.ID, "after delete")
	require.NoError(t, err)
}

func TestCommercialItemLimitCoversDuplicateAndTemplateCreation(t *testing.T) {
	owner := hostedUsageOwner(t, 1, 1<<30, 1)
	collection := hostedUsageGroup(t, owner, "Only")
	item, err := createUsageItem(t, collection.ID, "source")
	require.NoError(t, err)

	_, err = createUsageItem(t, collection.ID, "overflow")
	require.ErrorIs(t, err, ErrCommercialLimitExceeded)

	_, err = tRepos.Entities.Duplicate(context.Background(), collection.ID, item.ID, DuplicateOptions{})
	require.ErrorIs(t, err, ErrCommercialLimitExceeded)

	_, err = tRepos.Entities.CreateFromTemplate(context.Background(), collection.ID, EntityCreateFromTemplate{
		Name: "from template", EntityTypeID: hostedItemType(t, collection.ID),
	})
	require.ErrorIs(t, err, ErrCommercialLimitExceeded)
}

func TestCommercialItemLimitBlocksLocationToItemConversion(t *testing.T) {
	ctx := context.Background()
	owner := hostedUsageOwner(t, 1, 1<<30, 1)
	collection := hostedUsageGroup(t, owner, "Conversions")
	item, err := createUsageItem(t, collection.ID, "existing item")
	require.NoError(t, err)
	shelf, err := tRepos.Entities.CreateContainer(ctx, collection.ID, EntityCreate{Name: "Shelf"})
	require.NoError(t, err)
	drawer, err := tRepos.Entities.CreateContainer(ctx, collection.ID, EntityCreate{Name: "Drawer"})
	require.NoError(t, err)
	itemType := hostedItemType(t, collection.ID)

	_, err = tRepos.Entities.UpdateByGroup(ctx, collection.ID, EntityUpdate{
		ID: shelf.ID, Name: "Converted shelf", EntityTypeID: itemType,
	})
	require.ErrorIs(t, err, ErrCommercialLimitExceeded)

	require.ErrorIs(t, tRepos.Entities.Patch(ctx, collection.ID, drawer.ID, EntityPatch{
		ID: drawer.ID, EntityTypeID: itemType,
	}), ErrCommercialLimitExceeded)

	// Deleting the one saved item frees a place for the conversion.
	require.NoError(t, tRepos.Entities.Delete(ctx, item.ID))
	_, err = tRepos.Entities.UpdateByGroup(ctx, collection.ID, EntityUpdate{
		ID: shelf.ID, Name: "Converted shelf", EntityTypeID: itemType,
	})
	require.NoError(t, err)
}

func TestCommercialLimitsIsolateOwnersAndRepeatDelete(t *testing.T) {
	ctx := context.Background()
	full := hostedUsageOwner(t, 1, 6, 1)
	other := hostedUsageOwner(t, 2, 6, 1)
	fullCollection := hostedUsageGroup(t, full, "Full")
	otherCollection := hostedUsageGroup(t, other, "Other")
	fullItem, err := createUsageItem(t, fullCollection.ID, "full item")
	require.NoError(t, err)
	_, err = createUsageItem(t, otherCollection.ID, "other item")
	require.NoError(t, err)

	_, err = createUsageItem(t, fullCollection.ID, "blocked")
	require.ErrorIs(t, err, ErrCommercialLimitExceeded)
	_, err = createUsageItem(t, otherCollection.ID, "independent")
	require.NoError(t, err, "another owner keeps an independent allowance")

	require.NoError(t, uploadText(t, tRepos.Attachments, fullItem.ID, "only.txt", "123456"))
	require.ErrorIs(t, uploadText(t, tRepos.Attachments, fullItem.ID, "overflow.txt", "x"), ErrCommercialLimitExceeded)
	row := attachmentByTitle(t, fullItem.ID, "only.txt")
	require.NoError(t, tRepos.Attachments.Delete(ctx, fullCollection.ID, row.ID))
	require.Error(t, tRepos.Attachments.Delete(ctx, fullCollection.ID, row.ID), "a repeated delete cannot release usage twice")
	require.NoError(t, uploadText(t, tRepos.Attachments, fullItem.ID, "fresh.txt", "654321"))
}

func TestCommercialAttachmentLimitNormalizesLegacyPathSpellings(t *testing.T) {
	ctx := context.Background()
	owner := hostedUsageOwner(t, 100, 13, 1)
	collection := hostedUsageGroup(t, owner, "Legacy paths")
	item, err := createUsageItem(t, collection.ID, "item")
	require.NoError(t, err)
	require.NoError(t, uploadText(t, tRepos.Attachments, item.ID, "first.txt", "123456"))

	original := attachmentByTitle(t, item.ID, "first.txt")
	_, err = tClient.Attachment.Create().
		SetEntityID(item.ID).
		SetType(original.Type).
		SetTitle("legacy copy").
		SetPath(strings.ReplaceAll(original.Path, "/", "\\")).
		SetMimeType(original.MimeType).
		SetSizeBytes(original.SizeBytes).
		Save(ctx)
	require.NoError(t, err)

	// Both spellings are one blob, so the seven-byte upload fits exactly.
	require.NoError(t, uploadText(t, tRepos.Attachments, item.ID, "second.txt", "1234567"))
}

func TestCommercialAttachmentLimitCountsEachCollectionOnce(t *testing.T) {
	ctx := context.Background()
	owner := hostedUsageOwner(t, 100, 12, 2)
	first := hostedUsageGroup(t, owner, "First")
	second := hostedUsageGroup(t, owner, "Second")
	firstItem, err := createUsageItem(t, first.ID, "first item")
	require.NoError(t, err)
	secondItem, err := createUsageItem(t, second.ID, "second item")
	require.NoError(t, err)

	require.NoError(t, uploadText(t, tRepos.Attachments, firstItem.ID, "first.txt", "123456"))

	// The same content in another collection is a distinct blob and counts
	// again. With a twelve-byte limit both copies fit exactly.
	require.NoError(t, uploadText(t, tRepos.Attachments, secondItem.ID, "second.txt", "123456"))
	require.ErrorIs(t, uploadText(t, tRepos.Attachments, secondItem.ID, "third.txt", "x"), ErrCommercialLimitExceeded)

	// Reusing a blob already counted in the collection is unchanged usage.
	require.NoError(t, uploadText(t, tRepos.Attachments, firstItem.ID, "copy.txt", "123456"))

	// A copy shares the original blob, so deleting one row releases nothing.
	require.NoError(t, tRepos.Attachments.Delete(ctx, first.ID, attachmentByTitle(t, firstItem.ID, "first.txt").ID))
	require.ErrorIs(t, uploadText(t, tRepos.Attachments, firstItem.ID, "nine.txt", "123456789"), ErrCommercialLimitExceeded)

	// The last row for that blob frees its six bytes.
	require.NoError(t, tRepos.Attachments.Delete(ctx, first.ID, attachmentByTitle(t, firstItem.ID, "copy.txt").ID))
	require.ErrorIs(t, uploadText(t, tRepos.Attachments, firstItem.ID, "nine.txt", "123456789"), ErrCommercialLimitExceeded)
	require.NoError(t, uploadText(t, tRepos.Attachments, firstItem.ID, "one.txt", "x"))
}

func TestCommercialAttachmentLimitIgnoresPreviews(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(2, 2, color.RGBA{R: 255, A: 255})
	var original bytes.Buffer
	require.NoError(t, png.Encode(&original, img))

	owner := hostedUsageOwner(t, 100, int64(original.Len())+1, 1)
	collection := hostedUsageGroup(t, owner, "Photos")
	item, err := createUsageItem(t, collection.ID, "photo item")
	require.NoError(t, err)

	repo := useQuotaRepos(0)
	uploaded, err := repo.Attachments.Create(context.Background(), item.ID, ItemCreateAttachment{
		Title: "photo.png", Content: bytes.NewReader(original.Bytes()),
	}, attachment.TypePhoto, true)
	require.NoError(t, err)
	require.NoError(t, repo.Attachments.CreateThumbnail(context.Background(), collection.ID, uploaded.ID))

	// The thumbnail occupies technical storage but not the commercial
	// allowance, so the final byte still fits.
	require.NoError(t, uploadText(t, repo.Attachments, item.ID, "last.txt", "z"))
}

func TestCommercialDowngradeRetainsDataAndBlocksGrowth(t *testing.T) {
	ctx := context.Background()
	owner := hostedUsageOwner(t, 5, 100, 2)
	collection := hostedUsageGroup(t, owner, "Downgraded")
	first, err := createUsageItem(t, collection.ID, "first")
	require.NoError(t, err)
	second, err := createUsageItem(t, collection.ID, "second")
	require.NoError(t, err)
	third, err := createUsageItem(t, collection.ID, "third")
	require.NoError(t, err)
	require.NoError(t, uploadText(t, tRepos.Attachments, third.ID, "kept.txt", "12345678"))

	recordUsageSnapshot(t, tRepos, owner, 2, 2, 5, 2)

	// Existing data and the collection are retained; reads work.
	groups, err := tRepos.Groups.GetAllGroups(ctx, owner.ID)
	require.NoError(t, err)
	require.Len(t, groups, 1)
	_, err = tRepos.Entities.GetOne(ctx, first.ID)
	require.NoError(t, err)

	// Growth above the new item limit is refused until usage falls below it.
	_, err = createUsageItem(t, collection.ID, "overflow")
	require.ErrorIs(t, err, ErrCommercialLimitExceeded)
	require.NoError(t, tRepos.Entities.Delete(ctx, first.ID))
	_, err = createUsageItem(t, collection.ID, "still over")
	require.ErrorIs(t, err, ErrCommercialLimitExceeded)
	require.NoError(t, tRepos.Entities.Delete(ctx, second.ID))
	_, err = createUsageItem(t, collection.ID, "after delete")
	require.NoError(t, err)

	// The attachment allowance follows the same rule.
	require.ErrorIs(t, uploadText(t, tRepos.Attachments, third.ID, "overflow.txt", "x"), ErrCommercialLimitExceeded)
	kept := attachmentByTitle(t, third.ID, "kept.txt")
	_, err = tRepos.Attachments.Get(ctx, collection.ID, kept.ID)
	require.NoError(t, err)
	require.NoError(t, tRepos.Attachments.Delete(ctx, collection.ID, kept.ID))
	require.NoError(t, uploadText(t, tRepos.Attachments, third.ID, "freed.txt", "z"))
}

// immediateSQLiteRepos gives the concurrency tests their own file database.
// Beginning every transaction with the write lock avoids SQLite's read-to-write
// upgrade deadlock, so the owner-row serialization is what decides each race.
func immediateSQLiteRepos(t *testing.T) (*AllRepos, *ent.Client) {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "commercial.db") +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate&_time_format=sqlite"
	client, err := ent.Open("sqlite3", dsn)
	require.NoError(t, err)
	require.NoError(t, client.Schema.Create(context.Background()))
	repos := New(client, tbus, config.Storage{
		PrefixPath: "/", ConnString: "file://" + t.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{}, nil)
	t.Cleanup(func() { _ = client.Close() })
	return repos, client
}

func addUsageSnapshot(t *testing.T, repos *AllRepos, owner UserOut, revision, items, attachmentBytes, slots int64) {
	t.Helper()
	require.NotNil(t, owner.OidcSubject)
	now := time.Now().UTC().Truncate(time.Second)
	_, _, err := repos.Commercial.RecordCommercialSnapshot(context.Background(), CommercialSnapshot{
		InstanceID:           "c303d421-421b-4c4a-964a-586ffb0ddb9a",
		Issuer:               testCloudIssuerForRepo,
		Subject:              *owner.OidcSubject,
		Version:              1,
		Revision:             revision,
		IssuedAt:             now.Add(-time.Minute),
		ExpiresAt:            now.Add(time.Hour),
		ReceivedAt:           now,
		OwnedStatus:          CommercialEnabled,
		PersonalStatus:       CommercialEnabled,
		CollectionSlots:      slots,
		ItemsLimit:           items,
		AttachmentBytesLimit: attachmentBytes,
		CanonicalContent:     uuid.NewString(),
	})
	require.NoError(t, err)
}

func TestCommercialUsageSummaryFollowsOwnerCounters(t *testing.T) {
	ctx := context.Background()
	owner := hostedUsageOwner(t, 10, 100, 3)
	first := hostedUsageGroup(t, owner, "First")
	second := hostedUsageGroup(t, owner, "Second")

	firstItem, err := createUsageItem(t, first.ID, "first item")
	require.NoError(t, err)
	secondItem, err := createUsageItem(t, second.ID, "second item")
	require.NoError(t, err)
	archived, err := createUsageItem(t, first.ID, "archived item")
	require.NoError(t, err)
	_, err = tClient.Entity.UpdateOneID(archived.ID).SetArchived(true).Save(ctx)
	require.NoError(t, err)

	// Locations are not part of the item allowance.
	_, err = tRepos.Entities.CreateContainer(ctx, first.ID, EntityCreate{Name: "Shelf"})
	require.NoError(t, err)

	require.NoError(t, uploadText(t, tRepos.Attachments, firstItem.ID, "first.txt", "123456"))
	// Reusing the blob in the same collection does not add usage.
	require.NoError(t, uploadText(t, tRepos.Attachments, firstItem.ID, "copy.txt", "123456"))
	// The same content in another collection is a distinct blob.
	require.NoError(t, uploadText(t, tRepos.Attachments, secondItem.ID, "second.txt", "123456"))

	// Another owner's data must never appear in this summary.
	other := hostedUsageOwner(t, 10, 100, 3)
	otherCollection := hostedUsageGroup(t, other, "Other")
	otherItem, err := createUsageItem(t, otherCollection.ID, "other item")
	require.NoError(t, err)
	require.NoError(t, uploadText(t, tRepos.Attachments, otherItem.ID, "other.txt", "1234567890"))

	// An unconfirmed preparation occupies a place exactly once.
	require.NotNil(t, owner.OidcIssuer)
	require.NotNil(t, owner.OidcSubject)
	prepared, err := tRepos.Groups.PrepareHostedCollection(ctx, HostedPreparationInput{
		OperationID:         uuid.New(),
		Name:                "Prepared",
		Issuer:              *owner.OidcIssuer,
		Subject:             *owner.OidcSubject,
		Token:               []byte("preparation-token"),
		InvitationExpiresAt: time.Now().Add(time.Hour),
	})
	require.NoError(t, err)
	// An unconfirmed preparation has no owner membership yet; remove the
	// fixture so restore accounting in later tests does not treat it as
	// orphaned.
	t.Cleanup(func() { _ = tClient.Group.DeleteOneID(prepared.Group.ID).Exec(ctx) })

	summary, err := tRepos.Commercial.UsageSummary(ctx, owner.ID)
	require.NoError(t, err)
	require.True(t, summary.LimitsActive)
	require.Equal(t, int64(3), summary.CollectionPlaces.Used)
	require.Equal(t, int64(3), summary.Items.Used, "two saved items and one archived item")
	require.Equal(t, int64(12), summary.AttachmentBytes.Used)
	require.NotNil(t, summary.CollectionPlaces.Limit)
	require.Equal(t, int64(3), *summary.CollectionPlaces.Limit)
	require.NotNil(t, summary.Items.Limit)
	require.Equal(t, int64(10), *summary.Items.Limit)
	require.NotNil(t, summary.AttachmentBytes.Limit)
	require.Equal(t, int64(100), *summary.AttachmentBytes.Limit)

	// A closed or expired scope keeps reporting actual usage without inventing
	// limits.
	closed := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	_, _, err = tRepos.Commercial.RecordCommercialSnapshot(ctx, CommercialSnapshot{
		InstanceID:           "c303d421-421b-4c4a-964a-586ffb0ddb9a",
		Issuer:               *owner.OidcIssuer,
		Subject:              *owner.OidcSubject,
		Version:              1,
		Revision:             2,
		IssuedAt:             closed,
		ExpiresAt:            closed.Add(time.Hour),
		ReceivedAt:           closed,
		OwnedStatus:          CommercialEnabled,
		PersonalStatus:       CommercialEnabled,
		CollectionSlots:      3,
		ItemsLimit:           10,
		AttachmentBytesLimit: 100,
		CanonicalContent:     uuid.NewString(),
	})
	require.NoError(t, err)

	summary, err = tRepos.Commercial.UsageSummary(ctx, owner.ID)
	require.NoError(t, err)
	require.False(t, summary.LimitsActive)
	require.Equal(t, int64(3), summary.CollectionPlaces.Used)
	require.Nil(t, summary.CollectionPlaces.Limit)
	require.Nil(t, summary.Items.Limit)
	require.Nil(t, summary.AttachmentBytes.Limit)
}

func TestCommercialUsageSummaryShowsZeroActiveLimit(t *testing.T) {
	ctx := context.Background()
	owner := hostedUsageOwner(t, 10, 100, 1)
	collection := hostedUsageGroup(t, owner, "Owned")
	_, err := createUsageItem(t, collection.ID, "over limit after downgrade")
	require.NoError(t, err)

	// A downgrade to zero is an active state with a real zero limit, not the
	// no-rights state.
	require.NotNil(t, owner.OidcSubject)
	now := time.Now().UTC().Truncate(time.Second)
	_, _, err = tRepos.Commercial.RecordCommercialSnapshot(ctx, CommercialSnapshot{
		InstanceID:           "c303d421-421b-4c4a-964a-586ffb0ddb9a",
		Issuer:               testCloudIssuerForRepo,
		Subject:              *owner.OidcSubject,
		Version:              1,
		Revision:             2,
		IssuedAt:             now.Add(-time.Minute),
		ExpiresAt:            now.Add(time.Hour),
		ReceivedAt:           now,
		OwnedStatus:          CommercialEnabled,
		PersonalStatus:       CommercialEnabled,
		CollectionSlots:      0,
		ItemsLimit:           0,
		AttachmentBytesLimit: 0,
		CanonicalContent:     uuid.NewString(),
	})
	require.NoError(t, err)

	summary, err := tRepos.Commercial.UsageSummary(ctx, owner.ID)
	require.NoError(t, err)
	require.True(t, summary.LimitsActive)
	require.Equal(t, int64(0), *summary.CollectionPlaces.Limit)
	require.Equal(t, int64(0), *summary.Items.Limit)
	require.Equal(t, int64(0), *summary.AttachmentBytes.Limit)
	require.Equal(t, int64(1), summary.CollectionPlaces.Used, "usage above a lowered limit stays visible")
	require.Equal(t, int64(1), summary.Items.Used)
}

func TestCommercialUsageSummaryWithoutHostedIdentity(t *testing.T) {
	ctx := context.Background()
	collection, err := tRepos.Groups.GroupCreate(ctx, "local-"+uuid.NewString(), tUser.ID)
	require.NoError(t, err)
	_, err = tRepos.Entities.Create(ctx, collection.ID, EntityCreate{Name: "local item"})
	require.NoError(t, err)

	summary, err := tRepos.Commercial.UsageSummary(ctx, tUser.ID)
	require.NoError(t, err)
	require.False(t, summary.LimitsActive)
	require.GreaterOrEqual(t, summary.CollectionPlaces.Used, int64(1))
	require.GreaterOrEqual(t, summary.Items.Used, int64(1))
	require.Nil(t, summary.CollectionPlaces.Limit)
	require.Nil(t, summary.Items.Limit)
	require.Nil(t, summary.AttachmentBytes.Limit)
}

func TestCommercialItemLimitConcurrentGrowthDoesNotExceed(t *testing.T) {
	const limit = 5
	repos, client := immediateSQLiteRepos(t)
	owner, err := repos.Users.CreateHostedProfile(
		context.Background(), "Concurrent Owner", uuid.NewString()+"@example.test",
		testCloudIssuerForRepo, uuid.NewString(),
	)
	require.NoError(t, err)
	addUsageSnapshot(t, repos, owner, 1, limit, 1<<30, 2)

	first, err := repos.Groups.CreateHostedCollection(context.Background(), owner.ID, "First")
	require.NoError(t, err)
	second, err := repos.Groups.CreateHostedCollection(context.Background(), owner.ID, "Second")
	require.NoError(t, err)
	groups := []Group{first, second}
	itemTypes := make([]uuid.UUID, len(groups))
	for i, g := range groups {
		et, err := repos.EntityTypes.GetDefault(context.Background(), g.ID, false)
		require.NoError(t, err)
		itemTypes[i] = et.ID
	}

	var (
		wg        sync.WaitGroup
		succeeded atomic.Int64
		other     atomic.Value
	)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			target := i % len(groups)
			_, err := repos.Entities.Create(context.Background(), groups[target].ID, EntityCreate{
				Name: fmt.Sprintf("concurrent %d", i), EntityTypeID: itemTypes[target],
			})
			switch {
			case err == nil:
				succeeded.Add(1)
			case errors.Is(err, ErrCommercialLimitExceeded):
			default:
				other.Store(err)
			}
		}(i)
	}
	wg.Wait()
	require.Nil(t, other.Load(), "concurrent creates must either commit or hit the limit")

	assert.Equal(t, int64(limit), succeeded.Load(), "only the free places may commit")
	count, err := client.Entity.Query().
		Where(
			entity.HasGroupWith(group.IDIn(first.ID, second.ID)),
			entity.HasEntityTypeWith(entitytype.IsLocationEQ(false)),
		).
		Count(context.Background())
	require.NoError(t, err)
	assert.Equal(t, limit, count, "the owner must never exceed the limit")
}

func TestCommercialAttachmentLimitConcurrentUploadsDoNotExceed(t *testing.T) {
	const (
		limit = 10
		size  = 4
	)
	repos, client := immediateSQLiteRepos(t)
	owner, err := repos.Users.CreateHostedProfile(
		context.Background(), "Upload Owner", uuid.NewString()+"@example.test",
		testCloudIssuerForRepo, uuid.NewString(),
	)
	require.NoError(t, err)
	addUsageSnapshot(t, repos, owner, 1, 100, limit, 1)
	collection, err := repos.Groups.CreateHostedCollection(context.Background(), owner.ID, "Concurrent")
	require.NoError(t, err)
	et, err := repos.EntityTypes.GetDefault(context.Background(), collection.ID, false)
	require.NoError(t, err)
	item, err := repos.Entities.Create(context.Background(), collection.ID, EntityCreate{
		Name: "item", EntityTypeID: et.ID,
	})
	require.NoError(t, err)

	var (
		wg        sync.WaitGroup
		succeeded atomic.Int64
		other     atomic.Value
	)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := uploadText(t, repos.Attachments, item.ID, fmt.Sprintf("%02d.txt", i), fmt.Sprintf("p%03d", i))
			switch {
			case err == nil:
				succeeded.Add(1)
			case errors.Is(err, ErrCommercialLimitExceeded):
			default:
				other.Store(err)
			}
		}(i)
	}
	wg.Wait()
	require.Nil(t, other.Load(), "concurrent uploads must either commit or hit the limit")

	assert.Equal(t, int64(limit/size), succeeded.Load(), "only the bytes that fit may commit")
	group, err := client.Group.Get(context.Background(), collection.ID)
	require.NoError(t, err)
	assert.Equal(t, succeeded.Load()*size, group.AttachmentBytes, "each successful upload reserves exactly its bytes")
	assert.LessOrEqual(t, group.AttachmentBytes, int64(limit), "the collection must never exceed the owner limit")
}
