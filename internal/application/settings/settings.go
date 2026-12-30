// Package settings is the use cases of what operators set up through the
// operators' API: which apps of ward lark serves and by which rules, the keys
// of their backends, their push services and their word lists. All of it is in the
// database, and a change holds for every replica within about a second; package
// live keeps what the rest of lark works with.
//
// The secrets among them are sealed before they are stored. They can be used
// and replaced, but not read back: what is shown of one is its hint.
package settings

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/lark/internal/application/audit"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/writ"
)

// App is an app of ward that lark serves.
type App struct {
	// ID is the app's ID at ward, the aud of its access tokens.
	ID string
	// Enabled says that its backends and users may call. What lark keeps of
	// one that is off stays, and goes with its users.
	Enabled bool
	chats.Rules
	// WardKey is one of the app's secret keys at ward, sealed, with which
	// lark reads push tokens and asks who was deleted, and WardKeyHint its
	// end.
	WardKey, WardKeyHint string
	// Revision is that of all settings when the app was changed last.
	Revision               int64
	CreateTime, UpdateTime time.Time
	// Problem, when not nil, is why the Rules cannot be used as they are
	// stored. The rest of the app is as it says.
	Problem error
}

// Key is a key of an app's backends.
type Key struct {
	ID, App, Name string
	// Digest is the SHA-256 of the key, in hex, and Hint its end.
	Digest, Hint string
	CreateTime   time.Time
	CreatedBy    string
}

// Push is with which push services the notifications of an app are sent.
type Push struct {
	App     string
	Enabled bool
	stored.Values
	Revision   int64
	UpdateTime time.Time
	// Problem, when not nil, is why it cannot be read.
	Problem error
}

// Binding is what the secrets of p are sealed with, so that they open nowhere
// else.
func (p Push) Binding() string {
	return stored.Binding("push", p.App, strconv.FormatInt(p.Revision, 10))
}

// Mode is what happens to a text that holds a listed word.
type Mode string

// The modes.
const (
	Off    Mode = "off"
	Mask   Mode = "mask"
	Reject Mode = "reject"
)

// Validate checks that m is one of the modes.
func (m Mode) Validate() error {
	if m != Off && m != Mask && m != Reject {
		return invalid("mode", "must be off, mask or reject")
	}
	return nil
}

// Filter is the words that an app's texts are checked against.
type Filter struct {
	App  string
	Mode Mode
	// Words is a word list in the text format of comb, and Digest tells it from
	// another one.
	Words, Digest string
	Revision      int64
	UpdateTime    time.Time
}

// ErrUnreadable marks settings that the database has in a form that this
// version of lark cannot use, such as after a change by hand.
var ErrUnreadable = errors.New("the stored settings cannot be used")

// Everything is all that lark works with. What cannot be used is there, with
// its Problem.
type Everything struct {
	Apps    []App
	Keys    []Key
	Push    []Push
	Filters []Filter
}

// Store keeps the settings. All of its writes happen in a transaction that
// called Touch first.
type Store interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
	// Touch counts up the revision of all settings and returns it, and keeps
	// others from changing any until the transaction of ctx ends.
	Touch(ctx context.Context) (int64, error)
	// Revision returns the revision of all settings.
	Revision(ctx context.Context) (int64, error)
	// Everything returns all settings as of one moment. The words of a filter
	// whose digest is the one that known has of the app are left out.
	Everything(ctx context.Context, known map[string]string) (Everything, error)

	// Apps lists the apps by ID.
	Apps(ctx context.Context) ([]App, error)
	// App returns an app, or chat.ErrAppNotFound.
	App(ctx context.Context, id string) (App, error)
	AddApp(ctx context.Context, a App) error
	SaveApp(ctx context.Context, a App) error
	// DeleteApp deletes an app with its keys, push settings and filter.
	DeleteApp(ctx context.Context, id string) error
	// Hold is App, and keeps others from beginning anything in the app until the
	// transaction ends.
	Hold(ctx context.Context, id string) (App, error)
	// AppUsed reports whether anything of the app's users is kept.
	AppUsed(ctx context.Context, id string) (bool, error)
	// EmptyApp deletes up to limit rows of what is kept of an app that
	// DeleteApp deleted, and returns how many it did.
	EmptyApp(ctx context.Context, id string, limit int) (int, error)

	// Keys lists the keys of an app, the oldest first.
	Keys(ctx context.Context, app string) ([]Key, error)
	AddKey(ctx context.Context, k Key) error
	// DeleteKey deletes a key and returns it, or chat.ErrKeyNotFound.
	DeleteKey(ctx context.Context, app, id string) (Key, error)

	// Push returns the push settings of an app, or chat.ErrPushNotFound.
	// PutPush stores some in the place of any before.
	Push(ctx context.Context, app string) (Push, error)
	PutPush(ctx context.Context, p Push) error
	DeletePush(ctx context.Context, app string) error

	// Filter returns the filter of an app, or chat.ErrAppNotFound. PutFilter
	// stores one in the place of any before.
	Filter(ctx context.Context, app string) (Filter, error)
	PutFilter(ctx context.Context, f Filter) error
}

// Ward is what the use cases ask of ward, as *apps.Directory of ward's SDK.
type Ward interface {
	Profiles(ctx context.Context, ids ...string) map[string]ward.AppProfile
	Has(ctx context.Context, id string) (bool, error)
	CheckKey(ctx context.Context, id, key string) (bool, error)
}

// Providers knows what the settings of the push services mean.
type Providers interface {
	// Shape says which settings there are, and which are secrets.
	Shape() stored.Shape
	// SentTo names the settings that say to which server a secret is sent.
	SentTo(secret string) []string
	// Check reports what is wrong with values, secrets among them, as an error
	// matching chat.ErrInvalid that shows no value.
	Check(values map[string]string) error
}

// Service is the use cases.
type Service struct {
	Store     Store
	Secrets   stored.Sealer
	Providers Providers
	Ward      Ward
	// ConsoleApp is the app that operators sign in to, which cannot be one of
	// those that lark serves: its backend could make its users operators.
	ConsoleApp string
	// Changed, when set, is called after each committed change.
	Changed func(ctx context.Context)
	Audit   audit.Recorder
	// Layers are the outermost layers of every use case, and Commit runs each
	// in a transaction. Nil runs it in one of the Store.
	Layers []writ.Layer
	Commit writ.Layer
	// Now is the clock. Nil means time.Now.
	Now func() time.Time

	once sync.Once
	uc   useCases
}

type useCases struct {
	createApp  writ.Command[CreateApp, App]
	updateApp  writ.Command[UpdateApp, App]
	setWardKey writ.Command[SetWardKey, App]
	deleteApp  writ.Command[DeleteApp, struct{}]
	appGone    writ.Command[appGone, struct{}]
	createKey  writ.Command[CreateKey, NewKey]
	revokeKey  writ.Command[RevokeKey, struct{}]
	savePush   writ.Command[SavePush, Push]
	deletePush writ.Command[DeletePush, struct{}]
	saveFilter writ.Command[SaveFilter, Filter]
}

func (s *Service) useCases() *useCases {
	s.once.Do(func() {
		commit := s.Commit
		if commit == nil {
			commit = writ.Transaction(s.Store)
		}
		layers := append(slices.Clone(s.Layers), writ.Validate(), commit)
		s.uc = useCases{
			createApp:  writ.NewCommand("settings.CreateApp", createApp{s}, layers...),
			updateApp:  writ.NewCommand("settings.UpdateApp", updateApp{s}, layers...),
			setWardKey: writ.NewCommand("settings.SetWardKey", setWardKey{s}, layers...),
			deleteApp:  writ.NewCommand("settings.DeleteApp", deleteApp{s}, layers...),
			appGone:    writ.NewCommand("settings.AppGone", appGoneHandler{s}, layers...),
			createKey:  writ.NewCommand("settings.CreateKey", createKey{s}, layers...),
			revokeKey:  writ.NewCommand("settings.RevokeKey", revokeKey{s}, layers...),
			savePush:   writ.NewCommand("settings.SavePush", savePush{s}, layers...),
			deletePush: writ.NewCommand("settings.DeletePush", deletePush{s}, layers...),
			saveFilter: writ.NewCommand("settings.SaveFilter", saveFilter{s}, layers...),
		}
	})
	return &s.uc
}

// changed runs a command and, once it has committed, says so.
func changed[C, R any](ctx context.Context, s *Service, command writ.Command[C, R], c C) (R, error) {
	r, err := command.Handle(ctx, c)
	if err == nil && s.Changed != nil {
		s.Changed(ctx)
	}
	return r, err
}

func (s *Service) now() time.Time {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	return now().UTC().Truncate(time.Microsecond)
}

// The actions and the types of resources of the audit log.
const (
	actionCreateApp  = "app.create"
	actionUpdateApp  = "app.update"
	actionWardKey    = "app.ward_key"
	actionDeleteApp  = "app.delete"
	actionCreateKey  = "key.create"
	actionRevokeKey  = "key.revoke"
	actionSavePush   = "push.save"
	actionDeletePush = "push.delete"
	actionSaveFilter = "filter.save"

	ofApp, ofKey, ofPush, ofFilter = "app", "key", "push", "filter"
)

// record records what was changed, with the names of settings and none of their
// values.
func (s *Service) record(ctx context.Context, app, action, kind, id string, attrs map[string]any) error {
	if s.Audit == nil {
		return nil
	}
	_, err := s.Audit.Record(ctx, wake.Event{Stream: app, Action: action, Resource: wake.Resource{Type: kind, ID: id}, Outcome: wake.Success, Attrs: attrs})
	return err
}

// invalid is chat.Invalid with a message that goes on from the field's name.
func invalid(field, message string) error { return chat.Invalid(field, field+": "+message) }

// refused returns err as an operator is told of it, if it says what is wrong
// with a setting.
func refused(err error) error {
	if bad, ok := errors.AsType[*stored.Error](err); ok {
		return invalid(bad.Setting, bad.Message)
	}
	return err
}
