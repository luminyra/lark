// Package meter holds lark's metrics: messages sent, the fan-out of
// deliveries, the results of push notifications and the duration of syncs and searches.
package meter

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
)

// scope names lark's meter.
const scope = "github.com/luminyra/lark"

// Metrics records lark's metrics. A nil *Metrics records nothing.
type Metrics struct {
	sent       metric.Int64Counter
	fanout     metric.Int64Histogram
	deliveries metric.Int64Counter
	push       metric.Int64Counter
	skipped    metric.Int64Counter
	sync       metric.Float64Histogram
	search     metric.Float64Histogram
}

// New registers the instruments with mp, nil for none.
func New(mp metric.MeterProvider) *Metrics {
	if mp == nil {
		mp = noop.NewMeterProvider()
	}
	meter := mp.Meter(scope)
	m := &Metrics{}
	m.sent, _ = meter.Int64Counter("lark.messages.sent",
		metric.WithDescription("Messages that users sent, by kind and transport; duplicates of a client message ID are not counted."))
	m.fanout, _ = meter.Int64Histogram("lark.delivery.fanout",
		metric.WithDescription("Users that one delivery addressed, by frame type."),
		metric.WithExplicitBucketBoundaries(1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 5000))
	m.deliveries, _ = meter.Int64Counter("lark.delivery.frames",
		metric.WithDescription("Deliveries handed to the moor router, by frame type and result."))
	m.push, _ = meter.Int64Counter("lark.push.results",
		metric.WithDescription("Push notifications sent, by provider and status: sent, unregistered, retryable or failed."))
	m.skipped, _ = meter.Int64Counter("lark.push.skipped",
		metric.WithDescription("Recipients of a message who got no push notification, by reason: online, muted, machine, no_targets or stale."))
	m.sync, _ = meter.Float64Histogram("lark.sync.duration", metric.WithUnit("s"),
		metric.WithDescription("Duration of syncs by transport and result."),
		metric.WithExplicitBucketBoundaries(0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5))
	m.search, _ = meter.Float64Histogram("lark.search.duration", metric.WithUnit("s"),
		metric.WithDescription("Duration of message searches by transport and result."),
		metric.WithExplicitBucketBoundaries(0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5))
	return m
}

// Sent counts a message that a user sent.
func (m *Metrics) Sent(ctx context.Context, kind, transport string) {
	if m == nil {
		return
	}
	m.sent.Add(ctx, 1, metric.WithAttributes(attribute.String("kind", kind), attribute.String("transport", transport)))
}

// Fanout records a delivery to users of a frame type, and whether the
// router took it.
func (m *Metrics) Fanout(ctx context.Context, frame string, users int, err error) {
	if m == nil {
		return
	}
	result := "ok"
	if err != nil {
		result = "error"
	}
	m.fanout.Record(ctx, int64(users), metric.WithAttributes(attribute.String("frame", frame)))
	m.deliveries.Add(ctx, 1, metric.WithAttributes(attribute.String("frame", frame), attribute.String("result", result)))
}

// Push counts push notifications by provider and status.
func (m *Metrics) Push(ctx context.Context, provider, status string, n int) {
	if m == nil || n == 0 {
		return
	}
	m.push.Add(ctx, int64(n), metric.WithAttributes(attribute.String("provider", provider), attribute.String("status", status)))
}

// Skipped counts recipients who got no push notification.
func (m *Metrics) Skipped(ctx context.Context, reason string, n int) {
	if m == nil || n == 0 {
		return
	}
	m.skipped.Add(ctx, int64(n), metric.WithAttributes(attribute.String("reason", reason)))
}

// Sync records the duration of a sync.
func (m *Metrics) Sync(ctx context.Context, transport string, d time.Duration, err error) {
	if m != nil {
		duration(ctx, m.sync, transport, d, err)
	}
}

// Search records the duration of a search.
func (m *Metrics) Search(ctx context.Context, transport string, d time.Duration, err error) {
	if m != nil {
		duration(ctx, m.search, transport, d, err)
	}
}

func duration(ctx context.Context, h metric.Float64Histogram, transport string, d time.Duration, err error) {
	result := "ok"
	if err != nil {
		result = "error"
	}
	h.Record(ctx, d.Seconds(), metric.WithAttributes(attribute.String("transport", transport), attribute.String("result", result)))
}
