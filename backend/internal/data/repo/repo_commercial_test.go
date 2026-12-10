package repo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func commercialSnapshotFixture(subject string, revision int64) CommercialSnapshot {
	now := time.Now().UTC().Truncate(time.Second)
	return CommercialSnapshot{
		InstanceID:           testCloudInstanceForRepo,
		Issuer:               "https://identity.example.test",
		Subject:              subject,
		Version:              1,
		Revision:             revision,
		IssuedAt:             now.Add(-time.Minute),
		ExpiresAt:            now.Add(time.Hour),
		ReceivedAt:           now,
		OwnedStatus:          CommercialEnabled,
		PersonalStatus:       CommercialEnabled,
		CollectionSlots:      1,
		ItemsLimit:           1000,
		AttachmentBytesLimit: 1 << 30,
		CanonicalContent:     uuid.NewString(),
	}
}

func TestCommercialSnapshotRevisionOutcomes(t *testing.T) {
	ctx := context.Background()
	subject := uuid.NewString()
	first := commercialSnapshotFixture(subject, 1)

	recorded, delivery, err := tRepos.Commercial.RecordCommercialSnapshot(ctx, first)
	require.NoError(t, err)
	require.Equal(t, CommercialDeliveryRecorded, delivery)
	require.Equal(t, int64(1), recorded.Revision)
	require.Equal(t, CommercialEnabled, recorded.OwnedStatus)

	replay, delivery, err := tRepos.Commercial.RecordCommercialSnapshot(ctx, first)
	require.NoError(t, err)
	require.Equal(t, CommercialDeliveryReplay, delivery)
	require.True(t, replay.ExpiresAt.Equal(first.ExpiresAt))

	conflict := first
	conflict.CollectionSlots = 2
	conflict.CanonicalContent = uuid.NewString()
	_, _, err = tRepos.Commercial.RecordCommercialSnapshot(ctx, conflict)
	require.ErrorIs(t, err, ErrCommercialRevisionConflict)

	second := commercialSnapshotFixture(subject, 2)
	second.CanonicalContent = uuid.NewString()
	recorded, delivery, err = tRepos.Commercial.RecordCommercialSnapshot(ctx, second)
	require.NoError(t, err)
	require.Equal(t, CommercialDeliveryRecorded, delivery)
	require.Equal(t, int64(2), recorded.Revision)

	stale, delivery, err := tRepos.Commercial.RecordCommercialSnapshot(ctx, first)
	require.NoError(t, err)
	require.Equal(t, CommercialDeliveryStale, delivery)
	require.Equal(t, int64(2), stale.Revision, "a stale delivery must report the recorded revision")

	recorded, err = tRepos.Commercial.SnapshotForIdentity(ctx, testCloudIssuerForRepo, subject)
	require.NoError(t, err)
	require.Equal(t, int64(2), recorded.Revision)
}

func TestCommercialPurgeOtherInstances(t *testing.T) {
	ctx := context.Background()
	oldInstance := commercialSnapshotFixture(uuid.NewString(), 1)
	oldInstance.InstanceID = uuid.NewString()
	_, _, err := tRepos.Commercial.RecordCommercialSnapshot(ctx, oldInstance)
	require.NoError(t, err)

	removed, err := tRepos.Commercial.PurgeOtherInstances(ctx, testCloudInstanceForRepo)
	require.NoError(t, err)
	require.Equal(t, 1, removed)

	_, err = tRepos.Commercial.SnapshotForIdentity(ctx, oldInstance.Issuer, oldInstance.Subject)
	require.Error(t, err)
}

const (
	testCloudIssuerForRepo   = "https://identity.example.test"
	testCloudInstanceForRepo = "c303d421-421b-4c4a-964a-586ffb0ddb9a"
)
