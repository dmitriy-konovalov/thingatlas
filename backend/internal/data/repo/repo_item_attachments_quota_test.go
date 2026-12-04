package repo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/entity"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/group"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

func useQuotaCollection(t *testing.T) (Group, uuid.UUID) {
	t.Helper()
	ctx := context.Background()

	g, err := tRepos.Groups.GroupCreate(ctx, "quota-"+uuid.NewString(), uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tRepos.Groups.GroupDelete(context.Background(), g.ID) })

	et, err := tRepos.EntityTypes.GetDefault(ctx, g.ID, false)
	require.NoError(t, err)
	e, err := tRepos.Entities.Create(ctx, g.ID, EntityCreate{Name: "quota item", EntityTypeID: et.ID})
	require.NoError(t, err)
	return g, e.ID
}

func useQuotaRepos(limit int64) *AllRepos {
	r := New(tClient, tbus, config.Storage{
		PrefixPath: "/",
		ConnString: "file://" + os.TempDir(),
	}, "mem://{{ .Topic }}", config.Thumbnail{Width: 16, Height: 16}, nil)
	r.Attachments.SetSizeLimit(limit)
	return r
}

func collectionBytes(t *testing.T, gid uuid.UUID) int64 {
	t.Helper()
	g, err := tClient.Group.Get(context.Background(), gid)
	require.NoError(t, err)
	return g.AttachmentBytes
}

func attachmentsInGroup(t *testing.T, gid uuid.UUID) []*ent.Attachment {
	t.Helper()
	rows, err := tClient.Attachment.Query().
		Where(attachment.HasEntityWith(entity.HasGroupWith(group.ID(gid)))).
		All(context.Background())
	require.NoError(t, err)
	return rows
}

func uploadText(t *testing.T, r *AttachmentRepo, entityID uuid.UUID, name, content string) error {
	t.Helper()
	_, err := r.Create(context.Background(), entityID, ItemCreateAttachment{
		Title:   name,
		Content: strings.NewReader(content),
	}, attachment.TypeAttachment, false)
	return err
}

func TestAttachmentRepo_QuotaRejectsAndReleases(t *testing.T) {
	const limit = 10
	g, entityID := useQuotaCollection(t)
	r := useQuotaRepos(limit)
	ctx := context.Background()

	require.NoError(t, uploadText(t, r.Attachments, entityID, "first.txt", "123456"))
	assert.Equal(t, int64(6), collectionBytes(t, g.ID))

	err := uploadText(t, r.Attachments, entityID, "second.txt", "abcdef")
	require.ErrorIs(t, err, ErrAttachmentQuotaExceeded)
	assert.Equal(t, int64(6), collectionBytes(t, g.ID), "a rejected upload must not reserve space")

	// Identical content reuses the same blob key and does not consume twice.
	require.NoError(t, uploadText(t, r.Attachments, entityID, "copy.txt", "123456"))
	assert.Equal(t, int64(6), collectionBytes(t, g.ID))

	// The remaining four bytes fit exactly.
	require.NoError(t, uploadText(t, r.Attachments, entityID, "third.txt", "7890"))
	assert.Equal(t, int64(10), collectionBytes(t, g.ID))
	require.ErrorIs(t, uploadText(t, r.Attachments, entityID, "fourth.txt", "x"), ErrAttachmentQuotaExceeded)

	// Reading and deleting keep working at the ceiling.
	byTitle := func(title string) *ent.Attachment {
		t.Helper()
		for _, row := range attachmentsInGroup(t, g.ID) {
			if row.Title == title {
				return row
			}
		}
		t.Fatalf("attachment %q not found", title)
		return nil
	}
	_, err = r.Attachments.Get(ctx, g.ID, byTitle("first.txt").ID)
	require.NoError(t, err)
	require.NoError(t, r.Attachments.Delete(ctx, g.ID, byTitle("third.txt").ID))
	assert.Equal(t, int64(6), collectionBytes(t, g.ID))

	// A one-byte upload now fits.
	require.NoError(t, uploadText(t, r.Attachments, entityID, "freed.txt", "z"))
	assert.Equal(t, int64(7), collectionBytes(t, g.ID))

	// Rows that share one blob release bytes only when the last one goes.
	require.NoError(t, r.Attachments.Delete(ctx, g.ID, byTitle("first.txt").ID))
	assert.Equal(t, int64(7), collectionBytes(t, g.ID))
	require.NoError(t, r.Attachments.Delete(ctx, g.ID, byTitle("copy.txt").ID))
	assert.Equal(t, int64(1), collectionBytes(t, g.ID))
}

func TestAttachmentRepo_ThumbnailBytesAreAccountedAndReleased(t *testing.T) {
	g, entityID := useQuotaCollection(t)
	r := useQuotaRepos(0)
	ctx := context.Background()

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(2, 2, color.RGBA{R: 255, A: 255})
	var original bytes.Buffer
	require.NoError(t, png.Encode(&original, img))

	att, err := r.Attachments.Create(ctx, entityID, ItemCreateAttachment{
		Title:   "photo.png",
		Content: bytes.NewReader(original.Bytes()),
	}, attachment.TypePhoto, true)
	require.NoError(t, err)
	require.Equal(t, int64(original.Len()), collectionBytes(t, g.ID))

	require.NoError(t, r.Attachments.CreateThumbnail(ctx, g.ID, att.ID))
	withThumb, err := tClient.Attachment.Query().
		Where(attachment.ID(att.ID)).
		WithThumbnail().
		Only(ctx)
	require.NoError(t, err)
	require.NotNil(t, withThumb.Edges.Thumbnail)
	require.Positive(t, withThumb.Edges.Thumbnail.SizeBytes)
	require.Equal(t, int64(original.Len())+withThumb.Edges.Thumbnail.SizeBytes, collectionBytes(t, g.ID))

	require.NoError(t, r.Attachments.Delete(ctx, g.ID, att.ID))
	assert.Zero(t, collectionBytes(t, g.ID), "deleting the parent must release the thumbnail bytes too")
}

func TestAttachmentRepo_ThumbnailRespectsCeiling(t *testing.T) {
	g, entityID := useQuotaCollection(t)
	ctx := context.Background()

	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(2, 2, color.RGBA{R: 255, A: 255})
	var original bytes.Buffer
	require.NoError(t, png.Encode(&original, img))

	r := useQuotaRepos(int64(original.Len()))
	att, err := r.Attachments.Create(ctx, entityID, ItemCreateAttachment{
		Title:   "photo.png",
		Content: bytes.NewReader(original.Bytes()),
	}, attachment.TypePhoto, true)
	require.NoError(t, err)
	require.Equal(t, int64(original.Len()), collectionBytes(t, g.ID))

	// The photo fills the collection exactly, so the derived thumbnail cannot
	// be admitted. The photo itself remains usable and accounted.
	require.ErrorIs(t, r.Attachments.CreateThumbnail(ctx, g.ID, att.ID), ErrAttachmentQuotaExceeded)
	assert.Equal(t, int64(original.Len()), collectionBytes(t, g.ID))
	_, err = r.Attachments.Get(ctx, g.ID, att.ID)
	require.NoError(t, err)
}

func TestAttachmentRepo_QuotaIsPerCollection(t *testing.T) {
	gA, entityA := useQuotaCollection(t)
	gB, entityB := useQuotaCollection(t)
	r := useQuotaRepos(10)

	require.NoError(t, uploadText(t, r.Attachments, entityA, "a.txt", "123456"))
	require.NoError(t, uploadText(t, r.Attachments, entityB, "b.txt", "abcdef"))
	assert.Equal(t, int64(6), collectionBytes(t, gA.ID))
	assert.Equal(t, int64(6), collectionBytes(t, gB.ID))

	// Filling A does not touch B, and B's own ceiling still works.
	require.NoError(t, uploadText(t, r.Attachments, entityA, "a2.txt", "7890"))
	require.ErrorIs(t, uploadText(t, r.Attachments, entityA, "a3.txt", "x"), ErrAttachmentQuotaExceeded)
	require.NoError(t, uploadText(t, r.Attachments, entityB, "b2.txt", "7890"))
	require.ErrorIs(t, uploadText(t, r.Attachments, entityB, "b3.txt", "x"), ErrAttachmentQuotaExceeded)
	assert.Equal(t, int64(10), collectionBytes(t, gA.ID))
	assert.Equal(t, int64(10), collectionBytes(t, gB.ID))

	// Freeing space in A lets A upload again and leaves B untouched.
	rows := attachmentsInGroup(t, gA.ID)
	for _, row := range rows {
		if row.Title == "a.txt" {
			require.NoError(t, r.Attachments.Delete(context.Background(), gA.ID, row.ID))
		}
	}
	require.NoError(t, uploadText(t, r.Attachments, entityA, "a3.txt", "z"))
	assert.Equal(t, int64(5), collectionBytes(t, gA.ID))
	assert.Equal(t, int64(10), collectionBytes(t, gB.ID))
}

func TestAttachmentRepo_FailedUploadDoesNotReserve(t *testing.T) {
	g, entityID := useQuotaCollection(t)
	r := useQuotaRepos(10)

	// The request is interrupted before the file is fully read.
	_, err := r.Attachments.Create(context.Background(), entityID, ItemCreateAttachment{
		Title:   "interrupted.txt",
		Content: iotest.ErrReader(errors.New("client went away")),
	}, attachment.TypeAttachment, false)
	require.Error(t, err)
	assert.Zero(t, collectionBytes(t, g.ID))

	// The storage write fails after the reservation was made. The rolled-back
	// transaction must return the reserved bytes.
	bad := New(tClient, tbus, config.Storage{
		PrefixPath: "/",
		ConnString: "file:///nonexistent/directory/that/does/not/exist",
	}, "mem://{{ . Topic }}", config.Thumbnail{}, nil)
	bad.Attachments.SetSizeLimit(10)
	_, err = bad.Attachments.Create(context.Background(), entityID, ItemCreateAttachment{
		Title:   "bad-storage.txt",
		Content: strings.NewReader("123456"),
	}, attachment.TypeAttachment, false)
	require.Error(t, err)
	assert.Zero(t, collectionBytes(t, g.ID))
}

func TestAttachmentRepo_QuotaParallelUploadsDoNotOvershoot(t *testing.T) {
	const (
		limit = 10
		size  = 4
	)
	g, entityID := useQuotaCollection(t)
	r := useQuotaRepos(limit)

	var (
		wg        sync.WaitGroup
		succeeded atomic.Int64
	)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := uploadText(t, r.Attachments, entityID, fmt.Sprintf("%02d.txt", i), fmt.Sprintf("p%03d", i))
			switch {
			case err == nil:
				succeeded.Add(1)
			case errors.Is(err, ErrAttachmentQuotaExceeded):
			default:
				t.Logf("parallel upload %d returned a transient error: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	assert.LessOrEqual(t, succeeded.Load(), int64(limit/size), "successful uploads must fit under the ceiling")
	assert.LessOrEqual(t, collectionBytes(t, g.ID), int64(limit), "the collection must never exceed its ceiling")
}
