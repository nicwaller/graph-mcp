package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"sync"
)

type sseSession struct {
	ch chan []byte
}

// SSETransport implements Transport over HTTP using Server-Sent Events.
// Mount HandleSSE() at /sse and HandlePost() at /message on your HTTP mux.
type SSETransport struct {
	mu       sync.RWMutex
	sessions map[string]*sseSession
	handler  MessageHandler
	sub      NotifySubscriber
}

func NewSSETransport() *SSETransport {
	return &SSETransport{
		sessions: make(map[string]*sseSession),
	}
}

func (t *SSETransport) Serve(ctx context.Context, h MessageHandler, sub NotifySubscriber) error {
	t.mu.Lock()
	t.handler = h
	t.sub = sub
	t.mu.Unlock()
	<-ctx.Done()
	return ctx.Err()
}

// HandleSSE returns an http.HandlerFunc that upgrades the connection to an SSE stream.
// On connect it emits an "endpoint" event containing the URL clients should POST to.
func (t *SSETransport) HandleSSE() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming not supported", http.StatusInternalServerError)
			return
		}

		id := newSessionID()
		ch := make(chan []byte, 16)

		t.mu.Lock()
		t.sessions[id] = &sseSession{ch: ch}
		t.mu.Unlock()

		defer func() {
			t.mu.Lock()
			delete(t.sessions, id)
			t.mu.Unlock()
		}()

		// Subscribe to server notifications for this session
		t.mu.RLock()
		sub := t.sub
		t.mu.RUnlock()
		var notifyCh <-chan []byte
		if sub != nil {
			var unsub func()
			notifyCh, unsub = sub()
			defer unsub()
		} else {
			notifyCh = make(chan []byte) // never fires
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("Access-Control-Allow-Origin", "*")

		fmt.Fprintf(w, "event: endpoint\ndata: /message?sessionId=%s\n\n", id)
		flusher.Flush()

		for {
			select {
			case <-r.Context().Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", msg)
				flusher.Flush()
			case msg, ok := <-notifyCh:
				if !ok {
					return
				}
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", msg)
				flusher.Flush()
			}
		}
	}
}

// HandlePost returns an http.HandlerFunc that accepts JSON-RPC messages via POST.
// Responses are delivered to the client's SSE stream identified by sessionId.
func (t *SSETransport) HandlePost() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sessionID := r.URL.Query().Get("sessionId")

		t.mu.RLock()
		sess := t.sessions[sessionID]
		handler := t.handler
		t.mu.RUnlock()

		if sess == nil {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
		if handler == nil {
			http.Error(w, "server not ready", http.StatusServiceUnavailable)
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read error", http.StatusBadRequest)
			return
		}

		if resp := handler(r.Context(), body); resp != nil {
			select {
			case sess.ch <- resp:
			default:
			}
		}

		w.WriteHeader(http.StatusAccepted)
	}
}

func newSessionID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}
