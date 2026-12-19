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

func TestCommercialMCPEntitlementUsable(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	record := func(snapshot CommercialSnapshot) {
		t.Helper()
		_, _, err := tRepos.Commercial.RecordCommercialSnapshot(ctx, snapshot)
		require.NoError(t, err)
	}
	usable := func(subject string) bool {
		t.Helper()
		ok, err := tRepos.Commercial.MCPEntitlementUsable(ctx, testCloudIssuerForRepo, subject, now)
		require.NoError(t, err)
		return ok
	}

	missing := uuid.NewString()
	require.False(t, usable(missing), "a missing snapshot grants nothing")

	valid := commercialSnapshotFixture(uuid.NewString(), 1)
	valid.IssuedAt = now.Add(-time.Minute)
	valid.ExpiresAt = now.Add(time.Hour)
	valid.ReceivedAt = now
	valid.PersonalStatus = CommercialEnabled
	valid.PersonalFeatures = []string{"mcp"}
	valid.OwnedStatus = CommercialDisabled
	record(valid)
	require.True(t, usable(valid.Subject), "personal mcp is independent of ownedCollections")

	for name, mutate := range map[string]func(*CommercialSnapshot){
		"personal disabled":    func(s *CommercialSnapshot) { s.PersonalStatus = CommercialDisabled },
		"personal unsupported": func(s *CommercialSnapshot) { s.PersonalStatus = CommercialUnsupported },
		"feature absent":       func(s *CommercialSnapshot) { s.PersonalFeatures = []string{"other"} },
		"unsupported version":  func(s *CommercialSnapshot) { s.Version = 2 },
		"issued in future": func(s *CommercialSnapshot) {
			s.IssuedAt = now.Add(time.Minute)
			s.ExpiresAt = now.Add(time.Hour)
		},
		"expires now": func(s *CommercialSnapshot) {
			s.IssuedAt = now.Add(-time.Hour)
			s.ExpiresAt = now
		},
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := commercialSnapshotFixture(uuid.NewString(), 1)
			snapshot.IssuedAt = now.Add(-time.Minute)
			snapshot.ExpiresAt = now.Add(time.Hour)
			snapshot.ReceivedAt = now
			snapshot.PersonalFeatures = []string{"mcp"}
			mutate(&snapshot)
			record(snapshot)
			require.False(t, usable(snapshot.Subject))
		})
	}

	t.Run("restore floor", func(t *testing.T) {
		subject := uuid.NewString()
		old := commercialSnapshotFixture(subject, 1)
		old.IssuedAt = now.Add(-time.Minute)
		old.ExpiresAt = now.Add(time.Hour)
		old.ReceivedAt = now.Add(-time.Hour)
		old.PersonalFeatures = []string{"mcp"}
		record(old)

		_, err := tRepos.Restore.Start(ctx, "mcp-floor-test", time.Time{}, now.Add(-30*time.Minute))
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = tClient.RestoreRun.Delete().Exec(ctx) })
		require.False(t, usable(subject), "a snapshot from before the restore boundary must not grant mcp")

		fresh := old
		fresh.Revision = 2
		fresh.CanonicalContent = uuid.NewString()
		fresh.ReceivedAt = now
		record(fresh)
		require.True(t, usable(subject), "a redelivered snapshot after the restore boundary grants mcp")
	})
}
