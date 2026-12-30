package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/o-mid/go-sse-relay/internal/buffer"
	"github.com/o-mid/go-sse-relay/internal/channel"
	"github.com/o-mid/go-sse-relay/internal/hub"
	"github.com/o-mid/go-sse-relay/internal/streamtoken"
)

const defaultWriteTimeout = 10 * time.Second

// StreamHandler serves SSE for a channel, with optional Last-Event-ID replay.
type StreamHandler struct {
	Hub           *hub.Hub
	Ring          *buffer.Ring
	SubscriberBuf int
	StreamSecret  string
	WriteTimeout  time.Duration
}

func (h *StreamHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ch := strings.TrimSpace(r.URL.Query().Get("channel"))
	if !channel.Valid(ch) {
		http.Error(w, "invalid channel", http.StatusBadRequest)
		return
	}
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		token = strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}
	if err := streamtoken.Verify(h.StreamSecret, token, ch, time.Now().UTC()); err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	sub := h.Hub.Subscribe(ch, h.SubscriberBuf)
	if sub == nil {
		http.Error(w, "too many subscribers", http.StatusServiceUnavailable)
		return
	}
	defer h.Hub.Unsubscribe(sub)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := flushStream(w, flusher, h.writeTimeout()); err != nil {
		return
	}

	lastID := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if lastID == "" {
		lastID = strings.TrimSpace(r.URL.Query().Get("lastEventId"))
	}
	for _, ev := range h.Ring.Since(ch, lastID) {
		if err := writeSSE(w, ev, h.writeTimeout()); err != nil {
			return
		}
	}
	if err := flushStream(w, flusher, h.writeTimeout()); err != nil {
		return
	}

	ctx := r.Context()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub.C:
			if !ok {
				return
			}
			if err := writeSSE(w, ev, h.writeTimeout()); err != nil {
				return
			}
			if err := flushStream(w, flusher, h.writeTimeout()); err != nil {
				return
			}
		case <-ticker.C:
			if err := setWriteDeadline(w, h.writeTimeout()); err != nil {
				return
			}
			if _, err := fmt.Fprintf(w, ": keepalive\n\n"); err != nil {
				return
			}
			if err := flushStream(w, flusher, h.writeTimeout()); err != nil {
				return
			}
		}
	}
}

func (h *StreamHandler) writeTimeout() time.Duration {
	if h.WriteTimeout > 0 {
		return h.WriteTimeout
	}
	return defaultWriteTimeout
}

func writeSSE(w http.ResponseWriter, ev hub.Event, timeout time.Duration) error {
	if err := setWriteDeadline(w, timeout); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "id: %s\n", sanitizeOneLine(ev.ID)); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\n", sanitizeOneLine(ev.Type)); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "data: %s\n\n", sanitizeOneLine(string(ev.Data)))
	return err
}

func flushStream(w http.ResponseWriter, flusher http.Flusher, timeout time.Duration) error {
	if err := setWriteDeadline(w, timeout); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func setWriteDeadline(w http.ResponseWriter, timeout time.Duration) error {
	if timeout <= 0 {
		return nil
	}
	// httptest.ResponseRecorder does not support deadlines. Ignore that and
	// rely on write errors plus the request context for cleanup.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(timeout))
	return nil
}

func sanitizeOneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return s
}
