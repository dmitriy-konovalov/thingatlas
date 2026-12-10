package repo

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entitytype"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

// TestPostgresCommercialUsageConcurrency exercises the owner-row serialization
// on the hosted working database. PostgreSQL is the production target for
// hosted collection accounting, so every concurrent request must either commit
// within the limit or be rejected as over-limit.
func TestPostgresCommercialUsageConcurrency(t *testing.T) {
	ctx := context.Background()
	client := postgresRevocationClient(t)
	repos := New(client, tbus, config.Storage{
		PrefixPath: "/", ConnString: "file://" + t.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{}, nil)

	owner, err := repos.Users.CreateHostedProfile(
		ctx, "Postgres Owner", uuid.NewString()+"@example.test",
		testCloudIssuerForRepo, uuid.NewString(),
	)
	require.NoError(t, err)
	recordUsageSnapshot(t, repos, owner, 1, 5, 10, 2)

	first, err := repos.Groups.CreateHostedCollection(ctx, owner.ID, "First")
	require.NoError(t, err)
	second, err := repos.Groups.CreateHostedCollection(ctx, owner.ID, "Second")
	require.NoError(t, err)
	groups := []Group{first, second}
	itemTypes := make([]uuid.UUID, len(groups))
	for i, g := range groups {
		et, err := repos.EntityTypes.GetDefault(ctx, g.ID, false)
		require.NoError(t, err)
		itemTypes[i] = et.ID
	}

	const itemLimit = 5
	// One item hosts the attachment uploads and also occupies a place, so the
	// concurrent creators can commit only the remaining four.
	uploadItem, err := repos.Entities.Create(ctx, first.ID, EntityCreate{
		Name: "upload item", EntityTypeID: itemTypes[0],
	})
	require.NoError(t, err)

	var (
		itemWG    sync.WaitGroup
		itemOK    atomic.Int64
		itemOther atomic.Value
	)
	for i := 0; i < 12; i++ {
		itemWG.Add(1)
		go func(i int) {
			defer itemWG.Done()
			target := i % len(groups)
			_, err := repos.Entities.Create(context.Background(), groups[target].ID, EntityCreate{
				Name: fmt.Sprintf("parallel item %d", i), EntityTypeID: itemTypes[target],
			})
			switch {
			case err == nil:
				itemOK.Add(1)
			case errors.Is(err, ErrCommercialLimitExceeded):
			default:
				itemOther.Store(err)
			}
		}(i)
	}
	itemWG.Wait()
	require.Nil(t, itemOther.Load(), "concurrent item creates must not fail transiently")
	assert.Equal(t, int64(itemLimit-1), itemOK.Load(), "only the remaining item places may commit")

	count, err := client.Entity.Query().
		Where(
			entity.HasGroupWith(group.IDIn(first.ID, second.ID)),
			entity.HasEntityTypeWith(entitytype.IsLocationEQ(false)),
		).
		Count(ctx)
	require.NoError(t, err)
	assert.Equal(t, itemLimit, count)

	// The attachment allowance is shared across both collections too: ten
	// bytes, four-byte uploads and ten parallel requests admit exactly two.
	const (
		attachmentLimit = 10
		uploadSize      = 4
	)

	var (
		uploadWG    sync.WaitGroup
		uploadOK    atomic.Int64
		uploadOther atomic.Value
	)
	for i := 0; i < 10; i++ {
		uploadWG.Add(1)
		go func(i int) {
			defer uploadWG.Done()
			err := uploadText(t, repos.Attachments, uploadItem.ID, fmt.Sprintf("p%02d.txt", i), fmt.Sprintf("u%03d", i))
			switch {
			case err == nil:
				uploadOK.Add(1)
			case errors.Is(err, ErrCommercialLimitExceeded):
			default:
				uploadOther.Store(err)
			}
		}(i)
	}
	uploadWG.Wait()
	require.Nil(t, uploadOther.Load(), "concurrent uploads must not fail transiently")
	assert.Equal(t, int64(attachmentLimit/uploadSize), uploadOK.Load())

	stored, err := client.Group.Get(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, uploadOK.Load()*uploadSize, stored.AttachmentBytes)
	assert.LessOrEqual(t, stored.AttachmentBytes, int64(attachmentLimit))

	// The distinct guest allowance also serializes on the owner row. Two
	// invitations to different collections of the same owner race for one
	// place, and only one acceptance may commit.
	guestLimit := int64(1)
	recordUsageSnapshotWithGuests(t, repos, owner, 2, 5, 10, 2, &guestLimit)
	type guestArrival struct {
		guest UserOut
		token []byte
	}
	arrivals := make([]guestArrival, len(groups))
	for i, group := range groups {
		guest, err := repos.Users.CreateHostedProfile(
			ctx, fmt.Sprintf("Postgres guest %d", i), uuid.NewString()+"@example.test",
			testCloudIssuerForRepo, uuid.NewString(),
		)
		require.NoError(t, err)
		require.NotNil(t, guest.OidcSubject)
		arrivals[i] = guestArrival{
			guest: guest,
			token: guestInvitation(t, repos, group.ID, *guest.OidcSubject),
		}
	}

	var (
		guestWG        sync.WaitGroup
		guestOK        atomic.Int64
		guestExhausted atomic.Int64
		guestOther     atomic.Value
	)
	for i, arrival := range arrivals {
		guestWG.Add(1)
		go func(i int, arrival guestArrival) {
			defer guestWG.Done()
			_, err := acceptGuestInvitation(t, repos, arrival.token, arrival.guest, true)
			switch {
			case err == nil:
				guestOK.Add(1)
			case errors.Is(err, ErrCommercialLimitExceeded):
				guestExhausted.Add(1)
			default:
				guestOther.Store(fmt.Errorf("guest arrival %d: %w", i, err))
			}
		}(i, arrival)
	}
	guestWG.Wait()
	require.Nil(t, guestOther.Load(), "concurrent guest acceptances must not fail transiently")
	assert.Equal(t, guestLimit, guestOK.Load(), "only the free guest place may commit")
	assert.Equal(t, int64(len(arrivals))-guestLimit, guestExhausted.Load())
}
