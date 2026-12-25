package revocations

import (
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
)

// journalTestDB creates a disposable database because the journal refuses to
// share its schema with the working database and the tests need a clean
// position sequence.
func journalTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set")
	}
	cfg, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	root := stdlib.OpenDB(*cfg)
	name := "revocations_unit_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	identifier := pgx.Identifier{name}.Sanitize()
	_, err = root.ExecContext(t.Context(), "CREATE DATABASE "+identifier)
	require.NoError(t, err)
	cfg.Database = name
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() {
		_ = db.Close()
		_, _ = root.Exec("DROP DATABASE " + identifier + " WITH (FORCE)")
		_ = root.Close()
	})
	return db
}

func testRequest() Request {
	return Request{
		ID:         uuid.New(),
		Collection: uuid.New(),
		Actor:      uuid.New(),
		Member:     uuid.New(),
	}
}

func TestJournalClaimsStrictlyNewerGeneration(t *testing.T) {
	db := journalTestDB(t)
	ctx := t.Context()

	first, err := Claim(ctx, db, 1)
	require.NoError(t, err)

	_, err = Claim(ctx, db, 1)
	require.ErrorIs(t, err, ErrFenced, "a generation cannot be reclaimed")

	second, err := Claim(ctx, db, 2)
	require.NoError(t, err)

	_, _, err = first.Record(ctx, testRequest(), func() (uuid.UUID, error) {
		return uuid.New(), nil
	})
	require.ErrorIs(t, err, ErrFenced, "the previous writer is fenced")

	_, _, err = second.Record(ctx, testRequest(), func() (uuid.UUID, error) {
		return uuid.New(), nil
	})
	require.NoError(t, err)
}

func TestJournalReplaysExactRequestAndRejectsDifferentContent(t *testing.T) {
	db := journalTestDB(t)
	ctx := t.Context()
	journal, err := Claim(ctx, db, 1)
	require.NoError(t, err)

	request := testRequest()
	incarnation := uuid.New()
	first, replay, err := journal.Record(ctx, request, func() (uuid.UUID, error) {
		return incarnation, nil
	})
	require.NoError(t, err)
	require.False(t, replay)
	require.Equal(t, incarnation, first.Membership)
	require.Positive(t, first.Position)
	require.EqualValues(t, 1, first.Generation)

	replayed, replay, err := journal.Record(ctx, request, func() (uuid.UUID, error) {
		t.Fatal("an exact retry must resolve before consulting the working membership")
		return uuid.Nil, nil
	})
	require.NoError(t, err)
	require.True(t, replay)
	require.Equal(t, first, replayed)

	conflict := request
	conflict.Member = uuid.New()
	_, _, err = journal.Record(ctx, conflict, func() (uuid.UUID, error) {
		return incarnation, nil
	})
	require.ErrorIs(t, err, ErrConflict)
}

func TestJournalDoesNotRecordWhenMembershipLookupFails(t *testing.T) {
	db := journalTestDB(t)
	ctx := t.Context()
	journal, err := Claim(ctx, db, 1)
	require.NoError(t, err)

	request := testRequest()
	_, _, err = journal.Record(ctx, request, func() (uuid.UUID, error) {
		return uuid.Nil, errors.New("working membership unavailable")
	})
	require.Error(t, err)

	var recorded bool
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT FROM membership_revocations WHERE operation_id = $1)`, request.ID).Scan(&recorded))
	require.False(t, recorded)
}

func TestJournalListsCollectionsAndAppliesInPositionOrder(t *testing.T) {
	db := journalTestDB(t)
	ctx := t.Context()
	journal, err := Claim(ctx, db, 1)
	require.NoError(t, err)

	firstCollection, secondCollection := uuid.New(), uuid.New()
	first := testRequest()
	first.Collection = firstCollection
	second := testRequest()
	second.Collection = firstCollection
	other := testRequest()
	other.Collection = secondCollection

	firstOp, _, err := journal.Record(ctx, first, func() (uuid.UUID, error) { return uuid.New(), nil })
	require.NoError(t, err)
	secondOp, _, err := journal.Record(ctx, second, func() (uuid.UUID, error) { return uuid.New(), nil })
	require.NoError(t, err)
	otherOp, _, err := journal.Record(ctx, other, func() (uuid.UUID, error) { return uuid.New(), nil })
	require.NoError(t, err)

	collections, err := journal.Collections(ctx)
	require.NoError(t, err)
	require.ElementsMatch(t, []uuid.UUID{firstCollection, secondCollection}, collections)

	var applied []Operation
	require.NoError(t, journal.Apply(ctx, firstCollection, 0, func(op Operation) error {
		applied = append(applied, op)
		return nil
	}))
	require.Equal(t, []Operation{firstOp, secondOp}, applied)

	applied = nil
	require.NoError(t, journal.Apply(ctx, firstCollection, firstOp.Position, func(op Operation) error {
		applied = append(applied, op)
		return nil
	}))
	require.Equal(t, []Operation{secondOp}, applied)

	var positions map[uuid.UUID]int64
	require.NoError(t, journal.Read(ctx, []uuid.UUID{firstCollection, secondCollection}, func(read map[uuid.UUID]int64) error {
		positions = read
		return nil
	}))
	require.Equal(t, secondOp.Position, positions[firstCollection])
	require.Equal(t, otherOp.Position, positions[secondCollection])
}

func TestJournalRejectsUnknownSchemaVersion(t *testing.T) {
	db := journalTestDB(t)
	ctx := t.Context()
	_, err := Claim(ctx, db, 1)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE membership_revocation_schema SET version = 99`)
	require.NoError(t, err)

	_, err = Claim(ctx, db, 2)
	require.ErrorIs(t, err, ErrSchemaVersion)
}

func TestJournalUpgradesVersionOneAndRecordsLifecycle(t *testing.T) {
	db := journalTestDB(t)
	ctx := t.Context()
	journal, err := Claim(ctx, db, 1)
	require.NoError(t, err)
	require.NotNil(t, journal)

	// Recreate the exact version 1 layout: no lifecycle stream and version 1.
	_, err = db.ExecContext(ctx, `DROP TABLE collection_lifecycle`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE membership_revocation_schema SET version = 1`)
	require.NoError(t, err)

	upgraded, err := Claim(ctx, db, 2)
	require.NoError(t, err)
	var version int
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT version FROM membership_revocation_schema WHERE singleton`).Scan(&version))
	require.Equal(t, journalSchemaVersion, version)

	collection, invitation := uuid.New(), uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	request := LifecycleRequest{
		ID:           uuid.New(),
		Collection:   collection,
		Kind:         LifecycleInvitationUse,
		InvitationID: invitation,
		UserID:       uuid.New(),
		MembershipID: uuid.New(),
		Role:         "user",
		RecordedAt:   now,
	}
	recorded, replay, err := upgraded.RecordLifecycle(ctx, request)
	require.NoError(t, err)
	require.False(t, replay)
	require.Positive(t, recorded.Position)

	replayed, replay, err := upgraded.RecordLifecycle(ctx, request)
	require.NoError(t, err)
	require.True(t, replay)
	require.Equal(t, recorded.Position, replayed.Position)

	conflict := request
	conflict.UserID = uuid.New()
	_, _, err = upgraded.RecordLifecycle(ctx, conflict)
	require.ErrorIs(t, err, ErrConflict)

	collections, err := upgraded.Collections(ctx)
	require.NoError(t, err)
	require.Contains(t, collections, collection)

	var applied []LifecycleOperation
	require.NoError(t, upgraded.ApplyLifecycle(ctx, collection, 0, func(op LifecycleOperation) error {
		applied = append(applied, op)
		return nil
	}))
	require.Len(t, applied, 1)
	require.Equal(t, recorded, applied[0])

	var positions map[uuid.UUID]Positions
	require.NoError(t, upgraded.ReadPositions(ctx, []uuid.UUID{collection}, func(read map[uuid.UUID]Positions) error {
		positions = read
		return nil
	}))
	require.Equal(t, recorded.Position, positions[collection].Lifecycle)
}

func TestJournalRefusesWorkingDatabase(t *testing.T) {
	db := journalTestDB(t)
	ctx := t.Context()
	_, err := db.ExecContext(ctx, `CREATE TABLE user_groups (user_id uuid, group_id uuid)`)
	require.NoError(t, err)

	_, err = Claim(ctx, db, 1)
	require.Error(t, err)
	require.Contains(t, err.Error(), "separate PostgreSQL database")
}

func TestJournalEpochRotatesIdempotently(t *testing.T) {
	db := journalTestDB(t)
	ctx := t.Context()
	journal, err := Claim(ctx, db, 1)
	require.NoError(t, err)

	initial, err := journal.Epoch(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, initial)

	operationID := uuid.New()
	first, firstAt, err := journal.RotateEpoch(ctx, operationID)
	require.NoError(t, err)
	require.NotEmpty(t, first)
	require.NotEqual(t, initial, first)
	require.False(t, firstAt.IsZero())

	replayed, replayedAt, err := journal.RotateEpoch(ctx, operationID)
	require.NoError(t, err)
	require.Equal(t, first, replayed)
	require.Equal(t, firstAt, replayedAt)

	second, _, err := journal.RotateEpoch(ctx, uuid.New())
	require.NoError(t, err)
	require.NotEqual(t, first, second)
	current, err := journal.Epoch(ctx)
	require.NoError(t, err)
	require.Equal(t, second, current)
}
