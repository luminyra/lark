package lark

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/resil"
	"github.com/luminyra/writ/writsql"
	"github.com/nats-io/nats.go/jetstream"
)

// newEventRelay publishes the committed events of the events outbox to
// NATS JetStream, each with the ID the outbox stamped as its message ID,
// which JetStream deduplicates on, so that an event the relay publishes
// twice, after a crash, is kept once.
func newEventRelay(c *ioc.Container) *outbox.Relay {
	cfg := c.Need[Config]()
	js := c.Need[jetstream.JetStream]()
	pub := &streamPublisher{next: dovenats.NewPublisher(js), ensure: func(ctx context.Context) error {
		return ensureStream(ctx, js, cfg.Events)
	}}
	box := c.Need[eventOutbox]()
	return box.Relay(pub, outbox.RelayConfig{
		Interval: cfg.Events.Interval, Concurrency: cfg.Events.Concurrency, Retention: cfg.Events.Retention,
		Retry:   c.Need[*otelresil.Metrics]().Retry("events", resil.Retry{Delay: 100 * time.Millisecond, MaxDelay: 30 * time.Second}),
		Claimer: box.Claimer(), Logger: c.Need[baseLogger]().Logger,
	})
}

// streamPublisher makes sure that the stream exists before it publishes the
// first message, and tries again on the next publication when it could not.
// It publishes each message without the writ-* headers that writsql.Commit
// stages with it: lark's events carry the headers of the event module
// alone.
type streamPublisher struct {
	next   dove.Publisher
	ensure func(context.Context) error

	mu    sync.Mutex
	ready bool
}

func (p *streamPublisher) Publish(ctx context.Context, msgs ...dove.Message) error {
	p.mu.Lock()
	if !p.ready {
		if err := p.ensure(ctx); err != nil {
			p.mu.Unlock()
			return err
		}
		p.ready = true
	}
	p.mu.Unlock()
	out := make([]dove.Message, len(msgs))
	for i, msg := range msgs {
		out[i] = withoutWritHeaders(msg)
	}
	return p.next.Publish(ctx, out...)
}

// withoutWritHeaders returns msg without the headers that writsql.Commit
// adds.
func withoutWritHeaders(msg dove.Message) dove.Message {
	headers := maps.Clone(msg.Headers)
	for _, h := range []string{writsql.HeaderEvent, writsql.HeaderAggregate, writsql.HeaderVersion} {
		delete(headers, h)
	}
	msg.Headers = headers
	return msg
}

// System returns "nats", for the telemetry of the relay.
func (p *streamPublisher) System() string { return "nats" }

// ensureStream creates the stream of the events when there is none, over
// every subject under the prefix, kept for MaxAge. An existing stream is
// left as its owner configured it.
func ensureStream(ctx context.Context, js jetstream.JetStream, cfg Events) error {
	_, err := js.Stream(ctx, cfg.Stream)
	if !errors.Is(err, jetstream.ErrStreamNotFound) {
		return err
	}
	_, err = js.CreateStream(ctx, jetstream.StreamConfig{
		Name:        cfg.Stream,
		Description: "lark's events: messages, members and conversations",
		Subjects:    []string{cfg.SubjectPrefix + ".>"},
		MaxAge:      cfg.MaxAge,
		Storage:     jetstream.FileStorage,
		Duplicates:  2 * time.Minute,
	})
	if errors.Is(err, jetstream.ErrStreamNameAlreadyInUse) {
		return nil
	}
	return err
}
