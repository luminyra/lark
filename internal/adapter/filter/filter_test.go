package filter

import (
	"errors"
	"strings"
	"testing"

	"github.com/luminyra/comb"
	"github.com/luminyra/lark/internal/application/settings"
	"github.com/luminyra/lark/internal/domain/chat"
)

func TestFilter(t *testing.T) {
	list, err := comb.Parse(strings.NewReader("heck\n"), "rude")
	if err != nil {
		t.Fatal(err)
	}
	m, err := comb.New(list, comb.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := (Filter{Words: m, Mode: settings.Mask}).Check("oh heck"); got != "oh ****" {
		t.Errorf("mask: %q", got)
	}
	if _, err := (Filter{Words: m, Mode: settings.Reject}).Check("oh heck"); !errors.Is(err, chat.ErrRejected) {
		t.Errorf("reject: %v", err)
	}
	if got, err := (Filter{Words: m, Mode: settings.Reject}).Check("fine"); err != nil || got != "fine" {
		t.Errorf("reject a clean text: %q, %v", got, err)
	}
	if got, _ := (Filter{Words: m, Mode: settings.Off}).Check("heck"); got != "heck" {
		t.Errorf("off: %q", got)
	}
	if _, err := (Unusable{}).Check("fine"); !errors.Is(err, chat.ErrAppUnusable) {
		t.Errorf("unusable: %v", err)
	}
}
