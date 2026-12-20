// Package idgen leases the node IDs of ordo's message ID generators from
// PostgreSQL, so that replicas never share one.
package idgen

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/ordo"
)

// ErrNoNode reports that every node ID is leased.
var ErrNoNode = errors.New("idgen: every node ID is leased")

// Leases hands out node IDs from the id_nodes table. A lease lasts TTL and
// is renewed every third of it; a replica that cannot renew it in time
// stops issuing IDs, and another may take the node ID once it lapsed.
type Leases struct {
	DB *cask.DB
	// TTL is the lifetime of a lease. Zero means a minute.
	TTL    time.Duration
	Logger *slog.Logger
}

func (l Leases) ttl() time.Duration {
	if l.TTL > 0 {
		return l.TTL
	}
	return time.Minute
}

// Source returns an ordo.NodeSource that leases a free node ID until ctx
// ends or the generator is closed.
func (l Leases) Source(ctx context.Context) ordo.NodeSource {
	return func(_ context.Context, maxNode int64) (ordo.Lease, error) {
		owner := rand.Text()
		ttl := l.ttl()
		// PostgreSQL now() is measured from the start of the statement.
		deadline := time.Now().Add(ttl - ttl/10)
		takeCtx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		node, err := l.take(takeCtx, owner, maxNode, ttl)
		if err != nil {
			return ordo.Lease{}, err
		}
		if !time.Now().Before(deadline) {
			return ordo.Lease{}, context.DeadlineExceeded
		}
		done := make(chan struct{})
		stop := make(chan struct{})
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			l.renew(ctx, node, owner, ttl, deadline, done, stop)
		}()
		release := func(ctx context.Context) error {
			close(stop)
			<-stopped
			_, err := l.DB.Exec(ctx, "DELETE FROM id_nodes WHERE node = @node AND owner = @owner", cask.Args{"node": node, "owner": owner})
			return err
		}
		return ordo.Lease{Node: node, Done: done, Release: release}, nil
	}
}

// take leases the lowest node ID that is free or lapsed.
func (l Leases) take(ctx context.Context, owner string, maxNode int64, ttl time.Duration) (int64, error) {
	node, err := l.DB.Get[int64](ctx, `
		INSERT INTO id_nodes (node, owner, expires)
		SELECT n, @owner, now() + @ttl * interval '1 microsecond'
		FROM generate_series(0, @max) AS n
		WHERE NOT EXISTS (SELECT 1 FROM id_nodes WHERE node = n AND expires > now())
		ORDER BY n LIMIT 1
		ON CONFLICT (node) DO UPDATE SET owner = excluded.owner, expires = excluded.expires
		WHERE id_nodes.expires <= now()
		RETURNING node`, cask.Args{"owner": owner, "ttl": ttl.Microseconds(), "max": maxNode})
	if errors.Is(err, cask.ErrNotFound) {
		return 0, ErrNoNode
	}
	return node, err
}

func (l Leases) renew(ctx context.Context, node int64, owner string, ttl time.Duration, deadline time.Time, done, stop chan struct{}) {
	ticker := time.NewTicker(ttl / 3)
	defer ticker.Stop()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
			close(done)
			return
		case <-ctx.Done():
			close(done)
			return
		case <-ticker.C:
		}
		started := time.Now()
		if !started.Before(deadline) {
			close(done)
			return
		}
		renewCtx, cancel := context.WithTimeout(ctx, min(ttl/3, time.Until(deadline)))
		result, err := l.DB.Exec(renewCtx, `
			UPDATE id_nodes SET expires = now() + @ttl * interval '1 microsecond'
			WHERE node = @node AND owner = @owner AND expires > clock_timestamp()`, cask.Args{"node": node, "owner": owner, "ttl": ttl.Microseconds()})
		cancel()
		var n int64
		if err == nil {
			n, err = result.RowsAffected()
		}
		switch {
		case !time.Now().Before(deadline):
			close(done)
			return
		case err == nil && n == 1:
			deadline = started.Add(ttl - ttl/10)
			timer.Reset(time.Until(deadline))
		case err == nil:
			l.logger().ErrorContext(ctx, "node ID lease taken over", slog.Int64("node", node))
			close(done)
			return
		case time.Now().Add(ttl / 3).After(deadline):
			l.logger().ErrorContext(ctx, "node ID lease not renewed in time", slog.Int64("node", node), slog.Any("error", err))
			close(done)
			return
		default:
			l.logger().WarnContext(ctx, "node ID lease not renewed", slog.Int64("node", node), slog.Any("error", err))
		}
	}
}

func (l Leases) logger() *slog.Logger {
	if l.Logger != nil {
		return l.Logger
	}
	return slog.Default()
}
