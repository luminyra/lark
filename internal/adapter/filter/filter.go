// Package filter checks texts against an app's word list with comb, masking
// or rejecting the words it finds.
package filter

import (
	"github.com/luminyra/comb"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/lark/internal/domain/chat"
)

// Filter implements chats.Filter.
type Filter struct {
	Words *comb.Matcher
	Mode  settings.Mode
}

// Unusable is the filter of an app whose word list cannot be read: no text
// passes unchecked.
type Unusable struct{}

var (
	_ chats.Filter = Filter{}
	_ chats.Filter = Unusable{}
)

// Check implements chats.Filter.
func (f Filter) Check(text string) (string, error) {
	switch {
	case f.Mode == settings.Mask:
		return f.Words.Mask(text, '*'), nil
	case f.Mode == settings.Reject && f.Words.Contains(text):
		return "", chat.ErrRejected
	}
	return text, nil
}

// Check implements chats.Filter.
func (Unusable) Check(string) (string, error) { return "", chat.ErrAppUnusable }
