package api

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits for a posted message.
const (
	maxChatText = 64 << 10 // 64 KiB of text per message
	maxChatName = 40       // characters in a sender nickname
)

// chatHeartbeat keeps idle streams alive through proxies and lets the server
// notice clients that vanished without closing the connection.
var chatHeartbeat = 25 * time.Second

type chatRequest struct {
	Text string `json:"text"`
	Name string `json:"name"`
}

func (a *API) handleChatHistory(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"messages": a.Chat.History()})
}

func (a *API) handleChatPost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxChatText+4096)
	var req chatRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeError(w, http.StatusBadRequest, "text is empty")
		return
	}
	if len(req.Text) > maxChatText {
		writeError(w, http.StatusRequestEntityTooLarge, "text exceeds 64 KiB")
		return
	}
	name := strings.TrimSpace(req.Name)
	if utf8.RuneCountInString(name) > maxChatName {
		name = string([]rune(name)[:maxChatName])
	}
	msg := a.Chat.Post(req.Text, name, clientIP(r))
	writeJSON(w, http.StatusCreated, msg)
}

func (a *API) handleChatClear(w http.ResponseWriter, _ *http.Request) {
	a.Chat.Clear()
	w.WriteHeader(http.StatusNoContent)
}

// handleChatStream is a Server-Sent Events feed. It first sends the current
// history as one "history" event, then a "message" or "clear" event for every
// change, until the client disconnects or the server shuts down.
func (a *API) handleChatStream(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	history, events, cancel := a.Chat.Subscribe()
	defer cancel()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no") // disable buffering in nginx-style proxies
	w.WriteHeader(http.StatusOK)

	send := func(event string, v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}

	if !send("history", map[string]any{"messages": history}) {
		return
	}

	ticker := time.NewTicker(chatHeartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-a.Chat.Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		case e, ok := <-events:
			if !ok {
				return // dropped for lagging, or hub closed: the client reconnects
			}
			if !send(e.Type, e) {
				return
			}
		}
	}
}

// clientIP is the address the request came from (no proxy headers trusted).
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
