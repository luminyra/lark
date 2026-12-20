package lark

import (
	"context"
	"errors"
	"testing"

	"github.com/luminyra/dove"
)

type countingPublisher struct{ n int }

func (p *countingPublisher) Publish(_ context.Context, msgs ...dove.Message) error {
	p.n += len(msgs)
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
