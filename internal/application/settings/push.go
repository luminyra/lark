package settings

import (
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/luminyra/conf/stored"
	"github.com/luminyra/lark/internal/domain/chat"
)

// maxValues bounds the push settings of an app, in bytes.
const maxValues = 64 << 10

// SavePush replaces the push settings of an app, or sets them up.
type SavePush struct {
	App string
	// Revision is that of the settings when they were read, 0 when they are
	// not set up. When they have changed, it is chat.ErrSettingsChanged.
	Revision int64
	Enabled  bool
	stored.Change
}

// Validate checks the size of the settings.
func (c SavePush) Validate() error {
	size := 0
	for _, values := range []map[string]string{c.Plain, c.Secrets} {
		for name, value := range values {
			size += len(name) + len(value)
		}
	}
	if size > maxValues {
		return invalid("settings", "must be at most 64 KiB")
	}
	return nil
}

type savePush struct{ s *Service }

func (h savePush) Handle(ctx context.Context, c SavePush) (Push, error) {
	s := h.s
	_, revision, err := s.change(ctx, c.App)
	if err != nil {
		return Push{}, err
	}
	now, err := s.push(ctx, c.App)
	if err != nil {
		return Push{}, err
	}
	if now.Revision != c.Revision {
		return Push{}, chat.ErrSettingsChanged
	}
	// A secret does not follow a changed address: it has to be entered again,
	// so that nobody has lark send one that they cannot read to a server of
	// their own.
	next, err := c.Apply(now.Values, s.Secrets, now.Binding(), s.Providers.Shape(), s.Providers.SentTo)
	if err != nil {
		return Push{}, refused(err)
	}
	values := maps.Clone(next.Plain)
	maps.Copy(values, next.Secrets)
	if err := s.Providers.Check(values); err != nil {
		return Push{}, err
	}
	fields := next.Changed
	if now.Enabled != c.Enabled || now.Revision == 0 {
		fields = append(fields, "enabled")
	}
	if len(fields) == 0 && now.Problem == nil {
		return now, nil
	}
	return s.PutPush(ctx, Push{App: c.App, Enabled: c.Enabled, Revision: revision}, next.Plain, next.Secrets, fields)
}

// PutPush seals and stores push settings that were checked, in the transaction
// of ctx.
func (s *Service) PutPush(ctx context.Context, p Push, plain, secrets map[string]string, fields []string) (Push, error) {
	var err error
	if p.Values, err = stored.Seal(s.Secrets, p.Binding(), plain, secrets); err != nil {
		return Push{}, err
	}
	p.UpdateTime = s.now()
	if err := s.Store.PutPush(ctx, p); err != nil {
		return Push{}, err
	}
	return p, s.record(ctx, p.App, actionSavePush, ofPush, p.App, map[string]any{"fields": strings.Join(fields, ", "), "enabled": p.Enabled})
}

// push returns the push settings of an app, without a revision when they are
// not set up.
func (s *Service) push(ctx context.Context, app string) (Push, error) {
	p, err := s.Store.Push(ctx, app)
	if errors.Is(err, chat.ErrPushNotFound) {
		return Push{App: app}, nil
	}
	return p, err
}

// SavePush replaces the push settings of an app.
func (s *Service) SavePush(ctx context.Context, c SavePush) (Push, error) {
	return changed(ctx, s, s.useCases().savePush, c)
}

// DeletePush deletes the push settings of an app, whose notifications are
// dropped from then on.
type DeletePush struct{ App string }

type deletePush struct{ s *Service }

func (h deletePush) Handle(ctx context.Context, c DeletePush) (struct{}, error) {
	if _, _, err := h.s.change(ctx, c.App); err != nil {
		return struct{}{}, err
	}
	if _, err := h.s.Store.Push(ctx, c.App); err != nil {
		return struct{}{}, err
	}
	if err := h.s.Store.DeletePush(ctx, c.App); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.record(ctx, c.App, actionDeletePush, ofPush, c.App, nil)
}

// DeletePush deletes the push settings of an app.
func (s *Service) DeletePush(ctx context.Context, app string) error {
	_, err := changed(ctx, s, s.useCases().deletePush, DeletePush{App: app})
	return err
}

// Push returns the push settings of an app, with a Revision of 0 when they are
// not set up.
func (s *Service) Push(ctx context.Context, app string) (Push, error) {
	if _, err := s.Store.App(ctx, app); err != nil {
		return Push{}, err
	}
	return s.push(ctx, app)
}
