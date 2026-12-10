// Package chat is an in-memory, broadcast-only message board: every connected
// device sees each posted text the moment it is sent. Nothing is persisted —
// the history lives only as long as the server process.
package chat

import (
	"sync"
	"time"
)

// MaxHistory bounds how many messages the hub remembers for late joiners.
const MaxHistory = 200

// Message is one posted piece of text.
type Message struct {
	ID   int64     `json:"id"`
	Text string    `json:"text"`
	Name string    `json:"name,omitempty"` // optional sender nickname
	Addr string    `json:"addr"`           // sender IP as seen by the server
	Time time.Time `json:"time"`
}

// Event is what subscribers receive.
type Event struct {
	// Type is "message" (Message is set) or "clear" (history was wiped).
	Type    string   `json:"type"`
	Message *Message `json:"message,omitempty"`
}

// Hub fans posted messages out to every subscriber.
type Hub struct {
	mu     sync.Mutex
	msgs   []Message
	nextID int64
	subs   map[chan Event]struct{}
	closed bool
	done   chan struct{}
}

// NewHub returns an empty hub.
func NewHub() *Hub {
	return &Hub{subs: make(map[chan Event]struct{}), done: make(chan struct{})}
}

// Post stores a message and broadcasts it.
func (h *Hub) Post(text, name, addr string) Message {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	m := Message{ID: h.nextID, Text: text, Name: name, Addr: addr, Time: time.Now().UTC()}
	h.msgs = append(h.msgs, m)
	if len(h.msgs) > MaxHistory {
		h.msgs = append([]Message(nil), h.msgs[len(h.msgs)-MaxHistory:]...)
	}
	h.broadcast(Event{Type: "message", Message: &m})
	return m
}

// Clear wipes the history on every device.
func (h *Hub) Clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.msgs = nil
	h.broadcast(Event{Type: "clear"})
}

// History returns a copy of the remembered messages, oldest first.
func (h *Hub) History() []Message {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Message{}, h.msgs...)
}

// Subscribe registers a listener and returns the history at that instant, so
// the caller misses nothing between the snapshot and the first live event.
// The channel is closed when the subscriber falls too far behind or the hub
// shuts down; cancel must be called once the caller is done.
func (h *Hub) Subscribe() (history []Message, events <-chan Event, cancel func()) {
	ch := make(chan Event, 64)
	h.mu.Lock()
	defer h.mu.Unlock()
	history = append([]Message{}, h.msgs...)
	if h.closed {
		close(ch)
		return history, ch, func() {}
	}
	h.subs[ch] = struct{}{}
	return history, ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
	}
}

// Done is closed when the hub shuts down.
func (h *Hub) Done() <-chan struct{} { return h.done }

// Close disconnects every subscriber so long-lived streams do not hold up a
// graceful server shutdown.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	close(h.done)
	for ch := range h.subs {
		delete(h.subs, ch)
		close(ch)
	}
}

// broadcast must be called with h.mu held. A subscriber whose buffer is full
// is dropped rather than blocking everyone; its client reconnects and gets
// the full history again.
func (h *Hub) broadcast(e Event) {
	for ch := range h.subs {
		select {
		case ch <- e:
		default:
			delete(h.subs, ch)
			close(ch)
		}
	}
}
