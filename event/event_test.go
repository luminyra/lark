package event_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/lark/event"
)

func TestMatches(t *testing.T) {
	for _, c := range []struct {
		t       event.Type
		pattern string
		want    bool
	}{
		{event.MessageCreated, "message.created", true},
		{event.MessageCreated, "message.*", true},
		{event.MessageRecalled, "message.*", true},
		{event.MembersAdded, "*", true},
		{event.MembersAdded, "message.*", false},
		{event.MessageCreated, "message", false},
		{event.MessageCreated, "", false},
	} {
		if got := c.t.Matches(c.pattern); got != c.want {
			t.Errorf("%s matches %q: %v", c.t, c.pattern, got)
		}
	}
	if !event.MessageEdited.MatchesAny(nil) {
		t.Error("no pattern takes every type")
	}
	if !event.MessageEdited.MatchesAny([]string{"members.*", "message.edited"}) || event.MessageEdited.MatchesAny([]string{"members.*"}) {
		t.Error("MatchesAny")
	}
	if len(event.Types) != 14 {
		t.Errorf("Types lists %d types", len(event.Types))
	}
}

func TestSubjects(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{event.Subject("", "app-1", event.MessageCreated), "lark.events.app-1.message.created"},
		{event.Subject("im.events", "app-1", event.MembersAdded), "im.events.app-1.members.added"},
		{event.Subjects("", "app-1"), "lark.events.app-1.>"},
		{event.Subjects("im.events", ""), "im.events.>"},
		{event.Subjects("", ""), "lark.events.>"},
	} {
		if c.got != c.want {
			t.Errorf("got %s, want %s", c.got, c.want)
		}
	}
}

// TestWire pins the body's field names and the decimal strings of int64s,
// which JavaScript reads without losing digits.
func TestWire(t *testing.T) {
	at := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)
	m := event.Message[event.MessageData]{ID: "not in the body", Type: event.MessageCreated, Timestamp: at, Data: event.MessageData{
		Conversation: event.Conversation{AppID: "app", ConversationID: 7340, ConversationType: event.Group, UserID: "ada"},
		Seq:          3, MessageID: 9007199254740993, SenderID: "ada", Kind: event.Text, ClientMsgID: "c1", CreateTime: at,
		Content: &event.Content{Text: "hi @bot"},
	}}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"message.created","timestamp":"2026-12-15T09:30:00Z","data":{"appId":"app","conversationId":"7340","conversationType":"group","userId":"ada","seq":"3","messageId":"9007199254740993","senderId":"ada","kind":"text","clientMsgId":"c1","createTime":"2026-12-15T09:30:00Z","content":{"text":"hi @bot"}}}`
	if string(body) != want {
		t.Fatalf("body\n got %s\nwant %s", body, want)
	}
	back, err := event.Decode[event.MessageData]("e1", body)
	if err != nil {
		t.Fatal(err)
	}
	if back.ID != "e1" || back.Data.MessageID != m.Data.MessageID || back.Data.Content.Text != "hi @bot" || back.Data.ConversationID != 7340 {
		t.Fatalf("decoded %+v", back)
	}
	// Mentions and the reply: absent above, so that receivers of v0.1.0
	// bodies see nothing new, and additive when set.
	m.Data.Mentions, m.Data.MentionAll, m.Data.ReplyToSeq = []string{"bot", "agent:7"}, true, 2
	body, err = json.Marshal(m.Data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(body), `"content":{"text":"hi @bot"},"mentions":["bot","agent:7"],"mentionAll":true,"replyToSeq":"2"}`) {
		t.Fatalf("mentions\n got %s", body)
	}
	var data event.MessageData
	if err := json.Unmarshal(body, &data); err != nil || data.ReplyToSeq != 2 || !data.Mentioned("anyone") {
		t.Fatalf("decoded %+v: %v", data, err)
	}
	data.MentionAll = false
	if !data.Mentioned("agent:7") || data.Mentioned("ada") {
		t.Error("Mentioned")
	}
	body, err = json.Marshal(event.MessageChangeData{ActorID: "ada", TargetSeq: 3, Time: at, Mentions: []string{"bot"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(body), `"time":"2026-12-15T09:30:00Z","mentions":["bot"]}`) {
		t.Fatalf("edit mentions\n got %s", body)
	}
	body, err = json.Marshal(event.ConversationData{AppID: "app", ConversationID: 1, ConversationType: event.Direct, ActorID: "ada", MemberIDs: []string{"ada", "bob"}, Time: at})
	if err != nil {
		t.Fatal(err)
	}
	want = `{"appId":"app","conversationId":"1","conversationType":"direct","actorId":"ada","memberIds":["ada","bob"],"time":"2026-12-15T09:30:00Z"}`
	if string(body) != want {
		t.Fatalf("conversation data\n got %s\nwant %s", body, want)
	}
	body, err = json.Marshal(event.ConversationData{AppID: "app", ConversationID: 1, ConversationType: event.Group, Seq: 4, MessageID: 5, Attributes: map[string]string{"agent": "helper"}, Time: at})
	if err != nil {
		t.Fatal(err)
	}
	want = `{"appId":"app","conversationId":"1","conversationType":"group","seq":"4","messageId":"5","actorId":"","attributes":{"agent":"helper"},"time":"2026-12-15T09:30:00Z"}`
	if string(body) != want {
		t.Fatalf("attributes data\n got %s\nwant %s", body, want)
	}
	body, err = json.Marshal(event.ReactionData{AppID: "app", ConversationID: 1, ConversationType: event.Group, Seq: 4, MessageID: 5, ActorID: "ada", TargetSeq: 3, Emoji: "👍", Count: 2, Time: at})
	if err != nil {
		t.Fatal(err)
	}
	want = `{"appId":"app","conversationId":"1","conversationType":"group","seq":"4","messageId":"5","actorId":"ada","targetSeq":"3","emoji":"👍","count":2,"time":"2026-12-15T09:30:00Z"}`
	if string(body) != want {
		t.Fatalf("reaction data\n got %s\nwant %s", body, want)
	}
	body, err = json.Marshal(event.ReportData{AppID: "app", ConversationID: 1, ConversationType: event.Direct, ReportID: 9007199254740993, Kind: "spam", ReporterID: "ada", UserIDs: []string{"bob"}, MessageCount: 2, Outcome: event.Upheld, RecalledCount: 1, SilencedIDs: []string{"bob"}, Time: at})
	if err != nil {
		t.Fatal(err)
	}
	want = `{"appId":"app","conversationId":"1","conversationType":"direct","reportId":"9007199254740993","kind":"spam","reporterId":"ada","userIds":["bob"],"messageCount":2,"outcome":"upheld","recalledCount":1,"silencedIds":["bob"],"time":"2026-12-15T09:30:00Z"}`
	if string(body) != want {
		t.Fatalf("report data\n got %s\nwant %s", body, want)
	}
	m.Data.StreamID = 77
	if body, err = json.Marshal(m.Data); err != nil || !strings.HasSuffix(string(body), `"replyToSeq":"2","streamId":"77"}`) {
		t.Fatalf("stream ID\n got %s, %v", body, err)
	}
}

func TestHandlersOfOneApp(t *testing.T) {
	told := 0
	h := event.Handlers{Message: func(context.Context, event.Message[event.MessageData]) error { told++; return nil }}
	body := []byte(`{"type":"message.created","data":{"appId":"shop"}}`)
	for app, ok := range map[string]bool{"shop": true, "": true, "blog": false} {
		told, h.AppID = 0, app
		if err := h.Handle(t.Context(), "e1", body); (err == nil) != ok || (told == 1) != ok || err != nil && !errors.Is(err, event.ErrMalformed) {
			t.Errorf("app %q: told %d times, %v", app, told, err)
		}
	}
}

func TestHandlers(t *testing.T) {
	var seen []string
	record := func(id string, typ event.Type) { seen = append(seen, id+" "+string(typ)) }
	h := event.Handlers{
		Message: func(_ context.Context, m event.Message[event.MessageData]) error {
			record(m.ID, m.Type)
			return nil
		},
		MessageChanged: func(_ context.Context, m event.Message[event.MessageChangeData]) error {
			record(m.ID, m.Type)
			return nil
		},
		Reaction: func(_ context.Context, m event.Message[event.ReactionData]) error {
			record(m.ID, m.Type)
			return nil
		},
		Members: func(_ context.Context, m event.Message[event.MembersData]) error {
			record(m.ID, m.Type)
			return nil
		},
		Conversation: func(_ context.Context, m event.Message[event.ConversationData]) error {
			record(m.ID, m.Type)
			return nil
		},
		Report: func(_ context.Context, m event.Message[event.ReportData]) error {
			record(m.ID, m.Type)
			return nil
		},
	}
	ctx := t.Context()
	for i, typ := range append(event.Types, "message.pinned") {
		body := []byte(`{"type":"` + string(typ) + `","timestamp":"2026-12-15T09:30:00Z","data":{}}`)
		if err := h.Handle(ctx, string(rune('a'+i)), body); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	if len(seen) != len(event.Types) || seen[0] != "a message.created" || seen[3] != "d message.reaction_added" || seen[4] != "e message.reaction_removed" ||
		seen[10] != "k conversation.disbanded" || seen[11] != "l conversation.attributes_changed" ||
		seen[13] != "n report.settled" {
		t.Fatalf("handled %v", seen)
	}

	for _, body := range []string{`not json`, `{"type":"message.created","data":{"seq":3}}`} {
		if err := h.Handle(ctx, "x", []byte(body)); !errors.Is(err, event.ErrMalformed) {
			t.Errorf("%s: %v", body, err)
		}
	}
	if err := (event.Handlers{}).Handle(ctx, "x", []byte(`{"type":"message.created","data":{"seq":3}}`)); err != nil {
		t.Errorf("a nil function decodes nothing: %v", err)
	}
	failure := errors.New("try again")
	h.Message = func(context.Context, event.Message[event.MessageData]) error { return failure }
	if err := h.Handle(ctx, "x", []byte(`{"type":"message.created"}`)); !errors.Is(err, failure) {
		t.Errorf("the function's error: %v", err)
	}
}
