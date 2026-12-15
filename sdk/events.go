package lark

import (
	"context"
	"errors"

	"github.com/luminyra/dove"
	"github.com/luminyra/lark/event"
)

// Events are the functions told of lark's events: event.Handlers, named
// here so that a backend needs one import.
type Events = event.Handlers

// Dove returns a dove handler of the events lark publishes to NATS, whose
// message ID is the event's ID. A body that is not an event can never be
// handled, so its error is marked dove.Permanent.
func Dove(e Events) dove.Handler {
	return func(ctx context.Context, m dove.Message) error {
		err := e.Handle(ctx, m.ID, m.Payload)
		if errors.Is(err, event.ErrMalformed) {
			return dove.Permanent(err)
		}
		return err
	}
}

// NewConsumer returns a consumer that gives the events of src to e, such as
// a subscription of dove/nats to Subjects("", app). Start it, or run it with
// srv. Wrap Dove(e) in dove.Dedup to drop repeats by ID.
func NewConsumer(src dove.Source, e Events, cfg dove.ConsumerConfig) *dove.Consumer {
	return dove.NewConsumer(src, Dove(e), cfg)
}

// Subjects returns the NATS subject filter of the events of app that lark
// publishes under prefix, its events.subject_prefix, or of every app's with
// app empty. An empty prefix means event.DefaultSubjectPrefix.
func Subjects(prefix, app string) string { return event.Subjects(prefix, app) }
