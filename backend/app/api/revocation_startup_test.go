package main

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

func TestSetupMembershipRevocationsRejectsMalformedURL(t *testing.T) {
	a, _ := newAuthTestApp(t)
	_, err := setupMembershipRevocations(config.CloudConfig{
		RevocationJournalURL:       "://not-a-connection-string",
		RevocationWriterGeneration: 1,
	}, a.services.Group)
	require.ErrorContains(t, err, "invalid membership revocation journal connection settings")
}

func TestSetupMembershipRevocationsRejectsUnreachableJournal(t *testing.T) {
	a, _ := newAuthTestApp(t)
	_, err := setupMembershipRevocations(config.CloudConfig{
		RevocationJournalURL:       "postgresql://postgres:pw@127.0.0.1:1/postgres?sslmode=disable&connect_timeout=1",
		RevocationWriterGeneration: 1,
	}, a.services.Group)
	require.ErrorContains(t, err, "start membership revocation journal")
}

func TestStartMembershipRevocationsFailsWhenJournalUnreadable(t *testing.T) {
	db := revocationTestJournal(t)
	journal, err := revocations.Claim(t.Context(), db, 1)
	require.NoError(t, err)
	_, err = db.Exec(`DROP TABLE membership_revocations`)
	require.NoError(t, err)

	a, _ := newAuthTestApp(t)
	err = a.services.Group.StartMembershipRevocations(t.Context(), journal)
	require.Error(t, err, "startup must fail rather than serve with an unreadable journal")
}

// TestCloudMembershipRevocationStartupReplaysUnappliedRecord simulates a crash
// after the journal commit but before the working-database apply. A restart
// must apply the record, not restore access.
func TestCloudMembershipRevocationStartupReplaysUnappliedRecord(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t)

	var membershipID uuid.UUID
	require.NoError(t, f.app.db.Sql().QueryRow(
		`SELECT membership_id FROM user_groups WHERE group_id = ? AND user_id = ?`,
		f.second, f.sharedID).Scan(&membershipID))
	require.NotEqual(t, uuid.Nil, membershipID)

	// Record directly so the working database is untouched, as a crash after
	// the durable commit but before apply would leave it.
	crashed, err := revocations.Claim(t.Context(), db, 2)
	require.NoError(t, err)
	_, _, err = crashed.Record(t.Context(), revocations.Request{
		ID:         uuid.New(),
		Collection: f.second,
		Actor:      uuid.New(),
		Member:     f.sharedID,
	}, func() (uuid.UUID, error) {
		return membershipID, nil
	})
	require.NoError(t, err)

	restarted := f.revocationServer(db, 3)
	restarted.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusForbidden)
	restarted.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)

	var remaining int
	require.NoError(t, restarted.app.db.Sql().QueryRow(
		`SELECT count(*) FROM user_groups WHERE group_id = ? AND user_id = ?`,
		f.second, f.sharedID).Scan(&remaining))
	require.Zero(t, remaining, "startup replay removes the membership")
}

// TestCloudMembershipRevocationStartupApplyFailureStaysClosed checks the other
// restart branch: a committed record whose apply fails keeps only the affected
// collection closed, and a later read repairs it.
func TestCloudMembershipRevocationStartupApplyFailureStaysClosed(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t)
	working := f.app.db.Sql()
	_, err := working.Exec(`CREATE TRIGGER interrupt_startup_revocation BEFORE DELETE ON user_groups
		BEGIN SELECT RAISE(ABORT, 'injected startup interruption'); END`)
	require.NoError(t, err)

	var membershipID uuid.UUID
	require.NoError(t, working.QueryRow(
		`SELECT membership_id FROM user_groups WHERE group_id = ? AND user_id = ?`,
		f.second, f.sharedID).Scan(&membershipID))
	journal, err := revocations.Claim(t.Context(), db, 1)
	require.NoError(t, err)
	_, _, err = journal.Record(t.Context(), revocations.Request{
		ID:         uuid.New(),
		Collection: f.second,
		Actor:      uuid.New(),
		Member:     f.sharedID,
	}, func() (uuid.UUID, error) {
		return membershipID, nil
	})
	require.NoError(t, err)

	restarted := f.revocationServer(db, 2)
	restarted.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusServiceUnavailable)
	restarted.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)

	_, err = working.Exec(`DROP TRIGGER interrupt_startup_revocation`)
	require.NoError(t, err)
	restarted.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusForbidden)
	restarted.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)
}
