package settings

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

func TestCheckLimits(t *testing.T) {
	rate := func(most int, window time.Duration) *chats.Rate { return &chats.Rate{Max: most, Window: window} }
	for name, x := range map[string]struct {
		limits chats.LimitRules
		ok     bool
	}{
		"none":                 {chats.LimitRules{}, true},
		"the least":            {chats.LimitRules{Send: rate(1, time.Second), DailyUploads: new(int64(1)), DailyBytes: new(int64(1)), MaxMentions: new(1)}, true},
		"the most":             {chats.LimitRules{Report: rate(maxRate, maxWindow), DailyUploads: new(int64(maxRate)), DailyBytes: new(int64(maxDailyBytes)), MaxMentions: new(maxMentions)}, true},
		"no limits":            {chats.LimitRules{Typing: rate(0, 0), Search: rate(0, time.Minute), DailyUploads: new(int64(0)), DailyBytes: new(int64(0))}, true},
		"a negative rate":      {chats.LimitRules{Send: rate(-1, time.Second)}, false},
		"a huge rate":          {chats.LimitRules{Typing: rate(maxRate+1, time.Second)}, false},
		"a rate without time":  {chats.LimitRules{Search: rate(1, 0)}, false},
		"a long window":        {chats.LimitRules{Report: rate(1, maxWindow+time.Second)}, false},
		"a part of a second":   {chats.LimitRules{Send: rate(1, 1500*time.Millisecond)}, false},
		"negative uploads":     {chats.LimitRules{DailyUploads: new(int64(-1))}, false},
		"too many uploads":     {chats.LimitRules{DailyUploads: new(int64(maxRate + 1))}, false},
		"too many bytes":       {chats.LimitRules{DailyBytes: new(int64(maxDailyBytes + 1))}, false},
		"no mentions":          {chats.LimitRules{MaxMentions: new(0)}, false},
		"far too many to name": {chats.LimitRules{MaxMentions: new(maxMentions + 1)}, false},
	} {
		r := DefaultRules()
		r.Limits = x.limits
		if err := Check(r); x.ok && err != nil || !x.ok && !errors.Is(err, chat.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDifferingLimits(t *testing.T) {
	old, r := DefaultRules(), DefaultRules()
	old.Limits = chats.LimitRules{Send: &chats.Rate{Max: 5, Window: time.Minute}, DailyBytes: new(int64(9))}
	r.Limits = chats.LimitRules{Send: &chats.Rate{Max: 5, Window: time.Minute}, MaxMentions: new(3)}
	if got := differing(r, old); !slices.Equal(got, []string{"daily_upload_bytes", "max_mentions"}) {
		t.Errorf("got %v", got)
	}
}
