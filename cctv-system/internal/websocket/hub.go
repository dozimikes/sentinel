package websocket

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/survetic/sentinel/cctv-system/pkg/utils"
)

// Hub maintains the set of active WebSocket clients and broadcasts messages.
//
// The clients map is owned exclusively by the Run goroutine. No other
// goroutine may read or write it. External access to the client count uses
// an atomic counter that Run keeps in sync.
type Hub struct {
	clients    map[*Client]struct{} // owned by Run goroutine only
	broadcast  chan []byte
	register   chan *Client
	unregister chan *Client

	// clientCount is updated atomically inside the Run goroutine and read
	// from outside via ClientCount(), avoiding a data race on the map.
	clientCount atomic.Int64

	// corsOrigins is the set of allowed WebSocket origins (same list as HTTP CORS).
	corsOrigins map[string]bool

	upgrader websocket.Upgrader
	metrics  *utils.Metrics
	log      *zap.Logger
}

// NewHub creates an initialised Hub. Call Run (in a goroutine) to start it.
func NewHub(metrics *utils.Metrics, corsOrigins []string) *Hub {
	allowed := make(map[string]bool, len(corsOrigins))
	for _, o := range corsOrigins {
		allowed[o] = true
	}

	h := &Hub{
		clients:     make(map[*Client]struct{}),
		broadcast:   make(chan []byte, 512),
		register:    make(chan *Client, 64),
		unregister:  make(chan *Client, 64),
		corsOrigins: allowed,
		metrics:     metrics,
		log:         utils.Named("websocket.hub"),
	}

	h.upgrader = websocket.Upgrader{
		ReadBufferSize:  1024,
		WriteBufferSize: 4096,
		// Validate Origin against the same CORS allowlist used by the HTTP router.
		// An empty allowlist allows all origins (development mode only).
		CheckOrigin: func(r *http.Request) bool {
			if len(h.corsOrigins) == 0 {
				return true
			}
			origin := r.Header.Get("Origin")
			return h.corsOrigins[origin]
		},
	}

	return h
}

// Run is the central event loop. Pass a context whose cancellation signals
// shutdown — Run will drain in-flight registrations and close all clients.
func (h *Hub) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			// Close all connected clients cleanly.
			for client := range h.clients {
				delete(h.clients, client)
				close(client.send)
				h.clientCount.Add(-1)
				h.metrics.WebSocketConnections.Dec()
			}
			return

		case client := <-h.register:
			h.clients[client] = struct{}{}
			h.clientCount.Add(1)
			h.metrics.WebSocketConnections.Inc()
			h.log.Debug("ws client registered",
				zap.Int64("total", h.clientCount.Load()))

		case client := <-h.unregister:
			if _, ok := h.clients[client]; ok {
				delete(h.clients, client)
				close(client.send)
				h.clientCount.Add(-1)
				h.metrics.WebSocketConnections.Dec()
				h.log.Debug("ws client unregistered",
					zap.Int64("total", h.clientCount.Load()))
			}

		case msg := <-h.broadcast:
			h.metrics.WebSocketMessages.WithLabelValues("out").Inc()

			// Decode just enough to check camera_id for per-camera filtering.
			var env struct {
				CameraID string `json:"camera_id"`
			}
			_ = json.Unmarshal(msg, &env)

			for client := range h.clients {
				if !client.wantsMessage(env.CameraID) {
					continue
				}
				select {
				case client.send <- msg:
				default:
					// Send buffer full — disconnect the slow client.
					delete(h.clients, client)
					close(client.send)
					h.clientCount.Add(-1)
					h.metrics.WebSocketConnections.Dec()
				}
			}
		}
	}
}

// Broadcast enqueues a pre-encoded JSON message for delivery to interested clients.
func (h *Hub) Broadcast(msg []byte) {
	select {
	case h.broadcast <- msg:
	default:
		h.log.Warn("ws broadcast channel full; message dropped")
	}
}

// BroadcastMessage marshals a Message and broadcasts it.
func (h *Hub) BroadcastMessage(m Message) {
	b, err := m.Encode()
	if err != nil {
		h.log.Error("ws marshal message", zap.Error(err))
		return
	}
	h.Broadcast(b)
}

// BroadcastEvent is a convenience wrapper for analytics/alert events.
func (h *Hub) BroadcastEvent(t MessageType, cameraID string, payload any) {
	msg, err := NewMessage(t, cameraID, time.Now().UnixMilli(), payload)
	if err != nil {
		h.log.Error("ws build event message", zap.Error(err))
		return
	}
	h.BroadcastMessage(msg)
}

// ServeWS upgrades an HTTP connection to WebSocket and registers the client.
// It does NOT increment WebSocketConnections — Run does that when it processes
// the register event, preventing the double-increment bug.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.log.Warn("ws upgrade failed", zap.Error(err))
		return
	}
	client := newClient(h, conn, h.log)
	h.register <- client

	go client.writePump()
	go client.readPump()
}

// ClientCount returns the current number of connected clients.
// Safe to call from any goroutine (uses atomic read).
func (h *Hub) ClientCount() int {
	return int(h.clientCount.Load())
}

// ---------------------------------------------------------------------------
// Inbound client message handling
// ---------------------------------------------------------------------------

type clientCommand struct {
	Action   string `json:"action"`
	CameraID string `json:"camera_id,omitempty"`
}

func (h *Hub) handleClientMessage(c *Client, raw []byte) {
	h.metrics.WebSocketMessages.WithLabelValues("in").Inc()

	var cmd clientCommand
	if err := json.Unmarshal(raw, &cmd); err != nil {
		h.sendError(c, 400, "invalid JSON command")
		return
	}
	switch cmd.Action {
	case "subscribe":
		if cmd.CameraID != "" {
			c.Subscribe(cmd.CameraID)
		}
	case "ping":
		msg, _ := NewMessage(MsgTypePong, "", time.Now().UnixMilli(), nil)
		if b, err := msg.Encode(); err == nil {
			select {
			case c.send <- b:
			default:
			}
		}
	default:
		h.sendError(c, 400, "unknown action: "+cmd.Action)
	}
}

func (h *Hub) sendError(c *Client, code int, msg string) {
	m, err := NewMessage(MsgTypeError, "", time.Now().UnixMilli(), ErrorPayload{
		Code: code, Message: msg,
	})
	if err != nil {
		return
	}
	b, err := m.Encode()
	if err != nil {
		return
	}
	select {
	case c.send <- b:
	default:
	}
}
