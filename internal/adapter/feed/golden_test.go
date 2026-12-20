package feed_test

import (
	"encoding/json"
	"maps"
	"os"
	"testing"

	"github.com/luminyra/lark/internal/adapter/feed"
	"github.com/luminyra/lark/internal/application/chats"
)

// TestGolden stages the event of each case and compares the messages with
// messages.golden.json: the subjects, keys, headers and bodies of lark's
// events, byte for byte, which must not change.
func TestGolden(t *testing.T) {
	data, err := os.ReadFile("testdata/messages.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var want []golden
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	var got []golden
	for _, c := range goldenCases() {
		pub := &capture{}
		f := feed.Feed{Publisher: pub, Prefix: c.Prefix, Content: c.Content}
		if c.Message != nil {
			err = f.Message(t.Context(), chats.MessageEvent{App: c.App, Type: c.Type, Message: *c.Message})
		} else {
			err = f.Conversation(t.Context(), chats.ConversationEvent{Conversation: *c.Conversation, Disbanded: c.Disbanded, Actor: c.Actor, Members: c.Members, At: c.At})
		}
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		for _, m := range pub.msgs {
			got = append(got, golden{Name: c.Name, Topic: m.Topic, Key: m.Key, Headers: m.Headers, Payload: string(m.Payload)})
		}
	}
	if len(got) != len(want) {
		t.Fatalf("staged %d messages, want %d", len(got), len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Name != w.Name || g.Topic != w.Topic || g.Key != w.Key || !maps.Equal(g.Headers, w.Headers) || g.Payload != w.Payload {
			t.Errorf("message %d:\n got %+v\nwant %+v", i, g, w)
		}
	}
}
