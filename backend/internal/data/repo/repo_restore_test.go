package repo

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// TestVerifyCollectionAttachmentsDetectsMissingObjectAndHeals checks the
// restore file pass: a lost object closes only that collection's file
// delivery, and putting the object back clears the refusal.
func TestVerifyCollectionAttachmentsDetectsMissingObjectAndHeals(t *testing.T) {
	ctx := context.Background()
	attachments := useAttachments(t, 1)
	attachment := attachments[0]

	reason, err := tRepos.Attachments.VerifyCollectionAttachments(ctx, tGroup.ID)
	require.NoError(t, err)
	require.Empty(t, reason)

	require.NoError(t, tRepos.Attachments.DeleteBlob(ctx, attachment.Path))
	reason, err = tRepos.Attachments.VerifyCollectionAttachments(ctx, tGroup.ID)
	require.NoError(t, err)
	require.Contains(t, reason, "is missing")

	group, err := tClient.Group.Get(ctx, tGroup.ID)
	require.NoError(t, err)
	_, err = tRepos.Attachments.UploadFile(ctx, group, ItemCreateAttachment{
		Title:   attachment.Title,
		Content: strings.NewReader("Test String"),
	})
	require.NoError(t, err)

	reason, err = tRepos.Attachments.VerifyCollectionAttachments(ctx, tGroup.ID)
	require.NoError(t, err)
	require.Empty(t, reason)

	// A row pointing into another collection's namespace is refused even when
	// the object exists: file delivery must never cross the collection.
	foreignPath := uuid.NewString() + "/documents/foreign"
	require.NoError(t, tClient.Attachment.UpdateOneID(attachment.ID).SetPath(foreignPath).Exec(ctx))
	reason, err = tRepos.Attachments.VerifyCollectionAttachments(ctx, tGroup.ID)
	require.NoError(t, err)
	require.Contains(t, reason, "outside the collection")

	// Leave the row scoped again so the shared fixture cleanup can delete it.
	require.NoError(t, tClient.Attachment.UpdateOneID(attachment.ID).SetPath(attachment.Path).Exec(ctx))
}

// TestHostedAccountingReportsCollectionWithoutOwner covers the blocking check:
// a hosted collection that cannot be authorized consistently refuses write
// reconciliation.
func TestHostedAccountingReportsCollectionWithoutOwner(t *testing.T) {
	ctx := context.Background()
	group, err := tRepos.Groups.GroupCreate(ctx, "hosted-accounting-ownerless", uuid.Nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tClient.Group.DeleteOneID(group.ID).Exec(ctx) })
	require.NoError(t, tClient.Group.UpdateOneID(group.ID).SetHosted(true).Exec(ctx))

	_, blocking, err := tRepos.Restore.HostedAccounting(ctx)
	require.NoError(t, err)
	require.Contains(t, blocking, "collection "+group.ID.String()+" does not have exactly one owner membership")
}

// TestHostedAccountingRecomputesOwnerUsage covers the owner-wide counters the
// commercial limits use, in the same queries as ordinary writes.
func TestHostedAccountingRecomputesOwnerUsage(t *testing.T) {
	ctx := context.Background()
	owner, err := tRepos.Users.Create(ctx, userFactory())
	require.NoError(t, err)
	t.Cleanup(func() { _ = tClient.User.DeleteOneID(owner.ID).Exec(ctx) })
	group, err := tRepos.Groups.GroupCreate(ctx, "hosted-accounting-owner", owner.ID)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tClient.Group.DeleteOneID(group.ID).Exec(ctx) })
	_, err = tRepos.Entities.Create(ctx, group.ID, EntityCreate{Name: "counted item"})
	require.NoError(t, err)
	// Mark it hosted after the row exists; the accounting pass reads restored
	// rows and must not depend on a commercial right to create them.
	require.NoError(t, tClient.Group.UpdateOneID(group.ID).SetHosted(true).Exec(ctx))

	accounting, blocking, err := tRepos.Restore.HostedAccounting(ctx)
	require.NoError(t, err)
	require.Empty(t, blocking)

	var found map[string]any
	for _, entry := range accounting {
		if entry["ownerId"] == owner.ID.String() {
			found = entry
			break
		}
	}
	require.NotNil(t, found)
	require.EqualValues(t, 1, found["collectionPlaces"])
	require.EqualValues(t, 1, found["items"])
	require.EqualValues(t, 0, found["attachmentBytes"])
}
