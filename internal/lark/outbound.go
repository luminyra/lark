package lark

import (
	"context"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/outbox"
	"github.com/luminyra/ioc"
	"github.com/luminyra/obs/otelresil"
	"github.com/luminyra/resil"
	"github.com/nats-io/nats.go/jetstream"
)

// newEventRelay publishes the committed events of the events outbox to
// NATS JetStream, each with the ID the outbox stamped as its message ID,
// which JetStream deduplicates on, so that an event the relay publishes
// twice, after a crash, is kept once.
func newEventRelay(c *ioc.Container) *outbox.Relay {
	cfg := c.Need[Config]()
	js := c.Need[jetstream.JetStream]()
	pub := linkedPublisher{dovenats.NewStreamPublisher(js, eventStream(cfg.Events)), c.Need[natsConn]()}
	box := c.Need[eventOutbox]()
	return box.Relay(pub, outbox.RelayConfig{
		Interval: cfg.Events.Interval, Concurrency: cfg.Events.Concurrency, Retention: cfg.Events.Retention,
		Retry:   c.Need[*otelresil.Metrics]().Retry("events", resil.Retry{Delay: 100 * time.Millisecond, MaxDelay: 30 * time.Second}),
		Claimer: box.Claimer(), Logger: c.Need[baseLogger]().Logger,
	})
}

// linkedPublisher fails at once without a connection to NATS, where a
// publication would wait for its timeout, and hold up a relay that stops.
type linkedPublisher struct {
	dove.Publisher
	conn interface{ IsConnected() bool }
}

func (p linkedPublisher) Publish(ctx context.Context, messages ...dove.Message) error {
	if !p.conn.IsConnected() {
		return errNoNATS
	}
	return p.Publisher.Publish(ctx, messages...)
}

// eventStream describes the stream of the events, which lark creates when
// there is none: every subject under the prefix, kept for MaxAge. An
// existing stream is left as its owner configured it.
func eventStream(cfg Events) jetstream.StreamConfig {
	return jetstream.StreamConfig{
		Name:        cfg.Stream,
		Description: "lark's events: messages, members and conversations",
		Subjects:    []string{cfg.SubjectPrefix + ".>"},
		MaxAge:      cfg.MaxAge,
		Storage:     jetstream.FileStorage,
		Duplicates:  2 * time.Minute,
	}
}
