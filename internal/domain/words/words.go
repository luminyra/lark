// Package words splits the texts of messages and the queries of searches
// into the same terms, with the tokenizer of github.com/luminyra/lore,
// which needs no dictionary for Chinese, Japanese and Korean, and finds
// where a query matches.
package words

import (
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/lore"
)

const (
	// MaxQuery is the longest query, in characters.
	MaxQuery = 200
	// maxBytes bounds what is indexed of a message, and maxPosition the
	// position of its last term. PostgreSQL holds at most 1 MiB of terms in a
	// tsvector, and no position above 16,383.
	maxBytes    = 64 << 10
	maxPosition = 16383
)

// Query is a parsed query: phrases that a message must all contain. A
// phrase is a word, a single CJK character, or the pairs of adjacent
// characters of a CJK run, at consecutive positions.
type Query struct{ phrases [][]string }

// Phrases returns the phrases of the query, each the terms that must stand
// at consecutive positions.
func (q Query) Phrases() [][]string { return q.phrases }

// Parse parses a query. It refuses one that is too long, or that has
// nothing to search for, such as one of punctuation alone.
func Parse(text string) (Query, error) {
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return Query{}, chat.Invalid("query", "query must be UTF-8")
	}
	if utf8.RuneCountInString(text) > MaxQuery {
		return Query{}, chat.Invalid("query", "query must be at most 200 characters")
	}
	var q Query
	tokens := lore.Tokenize(text)
	for i := 0; i < len(tokens); {
		var phrase []string
		if tokens[i].Kind == lore.Word {
			phrase = []string{tokens[i].Term}
			i++
		} else {
			phrase, i = run(tokens, i)
		}
		if !slices.ContainsFunc(q.phrases, func(p []string) bool { return slices.Equal(p, phrase) }) {
			q.phrases = append(q.phrases, phrase)
		}
	}
	if len(q.phrases) == 0 {
		return Query{}, chat.Invalid("query", "query must have a letter or a digit")
	}
	return q, nil
}

// run returns the phrase of the CJK run that starts at token i, and the
// token after it: the run's pairs, or its only character. In a run, each
// character's token starts where the one before it ends.
func run(tokens []lore.Token, i int) ([]string, int) {
	first, end := tokens[i].Term, tokens[i].Start
	var pairs []string
	for ; i < len(tokens); i++ {
		t := tokens[i]
		switch {
		case t.Kind == lore.Bigram:
			pairs = append(pairs, t.Term)
			continue
		case t.Kind == lore.Unigram && t.Start == end:
			end = t.End
			continue
		}
		break
	}
	if len(pairs) == 0 {
		return []string{first}, i
	}
	return pairs, i
}

// Terms returns the terms of a message's texts with their positions, in
// ascending order. The texts follow each other with a gap, so that no
// phrase matches across two of them. What lies past the first 64 KiB is
// left out.
func Terms(c chat.Content) map[string][]int {
	terms := map[string][]int{}
	base, room := 0, maxBytes
	for _, text := range c.SearchTexts() {
		s := cut(text.Text, room)
		room -= len(s)
		last := base
		for _, t := range lore.Tokenize(s) {
			last = base + t.Pos
			if last > maxPosition {
				return terms
			}
			terms[t.Term] = append(terms[t.Term], last)
		}
		base = last + 1
	}
	return terms
}

// cut returns the first n bytes of s, or a little less, without splitting a
// character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// Highlights returns where the query's phrases are in the texts of c, in
// the order of the fields and of their text. Ranges that touch are one.
func (q Query) Highlights(c chat.Content) []chat.Highlight {
	var out []chat.Highlight
	for _, text := range c.SearchTexts() {
		for _, s := range units(text.Text, q.spans(text.Text)) {
			out = append(out, chat.Highlight{Field: text.Field, Start: s.Start, End: s.End})
		}
	}
	return out
}

// spans returns the merged byte ranges of text where a phrase occurs.
func (q Query) spans(text string) []lore.Span {
	type at struct {
		pos  int
		term string
	}
	tokens := lore.Tokenize(text)
	ends := make(map[at]int, len(tokens))
	for _, t := range tokens {
		ends[at{t.Pos, t.Term}] = t.End
	}
	var spans []lore.Span
	for _, t := range tokens {
		for _, phrase := range q.phrases {
			if phrase[0] != t.Term {
				continue
			}
			end, ok := t.End, true
			for k := 1; ok && k < len(phrase); k++ {
				end, ok = ends[at{t.Pos + k, phrase[k]}]
			}
			if ok {
				spans = append(spans, lore.Span{Start: t.Start, End: end})
			}
		}
	}
	// Tokens come in the order of their start, so only the ends may cross.
	var merged []lore.Span
	for _, s := range spans {
		if n := len(merged); n > 0 && s.Start <= merged[n-1].End {
			merged[n-1].End = max(merged[n-1].End, s.End)
			continue
		}
		merged = append(merged, s)
	}
	return merged
}

// units converts sorted byte ranges of text to UTF-16 code units.
func units(text string, spans []lore.Span) []lore.Span {
	at, unit := 0, 0
	to := func(offset int) int {
		for _, r := range text[at:offset] {
			// A character of invalid UTF-8 reads as U+FFFD, one unit.
			unit += utf16.RuneLen(r)
		}
		at = offset
		return unit
	}
	for i, s := range spans {
		start := to(s.Start)
		spans[i] = lore.Span{Start: start, End: to(s.End)}
	}
	return spans
}
