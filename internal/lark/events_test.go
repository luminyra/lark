package lark

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/hail"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
	"github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// startNATS starts a NATS server with JetStream and connects to it.
func startNATS(t *testing.T) jetstream.JetStream {
	t.Helper()
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	t.Cleanup(func() { s.Shutdown(); s.WaitForShutdown() })
	if !s.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	nc, err := natsgo.Connect(s.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	return js
}

var wardEvents = WardEvents{Stream: "WARD_EVENTS", SubjectPrefix: "ward.events", Group: "lark"}

func createWardStream(t *testing.T, js jetstream.JetStream) {
	t.Helper()
	if _, err := js.CreateStream(t.Context(), jetstream.StreamConfig{Name: "WARD_EVENTS", Subjects: []string{"ward.events.>"}}); err != nil {
		t.Fatal(err)
	}
}

// The durables keep the names and starting points of earlier versions, so
// that an upgrade neither handles events again nor misses any, and lark
// starts and stops without ward's stream.
func TestEventConsumersDurables(t *testing.T) {
	js := startNATS(t)
	run := func(until func() bool) {
		t.Helper()
		app, err := srv.New(srv.Config{Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		consumers, err := eventConsumers(wardEvents, js, nil, nil, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		app.Add(consumers)
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		done := make(chan error, 1)
		go func() { done <- app.Run(ctx) }()
		for !until() && ctx.Err() == nil {
			time.Sleep(10 * time.Millisecond)
		}
		if ctx.Err() != nil {
			t.Error("the consumers did not subscribe")
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	run(func() bool { return true })
	createWardStream(t, js)
	stream, err := js.Stream(t.Context(), "WARD_EVENTS")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]jetstream.DeliverPolicy{}
	run(func() bool {
		for c := range stream.ListConsumers(t.Context()).Info() {
			got[c.Name+" "+c.Config.FilterSubject] = c.Config.DeliverPolicy
		}
		return len(got) == 4
	})
	want := map[string]jetstream.DeliverPolicy{
		"lark_ward-events-any-user-all_f14da130 ward.events.*.user.>":                   jetstream.DeliverAllPolicy,
		"lark-machines_ward-events-any-machine-all_0a851e94 ward.events.*.machine.>":    jetstream.DeliverAllPolicy,
		"lark-apps_ward-events-any-app-all_606e11c1 ward.events.*.app.>":                jetstream.DeliverAllPolicy,
		"lark-sessions-v2_ward-events-any-session-all_fa749521 ward.events.*.session.>": jetstream.DeliverNewPolicy,
	}
	if !maps.Equal(got, want) {
		t.Errorf("durables %v, want %v", got, want)
	}
}

func TestWebhookSecretsReload(t *testing.T) {
	h := &apps.Webhook{}
	if err := h.Apply(nil, nil); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("without secrets: %d", rec.Code)
	}
	if err := h.Apply([]string{hail.NewSecret().Encode()}, nil); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/ward", strings.NewReader("{}")))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned: %d", rec.Code)
	}
	if err := h.Apply([]string{"nope"}, nil); err == nil {
		t.Fatal("a bad secret applied")
	}
}

// A deletion that fails for longer than ten attempts is not dropped, and the
// consumer waits for ward's stream and outlives its deletion.
func TestEventConsumerOutlivesFailures(t *testing.T) {
	js := startNATS(t)
	publish := func(user string) {
		t.Helper()
		body := `{"type":"user.deleted","timestamp":"2026-12-22T00:00:00Z","data":{"appId":"app","user":{"userId":"` + user + `"}}}`
		if err := dovenats.NewPublisher(js).Publish(t.Context(), dove.Message{ID: user, Topic: "ward.events.app.user.deleted", Payload: []byte(body)}); err != nil {
			t.Fatal(err)
		}
	}
	handled := make(chan string, 1)
	var attempts atomic.Int32
	consumer, err := eventConsumer(wardEvents, js, dovenats.Subscription{Topic: "ward.events.*.user.>", Group: "lark"}, jetstream.DeliverAllPolicy,
		ward.Events{User: func(_ context.Context, m event.Message[event.UserData]) error {
			if attempts.Add(1) <= 11 {
				return errors.New("database down")
			}
			handled <- m.Data.User.UserID
			return nil
		}}, time.Millisecond, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := consumer.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := func(user string) {
		t.Helper()
		select {
		case got := <-handled:
			if got != user {
				t.Fatalf("handled %q, want %q", got, user)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("%s not handled after %d attempts", user, attempts.Load())
		}
	}
	time.Sleep(20 * time.Millisecond)
	createWardStream(t, js)
	publish("alice")
	want("alice")
	if err := js.DeleteStream(t.Context(), "WARD_EVENTS"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	createWardStream(t, js)
	publish("bob")
	want("bob")
	if err := consumer.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}
