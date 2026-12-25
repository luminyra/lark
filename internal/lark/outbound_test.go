package lark

import (
	"errors"
	"testing"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/nats-io/nats.go/jetstream"
)

// The events' stream is made over every subject under the prefix, and made
// again by the publication after the one that finds it deleted.
func TestEventStream(t *testing.T) {
	js := startNATS(t)
	cfg := Events{Stream: "LARK_EVENTS", SubjectPrefix: "lark.events", MaxAge: time.Hour}
	p := dovenats.NewStreamPublisher(js, eventStream(cfg))
	m := dove.Message{ID: "e1", Topic: cfg.SubjectPrefix + ".app.message.created", Payload: []byte("{}")}
	if err := p.Publish(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if err := js.DeleteStream(t.Context(), cfg.Stream); err != nil {
		t.Fatal(err)
	}
	if err := p.Publish(t.Context(), m); !errors.Is(err, jetstream.ErrNoStreamResponse) {
		t.Fatalf("without a stream: %v", err)
	}
	for range 2 {
		if err := p.Publish(t.Context(), m); err != nil {
			t.Fatalf("the stream did not come back: %v", err)
		}
	}
	if err := (linkedPublisher{p, &link{}}).Publish(t.Context(), m); !errors.Is(err, errNoNATS) {
		t.Fatalf("without a connection: %v", err)
	}
	if err := (linkedPublisher{p, linked()}).Publish(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	stream, err := js.Stream(t.Context(), cfg.Stream)
	if err != nil {
		t.Fatal(err)
	}
	if info := stream.CachedInfo(); info.State.Msgs != 1 || info.Config.MaxAge != time.Hour || info.Config.Subjects[0] != "lark.events.>" {
		t.Errorf("the new stream holds %d messages, want 1: %+v", info.State.Msgs, info.Config)
	}
}
