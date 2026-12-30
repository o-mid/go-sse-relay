package api_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/o-mid/go-sse-relay/internal/api"
	"github.com/o-mid/go-sse-relay/internal/buffer"
	"github.com/o-mid/go-sse-relay/internal/bus"
	"github.com/o-mid/go-sse-relay/internal/config"
	"github.com/o-mid/go-sse-relay/internal/hub"
	"github.com/o-mid/go-sse-relay/internal/streamtoken"
)

func TestHealthz(t *testing.T) {
	mux := newTestMux(config.Config{})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
}

func TestHookRejectsBadChannel(t *testing.T) {
	mux := newTestMux(config.Config{})
	body := []byte(`{"type":"x","data":{}}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/bad%20name", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d want 400", rec.Code)
	}
}

func TestHookRequiresValidSignatureWhenSecretSet(t *testing.T) {
	mux := newTestMux(config.Config{HookSecret: "topsecret"})
	body := []byte(`{"type":"payment.updated","data":{"status":"settled"}}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/user_1", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401", rec.Code)
	}

	mac := hmac.New(sha256.New, []byte("topsecret"))
	_, _ = mac.Write(body)
	sig := hex.EncodeToString(mac.Sum(nil))
	req = httptest.NewRequest(http.MethodPost, "/v1/hooks/user_1", bytes.NewReader(body))
	req.Header.Set("X-Signature", sig)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestStreamRequiresTokenWhenConfigured(t *testing.T) {
	mux := newTestMux(config.Config{StreamSecret: "stream-secret", SubscriberBuf: 4, ReplayCapacity: 8})
	req := httptest.NewRequest(http.MethodGet, "/v1/stream?channel=demo_user", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401", rec.Code)
	}

	tok, err := streamtoken.Mint("stream-secret", "demo_user", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	req = httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/stream?channel=demo_user&token="+tok.Raw, nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMintToken(t *testing.T) {
	mux := newTestMux(config.Config{
		StreamSecret:    "stream-secret",
		TokenMintSecret: "mint-secret",
		DefaultTokenTTL: 3600,
	})
	body := []byte(`{"channel":"demo_user","ttl_seconds":120}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/tokens", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer mint-secret")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	token, _ := out["token"].(string)
	if err := streamtoken.Verify("stream-secret", token, "demo_user", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}

func TestStreamReceivesPublishedEvent(t *testing.T) {
	cfg := config.Config{SubscriberBuf: 4, ReplayCapacity: 8, InstanceID: "t1"}
	h := hub.New()
	ring := buffer.New(cfg.ReplayCapacity)
	mux := api.NewMux(cfg, h, ring, bus.NewMemory())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/stream?channel=user_9", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status=%d", resp.StatusCode)
	}

	deadline := time.Now().Add(2 * time.Second)
	for h.SubscriberCount("user_9") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.SubscriberCount("user_9") == 0 {
		t.Fatal("subscriber never registered")
	}

	body := []byte(`{"type":"payment.updated","data":{"status":"settled"}}`)
	hookResp, err := http.Post(srv.URL+"/v1/hooks/user_9", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer hookResp.Body.Close()
	if hookResp.StatusCode != http.StatusAccepted {
		t.Fatalf("hook status=%d", hookResp.StatusCode)
	}

	got := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		var b strings.Builder
		for sc.Scan() {
			b.WriteString(sc.Text())
			b.WriteByte('\n')
			if strings.Contains(b.String(), "event: payment.updated") &&
				strings.Contains(b.String(), `"status":"settled"`) {
				got <- b.String()
				return
			}
		}
	}()
	select {
	case <-got:
	case <-ctx.Done():
		t.Fatal("stream body missing event")
	}
}

func TestReplayUsesLastEventID(t *testing.T) {
	cfg := config.Config{SubscriberBuf: 4, ReplayCapacity: 8}
	h := hub.New()
	ring := buffer.New(cfg.ReplayCapacity)
	mux := api.NewMux(cfg, h, ring, bus.NewMemory())

	body := []byte(`{"type":"one","data":{"n":1}}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/replay", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var first map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	id1, _ := first["id"].(string)
	if id1 == "" {
		t.Fatal("missing id")
	}

	body = []byte(`{"type":"two","data":{"n":2}}`)
	req = httptest.NewRequest(http.MethodPost, "/v1/hooks/replay", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	streamReq := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/stream?channel=replay", nil)
	streamReq.Header.Set("Last-Event-ID", id1)
	streamRec := httptest.NewRecorder()
	mux.ServeHTTP(streamRec, streamReq)

	var events []string
	sc := bufio.NewScanner(strings.NewReader(streamRec.Body.String()))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			events = append(events, strings.TrimPrefix(line, "event: "))
		}
	}
	if len(events) < 1 || events[0] != "two" {
		t.Fatalf("events=%v body=%q", events, streamRec.Body.String())
	}
	for _, ev := range events {
		if ev == "one" {
			t.Fatalf("replay included event before Last-Event-ID: %v", events)
		}
	}
}

func TestHookRejectsOversizedBody(t *testing.T) {
	mux := newTestMux(config.Config{})
	payload := []byte(`{"type":"x","data":{"pad":"` + strings.Repeat("a", 1<<20) + `"}}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks/user_1", bytes.NewReader(payload))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status=%d want 413 body=%q", rec.Code, rec.Body.String())
	}
}

func TestStreamAcceptsTokenForDottedChannel(t *testing.T) {
	mux := newTestMux(config.Config{StreamSecret: "stream-secret", TokenMintSecret: "mint-secret", DefaultTokenTTL: 60})
	mintBody := []byte(`{"channel":"a.b","ttl_seconds":60}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/tokens", bytes.NewReader(mintBody))
	req.Header.Set("Authorization", "Bearer mint-secret")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mint status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	token, _ := out["token"].(string)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	streamReq := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/stream?channel=a.b&token="+token, nil)
	streamRec := httptest.NewRecorder()
	mux.ServeHTTP(streamRec, streamReq)
	if streamRec.Code != http.StatusOK {
		t.Fatalf("stream status=%d body=%s", streamRec.Code, streamRec.Body.String())
	}
}

func TestStreamUnsubscribesWhenClientGone(t *testing.T) {
	cfg := config.Config{SubscriberBuf: 4, ReplayCapacity: 8}
	h := hub.New()
	ring := buffer.New(cfg.ReplayCapacity)
	mux := api.NewMux(cfg, h, ring, bus.NewMemory())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/v1/stream?channel=gone", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	deadline := time.Now().Add(2 * time.Second)
	for h.SubscriberCount("gone") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.SubscriberCount("gone") != 1 {
		t.Fatalf("subscriber count=%d", h.SubscriberCount("gone"))
	}
	cancel()
	deadline = time.Now().Add(2 * time.Second)
	for h.SubscriberCount("gone") != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.SubscriberCount("gone") != 0 {
		t.Fatalf("subscriber leaked, count=%d", h.SubscriberCount("gone"))
	}
}

func TestSlowStreamDoesNotBlockOtherSubscriber(t *testing.T) {
	cfg := config.Config{SubscriberBuf: 1, ReplayCapacity: 8, StreamWriteTimeout: 1}
	h := hub.New()
	ring := buffer.New(cfg.ReplayCapacity)
	mux := api.NewMux(cfg, h, ring, bus.NewMemory())
	srv := httptest.NewServer(mux)
	defer srv.Close()

	fastCtx, fastCancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer fastCancel()
	fastReq, err := http.NewRequestWithContext(fastCtx, http.MethodGet, srv.URL+"/v1/stream?channel=slowch", nil)
	if err != nil {
		t.Fatal(err)
	}
	fastResp, err := http.DefaultClient.Do(fastReq)
	if err != nil {
		t.Fatal(err)
	}
	defer fastResp.Body.Close()

	slowCtx, slowCancel := context.WithCancel(context.Background())
	defer slowCancel()
	slowReq, err := http.NewRequestWithContext(slowCtx, http.MethodGet, srv.URL+"/v1/stream?channel=slowch", nil)
	if err != nil {
		t.Fatal(err)
	}
	slowResp, err := http.DefaultClient.Do(slowReq)
	if err != nil {
		t.Fatal(err)
	}
	defer slowResp.Body.Close()

	deadline := time.Now().Add(2 * time.Second)
	for h.SubscriberCount("slowch") < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.SubscriberCount("slowch") < 2 {
		t.Fatalf("subscribers=%d", h.SubscriberCount("slowch"))
	}

	pad := strings.Repeat("x", 2048)
	for i := 0; i < 20; i++ {
		body := []byte(`{"type":"n","data":{"i":` + strconv.Itoa(i) + `,"pad":"` + pad + `"}}`)
		resp, err := http.Post(srv.URL+"/v1/hooks/slowch", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("hook status=%d", resp.StatusCode)
		}
	}

	got := 0
	sc := bufio.NewScanner(fastResp.Body)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "event: n") {
			got++
			if got >= 5 {
				return
			}
		}
	}
	t.Fatalf("fast subscriber got %d events", got)
}

func TestShutdownCancelsOpenStreams(t *testing.T) {
	cfg := config.Config{SubscriberBuf: 4, ReplayCapacity: 8}
	h := hub.New()
	ring := buffer.New(cfg.ReplayCapacity)
	mux := api.NewMux(cfg, h, ring, bus.NewMemory())

	baseCtx, baseCancel := context.WithCancel(context.Background())
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.BaseContext = func(_ net.Listener) context.Context { return baseCtx }
	srv.Start()
	defer srv.Close()

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/v1/stream?channel=stop", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	deadline := time.Now().Add(2 * time.Second)
	for h.SubscriberCount("stop") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if h.SubscriberCount("stop") != 1 {
		t.Fatalf("subscriber count=%d", h.SubscriberCount("stop"))
	}

	baseCancel()
	done := make(chan struct{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Config.Shutdown(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown blocked on open SSE stream")
	}
}

func newTestMux(cfg config.Config) http.Handler {
	if cfg.SubscriberBuf == 0 {
		cfg.SubscriberBuf = 4
	}
	if cfg.ReplayCapacity == 0 {
		cfg.ReplayCapacity = 8
	}
	if cfg.InstanceID == "" {
		cfg.InstanceID = "test"
	}
	if cfg.DefaultTokenTTL == 0 {
		cfg.DefaultTokenTTL = 3600
	}
	return api.NewMux(cfg, hub.New(), buffer.New(cfg.ReplayCapacity), bus.NewMemory())
}
