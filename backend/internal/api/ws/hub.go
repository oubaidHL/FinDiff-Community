// SPDX-License-Identifier: AGPL-3.0-only

// Package ws broadcasts newly-detected diff_events to connected browser tabs
// over WebSocket, so Diff Timeline updates live instead of requiring a
// manual refresh or poll. It is intentionally minimal: one hub, fan-out
// only, no per-client filtering beyond what the client itself discards —
// with the modest event volumes this app produces, broadcasting everything
// and letting the client filter by database is simpler and just as fast as
// server-side subscription management.
package ws

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"nhooyr.io/websocket"

	"github.com/networkini/findiff/backend/internal/store"
)

type DiffEventMessage struct {
	Type  string          `json:"type"` // "diff_event"
	Event store.DiffEvent `json:"event"`
}

type Hub struct {
	mu      sync.Mutex
	clients map[*websocket.Conn]struct{}
}

func NewHub() *Hub {
	return &Hub{clients: make(map[*websocket.Conn]struct{})}
}

// Broadcast fans one diff_event out to every connected client. Called from
// the diff engine right after a diff_event is persisted; never blocks the
// snapshot pipeline on a slow client — each send has its own short timeout
// and a failing client is dropped rather than retried.
func (h *Hub) Broadcast(event store.DiffEvent) {
	h.mu.Lock()
	conns := make([]*websocket.Conn, 0, len(h.clients))
	for c := range h.clients {
		conns = append(conns, c)
	}
	h.mu.Unlock()

	if len(conns) == 0 {
		return
	}

	msg, err := json.Marshal(DiffEventMessage{Type: "diff_event", Event: event})
	if err != nil {
		log.Printf("ws: failed to encode diff_event broadcast: %v", err)
		return
	}

	for _, c := range conns {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := c.Write(ctx, websocket.MessageText, msg)
		cancel()
		if err != nil {
			h.remove(c)
			_ = c.Close(websocket.StatusInternalError, "write failed")
		}
	}
}

func (h *Hub) add(c *websocket.Conn) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *Hub) remove(c *websocket.Conn) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

// ServeHTTP upgrades the request to a WebSocket and holds the connection
// open until the client disconnects. FinDiff never reads anything
// meaningful from the client on this socket — it's push-only — so the read
// loop here exists solely to detect disconnects (a closed/errored Read).
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	h.add(conn)
	defer func() {
		h.remove(conn)
		conn.Close(websocket.StatusNormalClosure, "")
	}()

	ctx := r.Context()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			return
		}
	}
}
