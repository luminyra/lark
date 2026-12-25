package settings

import (
	"context"
	"errors"
	"strings"

	"github.com/luminyra/comb"
	"github.com/luminyra/lark/internal/domain/chat"
)

// maxWords bounds a word list, in bytes.
const maxWords = 1 << 20

// Compile returns what finds the words of a list, and an error that says which
// line is wrong.
func Compile(words string) (*comb.Matcher, error) {
	list, err := comb.Parse(strings.NewReader(words), "")
	if err != nil {
		return nil, err
	}
	return comb.New(list, comb.Options{WholeWords: true})
}

// SaveFilter replaces the word list of an app.
type SaveFilter struct {
	App string
	// Revision is that of the filter when it was read, 0 for one that was never
	// saved. When it has changed, it is chat.ErrSettingsChanged.
	Revision int64
	Mode     Mode
	Words    string
}

// Validate checks the mode and compiles the words.
func (c SaveFilter) Validate() error {
	if err := c.Mode.Validate(); err != nil {
		return err
	}
	if len(c.Words) > maxWords || strings.ContainsRune(c.Words, 0) {
		return invalid("words", "must be text of at most 1 MiB")
	}
	m, err := Compile(c.Words)
	if err != nil {
		return invalid("words", strings.TrimPrefix(err.Error(), "comb: "))
	}
	if c.Mode != Off && m.Len() == 0 {
		return invalid("words", "must have a word when the filter is on")
	}
	return nil
}

type saveFilter struct{ s *Service }

func (h saveFilter) Handle(ctx context.Context, c SaveFilter) (Filter, error) {
	s := h.s
	_, revision, err := s.change(ctx, c.App)
	if err != nil {
		return Filter{}, err
	}
	now, err := s.filter(ctx, c.App)
	if err != nil {
		return Filter{}, err
	}
	if now.Revision != c.Revision {
		return Filter{}, chat.ErrSettingsChanged
	}
	var fields []string
	if now.Mode != c.Mode {
		fields = append(fields, "mode")
	}
	if now.Words != c.Words {
		fields = append(fields, "words")
	}
	if len(fields) == 0 {
		return now, nil
	}
	return s.PutFilter(ctx, Filter{App: c.App, Mode: c.Mode, Words: c.Words, Revision: revision}, fields)
}

// PutFilter stores a filter that was checked, in the transaction of ctx.
func (s *Service) PutFilter(ctx context.Context, f Filter, fields []string) (Filter, error) {
	f.UpdateTime = s.now()
	if err := s.Store.PutFilter(ctx, f); err != nil {
		return Filter{}, err
	}
	return f, s.record(ctx, f.App, actionSaveFilter, ofFilter, f.App, map[string]any{"fields": strings.Join(fields, ", "), "mode": string(f.Mode)})
}

func (s *Service) filter(ctx context.Context, app string) (Filter, error) {
	f, err := s.Store.Filter(ctx, app)
	if errors.Is(err, chat.ErrAppNotFound) {
		return Filter{App: app, Mode: Off}, nil
	}
	return f, err
}

// SaveFilter replaces the word list of an app.
func (s *Service) SaveFilter(ctx context.Context, c SaveFilter) (Filter, error) {
	return changed(ctx, s, s.useCases().saveFilter, c)
}

// Filter returns the word list of an app, with a Revision of 0 when none was
// ever saved.
func (s *Service) Filter(ctx context.Context, app string) (Filter, error) {
	if _, err := s.Store.App(ctx, app); err != nil {
		return Filter{}, err
	}
	return s.filter(ctx, app)
}
