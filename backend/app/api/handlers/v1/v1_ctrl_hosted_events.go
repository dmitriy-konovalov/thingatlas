package v1

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hay-kot/httpkit/errchain"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/validate"
)

func (ctrl *V1Controller) handleJournaledCacheWS() errchain.HandlerFunc {
	upgrader := websocket.Upgrader{Subprotocols: []string{"hb-auth"}}
	var mu sync.Mutex
	listeners := make(map[uuid.UUID]map[chan []byte]struct{})
	ctrl.subscribeCacheEvents(func(group uuid.UUID, event []byte) {
		mu.Lock()
		defer mu.Unlock()
		for events := range listeners[group] {
			select {
			case events <- event:
			default:
				// A slow client must reconnect and refresh its cache.
				delete(listeners[group], events)
				close(events)
			}
		}
	})

	return func(w http.ResponseWriter, r *http.Request) error {
		auth := services.NewContext(r.Context())
		var conn *websocket.Conn
		err := ctrl.svc.Group.ReadVerifiedCollection(auth, auth.GID, func() error {
			if !ctrl.svc.Group.CanReceiveHostedCollectionEvents(auth) {
				return validate.NewRequestError(repo.ErrCollectionUnavailable, http.StatusForbidden)
			}
			conn, _ = upgrader.Upgrade(w, r, http.Header{"Cache-Control": {"no-store"}})
			return nil // Gorilla writes the HTTP error itself if the handshake fails.
		})
		if err != nil || conn == nil {
			return err
		}
		defer func() { _ = conn.Close() }()

		events := make(chan []byte, 32)
		mu.Lock()
		if listeners[auth.GID] == nil {
			listeners[auth.GID] = make(map[chan []byte]struct{})
		}
		listeners[auth.GID][events] = struct{}{}
		mu.Unlock()
		defer func() {
			mu.Lock()
			defer mu.Unlock()
			delete(listeners[auth.GID], events)
			if len(listeners[auth.GID]) == 0 {
				delete(listeners, auth.GID)
			}
		}()
		ctrl.writeHostedEvents(conn, auth, events)
		return nil
	}
}

var errEventAccess = errors.New("collection event access ended")

func (ctrl *V1Controller) writeHostedEvents(conn *websocket.Conn, auth services.Context, events <-chan []byte) {
	const pingInterval = 10 * time.Second
	const readTimeout = 3 * pingInterval
	conn.SetReadLimit(1024)
	_ = conn.SetReadDeadline(time.Now().Add(readTimeout))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(readTimeout)) })

	ctx, cancel := context.WithCancel(auth.Context)
	defer cancel()
	go func() {
		defer cancel()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	ping := time.NewTicker(pingInterval)
	defer ping.Stop()

	for {
		var frame []byte
		select {
		case <-ctx.Done():
			return
		case message, ok := <-events:
			if !ok {
				return
			}
			frame = message
		case <-ping.C:
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)); err != nil {
				return
			}
			frame = cachePing
		}
		if err := ctrl.writeVerifiedEvent(ctx, conn, auth, frame); err != nil {
			return
		}
	}
}

func (ctrl *V1Controller) writeVerifiedEvent(ctx context.Context, conn *websocket.Conn, auth services.Context, frame []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	auth.Context = ctx
	return ctrl.svc.Group.ReadVerifiedCollection(ctx, auth.GID, func() error {
		if !ctrl.svc.Group.CanReceiveHostedCollectionEvents(auth) || !ctrl.hostedStreamAuthorized(auth.Context) {
			return errEventAccess
		}
		if err := conn.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
			return err
		}
		return conn.WriteMessage(websocket.TextMessage, frame)
	})
}
