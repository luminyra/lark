package lark

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/hail"
	"github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func TestEventWorkerWaitsForTheStream(t *testing.T) {
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	t.Cleanup(s.Shutdown)
	nc, err := natsgo.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, _ := jetstream.New(nc)
	var log lockedBuffer
	logger := slog.New(slog.NewTextHandler(&log, nil))
	w := &eventWorker{stream: "WARD_EVENTS", js: js, logger: logger, retry: 5 * time.Millisecond, maxRetry: 10 * time.Millisecond,
		sub: subscription{topic: "ward.events.session.>", group: "lark-cache-test", own: true}}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.run(ctx) }()
	time.Sleep(50 * time.Millisecond)
	if _, err := js.CreateStream(t.Context(), jetstream.StreamConfig{Name: "WARD_EVENTS", Subjects: []string{"ward.events.>"}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(log.String(), "consuming ward's events") {
		if time.Now().After(deadline) {
			t.Fatalf("not consuming:\n%s", log.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(log.String(), "retrying") {
		t.Error("no retry logged")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// Stopped before the stream exists, it returns at once.
	w.stream = "NONE"
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := w.run(stopped); err != nil {
		t.Fatal(err)
	}
}

func TestWebhookSecretsReload(t *testing.T) {
	h := &webhook{}
	if err := h.apply(Webhook{}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/hooks/ward", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("without secrets: %d", rec.Code)
	}
	if err := h.apply(Webhook{Secrets: []string{hail.NewSecret().Encode()}}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/hooks/ward", strings.NewReader("{}")))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned: %d", rec.Code)
	}
	if err := h.apply(Webhook{Secrets: []string{"nope"}}); err == nil {
		t.Fatal("a bad secret applied")
	}
}

func TestKeysClient(t *testing.T) {
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(r.URL.Path)) }))
	defer keys.Close()
	client := keysClient("https://ward.test/.well-known/jwks.json", keys.URL+"/internal/jwks.json")
	resp, err := client.Get("https://ward.test/.well-known/jwks.json")
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	_, _ = body.ReadFrom(resp.Body)
	resp.Body.Close()
	if body.String() != "/internal/jwks.json" {
		t.Fatalf("fetched %q", body.String())
	}
	if _, err := keysClient("https://a/", "::").Get("https://a/"); err == nil {
		t.Fatal("a bad URL fetched")
	}
}

// lockedBuffer is a log sink safe to read while a worker writes to it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
