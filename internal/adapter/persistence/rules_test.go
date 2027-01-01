package persistence

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/application/settings"
)

// The limits that an app sets are kept apart from those that it does not, zero
// among them.
func TestLimitsAreKept(t *testing.T) {
	r := settings.DefaultRules()
	raw, err := encodedRules(r)
	if err != nil || strings.Contains(raw, "limits") {
		t.Fatalf("an app that sets none: %s, %v", raw, err)
	}
	r.Limits = chats.LimitRules{Send: &chats.Rate{Max: 5, Window: time.Minute}, Typing: &chats.Rate{}, DailyBytes: new(int64(0)), MaxMentions: new(3)}
	if raw, err = encodedRules(r); err != nil {
		t.Fatal(err)
	}
	var x rulesJSON
	if err := json.Unmarshal([]byte(raw), &x); err != nil {
		t.Fatal(err)
	}
	if got := x.rules(); !reflect.DeepEqual(got, r) {
		t.Errorf("%s was read as %+v", raw, got)
	}
}
