package lark

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk"
	"github.com/nats-io/nats.go/jetstream"
)

// userEvents records the users of ward's user events: their display names,
// which push notifications show, and the deletions. One replica handles
// each event.
func userEvents(service *chats.Service) ward.Events {
	return ward.Events{User: func(ctx context.Context, m event.Message[event.UserData]) error {
		u := m.Data.User
		if u.UserID == "" {
			return nil
		}
		if m.Type == event.UserDeleted {
			return service.UserDeleted(ctx, m.Data.AppID, u.UserID)
		}
		name := u.DisplayName
		if name == "" {
			name = u.Username
		}
		return service.UserChanged(ctx, m.Data.AppID, u.UserID, name)
	}}
}

// sessionEvents drop the push tokens that this replica cached of a user
// whose session ended or whose tokens changed.
func sessionEvents(service *chats.Service) ward.Events {
	return ward.Events{
		SessionEnded: func(ctx context.Context, m event.Message[event.SessionData]) error {
			service.SessionEnded(ctx, m.Data.AppID, m.Data.UserID)
			return nil
		},
		PushTokensChanged: func(ctx context.Context, m event.Message[event.PushTokensData]) error {
			service.PushTokensChanged(ctx, m.Data.AppID, m.Data.UserID)
			return nil
		},
	}
}

// allEvents are what a webhook, which reaches one replica, acts on.
func allEvents(service *chats.Service) ward.Events {
	e := sessionEvents(service)
	e.User = userEvents(service).User
	return e
}

// subscription is what an events worker consumes.
type subscription struct {
	name   string
	topic  string
	group  string
	events ward.Events
	// own makes the durable consumer this replica's alone: it starts with
	// new events, and the server deletes it once the replica is gone.
	own bool
}

// eventWorkers consume ward's events over NATS: the user events once across
// the replicas, in the group of ward.events.group, and the session events on
// every replica, each in a group of its own.
func eventWorkers(cfg WardEvents, js jetstream.JetStream, service *chats.Service, logger *slog.Logger) []srv.Component {
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	subs := []subscription{
		{name: "ward-user-events", topic: cfg.SubjectPrefix + ".user.>", group: cfg.Group, events: userEvents(service)},
		{name: "ward-session-events", topic: cfg.SubjectPrefix + ".session.>", group: cfg.Group + "-cache-" + hex.EncodeToString(suffix), events: sessionEvents(service), own: true},
	}
	var out []srv.Component
	for _, s := range subs {
		w := &eventWorker{stream: cfg.Stream, js: js, sub: s, logger: logger, retry: time.Second, maxRetry: 30 * time.Second}
		out = append(out, srv.Worker(s.name, w.run))
	}
	return out
}

// inactiveThreshold is how long the server keeps a replica's own consumer
// after the replica stops fetching.
const inactiveThreshold = 10 * time.Minute

type eventWorker struct {
	stream          string
	js              jetstream.JetStream
	sub             subscription
	logger          *slog.Logger
	retry, maxRetry time.Duration
}

// run subscribes once ward's stream exists, which ward creates when it first
// starts with NATS, then consumes until ctx ends.
func (w *eventWorker) run(ctx context.Context) error {
	cfg := dovenats.Config{JS: w.js, Stream: w.stream}
	if w.sub.own {
		cfg.Consumer = func(c *jetstream.ConsumerConfig) {
			c.DeliverPolicy = jetstream.DeliverNewPolicy
			c.InactiveThreshold = inactiveThreshold
		}
	}
	delay := w.retry
	var src *dovenats.Source
	for {
		var err error
		if src, err = dovenats.NewSubscription(cfg, dovenats.Subscription{Topic: w.sub.topic, Group: w.sub.group}); err == nil {
			break
		}
		w.logger.Warn("ward's events not subscribed yet; retrying", slog.String("stream", w.stream), slog.String("subject", w.sub.topic), slog.Any("error", err))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(2*delay, w.maxRetry)
	}
	consumer := ward.NewConsumer(src, w.sub.events, dove.ConsumerConfig{Concurrency: 4, MaxAttempts: 10, Logger: w.logger})
	if err := consumer.Start(ctx); err != nil {
		_ = src.Close()
		return err
	}
	w.logger.Info("consuming ward's events", slog.String("stream", w.stream), slog.String("subject", w.sub.topic), slog.String("group", w.sub.group))
	done := make(chan error, 1)
	go func() { done <- consumer.Wait() }()
	select {
	case err := <-done:
		_ = consumer.Close()
		return err
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err := consumer.Shutdown(stop)
	return errors.Join(err, consumer.Close())
}

// webhook serves ward's webhooks with the secrets of the latest
// configuration, and answers 404 without any.
type webhook struct {
	events  ward.Events
	logger  *slog.Logger
	handler atomic.Pointer[http.Handler]
}

// apply switches to the secrets of cfg.
func (h *webhook) apply(cfg Webhook) error {
	if !cfg.Configured() {
		h.handler.Store(nil)
		return nil
	}
	next, err := ward.Webhook{Events: h.events, Secrets: cfg.Secrets, AppSecrets: cfg.AppSecrets, Logger: h.logger}.Handler()
	if err != nil {
		return err
	}
	h.handler.Store(&next)
	return nil
}

func (h *webhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	next := h.handler.Load()
	if next == nil {
		http.NotFound(w, r)
		return
	}
	(*next).ServeHTTP(w, r)
}
