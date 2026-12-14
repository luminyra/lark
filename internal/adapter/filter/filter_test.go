package filter

import (
	"errors"
	"strings"
	"testing"

	"github.com/luminyra/comb"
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
	live := &comb.Live{}
	if got, err := (Filter{Live: live, Mode: Mask}).Check("heck"); err != nil || got != "heck" {
		t.Errorf("without a matcher: %q, %v", got, err)
	}
	live.Store(m)
	if got, _ := (Filter{Live: live, Mode: Mask}).Check("oh heck"); got != "oh ****" {
		t.Errorf("mask: %q", got)
	}
	if _, err := (Filter{Live: live, Mode: Reject}).Check("oh heck"); !errors.Is(err, chat.ErrRejected) {
		t.Errorf("reject: %v", err)
	}
	if got, err := (Filter{Live: live, Mode: Reject}).Check("fine"); err != nil || got != "fine" {
		t.Errorf("reject a clean text: %q, %v", got, err)
	}
	if got, _ := (Filter{Live: live, Mode: Off}).Check("heck"); got != "heck" {
		t.Errorf("off: %q", got)
	}
}
