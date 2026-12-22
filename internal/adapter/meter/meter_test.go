package meter

import (
	"errors"
	"testing"
	"time"
)

func TestMetrics(t *testing.T) {
	ctx := t.Context()
	for _, m := range []*Metrics{nil, New(nil)} {
		m.Sent(ctx, "text", "http")
		m.Fanout(ctx, "message", 3, nil)
		m.Fanout(ctx, "message", 3, errors.New("x"))
		m.Push(ctx, "fcm", "sent", 1)
		m.Push(ctx, "fcm", "sent", 0)
		m.Skipped(ctx, "online", 1)
		m.Skipped(ctx, "online", 0)
		m.Sync(ctx, "http", time.Millisecond, nil)
		m.Sync(ctx, "http", time.Millisecond, errors.New("x"))
		m.Search(ctx, "http", time.Millisecond, nil)
		m.Search(ctx, "socket", time.Millisecond, errors.New("x"))
	}
}
