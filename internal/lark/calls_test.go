package lark

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luminyra/dove"
)

// line is a subscription that records how it ended.
type line struct {
	dove.CallReceiver
	ended string
}

func (l *line) Receive(context.Context) (dove.Call, error) { return nil, dove.Dropped(1) }
func (l *line) As(any) bool                                { return true }
func (l *line) Drain() error                               { l.ended += "drained "; return nil }
func (l *line) Close() error                               { l.ended += "closed "; return nil }

func TestLateCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nc, sub, info := &link{}, &line{}, dove.SourceInfo{Topic: "chat", Group: "lark"}
		var fail error
		open := func() *lateCalls {
			t.Helper()
			l, err := newCalls(nc, info, func() (dove.CallReceiver, error) { return sub, fail })
			if err != nil {
				t.Fatal(err)
			}
			return l
		}
		receive := func(ctx context.Context, l *lateCalls) chan error {
			got := make(chan error, 1)
			go func() { _, err := l.Receive(ctx); got <- err }()
			synctest.Wait()
			return got
		}

		// It waits for the connection, or the end of the context.
		l := open()
		if l.Describe() != info || l.As(nil) {
			t.Errorf("before the connection: %+v", l.Describe())
		}
		ctx, cancel := context.WithCancel(t.Context())
		got := receive(ctx, l)
		cancel()
		if err := <-got; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		got = receive(t.Context(), l)
		nc.up.Store(true)
		if err := <-got; !errors.Is(err, dove.ErrDropped) || !l.As(nil) {
			t.Fatalf("connected: %v", err)
		}
		if err := errors.Join(l.Drain(), l.Close()); err != nil || sub.ended != "drained closed " {
			t.Fatalf("%q, %v", sub.ended, err)
		}

		// A connection that went ends it at once.
		sub.ended = ""
		l = open()
		nc.up.Store(false)
		if err := l.Drain(); err != nil || sub.ended != "closed " {
			t.Fatalf("without a connection: %q, %v", sub.ended, err)
		}

		// One that never came leaves nothing to end, but the waiting.
		sub.ended = ""
		l = open()
		got = receive(t.Context(), l)
		if err := errors.Join(l.Drain(), l.Close()); err != nil || sub.ended != "" {
			t.Fatalf("never connected: %q, %v", sub.ended, err)
		}
		time.Sleep(callsRetry)
		if err := <-got; !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal(err)
		}

		// What the server refuses is told: at once, or by Receive.
		l = open()
		fail = errors.New("refused")
		nc.up.Store(true)
		if err := <-receive(t.Context(), l); !errors.Is(err, fail) {
			t.Fatal(err)
		}
		if _, err := newCalls(nc, info, func() (dove.CallReceiver, error) { return nil, fail }); !errors.Is(err, fail) {
			t.Fatal(err)
		}
	})
}
