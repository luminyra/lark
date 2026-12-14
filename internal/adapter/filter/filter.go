// Package filter checks the texts of messages against word lists with
// comb, masking or rejecting the words it finds.
package filter

import (
	"github.com/luminyra/comb"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// Mode is what the filter does with a text that holds a listed word.
type Mode string

const (
	// Mask replaces each listed word with asterisks.
	Mask Mode = "mask"
	// Reject refuses the message with LARK_CONTENT_REJECTED.
	Reject Mode = "reject"
	// Off checks nothing.
	Off Mode = "off"
)

// Filter implements chats.Filter with the current matcher of a comb.Live,
// whose word list may be reloaded while it runs.
type Filter struct {
	Live *comb.Live
	Mode Mode
}

var _ chats.Filter = Filter{}

func (f Filter) Check(text string) (string, error) {
	m := f.Live.Matcher()
	if m == nil || f.Mode == Off {
		return text, nil
	}
	if f.Mode == Reject {
		if m.Contains(text) {
			return "", chat.ErrRejected
		}
		return text, nil
	}
	return m.Mask(text, '*'), nil
}
