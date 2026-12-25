package feed_test

import (
	"encoding/json"
	"maps"
	"os"
	"testing"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/dove/envelope"
	"github.com/luminyra/lark/event"
	"github.com/luminyra/lark/internal/adapter/feed"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

// TestGolden maps the domain event of each case and compares the messages
// with what lark staged for it before its use cases moved to writ: the
// subjects, keys, headers and bodies of lark's events stay as they were,
// byte for byte.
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
		m := feed.Mapper{Prefix: c.Prefix, Content: c.Content}
		var e writ.Event
		switch {
		case c.Message != nil:
			e = chat.Posted(c.App, c.Type, *c.Message)
		case c.Disbanded:
			e = chat.GroupDisbanded(*c.Conversation, c.Actor, c.At)
		default:
			e = chat.DirectOpened(*c.Conversation, c.Actor, c.Members, c.At)
		}
		msgs, err := m.Map(t.Context(), e)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		for _, msg := range msgs {
			if msg.ID != "" || !msg.Time.IsZero() || !msg.DeliverAt.IsZero() {
				t.Errorf("%s: the outbox stamps the ID and the time: %+v", c.Name, msg)
			}
			got = append(got, golden{Name: c.Name, Topic: msg.Topic, Key: msg.Key, Headers: msg.Headers, Payload: string(msg.Payload)})
		}
	}
	if len(got) != len(want) {
		t.Fatalf("mapped %d messages, want %d", len(got), len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Name != w.Name || g.Topic != w.Topic || g.Key != w.Key || !maps.Equal(g.Headers, w.Headers) || g.Payload != w.Payload {
			t.Errorf("message %d:\n got %+v\nwant %+v", i, g, w)
		}
	}
}

// The user of a system message's event is who did it, whoever the message is
// from, and none when the app's backend did.
func TestSystemUser(t *testing.T) {
	for _, actor := range []string{"ada", ""} {
		msgs, err := feed.Mapper{}.Map(t.Context(), chat.Posted("app-1", chat.Group, chat.Message{
			ID: 9, ConversationID: 42, Seq: 7, SenderID: "someone", Kind: chat.System,
			Content: chat.Content{System: &chat.SystemEvent{Type: chat.Joined, ActorID: actor, UserIDs: []string{"joe"}}},
		}))
		if err != nil || len(msgs) != 1 {
			t.Fatal(msgs, err)
		}
		if h, err := envelope.HeadOf(msgs[0].Payload); err != nil || h.AppID != "app-1" || h.UserID != actor {
			t.Errorf("%+v, %v; want the user %q", h, err, actor)
		}
	}
}

// TestDecodes checks that receivers decode what Map returns with the event
// module.
func TestDecodes(t *testing.T) {
	at := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)
	msgs, err := feed.Mapper{Content: true}.Map(t.Context(), chat.Posted("app-1", chat.Group, chat.Message{
		ID: 9, ConversationID: 42, Seq: 7, SenderID: "ada", Kind: chat.Text, ClientMsgID: "c", CreatedAt: at,
		Content: chat.Content{Text: "hi", Mentions: []string{"bob"}},
	}))
	if err != nil || len(msgs) != 1 {
		t.Fatal(msgs, err)
	}
	if msgs[0].Topic != event.Subject("", "app-1", event.MessageCreated) || msgs[0].Headers[dove.HeaderContentType] != "application/json" {
		t.Errorf("%+v", msgs[0])
	}
	got, err := event.Decode[event.MessageData]("id-1", msgs[0].Payload)
	if err != nil || got.ID != "id-1" || got.Data.Seq != 7 || got.Data.Content.Text != "hi" || !got.Data.Mentioned("bob") || !got.Timestamp.Equal(at) {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestReactions(t *testing.T) {
	at := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)
	for _, c := range []struct {
		content, removed bool
		want             event.Type
		emoji            string
	}{
		{true, false, event.MessageReactionAdded, "👍"},
		{true, true, event.MessageReactionRemoved, "👍"},
		{false, false, event.MessageReactionAdded, ""},
	} {
		msgs, err := feed.Mapper{Content: c.content}.Map(t.Context(), chat.Posted("app-1", chat.Direct, chat.Message{
			ID: 9, ConversationID: 42, Seq: 7, SenderID: "ada", Kind: chat.React, TargetSeq: 3, CreatedAt: at,
			Content: chat.Content{Reaction: &chat.ReactionChange{Emoji: "👍", Removed: c.removed, Count: 2}},
		}))
		if err != nil || len(msgs) != 1 || msgs[0].Topic != event.Subject("", "app-1", c.want) || msgs[0].Key != "c:42" || msgs[0].Headers[event.HeaderType] != string(c.want) {
			t.Fatalf("%+v, %v", msgs, err)
		}
		got, err := event.Decode[event.ReactionData]("id", msgs[0].Payload)
		want := event.ReactionData{
			AppID: "app-1", ConversationID: 42, ConversationType: event.Direct, UserID: "ada",
			Seq: 7, MessageID: 9, ActorID: "ada", TargetSeq: 3, Emoji: c.emoji, Count: 2, Time: at,
		}
		if err != nil || got.Type != c.want || got.Data != want {
			t.Fatalf("%+v, %v; want %+v", got, err, want)
		}
	}
}

// TestCreatedWithAttributes checks that receivers hear of the attributes
// that a group is made with.
func TestCreatedWithAttributes(t *testing.T) {
	attributes := map[string]string{"topic": "billing"}
	msgs, err := (feed.Mapper{}).Map(t.Context(), chat.Posted("app-1", chat.Group, chat.Message{
		ID: 9, ConversationID: 42, Seq: 1, SenderID: "ada", Kind: chat.System,
		Content: chat.Content{System: &chat.SystemEvent{Type: chat.Created, ActorID: "ada", Name: "team", Attributes: attributes}},
	}))
	if err != nil || len(msgs) != 1 {
		t.Fatal(msgs, err)
	}
	got, err := event.Decode[event.ConversationData]("id", msgs[0].Payload)
	if err != nil || got.Type != event.ConversationCreated || !maps.Equal(got.Data.Attributes, attributes) {
		t.Fatalf("%+v, %v", got, err)
	}
}

// TestReports checks the events of a report, which say nothing of what the
// reporter or the operator wrote.
func TestReports(t *testing.T) {
	at := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)
	r := chat.Report{
		ID: 5, App: "app-1", ConversationID: 42, ConversationType: chat.Direct, ReporterID: "ada", Kind: "spam", Note: "secret", SettleReason: "secret", Seqs: []int64{1, 2},
		Reported: []chat.ReportedUser{{UserID: "bob"}, {UserID: "eve", SilencedUntil: at}}, State: chat.ReportOpen, CreatedAt: at, SettledAt: at,
	}
	settled, dismissed := r, r
	settled.State, settled.Recalled, dismissed.State, dismissed.Reported = chat.ReportUpheld, 2, chat.ReportDismissed, nil
	r.Reported = r.Reported[:1]
	for _, c := range []struct {
		e    writ.Event
		body string
	}{
		{chat.Reported(r), `{"type":"report.created","timestamp":"2026-12-15T09:30:00Z","data":{"appId":"app-1","conversationId":"42","conversationType":"direct","userId":"ada","reportId":"5","kind":"spam","reporterId":"ada","userIds":["bob"],"messageCount":2,"time":"2026-12-15T09:30:00Z"}}`},
		{chat.ReportSettled(settled), `{"type":"report.settled","timestamp":"2026-12-15T09:30:00Z","data":{"appId":"app-1","conversationId":"42","conversationType":"direct","reportId":"5","kind":"spam","reporterId":"ada","userIds":["bob","eve"],"messageCount":2,"outcome":"upheld","recalledCount":2,"silencedIds":["eve"],"time":"2026-12-15T09:30:00Z"}}`},
		{chat.ReportSettled(dismissed), `{"type":"report.settled","timestamp":"2026-12-15T09:30:00Z","data":{"appId":"app-1","conversationId":"42","conversationType":"direct","reportId":"5","kind":"spam","reporterId":"ada","userIds":[],"messageCount":2,"outcome":"dismissed","time":"2026-12-15T09:30:00Z"}}`},
	} {
		msgs, err := (feed.Mapper{Content: true}).Map(t.Context(), c.e)
		if err != nil || len(msgs) != 1 || string(msgs[0].Payload) != c.body || msgs[0].Key != "r:5" || msgs[0].Headers[event.HeaderConversation] != "42" || c.e.AggregateID() != "5" {
			t.Errorf("%s: %+v, %v\nwant %s", c.e.EventName(), msgs, err, c.body)
		}
	}
}

// otherEvent is an event that tells nothing to other backends.
type otherEvent struct{ writ.EventMeta }

func TestOtherEvents(t *testing.T) {
	for _, e := range []writ.Event{
		&otherEvent{writ.EventMeta{Name: "other"}},
		chat.Posted("app-1", chat.Group, chat.Message{Kind: chat.System, Content: chat.Content{System: &chat.SystemEvent{Type: chat.SilenceChanged}}}),
	} {
		if msgs, err := (feed.Mapper{}).Map(t.Context(), e); err != nil || msgs != nil {
			t.Errorf("%s: %v, %v", e.EventName(), msgs, err)
		}
	}
}

func TestEventMeta(t *testing.T) {
	at := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)
	posted := chat.Posted("app-1", chat.Group, chat.Message{ConversationID: 42, Seq: 7, CreatedAt: at})
	if posted.EventName() != chat.EventPosted || posted.AggregateID() != "42" || posted.AggregateVersion() != 7 || !posted.OccurredAt().Equal(at) {
		t.Errorf("posted: %+v", posted.EventMeta)
	}
	c := chat.Conversation{ID: 5, App: "app-1", Type: chat.Direct}
	if e := chat.DirectOpened(c, "ada", nil, at); e.EventName() != chat.EventDirectCreated || e.AggregateID() != "5" || e.AggregateVersion() != 0 {
		t.Errorf("created: %+v", e.EventMeta)
	}
	if e := chat.GroupDisbanded(c, "ada", at); e.EventName() != chat.EventDisbanded || e.AggregateID() != "5" || !e.OccurredAt().Equal(at) {
		t.Errorf("disbanded: %+v", e.EventMeta)
	}
}
