package lark

import (
	"context"
	"log/slog"
	"sync"

	"github.com/luminyra/lark/internal/application/chats"
)

// userLimits are the limits of the configuration, for the apps that set none
// of their own.
func userLimits(cfg Config) chats.UserLimits {
	l := cfg.Limits
	return chats.UserLimits{
		Send: chats.Rate{Max: l.SendRate, Window: l.SendWindow}, Typing: chats.Rate{Max: l.TypingRate, Window: l.TypingWindow},
		Search: chats.Rate{Max: l.SearchRate, Window: l.SearchWindow}, Report: chats.Rate{Max: l.ReportRate, Window: l.ReportWindow},
		Uploads:     chats.UploadQuota{Uploads: cfg.Uploads.DailyCount, Bytes: cfg.Uploads.DailyBytes},
		MaxMentions: cfg.Messages.MaxMentions,
	}
}

// maxRates bounds the limiters that a rateLimits keeps.
const maxRates = 256

// rateLimits implements chats.RateLimiter with a limiter for each rate that it
// was asked with. Those of one window count in the same counters, so that
// another Max holds at once for what users did before.
type rateLimits struct {
	open   func(chats.Rate) (chats.Limiter, error)
	logger *slog.Logger

	mu sync.RWMutex
	by map[chats.Rate]chats.Limiter
}

// AllowAt implements chats.RateLimiter.
func (l *rateLimits) AllowAt(ctx context.Context, key string, r chats.Rate) bool {
	l.mu.RLock()
	limiter := l.by[r]
	l.mu.RUnlock()
	if limiter == nil {
		var err error
		if limiter, err = l.add(r); err != nil {
			// Rates are checked before they are in use.
			l.logger.ErrorContext(ctx, "a rate cannot be used; calls are not limited", slog.Any("error", err))
			return true
		}
	}
	return limiter.Allow(ctx, key)
}

func (l *rateLimits) add(r chats.Rate) (chats.Limiter, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if limiter := l.by[r]; limiter != nil {
		return limiter, nil
	}
	limiter, err := l.open(r)
	if err != nil {
		return nil, err
	}
	// Rates that no app has any more go, with what replicas do not share.
	if l.by == nil || len(l.by) >= maxRates {
		l.by = map[chats.Rate]chats.Limiter{}
	}
	l.by[r] = limiter
	return limiter, nil
}
