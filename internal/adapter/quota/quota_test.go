package quota

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/resil"
)

type broken struct{}

func (broken) Add(context.Context, string, int64, time.Duration) (int64, error) {
	return 0, errors.New("down")
}
func (broken) Load(context.Context, string) (int64, error) { return 0, errors.New("down") }

func TestQuota(t *testing.T) {
	for name, store := range map[string]resil.CounterStore{"shared": resil.NewMemoryCounterStore(), "without the store": broken{}} {
		t.Run(name, func(t *testing.T) {
			now := time.Now().Truncate(chats.QuotaWindow)
			q := New(store, slog.New(slog.DiscardHandler))
			q.Now = func() time.Time { return now }
			for i, step := range []struct {
				after time.Duration
				key   string
				n     int
				want  bool
			}{
				{0, "ada", 6, true}, {0, "ada", 5, false}, {0, "ada", 4, true}, {0, "ada", 1, false}, {0, "bob", 10, true}, {0, "cid", 11, false},
				// Of the 10 of the window before, half count at its middle.
				{chats.QuotaWindow, "ada", 1, false}, {chats.QuotaWindow / 2, "ada", 6, false}, {0, "ada", 5, true},
				{2 * chats.QuotaWindow, "ada", 10, true},
			} {
				now = now.Add(step.after)
				if got := q.Take(t.Context(), step.key, step.n, 10); got != step.want {
					t.Fatalf("step %d, %+v: %v", i, step, got)
				}
			}
		})
	}
}

func TestQuotaAtOnce(t *testing.T) {
	q := New(resil.NewMemoryCounterStore(), slog.New(slog.DiscardHandler))
	var in atomic.Int64
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if q.Take(t.Context(), "ada", 1, 10) {
				in.Add(1)
			}
		})
	}
	wg.Wait()
	if n := in.Load(); n < 1 || n > 10 {
		t.Fatal(n)
	}
}
