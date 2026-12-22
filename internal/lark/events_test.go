package lark

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk"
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
		sub: subscription{topic: "ward.events.session.>", group: "lark-sessions-v2", newOnly: true}}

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
	stream, err := js.Stream(t.Context(), "WARD_EVENTS")
	if err != nil {
		t.Fatal(err)
	}
	observed := false
	for c := range stream.ListConsumers(t.Context()).Info() {
		observed = true
		if c.Config.DeliverPolicy != jetstream.DeliverNewPolicy {
			t.Fatal(c.Config.DeliverPolicy)
		}
	}
	if !observed {
		t.Fatal("missing consumer")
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
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("without secrets: %d", rec.Code)
	}
	if err := h.apply(Webhook{Secrets: []string{hail.NewSecret().Encode()}}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward", strings.NewReader("{}")))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned: %d", rec.Code)
	}
	if err := h.apply(Webhook{Secrets: []string{"nope"}}); err == nil {
		t.Fatal("a bad secret applied")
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

// A deletion that fails for longer than ten attempts is not dropped, and the
// worker outlives the deletion of the stream.
func TestEventWorkerOutlivesFailures(t *testing.T) {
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
	publish := func(user string) {
		t.Helper()
		body := `{"type":"user.deleted","timestamp":"2026-12-22T00:00:00Z","data":{"appId":"app","user":{"userId":"` + user + `"}}}`
		if err := dovenats.NewPublisher(js).Publish(t.Context(), dove.Message{ID: user, Topic: "ward.events.user.deleted", Payload: []byte(body)}); err != nil {
			t.Fatal(err)
		}
	}
	create := func() {
		t.Helper()
		if _, err := js.CreateStream(t.Context(), jetstream.StreamConfig{Name: "WARD_EVENTS", Subjects: []string{"ward.events.>"}}); err != nil {
			t.Fatal(err)
		}
	}
	handled := make(chan string, 1)
	var attempts atomic.Int32
	w := &eventWorker{stream: "WARD_EVENTS", js: js, logger: slog.New(slog.DiscardHandler), retry: time.Millisecond, maxRetry: 10 * time.Millisecond,
		sub: subscription{topic: "ward.events.user.>", group: "lark", events: ward.Events{User: func(_ context.Context, m event.Message[event.UserData]) error {
			if attempts.Add(1) <= 11 {
				return errors.New("database down")
			}
			handled <- m.Data.User.UserID
			return nil
		}}}}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.run(ctx) }()
	want := func(user string) {
		t.Helper()
		select {
		case got := <-handled:
			if got != user {
				t.Fatalf("handled %q, want %q", got, user)
			}
		case err := <-done:
			t.Fatalf("the worker ended: %v", err)
		case <-time.After(20 * time.Second):
			t.Fatalf("%s not handled after %d attempts", user, attempts.Load())
		}
	}
	create()
	publish("alice")
	want("alice")
	if err := js.DeleteStream(t.Context(), "WARD_EVENTS"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	create()
	publish("bob")
	want("bob")
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
