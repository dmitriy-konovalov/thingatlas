package main

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

const (
	metadataGroupID      = "group_id"
	metadataAttachmentID = "attachment_id"
)

// A message whose metadata cannot be decoded must not reach the repository.
// It is acknowledged and skipped so a poison message is not redelivered
// forever. See issue #27.
func TestHandleThumbnailMessageSkipsInvalidMetadata(t *testing.T) {
	t.Parallel()

	validGroup := uuid.New()
	validAttachment := uuid.New()

	tests := []struct {
		name     string
		metadata map[string]string
	}{
		{
			name:     "missing group_id",
			metadata: map[string]string{metadataAttachmentID: validAttachment.String()},
		},
		{
			name:     "malformed group_id",
			metadata: map[string]string{metadataGroupID: "not-a-uuid", metadataAttachmentID: validAttachment.String()},
		},
		{
			name:     "missing attachment_id",
			metadata: map[string]string{metadataGroupID: validGroup.String()},
		},
		{
			name:     "malformed attachment_id",
			metadata: map[string]string{metadataGroupID: validGroup.String(), metadataAttachmentID: "not-a-uuid"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			acked := 0
			created := 0
			handleThumbnailMessage(context.Background(), tt.metadata,
				func() { acked++ },
				func(context.Context, uuid.UUID, uuid.UUID) error {
					created++
					return nil
				},
			)

			assert.Equal(t, 1, acked, "the message must be acknowledged so it is not redelivered")
			assert.Zero(t, created, "CreateThumbnail must not run with unusable identifiers")
		})
	}
}

func TestHandleThumbnailMessageCreatesThumbnail(t *testing.T) {
	t.Parallel()

	groupID, attachmentID := uuid.New(), uuid.New()

	acked := 0
	created := 0
	var gotGroupID, gotAttachmentID uuid.UUID
	handleThumbnailMessage(context.Background(), map[string]string{
		metadataGroupID:      groupID.String(),
		metadataAttachmentID: attachmentID.String(),
	}, func() { acked++ }, func(_ context.Context, g, a uuid.UUID) error {
		created++
		gotGroupID, gotAttachmentID = g, a
		return nil
	})

	assert.Equal(t, 1, created)
	assert.Equal(t, groupID, gotGroupID)
	assert.Equal(t, attachmentID, gotAttachmentID)
	assert.Equal(t, 1, acked)
}

// A failed thumbnail must still be acknowledged: retrying cannot recover a
// message that the repository rejected, so redelivery would only loop.
func TestHandleThumbnailMessageAcksWhenCreationFails(t *testing.T) {
	t.Parallel()

	acked := 0
	handleThumbnailMessage(context.Background(), map[string]string{
		metadataGroupID:      uuid.New().String(),
		metadataAttachmentID: uuid.New().String(),
	}, func() { acked++ }, func(context.Context, uuid.UUID, uuid.UUID) error {
		return errors.New("thumbnail generation failed")
	})

	assert.Equal(t, 1, acked)
}
