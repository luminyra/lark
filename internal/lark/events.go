package lark

import (
	"cmp"
	"context"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/ioc"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/resil"
	"github.com/luminyra/srv"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk"
	"github.com/luminyra/ward/sdk/apps"
	"github.com/nats-io/nats.go/jetstream"
)

// userEvents records the users and machines of ward's events: their display
// names, which push notifications show, and the deletions. One replica
// handles each event.
func userEvents(service *chats.Service) ward.Events {
	record := func(ctx context.Context, app, id, name string, deleted bool, at time.Time) error {
		if id == "" {
			return nil
		}
		if at.IsZero() {
			at = time.Now()
		}
		if deleted {
			return service.UserDeleted(ctx, app, id, at)
		}
		return service.UserChanged(ctx, app, id, name, at)
	}
	return ward.Events{
		User: func(ctx context.Context, m event.Message[event.UserData]) error {
			u := m.Data.User
			return record(ctx, m.Data.AppID, u.UserID, cmp.Or(u.DisplayName, u.Username), m.Type == event.UserDeleted, m.Timestamp)
		},
		Machine: func(ctx context.Context, m event.Message[event.MachineData]) error {
			return record(ctx, m.Data.AppID, m.Data.Machine.MachineID, m.Data.Machine.DisplayName, m.Type == event.MachineDeleted, m.Timestamp)
		},
	}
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

// appGone handles ward's event of a deleted app.
type appGone func(ctx context.Context, m event.Message[event.AppData]) error

// emptyBatch is how many rows of a deleted app go at a time.
const emptyBatch = 500

// newAppGone deletes an app, once ward says itself that it is gone.
func newAppGone(c *ioc.Container) appGone {
	set := c.Need[*settings.Service]()
	return c.Need[*apps.Directory]().WhenDeleted(func(ctx context.Context, app string) error { return set.AppGone(ctx, app, emptyBatch) }, c.Need[*slog.Logger]())
}

// allEvents are what a webhook, which reaches one replica, acts on.
func allEvents(service *chats.Service, gone appGone) ward.Events {
	e := sessionEvents(service)
	e.App = gone
	recorded := userEvents(service)
	e.User, e.Machine = recorded.User, recorded.Machine
	return e
}

// noted has ended told first of what comes by a webhook, which reaches one
// replica, until that one restarts.
func noted(ended *ward.Ended, e ward.Events) ward.Events {
	note := ended.Events()
	e.User, e.Machine, e.SessionEnded = both(note.User, e.User), both(note.Machine, e.Machine), both(note.SessionEnded, e.SessionEnded)
	e.App = both(note.App, e.App)
	return e
}

func both[M any](first, second func(context.Context, M) error) func(context.Context, M) error {
	return func(ctx context.Context, m M) error {
		if err := first(ctx, m); err != nil {
			return err
		}
		return second(ctx, m)
	}
}

// eventConsumers consume ward's user, machine, session and app events, each through
// one durable that all replicas share. While ward's stream is missing, lark serves
// on without them.
func eventConsumers(cfg WardEvents, js jetstream.JetStream, service *chats.Service, gone appGone, logger *slog.Logger) (srv.Component, error) {
	users, err := eventConsumer(cfg, js, dovenats.Subscription{Topic: event.Filter(cfg.SubjectPrefix, "", "user.>"), Group: cfg.Group},
		jetstream.DeliverAllPolicy, userEvents(service), time.Second, logger)
	if err != nil {
		return srv.Component{}, err
	}
	machines, err := eventConsumer(cfg, js, dovenats.Subscription{Topic: event.Filter(cfg.SubjectPrefix, "", "machine.>"), Group: cfg.Group + "-machines"},
		jetstream.DeliverAllPolicy, userEvents(service), time.Second, logger)
	if err != nil {
		return srv.Component{}, err
	}
	deleted, err := eventConsumer(cfg, js, dovenats.Subscription{Topic: event.Filter(cfg.SubjectPrefix, "", "app.>"), Group: cfg.Group + "-apps"},
		jetstream.DeliverAllPolicy, ward.Events{App: gone}, time.Second, logger)
	if err != nil {
		return srv.Component{}, err
	}
	// A session that ended before the durable was made is moot.
	sessions, err := eventConsumer(cfg, js, dovenats.Subscription{Topic: event.Filter(cfg.SubjectPrefix, "", "session.>"), Group: cfg.Group + "-sessions-v2"},
		jetstream.DeliverNewPolicy, sessionEvents(service), time.Second, logger)
	if err != nil {
		return srv.Component{}, err
	}
	return srv.Together(srv.Serve("ward-user-events", users), srv.Serve("ward-machine-events", machines), srv.Serve("ward-app-events", deleted), srv.Serve("ward-session-events", sessions)), nil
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
		// What a large app has takes a while; what a timeout cuts short goes on
		// with the next delivery.
		HandlerTimeout: 5 * time.Minute,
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

// endedConsumer returns the consumer that tells ended what ward ended, for
// this replica alone: each checks the tokens that come to it. A replica starts
// without a memory, so its durable is made anew each time and starts as far
// back as a token from before may last. That of a replica that is gone goes
// after an hour.
func endedConsumer(cfg WardEvents, js jetstream.JetStream, replica string, ended *ward.Ended, logger *slog.Logger) (*dove.Consumer, error) {
	durable, topic := EndedDurable(cfg.Group, replica), ward.Subjects(cfg.SubjectPrefix, "")
	logger = logger.With(slog.String("source", "ward events"), slog.String("subject", topic))
	src, err := dovenats.NewSubscriber(dovenats.Config{
		JS: js, Stream: cfg.Stream,
		Consumer: func(c *jetstream.ConsumerConfig) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// There is none, most of the time. One that stays has the
			// subscription fail, which is logged and tried again.
			_ = js.DeleteConsumer(ctx, cfg.Stream, durable)
			since := ended.Since()
			c.DeliverPolicy, c.OptStartTime, c.InactiveThreshold = jetstream.DeliverByStartTimePolicy, &since, time.Hour
		},
	}, dovenats.Subscription{Topic: topic, Group: durable, Durable: durable}, dovenats.SubscriberOptions{Logger: logger})
	if err != nil {
		return nil, err
	}
	return ward.NewConsumer(src, ended.Events(), dove.ConsumerConfig{Concurrency: 4, Logger: logger, Backoff: resil.Retry{Delay: time.Second, MaxDelay: 30 * time.Second, Jitter: 0.2}}), nil
}

// EndedDurable names the durable of endedConsumer, for NATS permissions.
func EndedDurable(group, replica string) string {
	return group + "-ended-" + strings.Map(func(r rune) rune {
		if r <= ' ' || r > '~' || strings.ContainsRune(`.*>/\`, r) {
			return '-'
		}
		return r
	}, replica)
}
