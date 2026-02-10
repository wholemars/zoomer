package signal

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/zoomer/zoomer/internal/meeting"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = (pongWait * 9) / 10
	maxMessageSize = 1 << 20
	sendBufferSize = 256
)

var peerIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{3,64}$`)

type inboundEnvelope struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type outboundEnvelope struct {
	Type    string `json:"type"`
	Payload any    `json:"payload,omitempty"`
}

type welcomePayload struct {
	SelfID    string         `json:"selfId"`
	MeetingID string         `json:"meetingId"`
	Peers     []meeting.Peer `json:"peers"`
}

type peerEventPayload struct {
	PeerID string `json:"peerId"`
	Name   string `json:"name,omitempty"`
}

type relaySignalPayload struct {
	Target string          `json:"target"`
	Data   json.RawMessage `json:"data"`
}

type forwardSignalPayload struct {
	From string          `json:"from"`
	Data json.RawMessage `json:"data"`
}

type errorPayload struct {
	Message string `json:"message"`
}

// Hub coordinates WebSocket clients and signal fan-out within meeting rooms.
type Hub struct {
	store    meeting.Store
	logger   *slog.Logger
	upgrader websocket.Upgrader

	mu    sync.RWMutex
	rooms map[string]map[string]*Client
}

type Client struct {
	id        string
	name      string
	meetingID string
	conn      *websocket.Conn
	hub       *Hub
	send      chan []byte
	done      chan struct{}
	once      sync.Once
}

func NewHub(store meeting.Store, logger *slog.Logger) *Hub {
	return &Hub{
		store:  store,
		logger: logger,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(r *http.Request) bool {
				// This server is intentionally open so external peers can connect.
				return true
			},
		},
		rooms: make(map[string]map[string]*Client),
	}
}

func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	meetingID := strings.TrimSpace(r.URL.Query().Get("meetingId"))
	if meetingID == "" {
		http.Error(w, "meetingId is required", http.StatusBadRequest)
		return
	}

	exists, err := h.store.MeetingExists(r.Context(), meetingID)
	if err != nil {
		h.logger.Error("meeting existence lookup failed", "meetingId", meetingID, "error", err)
		http.Error(w, "failed to load meeting", http.StatusInternalServerError)
		return
	}
	if !exists {
		http.Error(w, "meeting not found", http.StatusNotFound)
		return
	}

	peerID := strings.TrimSpace(r.URL.Query().Get("peerId"))
	if peerID == "" {
		peerID = strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	}
	if !peerIDPattern.MatchString(peerID) {
		http.Error(w, "invalid peerId", http.StatusBadRequest)
		return
	}

	name := sanitizeDisplayName(r.URL.Query().Get("name"), peerID)

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.logger.Warn("websocket upgrade failed", "error", err)
		return
	}

	client := &Client{
		id:        peerID,
		name:      name,
		meetingID: meetingID,
		conn:      conn,
		hub:       h,
		send:      make(chan []byte, sendBufferSize),
		done:      make(chan struct{}),
	}

	existing, err := h.registerClient(client)
	if err != nil {
		_ = client.enqueue("error", errorPayload{Message: err.Error()})
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, err.Error()))
		_ = conn.Close()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := h.store.AddPeer(ctx, meetingID, meeting.Peer{ID: peerID, Name: name}); err != nil {
		h.logger.Error("failed to persist peer", "meetingId", meetingID, "peerId", peerID, "error", err)
		h.unregisterClient(client, false)
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "failed to join room"))
		_ = conn.Close()
		return
	}

	go client.writePump()
	go client.readPump()

	if err := client.enqueue("welcome", welcomePayload{
		SelfID:    client.id,
		MeetingID: meetingID,
		Peers:     existing,
	}); err != nil {
		h.logger.Warn("failed sending welcome", "meetingId", meetingID, "peerId", peerID, "error", err)
		h.unregisterClient(client, true)
		return
	}

	h.broadcast(meetingID, client.id, "peer-joined", peerEventPayload{PeerID: client.id, Name: client.name})
	h.logger.Info("peer joined", "meetingId", meetingID, "peerId", peerID, "name", name)
}

func (h *Hub) registerClient(client *Client) ([]meeting.Peer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	room := h.rooms[client.meetingID]
	if room == nil {
		room = make(map[string]*Client)
		h.rooms[client.meetingID] = room
	}

	if _, exists := room[client.id]; exists {
		return nil, fmt.Errorf("peerId already connected")
	}

	existing := make([]meeting.Peer, 0, len(room))
	for _, peer := range room {
		existing = append(existing, meeting.Peer{ID: peer.id, Name: peer.name})
	}
	sort.Slice(existing, func(i, j int) bool {
		return existing[i].ID < existing[j].ID
	})

	room[client.id] = client
	return existing, nil
}

func (h *Hub) unregisterClient(client *Client, notify bool) {
	client.once.Do(func() {
		close(client.done)

		h.mu.Lock()
		room := h.rooms[client.meetingID]
		if room != nil {
			delete(room, client.id)
			if len(room) == 0 {
				delete(h.rooms, client.meetingID)
			}
		}
		h.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.store.RemovePeer(ctx, client.meetingID, client.id); err != nil {
			h.logger.Warn("failed removing peer", "meetingId", client.meetingID, "peerId", client.id, "error", err)
		}

		_ = client.conn.Close()

		if notify {
			h.broadcast(client.meetingID, client.id, "peer-left", peerEventPayload{PeerID: client.id})
			h.logger.Info("peer left", "meetingId", client.meetingID, "peerId", client.id)
		}
	})
}

func (h *Hub) broadcast(meetingID, excludePeerID, msgType string, payload any) {
	h.mu.RLock()
	room := h.rooms[meetingID]
	targets := make([]*Client, 0, len(room))
	for peerID, client := range room {
		if peerID == excludePeerID {
			continue
		}
		targets = append(targets, client)
	}
	h.mu.RUnlock()

	for _, client := range targets {
		if err := client.enqueue(msgType, payload); err != nil {
			h.logger.Warn("broadcast delivery failed", "meetingId", meetingID, "peerId", client.id, "error", err)
		}
	}
}

func (h *Hub) relaySignal(from *Client, payload relaySignalPayload) {
	h.mu.RLock()
	room := h.rooms[from.meetingID]
	target := room[payload.Target]
	h.mu.RUnlock()

	if target == nil {
		_ = from.enqueue("error", errorPayload{Message: "target peer is not connected"})
		return
	}

	if err := target.enqueue("signal", forwardSignalPayload{From: from.id, Data: payload.Data}); err != nil {
		h.logger.Warn("signal relay failed", "from", from.id, "to", payload.Target, "error", err)
	}
}

func (h *Hub) handleClientMessage(client *Client, raw []byte) {
	var incoming inboundEnvelope
	if err := json.Unmarshal(raw, &incoming); err != nil {
		_ = client.enqueue("error", errorPayload{Message: "invalid JSON envelope"})
		return
	}

	switch incoming.Type {
	case "signal":
		var payload relaySignalPayload
		if err := json.Unmarshal(incoming.Payload, &payload); err != nil {
			_ = client.enqueue("error", errorPayload{Message: "invalid signal payload"})
			return
		}
		if payload.Target == "" || len(payload.Data) == 0 {
			_ = client.enqueue("error", errorPayload{Message: "signal payload requires target and data"})
			return
		}
		h.relaySignal(client, payload)
	case "leave":
		h.unregisterClient(client, true)
	case "ping":
		_ = client.enqueue("pong", map[string]any{"ts": time.Now().UnixMilli()})
	default:
		_ = client.enqueue("error", errorPayload{Message: "unsupported message type"})
	}
}

func (c *Client) readPump() {
	defer c.hub.unregisterClient(c, true)

	c.conn.SetReadLimit(maxMessageSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	for {
		_, raw, err := c.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				c.hub.logger.Warn("websocket read failed", "peerId", c.id, "meetingId", c.meetingID, "error", err)
			}
			return
		}
		c.hub.handleClientMessage(c, raw)
	}
}

func (c *Client) writePump() {
	defer c.hub.unregisterClient(c, true)
	ticker := time.NewTicker(pingPeriod)
	defer ticker.Stop()

	for {
		select {
		case msg := <-c.send:
			if err := c.conn.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			if err := c.conn.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-c.done:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			_ = c.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
			return
		}
	}
}

func (c *Client) enqueue(msgType string, payload any) error {
	encoded, err := json.Marshal(outboundEnvelope{Type: msgType, Payload: payload})
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}

	select {
	case <-c.done:
		return fmt.Errorf("client already closed")
	default:
	}

	select {
	case c.send <- encoded:
		return nil
	case <-c.done:
		return fmt.Errorf("client already closed")
	default:
		go c.hub.unregisterClient(c, true)
		return fmt.Errorf("client send buffer full")
	}
}

func sanitizeDisplayName(raw, fallback string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		short := fallback
		if len(short) > 4 {
			short = short[:4]
		}
		return "Guest-" + strings.ToUpper(short)
	}

	if len(name) > 48 {
		return name[:48]
	}
	return name
}
