package settings

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk"
)

// ValidAppID reports whether id can be that of an app, which is a segment of
// the paths of the API.
func ValidAppID(id string) bool {
	return id != "" && len(id) <= 128 && utf8.ValidString(id) && !strings.ContainsFunc(id, func(r rune) bool { return r <= ' ' || r == '/' || r == 0x7f })
}

// CreateApp adds an app of ward to those that lark serves, with the default
// rules.
type CreateApp struct{ App string }

// Validate checks the ID.
func (c CreateApp) Validate() error {
	if !ValidAppID(c.App) {
		return invalid("app_id", "must be the app's ID at ward, without slashes or spaces")
	}
	return nil
}

type createApp struct{ s *Service }

func (h createApp) Handle(ctx context.Context, c CreateApp) (App, error) {
	revision, err := h.s.Store.Touch(ctx)
	if err != nil {
		return App{}, err
	}
	return h.s.AddApp(ctx, App{ID: c.App, Enabled: true, Rules: DefaultRules(), Revision: revision})
}

// AddApp stores a new app, in the transaction of ctx, which has touched the
// settings and set the app's Revision.
func (s *Service) AddApp(ctx context.Context, a App) (App, error) {
	if a.ID == s.ConsoleApp {
		return App{}, invalid("app_id", "is the app that operators sign in to, which lark cannot serve: its backend could make its users operators")
	}
	switch _, err := s.Store.App(ctx, a.ID); {
	case err == nil:
		return App{}, chat.ErrAppExists
	case !errors.Is(err, chat.ErrAppNotFound):
		return App{}, err
	}
	a.CreateTime = s.now()
	a.UpdateTime = a.CreateTime
	if err := s.Store.AddApp(ctx, a); err != nil {
		return App{}, err
	}
	return a, s.record(ctx, a.ID, actionCreateApp, ofApp, a.ID, nil)
}

// CreateApp adds an app, once ward says that it has it.
func (s *Service) CreateApp(ctx context.Context, c CreateApp) (App, error) {
	if err := c.Validate(); err != nil {
		return App{}, err
	}
	if s.Ward != nil && c.App != s.ConsoleApp {
		has, err := s.Ward.Has(ctx, c.App)
		if err != nil {
			return App{}, fmt.Errorf("%w: %w", chat.ErrWardUnavailable, err)
		}
		if !has {
			return App{}, invalid("app_id", "is of no app that ward has")
		}
	}
	return changed(ctx, s, s.useCases().createApp, c)
}

// UpdateApp replaces the rules of an app that was read at Revision, else it is
// chat.ErrSettingsChanged.
type UpdateApp struct {
	App      string
	Revision int64
	Enabled  bool
	chats.Rules
}

// Validate checks the rules.
func (c UpdateApp) Validate() error { return Check(c.Rules) }

type updateApp struct{ s *Service }

func (h updateApp) Handle(ctx context.Context, c UpdateApp) (App, error) {
	s := h.s
	a, revision, err := s.change(ctx, c.App)
	if err != nil {
		return App{}, err
	}
	if a.Revision != c.Revision {
		return App{}, chat.ErrSettingsChanged
	}
	fields := differing(c.Rules, a.Rules)
	if a.Enabled != c.Enabled {
		fields = append(fields, "enabled")
	}
	if len(fields) == 0 && a.Problem == nil {
		return a, nil
	}
	a.Enabled, a.Rules, a.Problem = c.Enabled, c.Rules, nil
	return s.saveApp(ctx, a, revision, actionUpdateApp, map[string]any{"fields": strings.Join(fields, ", "), "enabled": a.Enabled})
}

// change returns an app for a change of it or of what it has, with others kept
// from changing any settings until the transaction of ctx ends, and the revision
// that the change makes.
func (s *Service) change(ctx context.Context, id string) (App, int64, error) {
	revision, err := s.Store.Touch(ctx)
	if err != nil {
		return App{}, 0, err
	}
	a, err := s.Store.App(ctx, id)
	return a, revision, err
}

func (s *Service) saveApp(ctx context.Context, a App, revision int64, action string, attrs map[string]any) (App, error) {
	if a.Problem != nil {
		// Saving the row would write over what is there to be repaired.
		return App{}, invalid("app_id", "is of an app whose settings cannot be read; save them anew first")
	}
	a.Revision, a.UpdateTime = revision, s.now()
	if err := s.Store.SaveApp(ctx, a); err != nil {
		return App{}, err
	}
	return a, s.record(ctx, a.ID, action, ofApp, a.ID, attrs)
}

// UpdateApp replaces the rules of an app.
func (s *Service) UpdateApp(ctx context.Context, c UpdateApp) (App, error) {
	return changed(ctx, s, s.useCases().updateApp, c)
}

// SetWardKey sets the key with which lark reads the push tokens of the app's
// users from ward, and asks who of them was deleted, or removes it when Key is
// empty.
type SetWardKey struct{ App, Key string }

// Validate checks that it looks like a key of ward's.
func (c SetWardKey) Validate() error {
	if c.Key != "" && (!strings.HasPrefix(c.Key, "sk_") && !strings.HasPrefix(c.Key, "rk_") || len(c.Key) > 256 ||
		strings.ContainsFunc(c.Key, func(r rune) bool { return r <= ' ' || r > '~' })) {
		return invalid("key", "must be one of the app's secret keys at ward, which start with rk_ or sk_")
	}
	return nil
}

type setWardKey struct{ s *Service }

func (h setWardKey) Handle(ctx context.Context, c SetWardKey) (App, error) {
	a, revision, err := h.s.change(ctx, c.App)
	if err != nil {
		return App{}, err
	}
	if err := a.SealWardKey(h.s.Secrets, c.Key); err != nil {
		return App{}, err
	}
	return h.s.saveApp(ctx, a, revision, actionWardKey, map[string]any{"set": c.Key != ""})
}

const wardKey = "ward_key"

// WardKeyBinding is what the ward key of app is sealed with.
func WardKeyBinding(app string) string { return stored.Binding("ward", app) }

// SealWardKey sets the ward key of a, whose ID must be set.
func (a *App) SealWardKey(sealer stored.Sealer, key string) error {
	secrets := map[string]string{}
	if key != "" {
		secrets[wardKey] = key
	}
	v, err := stored.Seal(sealer, WardKeyBinding(a.ID), nil, secrets)
	a.WardKey, a.WardKeyHint = v.Sealed, v.Hints[wardKey]
	return err
}

// SealedWardKey is the ward key as values that are stored. It goes to ward
// alone, whose address is in lark's configuration, so that there is nothing
// else to bind it to.
func (a App) SealedWardKey() stored.Values { return stored.Values{Sealed: a.WardKey} }

// OpenWardKey returns the ward key, empty without one, or stored.ErrSealed.
func (a App) OpenWardKey(sealer stored.Sealer) (string, error) {
	values, err := a.SealedWardKey().Secrets(sealer, WardKeyBinding(a.ID))
	return values[wardKey], err
}

// SetWardKey sets the ward key of an app, once ward says that it is one of the
// app's: to the key of another app, every user would be deleted.
func (s *Service) SetWardKey(ctx context.Context, c SetWardKey) (App, error) {
	c.Key = strings.TrimSpace(c.Key)
	if err := c.Validate(); err != nil {
		return App{}, err
	}
	if _, err := s.Store.App(ctx, c.App); err != nil {
		return App{}, err
	}
	if c.Key != "" && s.Ward != nil {
		ok, err := s.Ward.CheckKey(ctx, c.App, c.Key)
		if err != nil {
			return App{}, fmt.Errorf("%w: %w", chat.ErrWardUnavailable, err)
		}
		if !ok {
			return App{}, invalid("key", "is not one that ward takes as a secret key of the app")
		}
	}
	return changed(ctx, s, s.useCases().setWardKey, c)
}

// DeleteApp deletes an app that has never been used, with its keys, push
// settings and word list. One that has is chat.ErrAppInUse: what lark keeps of its users
// must go when ward deletes them.
type DeleteApp struct{ App string }

type deleteApp struct{ s *Service }

func (h deleteApp) Handle(ctx context.Context, c DeleteApp) (struct{}, error) {
	if _, err := h.s.Store.Touch(ctx); err != nil {
		return struct{}{}, err
	}
	a, err := h.s.Store.Hold(ctx, c.App)
	if err != nil {
		return struct{}{}, err
	}
	used, err := h.s.Store.AppUsed(ctx, a.ID)
	if err != nil {
		return struct{}{}, err
	}
	if used {
		return struct{}{}, chat.ErrAppInUse
	}
	if err := h.s.Store.DeleteApp(ctx, a.ID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.record(ctx, a.ID, actionDeleteApp, ofApp, a.ID, nil)
}

// DeleteApp deletes an app that has never been used.
func (s *Service) DeleteApp(ctx context.Context, app string) error {
	_, err := changed(ctx, s, s.useCases().deleteApp, DeleteApp{App: app})
	return err
}

// appGone deletes an app that ward deleted, used or not, if lark serves it.
type appGone struct{ App string }

type appGoneHandler struct{ s *Service }

func (h appGoneHandler) Handle(ctx context.Context, c appGone) (struct{}, error) {
	if _, err := h.s.Store.Touch(ctx); err != nil {
		return struct{}{}, err
	}
	a, err := h.s.Store.Hold(ctx, c.App)
	if errors.Is(err, chat.ErrAppNotFound) {
		return struct{}{}, nil
	}
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Store.DeleteApp(ctx, a.ID); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.record(ctx, a.ID, actionDeleteApp, ofApp, a.ID, nil)
}

// AppGone deletes an app that ward deleted, and all that is kept of it: first
// the app with its keys and settings, after which nothing of it is served or
// begun, and then its conversations and the rest, batch rows at a time. A run
// that ends early leaves the rest to the next, which finds it also without the
// app. It tells nobody, as there is no backend left to tell.
func (s *Service) AppGone(ctx context.Context, app string, batch int) error {
	if !ValidAppID(app) || app == s.ConsoleApp {
		return nil
	}
	ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.SystemActor("ward")})
	if _, err := changed(ctx, s, s.useCases().appGone, appGone{App: app}); err != nil {
		return err
	}
	for {
		if n, err := s.Store.EmptyApp(ctx, app, batch); err != nil || n == 0 {
			return err
		}
	}
}

// Apps lists the apps by ID.
func (s *Service) Apps(ctx context.Context) ([]App, error) { return s.Store.Apps(ctx) }

// App returns an app, or chat.ErrAppNotFound.
func (s *Service) App(ctx context.Context, id string) (App, error) { return s.Store.App(ctx, id) }

// Profiles returns the names and icons of apps at ward, by ID.
func (s *Service) Profiles(ctx context.Context, ids ...string) map[string]ward.AppProfile {
	if s.Ward != nil {
		return s.Ward.Profiles(ctx, ids...)
	}
	out := map[string]ward.AppProfile{}
	for _, id := range ids {
		out[id] = ward.AppProfile{AppID: id, Name: id}
	}
	return out
}
