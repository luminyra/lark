package chat

import (
	"errors"
	"maps"
	"strings"
	"testing"
)

func TestAttributeChecks(t *testing.T) {
	l := AttributeLimits{MaxCount: 2, MaxKeyBytes: 8, MaxValueBytes: 8}
	for name, c := range map[string]struct {
		set    map[string]string
		remove []string
	}{
		"nothing":        {},
		"empty key":      {set: map[string]string{"": "v"}},
		"long key":       {set: map[string]string{"abcdefghi": "v"}},
		"key character":  {set: map[string]string{"a b": "v"}},
		"empty value":    {set: map[string]string{"k": ""}},
		"long value":     {set: map[string]string{"k": "abcdefghi"}},
		"not UTF-8":      {set: map[string]string{"k": "\xff"}},
		"control":        {set: map[string]string{"k": "a\nb"}},
		"delete":         {set: map[string]string{"k": "a\x7f"}},
		"bad removal":    {remove: []string{"a/b"}},
		"set and remove": {set: map[string]string{"k": "v"}, remove: []string{"k"}},
	} {
		if _, _, err := l.ChangeAttributes(nil, c.set, c.remove); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := l.CheckAttributeKey("k", "agent.v2:x_y-z"[:8]); err != nil {
		t.Error(err)
	}
	if err := l.CheckAttributeValue("v", strings.Repeat("é", 4)); err != nil {
		t.Error(err)
	}
}

func TestChangeAttributes(t *testing.T) {
	l := AttributeLimits{MaxCount: 2, MaxKeyBytes: 8, MaxValueBytes: 8}
	current := map[string]string{"a": "1"}
	next, changed, err := l.ChangeAttributes(current, map[string]string{"b": "2"}, nil)
	if err != nil || !changed || !maps.Equal(next, map[string]string{"a": "1", "b": "2"}) || len(current) != 1 {
		t.Fatalf("set: %v %v %v", next, changed, err)
	}
	if _, _, err := l.ChangeAttributes(next, map[string]string{"c": "3"}, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("too many: %v", err)
	}
	// Replacing within the limit, removing one to add another.
	if n, changed, err := l.ChangeAttributes(next, map[string]string{"c": "3"}, []string{"a"}); err != nil || !changed || !maps.Equal(n, map[string]string{"b": "2", "c": "3"}) {
		t.Errorf("swap: %v %v %v", n, changed, err)
	}
	if _, changed, err := l.ChangeAttributes(next, map[string]string{"a": "1"}, []string{"z"}); err != nil || changed {
		t.Errorf("no change: %v %v", changed, err)
	}
}

func TestCheckAttributes(t *testing.T) {
	l := AttributeLimits{MaxCount: 2, MaxKeyBytes: 8, MaxValueBytes: 8}
	for _, ok := range []map[string]string{nil, {"a": "1", "b": "2"}} {
		if err := l.CheckAttributes("attributes", ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range []map[string]string{{"a": "1", "b": "2", "c": "3"}, {"a b": "1"}, {"a": ""}} {
		if err := l.CheckAttributes("attributes", bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: %v", bad, err)
		}
	}
}
