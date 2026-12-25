package chat

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestReports(t *testing.T) {
	for _, s := range []string{"spam", "self_harm", "b-2", strings.Repeat("a", 64)} {
		if !ValidReportKind(s) {
			t.Errorf("%q is refused", s)
		}
	}
	for _, s := range []string{"", "Spam", "a b", "é", strings.Repeat("a", 65)} {
		if ValidReportKind(s) {
			t.Errorf("%q is a kind", s)
		}
	}
	for reason, ok := range map[string]bool{"why": true, "": false, "\t ": false, strings.Repeat("é", 500): true, strings.Repeat("é", 501): false, "a\x00": false, "\xff": false} {
		if err := CheckReason(reason); (err == nil) != ok || err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("%.10q: %v", reason, err)
		}
	}
	for name, c := range map[string]struct {
		m  Message
		ok bool
	}{
		"another's": {Message{Kind: Text, SenderID: "bob"}, true}, "an anonymized user's": {Message{Kind: Image}, true},
		"one's own": {Message{Kind: Text, SenderID: "ada"}, false}, "recalled": {Message{Kind: Text, SenderID: "bob", Recalled: true}, false}, "an edit": {Message{Kind: Edit, SenderID: "bob"}, false},
	} {
		if err := c.m.CanReport("ada"); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	now := time.Now()
	for name, c := range map[string]struct {
		r  Report
		ok bool
	}{
		"open": {Report{Copied: true}, true}, "settled": {Report{Copied: true, SettledAt: now.Add(-time.Minute)}, true},
		"expired": {Report{Copied: true, SettledAt: now.Add(-time.Hour)}, false}, "deleted": {Report{SettledAt: now}, false},
	} {
		if c.r.Readable(time.Hour, now) != c.ok {
			t.Errorf("%s: %v", name, !c.ok)
		}
	}
}
