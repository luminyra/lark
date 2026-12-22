package words

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/lark/internal/domain/chat"
)

func TestParse(t *testing.T) {
	for text, want := range map[string][][]string{
		"Deployment":        {{"deployment"}},
		"the  QUERIES, now": {{"the"}, {"query"}, {"now"}},
		"tea tea Tea":       {{"tea"}},
		"数":                 {{"数"}},
		"数据库":               {{"数据", "据库"}},
		"数据 库":              {{"数据"}, {"库"}},
		"数据v2版本":            {{"数据"}, {"v2"}, {"版本"}},
		"ＡＢＣ café":          {{"abc"}, {"cafe"}},
		"東京、大阪":             {{"東京"}, {"大阪"}},
	} {
		q, err := Parse(text)
		if err != nil || !slices.EqualFunc(q.Phrases(), want, slices.Equal[[]string]) {
			t.Errorf("Parse(%q) = %v, %v; want %v", text, q.Phrases(), err, want)
		}
	}
	for name, text := range map[string]string{
		"empty": "", "punctuation": "?! 😀", "NUL": "a\x00b", "not UTF-8": "a\xff", "too long": strings.Repeat("数", MaxQuery+1),
	} {
		if _, err := Parse(text); !errors.Is(err, chat.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Parse(strings.Repeat("数", MaxQuery)); err != nil {
		t.Errorf("the longest query: %v", err)
	}
}

func TestTerms(t *testing.T) {
	terms := Terms(chat.Content{Attachment: &chat.Attachment{Caption: "数据", Name: "库 plan.pdf"}})
	if !slices.Equal(terms["数"], []int{1}) || !slices.Equal(terms["数据"], []int{1}) || !slices.Equal(terms["据"], []int{2}) {
		t.Errorf("caption %v", terms)
	}
	// The gap keeps the end of the caption from the start of the name.
	if p := terms["库"]; len(p) != 1 || p[0] <= 3 {
		t.Errorf("name %v", terms)
	}
	if !slices.Equal(terms["plan"], []int{terms["库"][0] + 1}) {
		t.Errorf("name %v", terms)
	}
	if got := Terms(chat.Content{Custom: &chat.CustomContent{FallbackText: "poll", Data: []byte("secret")}}); len(got) != 1 || got["poll"] == nil {
		t.Errorf("custom %v", got)
	}

	// What is past 64 KiB or the last position is left out, and no
	// character is split.
	long := Terms(chat.Content{Text: "x" + strings.Repeat("数", 40000) + " end"})
	if long["end"] != nil || long["数"] == nil || long["\ufffd"] != nil || slices.Max(long["数"]) > maxPosition {
		t.Errorf("a long text: %d terms, last at %d", len(long), slices.Max(long["数"]))
	}
	if cut("数据", 4) != "数" || cut("ab", 2) != "ab" || cut("数", 0) != "" {
		t.Error("cut")
	}
	many := Terms(chat.Content{Text: strings.Repeat("a ", 20000) + "end"})
	if many["end"] != nil || len(many["a"]) != maxPosition {
		t.Errorf("many words: %d", len(many["a"]))
	}
}

func TestHighlights(t *testing.T) {
	type at struct {
		field      chat.SearchField
		start, end int
	}
	for _, c := range []struct {
		query   string
		content chat.Content
		want    []at
	}{
		{"queries", chat.Content{Text: "Slow query, slower queries"}, []at{{chat.FieldText, 5, 10}, {chat.FieldText, 19, 26}}},
		{"数据库", chat.Content{Text: "看数据库，数据的库"}, []at{{chat.FieldText, 1, 4}}},
		// Two adjacent words are one range, and an emoji is two units.
		{"数据 库存", chat.Content{Text: "😀数据库存"}, []at{{chat.FieldText, 2, 6}}},
		{"据", chat.Content{Text: "数据"}, []at{{chat.FieldText, 1, 2}}},
		{"plan", chat.Content{Attachment: &chat.Attachment{Caption: "the plan", Name: "plan.pdf"}}, []at{{chat.FieldCaption, 4, 8}, {chat.FieldFileName, 0, 4}}},
		{"poll", chat.Content{Custom: &chat.CustomContent{FallbackText: "a poll"}}, []at{{chat.FieldFallbackText, 2, 6}}},
		{"nothing", chat.Content{Text: "tea"}, nil},
	} {
		q, err := Parse(c.query)
		if err != nil {
			t.Fatal(err)
		}
		var got []at
		for _, h := range q.Highlights(c.content) {
			got = append(got, at{h.Field, h.Start, h.End})
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q in %+v: %v, want %v", c.query, c.content, got, c.want)
		}
	}
}
