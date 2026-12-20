package lark

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/luminyra/dove"
	"github.com/luminyra/writ/writsql"
)

type countingPublisher struct {
	n    int
	last []dove.Message
}

func (p *countingPublisher) Publish(_ context.Context, msgs ...dove.Message) error {
	p.n += len(msgs)
	p.last = msgs
	return nil
}

// The stream is ensured before the first publication, again after a
// failure, and not once it exists.
func TestStreamPublisher(t *testing.T) {
	next := &countingPublisher{}
	ensured, fail := 0, errors.New("no NATS")
	p := &streamPublisher{next: next, ensure: func(context.Context) error {
		ensured++
		if ensured == 1 {
			return fail
		}
		return nil
	}}
	if err := p.Publish(t.Context(), dove.Message{Topic: "a"}); !errors.Is(err, fail) || next.n != 0 {
		t.Fatalf("first: %v, %d published", err, next.n)
	}
	for range 2 {
		if err := p.Publish(t.Context(), dove.Message{Topic: "a"}); err != nil {
			t.Fatal(err)
		}
	}
	if ensured != 2 || next.n != 2 || p.System() != "nats" {
		t.Fatalf("ensured %d times, published %d", ensured, next.n)
	}
}

// The relay publishes lark's events with their own headers alone: those
// that writsql.Commit staged with them stay in the outbox.
func TestStreamPublisherDropsWritHeaders(t *testing.T) {
	next := &countingPublisher{}
	p := &streamPublisher{next: next, ensure: func(context.Context) error { return nil }}
	staged := dove.Message{Topic: "lark.events.app.message.created", Key: "c:42", Headers: map[string]string{
		"Lark-Event-Type": "message.created", writsql.HeaderEvent: "conversation.message_posted",
		writsql.HeaderAggregate: "42", writsql.HeaderVersion: "7",
	}}
	if err := p.Publish(t.Context(), staged); err != nil {
		t.Fatal(err)
	}
	got := next.last[0]
	if !maps.Equal(got.Headers, map[string]string{"Lark-Event-Type": "message.created"}) || got.Key != "c:42" || got.Topic != staged.Topic {
		t.Fatalf("published %+v", got)
	}
	if len(staged.Headers) != 4 {
		t.Fatalf("the staged message changed: %v", staged.Headers)
	}
}
