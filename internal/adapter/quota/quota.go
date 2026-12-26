// Package quota counts what users did lately against limits that each app sets
// for itself, across replicas.
package quota

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/resil"
)

// timeout bounds each question to the store.
const timeout = time.Second

// Quota implements chats.Quota over the counters of the other limits. It
// weighs the window before by how much of it the last chats.QuotaWindow still
// covers. While the store fails, each replica counts for itself.
type Quota struct {
	Store  resil.CounterStore
	Logger *slog.Logger
	// Now is the clock. Nil means time.Now.
	Now func() time.Time

	// local counts while Store fails.
	local *resil.MemoryCounterStore
}

// New returns a Quota over store.
func New(store resil.CounterStore, logger *slog.Logger) *Quota {
	return &Quota{Store: store, Logger: logger, local: resil.NewMemoryCounterStore()}
}

// Take implements chats.Quota.
func (q *Quota) Take(ctx context.Context, key string, n, limit int) bool {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ok, err := q.take(ctx, q.Store, key, int64(n), int64(limit))
	if err == nil {
		return ok
	}
	q.Logger.WarnContext(ctx, "group limit store failed", slog.Any("error", err))
	ok, _ = q.take(context.WithoutCancel(ctx), q.local, key, int64(n), int64(limit))
	return ok
}

func (q *Quota) take(ctx context.Context, store resil.CounterStore, key string, n, limit int64) (bool, error) {
	now := time.Now()
	if q.Now != nil {
		now = q.Now()
	}
	const window = int64(chats.QuotaWindow)
	i, gone := now.UnixNano()/window, now.UnixNano()%window
	name := func(i int64) string { return "group/" + key + "/" + strconv.FormatInt(i, 10) }
	before, err := store.Load(ctx, name(i-1))
	if err != nil {
		return false, err
	}
	used := int64(float64(before) * (1 - float64(gone)/float64(window)))
	have, err := store.Load(ctx, name(i))
	if err != nil {
		return false, err
	}
	// What is refused does not count, but for calls at the same time, which
	// may each be the one too many.
	if used+have+n > limit {
		return false, nil
	}
	have, err = store.Add(ctx, name(i), n, 2*chats.QuotaWindow)
	return used+have <= limit, err
}
