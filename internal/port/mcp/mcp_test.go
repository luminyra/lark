package mcp

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/dock/httptools/httptoolstest"
	"github.com/luminyra/lark/internal/adapter/providers"
)

// TestEveryMethodHasATool fails for a new method until service says what it
// is as a tool, or why it is none.
func TestEveryMethodHasATool(t *testing.T) {
	s := service()
	tools, err := s.Tools()
	if err != nil {
		t.Fatal(err)
	}
	httptoolstest.Complete(t, s.Routes(), tools, s.Excluded())
	if _, err := New(http.NotFoundHandler(), func(next http.Handler) http.Handler { return next }, "test", slog.Default()); err != nil {
		t.Error(err)
	}
}

// TestPushSettings keeps the names that save_push lists those of the
// providers.
func TestPushSettings(t *testing.T) {
	p, err := providers.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	words := map[string]bool{}
	for w := range strings.FieldsFuncSeq(pushSettings, func(r rune) bool { return strings.ContainsRune(" \n,;:", r) }) {
		words[strings.TrimSuffix(w, ".")] = true
	}
	for w := range words {
		name := strings.TrimSuffix(w, "*")
		if service, rest, _ := strings.Cut(name, "."); rest == "" || !slices.Contains([]string{"apns", "fcm", "wns"}, service) {
			continue
		}
		if x, ok := p.Shape().Find(name); !ok || x.Secret == (name == w) {
			t.Errorf("%s is listed, and is not a setting or not such a one", w)
		}
	}
	listed := 0
	for s := range p.Shape().All() {
		name := s.Name
		if strings.HasPrefix(name, "apns_sandbox.") {
			continue // as apns has them
		}
		if s.Secret {
			name += "*"
		}
		if !words[name] {
			t.Errorf("%s is not listed", name)
		}
		listed++
	}
	if listed == 0 {
		t.Error("the providers have no settings")
	}
}
