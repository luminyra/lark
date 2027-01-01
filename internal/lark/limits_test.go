package lark

import (
	"log/slog"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/resil"
)

func TestRateLimits(t *testing.T) {
	store := resil.NewMemoryCounterStore()
	opened := 0
	l := &rateLimits{logger: slog.New(slog.DiscardHandler), open: func(r chats.Rate) (chats.Limiter, error) {
		opened++
		return resil.NewSharedLimiter(store, "send", resil.SharedLimiterConfig{Limit: r.Max, Window: r.Window})
	}}
	allowed := func(key string, r chats.Rate, calls int) (n int) {
		for range calls {
			if l.AllowAt(t.Context(), key, r) {
				n++
			}
		}
		return n
	}
	// Long windows, so that none ends while the test runs.
	two, five := chats.Rate{Max: 2, Window: 1000 * time.Hour}, chats.Rate{Max: 5, Window: 1000 * time.Hour}
	if n := allowed("a:ada", two, 4); n != 2 {
		t.Errorf("%d calls, want 2", n)
	}
	if n := allowed("b:ada", five, 9); n != 5 {
		t.Errorf("another app: %d calls, want 5", n)
	}
	// The two that were let through count.
	if n := allowed("a:ada", five, 9); n != 3 {
		t.Errorf("after the app raised its limit: %d more calls, want 3", n)
	}
	if opened != 2 {
		t.Errorf("%d limiters for 2 rates", opened)
	}
	for i := range 2 * maxRates {
		l.AllowAt(t.Context(), "c:ada", chats.Rate{Max: i + 10, Window: time.Second})
	}
	if len(l.by) > maxRates {
		t.Errorf("%d limiters are kept", len(l.by))
	}
	// A rate that no limiter takes limits nobody.
	if !l.AllowAt(t.Context(), "a:ada", chats.Rate{Max: 1, Window: -1}) {
		t.Error("refused")
	}
}

func TestUserLimits(t *testing.T) {
	cfg := Config{
		Limits:   Limits{SendRate: 20, SendWindow: 10 * time.Second, ReportRate: 10, ReportWindow: time.Minute},
		Uploads:  Uploads{DailyCount: 300, DailyBytes: 1 << 30},
		Messages: Messages{MaxMentions: 50},
	}
	want := chats.UserLimits{
		Send: chats.Rate{Max: 20, Window: 10 * time.Second}, Report: chats.Rate{Max: 10, Window: time.Minute},
		Uploads: chats.UploadQuota{Uploads: 300, Bytes: 1 << 30}, MaxMentions: 50,
	}
	if got := userLimits(cfg); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
