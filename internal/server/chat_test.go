package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"goscp/internal/config"
)

// sseEvent reads the next named event from an SSE stream, skipping comments.
func sseEvent(t *testing.T, r *bufio.Reader) (name, data string) {
	t.Helper()
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("reading stream: %v", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		case line == "" && name != "":
			return name, data
		}
	}
}

func chatPost(t *testing.T, base, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, base+"/api/v1/chat", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

func TestChatStreamDeliversHistoryAndLiveMessages(t *testing.T) {
	h, _ := newTestHandler(t)
	ts := httptest.NewServer(h)
	defer ts.Close()

	if res := chatPost(t, ts.URL, `{"text":"before","name":"laptop"}`); res.StatusCode != http.StatusCreated {
		t.Fatalf("post = %d, want 201", res.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/chat/stream", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type = %q", ct)
	}
	r := bufio.NewReader(res.Body)

	name, data := sseEvent(t, r)
	var hist struct {
		Messages []struct{ Text, Name string } `json:"messages"`
	}
	if err := json.Unmarshal([]byte(data), &hist); err != nil || name != "history" {
		t.Fatalf("first event = %s %s (%v)", name, data, err)
	}
	if len(hist.Messages) != 1 || hist.Messages[0].Text != "before" || hist.Messages[0].Name != "laptop" {
		t.Fatalf("history = %+v", hist.Messages)
	}

	chatPost(t, ts.URL, `{"text":"line 1\nline 2"}`)
	name, data = sseEvent(t, r)
	var ev struct {
		Type    string
		Message struct{ Text, Addr string }
	}
	if err := json.Unmarshal([]byte(data), &ev); err != nil || name != "message" {
		t.Fatalf("live event = %s %s (%v)", name, data, err)
	}
	if ev.Message.Text != "line 1\nline 2" || ev.Message.Addr == "" {
		t.Fatalf("live message = %+v", ev.Message)
	}

	clr, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/chat", nil)
	clr.Header.Set("Authorization", "Bearer "+testToken)
	if res, err := http.DefaultClient.Do(clr); err != nil || res.StatusCode != http.StatusNoContent {
		t.Fatalf("clear = %v %v", res, err)
	}
	if name, _ = sseEvent(t, r); name != "clear" {
		t.Fatalf("after clear got %q event", name)
	}
}

func TestChatRejectsEmptyAndUnauthenticated(t *testing.T) {
	h, _ := newTestHandler(t)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/chat", strings.NewReader(`{"text":"   "}`))
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty text = %d, want 400", rec.Code)
	}

	for _, target := range []string{"/api/v1/chat", "/api/v1/chat/stream"} {
		if rec := do(h, http.MethodGet, target, false, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s without token = %d, want 401", target, rec.Code)
		}
	}
}

func TestShutdownEndsChatStreams(t *testing.T) {
	s, err := New(&config.Config{Root: t.TempDir(), Token: testToken, MaxUploadBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(s.http.Handler)
	ts.Config = s.http
	ts.Start()
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/chat/stream", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	sseEvent(t, bufio.NewReader(res.Body)) // history: the stream is live

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown blocked by open chat stream: %v", err)
	}
}
