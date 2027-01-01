package chats

import (
	"context"
	"time"
)

// Rate is how many of something a user does per window. A Max of zero is no
// limit.
type Rate struct {
	Max    int
	Window time.Duration
}

// UserLimits bound what one user does, across replicas.
type UserLimits struct {
	// Send is for messages, edits, recalls, changes of reactions and starts of
	// streams, together.
	Send Rate
	// Typing is for typing notices, which are dropped beyond it.
	Typing Rate
	// Search is for searches, and Report for reports of messages.
	Search, Report Rate
	// Uploads are what they announce a day.
	Uploads UploadQuota
	// MaxMentions bounds the users that one message mentions, after repeats
	// are dropped.
	MaxMentions int
}

// LimitRules are the UserLimits that an app sets for itself. What is nil is as
// in lark's configuration, also when that changes.
type LimitRules struct {
	Send, Typing, Search, Report *Rate
	DailyUploads, DailyBytes     *int64
	MaxMentions                  *int
}

// over returns d with what r sets in its place.
func (r LimitRules) over(d UserLimits) UserLimits {
	return UserLimits{
		Send: either(r.Send, d.Send), Typing: either(r.Typing, d.Typing), Search: either(r.Search, d.Search), Report: either(r.Report, d.Report),
		Uploads:     UploadQuota{Uploads: either(r.DailyUploads, d.Uploads.Uploads), Bytes: either(r.DailyBytes, d.Uploads.Bytes)},
		MaxMentions: either(r.MaxMentions, d.MaxMentions),
	}
}

func either[T any](set *T, otherwise T) T {
	if set != nil {
		return *set
	}
	return otherwise
}

// UserLimits returns the limits of the app's users as they are now: its own,
// and lark's configuration where it sets none. It reads memory alone.
func (s *Service) UserLimits(app string) UserLimits { return s.app(app).Limits.over(s.o.Defaults) }

// allow counts a call of c with l against the rate, and reports whether it is
// within it.
func (s *Service) allow(ctx context.Context, l RateLimiter, c Caller, r Rate) bool {
	return l == nil || r.Max <= 0 || l.AllowAt(ctx, c.limitKey(), r)
}
