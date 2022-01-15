package websocket

import (
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = 50 * time.Second // must be < pongWait
	maxMessageSize = 4096
	sendBufSize    = 256
)

// Client is a single WebSocket connection managed by the Hub.
type Client struct {
	hub  *Hub
	conn *websocket.Conn
	send chan []byte
	log  *zap.Logger

	// Subscriptions: if non-empty, only messages for these camera IDs are sent.
	cameras map[string]struct{}
}

// newClient wraps a raw WebSocket connection in a Client and registers it
// with the hub.
func newClient(hub *Hub, conn *websocket.Conn, log *zap.Logger) *Client {
	return &Client{
		hub:     hub,
		conn:    conn,
		send:    make(chan []byte, sendBufSize),
		log:     log,
		cameras: make(map[string]struct{}),
	}
}

// Subscribe adds a camera ID filter. Pass "" to subscribe to all cameras.
func (c *Client) Subscribe(cameraID string) {
	if cameraID != "" {
		c.cameras[cameraID] = struct{}{}
	}
}

// wantsMessage returns true if the client should receive a message for
// the given camera ID (empty camera ID = broadcast to all).
func (c *Client) wantsMessage(cameraID string) bool {
	if len(c.cameras) == 0 || cameraID == "" {
		return true
	}
	_, ok := c.cameras[cameraID]
	return ok
}

// writePump drains the send channel and forwards messages to the WebSocket.
// One goroutine per client.
func (c *Client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		c.conn.Close()
	}()

	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				// Hub closed the channel.
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}

		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// readPump reads inbound control frames (pong, close) and client commands.
// One goroutine per client.
func (c *Client) readPump() {
	defer func() {
		c.hub.unregister <- c
		c.conn.Close()
	}()

	c.conn.SetReadLimit(maxMessageSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
		return nil
	})

	for {
		_, raw, err := c.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err,
				websocket.CloseGoingAway,
				websocket.CloseNormalClosure,
			) {
				c.log.Debug("ws read error", zap.Error(err))
			}
			return
		}
		// Handle inbound client messages (e.g. subscribe requests).
		c.hub.handleClientMessage(c, raw)
	}
}
