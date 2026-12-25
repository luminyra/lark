package lark

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luminyra/resil"
	"github.com/nats-io/nats.go/jetstream"
)

type link struct{ up atomic.Bool }

func (l *link) IsConnected() bool { return l.up.Load() }

func linked() *link {
	l := &link{}
	l.up.Store(true)
	return l
}

// brokenStore fails while err is set.
type brokenStore struct {
	resil.CounterStore
	err error
}

func (s *brokenStore) Add(ctx context.Context, key string, n int64, ttl time.Duration) (int64, error) {
	if s.err != nil {
		return 0, s.err
	}
	return s.CounterStore.Add(ctx, key, n, ttl)
}

func (s *brokenStore) Load(ctx context.Context, key string) (int64, error) {
	if s.err != nil {
		return 0, s.err
	}
	return s.CounterStore.Load(ctx, key)
}

// The store opens once NATS is there, and is looked after when it fails,
// one try every countersRetry.
func TestCounters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		nc, store := &link{}, &brokenStore{CounterStore: resil.NewMemoryCounterStore()}
		var opens int
		var fail error
		var log bytes.Buffer
		c, err := newCounters(nc, func(context.Context) (resil.CounterStore, error) {
			opens++
			return store, fail
		}, slog.New(slog.NewTextHandler(&log, nil)))
		if err != nil || opens != 0 {
			t.Fatalf("without NATS: %d tries, %v", opens, err)
		}
		add := func() error {
			_, err := c.Add(t.Context(), "k", 1, time.Minute)
			synctest.Wait()
			return err
		}
		if err := add(); !errors.Is(err, errNoNATS) || opens != 0 {
			t.Fatalf("without NATS: %d tries, %v", opens, err)
		}
		// NATS is there, but not yet its JetStream.
		nc.up.Store(true)
		fail = errors.New("no leader")
		if err := add(); err == nil || opens != 1 {
			t.Fatalf("while it opens: %d tries, %v", opens, err)
		}
		if err := add(); !errors.Is(err, fail) || opens != 1 {
			t.Fatalf("right after a failed try: %d tries, %v", opens, err)
		}
		fail = nil
		time.Sleep(countersRetry)
		if _, err := c.Load(t.Context(), "k"); err == nil {
			t.Fatal("open before the try ended")
		}
		synctest.Wait()
		if err := add(); err != nil || opens != 2 {
			t.Fatalf("open: %d tries, %v", opens, err)
		}
		if n, err := c.Load(t.Context(), "k"); n != 1 || err != nil {
			t.Fatalf("Load = %d, %v", n, err)
		}
		// The stream is gone: a try brings it back, and only one.
		store.err = context.DeadlineExceeded
		time.Sleep(countersRetry)
		for range 3 {
			if err := add(); err == nil {
				t.Fatal("a failure is lost")
			}
		}
		if opens != 3 {
			t.Fatalf("%d tries, want 3", opens)
		}
		// Without NATS there is nothing to look after.
		time.Sleep(countersRetry)
		c.failed(t.Context(), store.err)
		synctest.Wait()
		nc.up.Store(false)
		c.failed(t.Context(), store.err)
		if err := add(); !errors.Is(err, errNoNATS) || opens != 4 {
			t.Fatalf("NATS gone: %d tries, %v", opens, err)
		}
	})
}

// A server that refuses the stream stops the start; one that is not ready
// does not.
func TestCountersAtStart(t *testing.T) {
	for name, c := range map[string]struct {
		err   error
		fatal bool
	}{
		"open":          {},
		"refused":       {&jetstream.APIError{Code: 400, Description: "subjects overlap with an existing stream"}, true},
		"no leader yet": {&jetstream.APIError{Code: 503, Description: "JetStream system temporarily unavailable"}, false},
		"no answer":     {context.DeadlineExceeded, false},
	} {
		var log bytes.Buffer
		_, err := newCounters(linked(), func(context.Context) (resil.CounterStore, error) { return nil, c.err }, slog.New(slog.NewTextHandler(&log, nil)))
		if (err != nil) != c.fatal || strings.Contains(log.String(), "limits are not shared") != (c.err != nil && !c.fatal) {
			t.Errorf("%s: %v, log %q", name, err, &log)
		}
	}
}
