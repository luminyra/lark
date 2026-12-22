package lark

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// TestIndexMessages checks the pace of the indexer: full batches follow
// each other after a rest as long as the batch, and a batch that is not
// full, or fails, waits for the interval.
func TestIndexMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		start := time.Now()
		var at []time.Duration
		index := func(_ context.Context, limit int) (int, error) {
			at = append(at, time.Since(start))
			switch len(at) {
			case 1:
				time.Sleep(100 * time.Millisecond)
				return limit, nil
			case 2:
				time.Sleep(time.Minute)
				return limit, nil
			case 3:
				return limit - 1, nil
			case 4:
				return 0, errors.New("no database")
			}
			cancel()
			return 0, ctx.Err()
		}
		var log bytes.Buffer
		if err := indexMessages(ctx, index, 5, 10*time.Second, slog.New(slog.NewTextHandler(&log, nil))); err != nil {
			t.Fatal(err)
		}
		want := []time.Duration{0, 200 * time.Millisecond, 70*time.Second + 200*time.Millisecond, 80*time.Second + 200*time.Millisecond, 90*time.Second + 200*time.Millisecond}
		if len(at) != len(want) {
			t.Fatalf("indexed at %v", at)
		}
		for i := range want {
			if at[i] != want[i] {
				t.Fatalf("indexed at %v, want %v", at, want)
			}
		}
		if n := strings.Count(log.String(), "messages not indexed"); n != 1 || !strings.Contains(log.String(), "no database") {
			t.Fatalf("log %s", log.String())
		}
	})
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := indexMessages(ctx, func(context.Context, int) (int, error) { return 0, nil }, 5, time.Minute, slog.Default()); err != nil {
			t.Fatal(err)
		}
	})
}
