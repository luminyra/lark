// Package live keeps the settings of every app in memory, ready to work with.
// What serves reads nothing else: not the database, and not what an operator is
// changing.
//
// Each replica asks once a second whether the settings have changed, and then
// reads them all. When it cannot, it goes on with those that it has. An app, its
// push services or a word list that cannot be used goes on as it was before,
// while the others move on.
package live

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/lark/internal/adapter/delivery"
	"github.com/luminyra/lark/internal/adapter/filter"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/console"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/lark/internal/domain/chat"
)

// Source is where the settings are, as settings.Store.
type Source interface {
	Revision(ctx context.Context) (int64, error)
	Everything(ctx context.Context, known map[string]string) (settings.Everything, error)
}

// Config is what a Settings needs.
type Config struct {
	Source  Source
	Secrets stored.Sealer
	// Open returns what sends with the push services that values describe.
	Open func(values map[string]string) (delivery.Sender, error)
	// ConsoleApp is the app that operators sign in to, which is never served.
	ConsoleApp string
	Logger     *slog.Logger
}

// Settings are the settings in use. Its methods are safe for concurrent use.
type Settings struct {
	Config
	*stored.Follower[snapshot]
}

var (
	_ chats.Apps       = (*Settings)(nil)
	_ console.Apps     = (*Settings)(nil)
	_ delivery.Senders = (*Settings)(nil)
)

// snapshot is the settings as of a revision. It does not change.
type snapshot struct {
	apps map[string]*app
	on   []string // the IDs of those that are turned on.
	keys map[string]string
}

type app struct {
	settings.App
	// known says that the Rules can be used: they are as stored, or with a
	// Problem those from before.
	known bool
	use   chats.App
	// key is the secret key at ward, and keyErr why it cannot be opened.
	key    string
	keyErr error
	push   *push
	words  *words
}

// push is the push services of an app, turned on.
type push struct {
	settings.Push // the one that sender is of.

	sender delivery.Sender // nil when none can be used.
	// problem is why the stored one is not in use.
	problem error
}

type words struct {
	settings.Filter
	filter  chats.Filter
	problem error
}

// unserved is an app that lark does not serve, or not now. Its members may be
// taken away and its streams end, but nothing new gets through.
var unserved = chats.App{
	DirectAccess: chat.AccessRestricted, AdminAdditions: true, StrictMentions: true, HidePreviews: true,
	Filter: filter.Unusable{},
}

// New returns settings without an app. Call Refresh before anything is served,
// and Run while lark serves.
func New(cfg Config) *Settings {
	cfg.Logger = cmp.Or(cfg.Logger, slog.Default())
	s := &Settings{Config: cfg}
	s.Follower = &stored.Follower[snapshot]{Revision: cfg.Source.Revision, Logger: cfg.Logger, Load: s.load}
	return s
}

// now returns the settings in use, those of no app before they were loaded.
func (s *Settings) now() *snapshot {
	if now := s.Get(); now != nil {
		return now
	}
	return &snapshot{}
}

func (s *Settings) load(ctx context.Context, old *snapshot) (*snapshot, error) {
	if old == nil {
		old = &snapshot{}
	}
	known := map[string]string{}
	for id, a := range old.apps {
		if a.words != nil && a.words.problem == nil {
			known[id] = a.words.Digest
		}
	}
	all, err := s.Source.Everything(ctx, known)
	if err != nil {
		return nil, err
	}
	next := &snapshot{apps: map[string]*app{}, keys: map[string]string{}}
	for _, stored := range all.Apps {
		if stored.ID == s.ConsoleApp {
			s.Config.Logger.ErrorContext(ctx, "an app is not served: operators sign in to it, and its backend could make its users operators", slog.String("app", stored.ID))
			continue
		}
		next.apps[stored.ID] = s.app(ctx, stored, old.apps[stored.ID])
		if stored.Enabled {
			next.on = append(next.on, stored.ID)
		}
	}
	for _, k := range all.Keys {
		if next.apps[k.App] != nil {
			next.keys[k.Digest] = k.App
		}
	}
	for _, p := range all.Push {
		if a := next.apps[p.App]; a != nil && a.Enabled && p.Enabled {
			var before *push
			if o := old.apps[p.App]; o != nil {
				before = o.push
			}
			a.push = s.open(ctx, p, before)
		}
	}
	for _, f := range all.Filters {
		if a := next.apps[f.App]; a != nil {
			var before *words
			if o := old.apps[f.App]; o != nil {
				before = o.words
			}
			a.words = s.compile(ctx, f, before)
			if a.known {
				a.use.Filter = a.words.filter
			}
		}
	}
	s.Config.Logger.InfoContext(ctx, "settings in use", slog.Any("apps", next.on))
	return next, nil
}

// app returns an app to work with. One whose rules cannot be used goes on with
// those of before. Without any, it is not served until it is repaired: who may
// talk to whom is not known.
func (s *Settings) app(ctx context.Context, stored settings.App, before *app) *app {
	a := &app{App: stored, known: stored.Problem == nil}
	log := s.Config.Logger.With(slog.String("app", a.ID))
	if a.key, a.keyErr = a.OpenWardKey(s.Secrets); a.keyErr != nil {
		log.ErrorContext(ctx, "the app's key at ward cannot be opened; push tokens cannot be read", slog.Any("error", a.keyErr))
	}
	if a.Problem != nil {
		if before == nil || !before.known {
			log.ErrorContext(ctx, "the settings of an app cannot be used; it is not served", slog.Any("error", a.Problem))
			a.use = unserved
			return a
		}
		a.known, a.Rules = true, before.Rules
		log.ErrorContext(ctx, "the settings of an app cannot be used; those from before stay in use", slog.Any("error", a.Problem))
	}
	a.use.Rules = a.Rules
	return a
}

// open opens push services, or returns before if it is of the same settings, or
// if these cannot be used.
func (s *Settings) open(ctx context.Context, p settings.Push, before *push) *push {
	if before != nil && before.problem == nil && p.Problem == nil && before.Revision == p.Revision && before.Sealed == p.Sealed && maps.Equal(before.Plain, p.Plain) {
		return before
	}
	err := p.Problem
	var sender delivery.Sender
	if err == nil {
		var values map[string]string
		if values, err = p.Open(s.Secrets, p.Binding()); err == nil {
			sender, err = s.Open(values)
		}
	}
	if err == nil {
		return &push{Push: p, sender: sender}
	}
	log := s.Config.Logger.With(slog.String("app", p.App), slog.Any("error", err))
	if before != nil && before.sender != nil {
		log.ErrorContext(ctx, "push settings cannot be used; those from before stay in use")
		kept := *before
		kept.problem = err
		return &kept
	}
	log.ErrorContext(ctx, "push settings cannot be used; the app's notifications wait")
	return &push{Push: p, problem: err}
}

// compile makes the filter of a word list, or goes on with before when this one
// cannot be used. Without one, no text passes unchecked.
func (s *Settings) compile(ctx context.Context, f settings.Filter, before *words) *words {
	var of filter.Filter
	have := false
	if before != nil {
		of, have = before.filter.(filter.Filter)
	}
	next, err := filter.Filter{Mode: f.Mode, Words: of.Words}, f.Mode.Validate()
	if err == nil && (!have || before.Digest != f.Digest) {
		next.Words, err = settings.Compile(f.Words)
	}
	if err == nil {
		return &words{Filter: f, filter: next}
	}
	log := s.Config.Logger.With(slog.String("app", f.App), slog.Any("error", err))
	if have {
		log.ErrorContext(ctx, "the word list of an app cannot be used; the one from before stays in use")
		return &words{Filter: before.Filter, filter: of, problem: err}
	}
	log.ErrorContext(ctx, "the word list of an app cannot be used; its texts are refused")
	return &words{Filter: f, filter: filter.Unusable{}, problem: err}
}

// App implements chats.Apps.
func (s *Settings) App(id string) chats.App {
	if a := s.now().apps[id]; a != nil {
		return a.use
	}
	return unserved
}

// IDs implements chats.Apps.
func (s *Settings) IDs() []string {
	var out []string
	for id, a := range s.now().apps {
		if a.known {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// Has implements console.Apps.
func (s *Settings) Has(id string) bool { return s.now().apps[id] != nil }

// Serve returns nil when lark serves an app now, chat.ErrAppUnusable when it
// cannot, and chat.ErrAppNotFound when it does not.
func (s *Settings) Serve(id string) error {
	a := s.now().apps[id]
	switch {
	case a == nil || !a.Enabled:
		return chat.ErrAppNotFound
	case !a.known:
		return chat.ErrAppUnusable
	}
	return nil
}

// Key returns the app whose key has the digest.
func (s *Settings) Key(digest string) (app string, ok bool) {
	app, ok = s.now().keys[digest]
	return app, ok
}

// WardKey returns the secret key at ward of an app, empty for one that has
// none, or stored.ErrSealed.
func (s *Settings) WardKey(id string) (string, error) {
	if a := s.now().apps[id]; a != nil {
		return a.key, a.keyErr
	}
	return "", nil
}

// Sender implements delivery.Senders.
func (s *Settings) Sender(id string) (delivery.Sender, error) {
	a := s.now().apps[id]
	switch {
	case a == nil || a.push == nil:
		return nil, nil
	case a.push.sender == nil:
		return nil, a.push.problem
	case a.keyErr != nil:
		// The push tokens cannot be read.
		return nil, a.keyErr
	}
	return a.push.sender, nil
}

// PushWaits reports whether the notifications of an app wait for its push
// settings, or its key at ward, to be repaired.
func (s *Settings) PushWaits(id string) bool {
	_, err := s.Sender(id)
	return err != nil
}

// On lists the apps that are turned on.
func (s *Settings) On() []string { return slices.Clone(s.now().on) }

// InUse returns an app with the rules that are in use, which are those from
// before while the stored ones cannot be used. It is false when there are none.
func (s *Settings) InUse(id string) (settings.App, bool) {
	a := s.now().apps[id]
	if a == nil || !a.known {
		return settings.App{}, false
	}
	return a.App, true
}

// PushProblem says why the stored push settings of an app are not in use, and
// FilterProblem why its word list is not. They are nil for those in order.
func (s *Settings) PushProblem(id string) error {
	if a := s.now().apps[id]; a != nil && a.push != nil {
		return a.push.problem
	}
	return nil
}

// FilterProblem is described at PushProblem.
func (s *Settings) FilterProblem(id string) error {
	if a := s.now().apps[id]; a != nil && a.words != nil {
		return a.words.problem
	}
	return nil
}
