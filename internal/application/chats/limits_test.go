package chats

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

func TestLimitRules(t *testing.T) {
	usual := UserLimits{
		Send: Rate{20, 10 * time.Second}, Typing: Rate{30, 10 * time.Second}, Search: Rate{30, 10 * time.Second}, Report: Rate{10, time.Minute},
		Uploads: UploadQuota{Uploads: 300, Bytes: 1 << 30}, MaxMentions: 50,
	}
	if got := (LimitRules{}).over(usual); got != usual {
		t.Errorf("an app that sets none has %+v", got)
	}
	want := usual
	want.Send, want.Report, want.Uploads.Bytes, want.MaxMentions = Rate{5, time.Minute}, Rate{}, 0, 3
	if got := (LimitRules{Send: new(want.Send), Report: new(Rate{}), DailyBytes: new(int64(0)), MaxMentions: new(3)}).over(usual); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

type asked struct {
	allow bool
	rates map[string]Rate
}

func (a *asked) AllowAt(_ context.Context, key string, r Rate) bool {
	a.rates[key] = r
	return a.allow
}

type appsByID map[string]App

func (a appsByID) App(id string) App { return a[id] }
func (a appsByID) IDs() []string     { return nil }

// Each call is counted at the rate that its caller's app has at the time.
func TestRateLimitByApp(t *testing.T) {
	own, usual := Rate{3, time.Minute}, Rate{20, 10 * time.Second}
	apps := appsByID{"own": {Limits: LimitRules{Send: &own}}, "free": {Limits: LimitRules{Send: &Rate{}}}}
	s := &Service{o: Options{Apps: apps, Defaults: UserLimits{Send: usual}}}
	l := &asked{rates: map[string]Rate{}}
	cmd := writ.NewCommand("t.Hide", echo[Hide](), s.rateLimit(l, func(u UserLimits) Rate { return u.Send }))
	hide := func(app string) error {
		_, err := cmd.Handle(t.Context(), Hide{App: app, User: "ada"})
		return err
	}
	for app, want := range map[string]error{"own": chat.ErrRateLimited, "other": chat.ErrRateLimited, "free": nil} {
		if err := hide(app); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", app, err, want)
		}
	}
	if l.rates["own:ada"] != own || l.rates["other:ada"] != usual || len(l.rates) != 2 {
		t.Errorf("asked with %v", l.rates)
	}
	own.Max = 9
	apps["own"] = App{Limits: LimitRules{Send: &own}}
	l.allow = true
	if err := hide("own"); err != nil || l.rates["own:ada"].Max != 9 {
		t.Errorf("after a change: %v, %v", err, l.rates)
	}
	if s.rateLimit(nil, nil) != nil {
		t.Error("a nil limiter adds a layer")
	}
}
