package lark

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/resil"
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
		at := m.Timestamp
		if at.IsZero() {
			at = time.Now()
		}
		if m.Type == event.UserDeleted {
			return service.UserDeleted(ctx, m.Data.AppID, u.UserID, at)
		}
		name := u.DisplayName
		if name == "" {
			name = u.Username
		}
		return service.UserChanged(ctx, m.Data.AppID, u.UserID, name, at)
	}}
}

// sessionEvents drop the push tokens that replicas cached of a user
// whose session ended or whose tokens changed.
func sessionEvents(service *chats.Service) ward.Events {
	return ward.Events{
		SessionEnded: func(ctx context.Context, m event.Message[event.SessionData]) error {
			return service.SessionEnded(ctx, m.Data.AppID, m.Data.UserID)
		},
		PushTokensChanged: func(ctx context.Context, m event.Message[event.PushTokensData]) error {
			return service.PushTokensChanged(ctx, m.Data.AppID, m.Data.UserID)
		},
	}
}

// allEvents are what a webhook, which reaches one replica, acts on.
func allEvents(service *chats.Service) ward.Events {
	e := sessionEvents(service)
	e.User = userEvents(service).User
	return e
}

// eventConsumers consume ward's user and session events, each through one
// durable that all replicas share. While ward's stream is missing, lark serves
// on without them.
func eventConsumers(cfg WardEvents, js jetstream.JetStream, service *chats.Service, logger *slog.Logger) (srv.Component, error) {
	users, err := eventConsumer(cfg, js, dovenats.Subscription{Topic: event.Filter(cfg.SubjectPrefix, "", "user.>"), Group: cfg.Group},
		jetstream.DeliverAllPolicy, userEvents(service), time.Second, logger)
	if err != nil {
		return srv.Component{}, err
	}
	// A session that ended before the durable was made is moot.
	sessions, err := eventConsumer(cfg, js, dovenats.Subscription{Topic: event.Filter(cfg.SubjectPrefix, "", "session.>"), Group: cfg.Group + "-sessions-v2"},
		jetstream.DeliverNewPolicy, sessionEvents(service), time.Second, logger)
	if err != nil {
		return srv.Component{}, err
	}
	return srv.Together(srv.Serve("ward-user-events", users), srv.Serve("ward-session-events", sessions)), nil
}

// eventConsumer gives the events of sub to events, and those that fail again
// after delay, then ever later.
func eventConsumer(cfg WardEvents, js jetstream.JetStream, sub dovenats.Subscription, from jetstream.DeliverPolicy, events ward.Events, delay time.Duration, logger *slog.Logger) (*dove.Consumer, error) {
	logger = logger.With(slog.String("source", "ward events"), slog.String("subject", sub.Topic))
	src, err := dovenats.NewSubscriber(dovenats.Config{
		JS: js, Stream: cfg.Stream, Consumer: func(c *jetstream.ConsumerConfig) { c.DeliverPolicy = from },
	}, sub, dovenats.SubscriberOptions{Logger: logger})
	if err != nil {
		return nil, err
	}
	return ward.NewConsumer(src, events, dove.ConsumerConfig{
		Concurrency: 4, Logger: logger,
		// An event is never given up while its handling fails, such as
		// through an outage of the database: a lost one would keep a deleted
		// user in their conversations. One that is not JSON is dropped.
		MaxAttempts: math.MaxInt32, Backoff: resil.Retry{Delay: delay, MaxDelay: 5 * time.Minute, Jitter: 0.2},
	}), nil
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
