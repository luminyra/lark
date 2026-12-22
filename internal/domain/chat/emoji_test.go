package chat

import (
	"errors"
	"strings"
	"testing"
)

func TestEmoji(t *testing.T) {
	// The samples are lines of Unicode 17.0's emoji-test.txt: a fully
	// qualified emoji, and the other forms of it.
	for want, forms := range map[string][]string{
		"\U0001F44D":           {"\U0001F44D\uFE0F"}, // thumbs up
		"\u2764\uFE0F":         {"\u2764"},           // red heart
		"\U0001F44D\U0001F3FD": nil,                  // medium skin tone
		"\u261D\U0001F3FF":     nil,                  // a text character with a skin tone
		"\U0001F1E8\U0001F1F3": nil,                  // a flag
		"\U0001F3F4\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F": nil, // England
		"#\uFE0F\u20E3":                      {"#\u20E3"},                                                                                // keycap
		"\u2764\uFE0F\u200D\U0001F525":       {"\u2764\u200D\U0001F525"},                                                                 // heart on fire
		"\U0001F575\uFE0F\u200D\u2642\uFE0F": {"\U0001F575\u200D\u2642\uFE0F", "\U0001F575\uFE0F\u200D\u2642", "\U0001F575\u200D\u2642"}, // detective
		"\U0001F469\U0001F3FB\u200D\u2764\uFE0F\u200D\U0001F48B\u200D\U0001F468\U0001F3FB": {"\U0001F469\U0001F3FB\u200D\u2764\u200D\U0001F48B\u200D\U0001F468\U0001F3FB"}, // kiss
		"\U0001F3F4\u200D\u2620\uFE0F": {"\U0001F3F4\u200D\u2620"}, // pirate flag
	} {
		for _, form := range append(forms, want) {
			if got, err := Emoji(form); err != nil || got != want {
				t.Errorf("Emoji(%+q) = %+q, %v; want %+q", form, got, err, want)
			}
		}
	}
	for name, s := range map[string]string{
		"empty":               "",
		"text":                "ok",
		"a digit":             "1",
		"a digit as emoji":    "1\uFE0F",
		"two":                 "\U0001F44D\U0001F44D",
		"with a space":        "\U0001F44D ",
		"half a flag":         "\U0001F1E8",
		"flag and half":       "\U0001F1E8\U0001F1F3\U0001F1E8",
		"half a flag, joined": "\U0001F1E8\u200D\U0001F44D",
		"open tags":           "\U0001F3F4\U000E0067",
		"a joiner alone":      "\u200D",
		"ends joined":         "\U0001F44D\u200D",
		"a selector alone":    "\uFE0F",
		"two selectors":       "\u2764\uFE0F\uFE0F",
		"a letter":            "\u6570",
		"not UTF-8":           "\xf0\x9f",
		"too long":            strings.Repeat("\U0001F44D\u200D", 9) + "\U0001F44D",
		"too long, qualified": strings.Repeat("\u2764\u200D", 8) + "\u2764",
	} {
		if got, err := Emoji(s); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %+q, %v", name, got, err)
		}
	}
}
