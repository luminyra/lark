package lark

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/luminyra/resil"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	// countersTimeout bounds one try to open the counter stream, and
	// countersRetry is how far apart tries are.
	countersTimeout = 10 * time.Second
	countersRetry   = 5 * time.Second
)

// counters is the store of the limits that replicas share, on a JetStream
// stream that it opens once NATS is there, and again after the store failed,
// as when the stream was deleted. Until it is open, and while NATS is away,
// its methods fail and each replica limits on its own, as resil's
// SharedLimiter does then.
type counters struct {
	conn interface{ IsConnected() bool }
	open func(context.Context) (resil.CounterStore, error)
	now  func() time.Time

	mu      sync.Mutex
	store   resil.CounterStore
	err     error // of the last try
	tried   time.Time
	opening bool
}

var _ resil.CounterStore = (*counters)(nil)

// newCounters opens the store when conn is up. It fails when the server
// refuses the stream, as when its subjects are another's; when NATS or
// JetStream is away, the store opens later.
func newCounters(conn interface{ IsConnected() bool }, open func(context.Context) (resil.CounterStore, error), logger *slog.Logger) (*counters, error) {
	c := &counters{conn: conn, open: open, now: time.Now}
	if !conn.IsConnected() {
		return c, nil
	}
	c.opening = true
	c.try(context.Background())
	var refused *jetstream.APIError
	if errors.As(c.err, &refused) && refused.Code != http.StatusServiceUnavailable {
		return nil, c.err
	}
	if c.err != nil {
		logger.Warn("limits are not shared between replicas yet", slog.Any("error", c.err))
	}
	return c, nil
}

// try opens the store; the caller has set opening.
func (c *counters) try(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, countersTimeout)
	defer cancel()
	store, err := c.open(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.opening, c.tried, c.err = false, c.now(), err
	if err == nil {
		c.store = store
	}
}

// reopen tries again in the background, unless a try runs or one ended
// lately. The try outlives ctx. The caller holds mu.
func (c *counters) reopen(ctx context.Context) {
	if c.opening || c.now().Sub(c.tried) < countersRetry {
		return
	}
	c.opening = true
	go c.try(context.WithoutCancel(ctx))
}

func (c *counters) opened(ctx context.Context) (resil.CounterStore, error) {
	if !c.conn.IsConnected() {
		return nil, errNoNATS
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.store != nil {
		return c.store, nil
	}
	c.reopen(ctx)
	if c.err != nil {
		return nil, fmt.Errorf("lark: the counters are not open: %w", c.err)
	}
	return nil, errors.New("lark: the counters are not open yet")
}

// failed looks after the stream when err may mean that it is gone. The store
// stays in use meanwhile.
func (c *counters) failed(ctx context.Context, err error) {
	if err == nil || !c.conn.IsConnected() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reopen(ctx)
}

func (c *counters) Add(ctx context.Context, key string, n int64, ttl time.Duration) (int64, error) {
	store, err := c.opened(ctx)
	if err != nil {
		return 0, err
	}
	total, err := store.Add(ctx, key, n, ttl)
	c.failed(ctx, err)
	return total, err
}

func (c *counters) Load(ctx context.Context, key string) (int64, error) {
	store, err := c.opened(ctx)
	if err != nil {
		return 0, err
	}
	total, err := store.Load(ctx, key)
	c.failed(ctx, err)
	return total, err
}
