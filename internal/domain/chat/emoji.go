package chat

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxEmojiBytes bounds an emoji. The longest that Unicode recommends takes
// 35 bytes.
const MaxEmojiBytes = 64

const (
	joiner        = '\u200d'     // zero width joiner
	variation     = '\ufe0f'     // variation selector-16: show as an emoji
	keycap        = '\u20e3'     // combining enclosing keycap
	firstTag      = '\U000e0020' // tags spell the region of a flag
	lastTag       = '\U000e007e'
	cancelTag     = '\U000e007f'
	firstModifier = '\U0001f3fb' // skin tones
	lastModifier  = '\U0001f3ff'
	firstRegional = '\U0001f1e6' // regional indicators, in pairs a flag
	lastRegional  = '\U0001f1ff'
)

// Emoji checks that s is one emoji and returns the form that Unicode calls
// fully qualified, so that the forms clients send for one emoji, with and
// without variation selectors, are the same reaction.
//
// It takes what the grammar possible_emoji of UTS #51, section 1.4.9,
// takes, of the characters that have the property Emoji, except a digit, #
// or * without a keycap: every emoji that Unicode recommends, and
// sequences of the same form that a device may show as several.
func Emoji(s string) (string, error) {
	bad := Invalid("emoji", "emoji must be one emoji")
	if len(s) > MaxEmojiBytes || !utf8.ValidString(s) {
		return "", bad
	}
	var b strings.Builder
	rest := []rune(s)
	for {
		var ok bool
		if rest, ok = emojiElement(rest, &b); !ok {
			return "", bad
		}
		if len(rest) == 0 {
			break
		}
		if rest[0] != joiner {
			return "", bad
		}
		b.WriteRune(joiner)
		rest = rest[1:]
	}
	if b.Len() > MaxEmojiBytes {
		return "", bad
	}
	return b.String(), nil
}

// emojiElement writes the element of a sequence that rs starts with, fully
// qualified, and returns what follows it.
func emojiElement(rs []rune, b *strings.Builder) ([]rune, bool) {
	if len(rs) == 0 || !unicode.Is(emojis, rs[0]) {
		return nil, false
	}
	base, rs := rs[0], rs[1:]
	b.WriteRune(base)
	within := func(lo, hi rune) bool { return len(rs) > 0 && rs[0] >= lo && rs[0] <= hi }
	take := func() { b.WriteRune(rs[0]); rs = rs[1:] }
	if base >= firstRegional && base <= lastRegional {
		if !within(firstRegional, lastRegional) {
			return nil, false
		}
		take()
		return rs, true
	}
	switch {
	case within(firstModifier, lastModifier):
		take()
		return rs, true
	case within(firstTag, lastTag):
		for within(firstTag, lastTag) {
			take()
		}
		if !within(cancelTag, cancelTag) {
			return nil, false
		}
		take()
		return rs, true
	}
	if within(variation, variation) {
		rs = rs[1:]
	}
	if base < utf8.RuneSelf {
		if !within(keycap, keycap) {
			return nil, false
		}
		b.WriteRune(variation)
		take()
		return rs, true
	}
	if !unicode.Is(emojiPresentations, base) {
		b.WriteRune(variation)
	}
	return rs, true
}
