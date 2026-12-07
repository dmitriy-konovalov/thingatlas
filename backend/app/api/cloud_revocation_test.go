package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services/reporting/eventbus"
	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
	"github.com/sysadminsmedia/homebox/backend/internal/web/mid"
)

func revocationTestJournal(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_URL")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_URL not set")
	}
	config, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	root := stdlib.OpenDB(*config)
	name := "revocations_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	database := pgx.Identifier{name}.Sanitize()
	_, err = root.ExecContext(t.Context(), "CREATE DATABASE "+database)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := root.Exec("DROP DATABASE " + database)
		require.NoError(t, err)
		require.NoError(t, root.Close())
	})
	config.Database = name
	db := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func (f *cloudIsolationFixture) revocationServer(db *sql.DB, generation int64) *cloudIsolationFixture {
	f.t.Helper()
	restarted := *f
	restarted.app = &app{conf: f.app.conf, db: f.app.db, repos: f.app.repos, bus: f.app.bus}
	restarted.app.services = services.New(f.app.repos)
	journal, err := revocations.Claim(f.t.Context(), db, generation)
	require.NoError(f.t, err)
	require.NoError(f.t, restarted.app.services.Group.StartMembershipRevocations(f.t.Context(), journal))
	restarted.router = chi.NewRouter()
	restarted.app.mountRoutes(restarted.router, errchain.New(mid.Errors(zerolog.Nop())), restarted.app.repos)
	return &restarted
}

func (f *cloudIsolationFixture) revoke(id, member uuid.UUID) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodDelete, "https://pilot.example.test/api/v1/groups/members/"+member.String(), nil)
	r.Header.Set("Authorization", "Bearer "+f.otherOwner)
	r.Header.Set("X-Tenant", f.second.String())
	r.Header.Set("Idempotency-Key", id.String())
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w
}

func TestCloudMembershipRevocationRetry(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	id := uuid.New()
	require.Equal(t, http.StatusBadRequest, f.revoke(uuid.Nil, f.sharedID).Code)

	for range 2 {
		response := f.revoke(id, f.sharedID)
		require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	}
	response := f.revoke(id, uuid.New())
	require.Equal(t, http.StatusConflict, response.Code, response.Body.String())

	f.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)

	invitation := f.request("POST", "/api/v1/groups/invitations", f.otherOwner, f.second, f.invitationForShared(), http.StatusCreated)
	var invite struct{ Token string }
	require.NoError(t, json.Unmarshal(invitation.Body.Bytes(), &invite))
	f.request("POST", "/api/v1/groups/invitations/"+invite.Token, f.shared, uuid.Nil, "", http.StatusOK)

	restarted := f.revocationServer(db, 2)
	require.Equal(t, http.StatusConflict, restarted.revoke(id, f.sharedID).Code,
		"an old key must not claim success over a newer membership")
	restarted.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusOK)
	newKey := uuid.New()
	require.Equal(t, http.StatusNoContent, restarted.revoke(newKey, f.sharedID).Code)
	restarted.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusForbidden)
	// The old process is fenced. Its tenant snapshot also no longer lists the
	// membership, so ordinary access is denied before it reaches the journal.
	f.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusForbidden)
	require.Equal(t, http.StatusServiceUnavailable, f.revoke(uuid.New(), f.sharedID).Code)
	_, err := revocations.Claim(t.Context(), db, 1)
	require.ErrorIs(t, err, revocations.ErrFenced)
}

func TestCloudMembershipRevocationProtectsAttachmentDownloads(t *testing.T) {
	db := revocationTestJournal(t)
	testCloudAttachmentDownloadsFollowCurrentAccess(t, newCloudIsolationFixture(t).revocationServer(db, 1))
}

type heldCollectionResponse struct {
	*httptest.ResponseRecorder
	flushing chan struct{}
	release  chan struct{}
}

func (w *heldCollectionResponse) Flush() {
	close(w.flushing)
	<-w.release
	w.ResponseRecorder.Flush()
}

func TestCloudMembershipRevocationWaitsForInFlightIssuance(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	const entities = "/api/v1/entities"
	request := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, entities, nil)
		r.Header.Set("Authorization", "Bearer "+f.shared)
		r.Header.Set("X-Tenant", f.second.String())
		return r
	}

	w := &heldCollectionResponse{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
	release := sync.OnceFunc(func() { close(w.release) })
	t.Cleanup(release)
	issued := make(chan struct{})
	go func() {
		defer close(issued)
		f.router.ServeHTTP(w, request())
	}()
	select {
	case <-w.flushing:
	case <-time.After(3 * time.Second):
		t.Fatal("collection response did not reach the issuance fence")
	}

	id := uuid.New()
	revoked := make(chan int, 1)
	go func() { revoked <- f.revoke(id, f.sharedID).Code }()
	require.Eventually(t, func() bool {
		response := httptest.NewRecorder()
		f.router.ServeHTTP(response, request())
		return response.Code == http.StatusServiceUnavailable
	}, 3*time.Second, 10*time.Millisecond)
	var recorded bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS (SELECT FROM membership_revocations WHERE operation_id = $1)`, id).Scan(&recorded))
	require.False(t, recorded, "the journal cannot commit while issuance is in flight")
	f.request("GET", entities, f.shared, f.first, "", http.StatusOK)
	release()
	select {
	case <-issued:
		require.Equal(t, http.StatusOK, w.Code)
	case <-time.After(3 * time.Second):
		t.Fatal("collection response did not finish")
	}
	select {
	case status := <-revoked:
		require.Equal(t, http.StatusNoContent, status)
	case <-time.After(3 * time.Second):
		t.Fatal("revocation did not finish")
	}
	f.request("GET", entities, f.shared, f.second, "", http.StatusForbidden)
}

func TestCloudMembershipRevocationReplaysAfterInterruptedApply(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	working := f.app.db.Sql()
	_, err := working.Exec(`CREATE TRIGGER interrupt_revocation BEFORE DELETE ON user_groups
		BEGIN SELECT RAISE(ABORT, 'injected interruption before apply'); END`)
	require.NoError(t, err)

	server := httptest.NewServer(f.router)
	t.Cleanup(server.Close)
	connect := func(id uuid.UUID) *websocket.Conn {
		conn, response, err := websocket.DefaultDialer.Dial(
			"ws"+strings.TrimPrefix(server.URL, "http")+"/api/v1/ws/events?tenant="+id.String(),
			http.Header{"Authorization": {"Bearer " + f.shared}})
		if err != nil && response != nil {
			_ = response.Body.Close()
		}
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	affected, unaffected := connect(f.second), connect(f.first)
	expectEvent := func(conn *websocket.Conn, group uuid.UUID) {
		t.Helper()
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)))
		f.app.bus.Publish(eventbus.EventTagMutation, eventbus.GroupMutationEvent{GID: group})
		var event struct{ Event string }
		require.NoError(t, conn.ReadJSON(&event))
		require.Equal(t, "tag.mutation", event.Event)
	}
	// Synchronize with both sessions' subscription before introducing the fault.
	for collection, conn := range map[uuid.UUID]*websocket.Conn{f.first: unaffected, f.second: affected} {
		conn.SetPongHandler(func(string) error {
			f.app.bus.Publish(eventbus.EventTagMutation, eventbus.GroupMutationEvent{GID: collection})
			return nil
		})
		require.NoError(t, conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)))
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)))
		var event struct{ Event string }
		require.NoError(t, conn.ReadJSON(&event))
		require.Equal(t, "tag.mutation", event.Event)
	}

	id := uuid.New()
	response := f.revoke(id, f.sharedID)
	require.Equal(t, http.StatusServiceUnavailable, response.Code, response.Body.String())
	var position, generation int64
	require.NoError(t, db.QueryRow(`SELECT position, generation FROM membership_revocations WHERE operation_id = $1`, id).Scan(&position, &generation))
	require.Positive(t, position)
	require.EqualValues(t, 1, generation)
	f.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusServiceUnavailable)
	collections := f.request("GET", "/api/v1/groups/all", f.shared, uuid.Nil, "", http.StatusOK)
	require.NotContains(t, collections.Body.String(), f.second.String())
	require.Contains(t, collections.Body.String(), f.first.String())
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)
	f.app.bus.Publish(eventbus.EventTagMutation, eventbus.GroupMutationEvent{GID: f.second})
	require.NoError(t, affected.SetReadDeadline(time.Now().Add(3*time.Second)))
	_, _, err = affected.ReadMessage()
	require.Error(t, err)
	expectEvent(unaffected, f.first)

	_, err = working.Exec(`DROP TRIGGER interrupt_revocation`)
	require.NoError(t, err)
	// The durable operation repairs itself on the next read of the affected
	// collection, without a restart or another client retry.
	f.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)
	restarted := f.revocationServer(db, 2)
	restarted.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusForbidden)
	restarted.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)
	require.Equal(t, http.StatusNoContent, restarted.revoke(id, f.sharedID).Code)
	var operations int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM membership_revocations`).Scan(&operations))
	require.Equal(t, 1, operations)
}

func TestCloudMembershipRevocationClosesUnverifiedReadScope(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	_, err := db.Exec(fmt.Sprintf(`ALTER TABLE membership_revocations ADD CONSTRAINT injected_journal_fault
		CHECK (collection_id <> '%s')`, f.second))
	require.NoError(t, err)

	id := uuid.New()
	response := f.revoke(id, f.sharedID)
	require.Equal(t, http.StatusServiceUnavailable, response.Code, response.Body.String())
	var recorded bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS (SELECT FROM membership_revocations WHERE operation_id = $1)`, id).Scan(&recorded))
	require.False(t, recorded)
	f.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusServiceUnavailable)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)

	_, err = db.Exec(`ALTER TABLE membership_revocations DROP CONSTRAINT injected_journal_fault`)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, f.revoke(id, f.sharedID).Code)
	f.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusForbidden)

	require.NoError(t, db.Close())
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusServiceUnavailable)
}

// TestCloudMembershipRevocationRepairsUnconfirmedRecordOnRead proves a
// collection does not stay closed until the client retries: once the journal
// fault clears, the next read resolves the same operation in-process.
func TestCloudMembershipRevocationRepairsUnconfirmedRecordOnRead(t *testing.T) {
	db := revocationTestJournal(t)
	f := newCloudIsolationFixture(t).revocationServer(db, 1)
	_, err := db.Exec(fmt.Sprintf(`ALTER TABLE membership_revocations ADD CONSTRAINT injected_journal_fault
		CHECK (collection_id <> '%s')`, f.second))
	require.NoError(t, err)

	id := uuid.New()
	response := f.revoke(id, f.sharedID)
	require.Equal(t, http.StatusServiceUnavailable, response.Code, response.Body.String())
	f.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusServiceUnavailable)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)

	_, err = db.Exec(`ALTER TABLE membership_revocations DROP CONSTRAINT injected_journal_fault`)
	require.NoError(t, err)
	// No client retry and no restart: the next read resolves the pending
	// operation, applies it, and opens the collection.
	f.request("GET", "/api/v1/entities", f.shared, f.second, "", http.StatusForbidden)
	f.request("GET", "/api/v1/entities", f.shared, f.first, "", http.StatusOK)

	var recorded bool
	require.NoError(t, db.QueryRow(`SELECT EXISTS (SELECT FROM membership_revocations WHERE operation_id = $1)`, id).Scan(&recorded))
	require.True(t, recorded)
}

func TestRevocationJournalRejectsUnknownSchemaVersion(t *testing.T) {
	db := revocationTestJournal(t)
	_, err := revocations.Claim(t.Context(), db, 1)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE membership_revocation_schema SET version = 99`)
	require.NoError(t, err)
	_, err = revocations.Claim(t.Context(), db, 2)
	require.ErrorIs(t, err, revocations.ErrSchemaVersion)
}
