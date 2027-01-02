//go:build integration

package e2e

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/dove"
	dovenats "github.com/luminyra/dove/nats"
	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/lark/event"
)

// heard is an event a backend consumed.
type heard struct {
	id           string
	t            event.Type
	conversation int64
	seq          int64
	message      *event.MessageData
	change       *event.MessageChangeData
	reaction     *event.ReactionData
	members      *event.MembersData
	conv         *event.ConversationData
	report       *event.ReportData
}

// backend consumes lark's events of appID as another service would: with
// dove, the event handlers and deduplication by event ID.
type backend struct {
	t     testing.TB
	mu    sync.Mutex
	heard []heard
	calls int
}

func (e *env) backend(group string) *backend {
	e.t.Helper()
	b := &backend{t: e.t}
	// lark creates its stream when it first publishes.
	eventually(e.t, "lark's event stream", func() bool {
		_, err := e.js.Stream(e.t.Context(), "LARK_EVENTS")
		return err == nil
	})
	src, err := dovenats.NewSubscription(dovenats.Config{JS: e.js, Stream: "LARK_EVENTS"},
		dovenats.Subscription{Topic: event.Subjects("", appID), Group: group})
	if err != nil {
		e.t.Fatal(err)
	}
	record := func(h heard) error {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.heard = append(b.heard, h)
		return nil
	}
	handlers := event.Handlers{
		Message: func(_ context.Context, m event.Message[event.MessageData]) error {
			return record(heard{id: m.ID, t: m.Type, conversation: m.Data.ConversationID, seq: m.Data.Seq, message: &m.Data})
		},
		MessageChanged: func(_ context.Context, m event.Message[event.MessageChangeData]) error {
			return record(heard{id: m.ID, t: m.Type, conversation: m.Data.ConversationID, seq: m.Data.Seq, change: &m.Data})
		},
		Reaction: func(_ context.Context, m event.Message[event.ReactionData]) error {
			return record(heard{id: m.ID, t: m.Type, conversation: m.Data.ConversationID, seq: m.Data.Seq, reaction: &m.Data})
		},
		Members: func(_ context.Context, m event.Message[event.MembersData]) error {
			return record(heard{id: m.ID, t: m.Type, conversation: m.Data.ConversationID, seq: m.Data.Seq, members: &m.Data})
		},
		Conversation: func(_ context.Context, m event.Message[event.ConversationData]) error {
			return record(heard{id: m.ID, t: m.Type, conversation: m.Data.ConversationID, seq: m.Data.Seq, conv: &m.Data})
		},
		Report: func(_ context.Context, m event.Message[event.ReportData]) error {
			return record(heard{id: m.ID, t: m.Type, conversation: m.Data.ConversationID, report: &m.Data})
		},
	}
	dedup, err := dove.NewMemoryDedup(10000)
	if err != nil {
		e.t.Fatal(err)
	}
	consumer := dove.NewConsumer(src, func(ctx context.Context, m dove.Message) error {
		b.mu.Lock()
		b.calls++
		b.mu.Unlock()
		if m.Headers[event.HeaderApp] != appID || m.Headers[event.HeaderType] == "" || m.Key == "" {
			b.t.Errorf("headers %v, key %q", m.Headers, m.Key)
		}
		// What writsql.Commit staged with the event stays in the outbox.
		for k := range m.Headers {
			if strings.HasPrefix(strings.ToLower(k), "writ-") {
				b.t.Errorf("header %s published: %v", k, m.Headers)
			}
		}
		err := handlers.Handle(ctx, m.ID, m.Payload)
		if errors.Is(err, event.ErrMalformed) {
			return dove.Permanent(err)
		}
		return err
	}, dove.ConsumerConfig{Middleware: []dove.Middleware{dove.Dedup(dedup, dove.DedupConfig{})}})
	if err := consumer.Start(e.t.Context()); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = consumer.Shutdown(ctx)
		_ = consumer.Close()
	})
	return b
}

// wait returns what the backend heard once it heard n events.
func (b *backend) wait(n int) []heard {
	b.t.Helper()
	eventually(b.t, fmt.Sprintf("%d events heard", n), func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.heard) >= n
	})
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.heard)
}

func types(hs []heard, conversation int64) []event.Type {
	var out []event.Type
	for _, h := range hs {
		if h.conversation == conversation {
			out = append(out, h.t)
		}
	}
	return out
}

func TestEventsReachOtherBackends(t *testing.T) {
	t.Parallel()
	e := start(t, settings{extra: "\n[events]\nenabled = true\ninterval = \"100ms\"\n"})

	// A message that mentions an agent, to a new direct conversation.
	var first chatv1.SendMessageResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		PeerId: "bob", ClientMsgId: "m1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "@helper what is new?",
	}, &first)
	direct := first.GetMessage().GetConversationId()
	b := e.backend("consumer")
	e.must("alice", "a1", chatv1.Command_COMMAND_EDIT_MESSAGE, &chatv1.EditMessageRequest{ConversationId: direct, Seq: 1, Text: "@helper what changed?"}, &chatv1.EditMessageResponse{})
	e.must("alice", "a1", chatv1.Command_COMMAND_RECALL_MESSAGE, &chatv1.RecallMessageRequest{ConversationId: direct, Seq: 1}, &chatv1.RecallMessageResponse{})
	// A message that is refused tells nothing.
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: direct, ClientMsgId: "m2", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: " ",
	}, nil); err == nil {
		t.Fatal("an empty text was sent")
	}

	g := e.group("alice", "bob")
	path := func(s string) string { return fmt.Sprintf("/v1/conversations/%d%s", g.GetConversationId(), s) }
	if status, problem := e.api("alice", http.MethodPost, path("/members"), &chatv1.AddMembersRequest{UserIds: []string{"carol"}}, nil); status != http.StatusOK {
		t.Fatalf("add: %d %v", status, problem)
	}
	e.send("carol", "c1", g.GetConversationId(), "c1", "hi team")
	if status, problem := e.api("alice", http.MethodPost, path(":disband"), &chatv1.DisbandGroupRequest{}, nil); status != http.StatusOK {
		t.Fatalf("disband: %d %v", status, problem)
	}

	got := b.wait(8)
	if want := []event.Type{event.ConversationCreated, event.MessageCreated, event.MessageEdited, event.MessageRecalled}; !slices.Equal(types(got, direct), want) {
		t.Errorf("direct conversation: %v, want %v", types(got, direct), want)
	}
	if want := []event.Type{event.ConversationCreated, event.MembersAdded, event.MessageCreated, event.ConversationDisbanded}; !slices.Equal(types(got, g.GetConversationId()), want) {
		t.Errorf("group: %v, want %v", types(got, g.GetConversationId()), want)
	}
	ids := map[string]bool{}
	for _, h := range got {
		if ids[h.id] {
			t.Errorf("event %s heard twice", h.id)
		}
		ids[h.id] = true
		switch h.t {
		case event.MessageCreated:
			m := h.message
			if m.AppID != appID || m.Kind != event.Text || m.MessageID == 0 || m.Content == nil {
				t.Errorf("message %+v", m)
			}
			if h.conversation == direct && (m.SenderID != "alice" || m.Seq != 1 || m.ConversationType != event.Direct || m.Content.Text != "@helper what is new?" || m.ClientMsgID != "m1") {
				t.Errorf("direct message %+v", m)
			}
		case event.MessageEdited:
			if c := h.change; c.TargetSeq != 1 || c.Seq != 2 || c.ActorID != "alice" || c.Content == nil || c.Content.Text != "@helper what changed?" {
				t.Errorf("edit %+v", c)
			}
		case event.MessageRecalled:
			if c := h.change; c.TargetSeq != 1 || c.Seq != 3 || c.Content != nil {
				t.Errorf("recall %+v", c)
			}
		case event.MembersAdded:
			if m := h.members; !slices.Equal(m.UserIDs, []string{"carol"}) || m.ActorID != "alice" || m.ConversationType != event.Group {
				t.Errorf("members %+v", m)
			}
		case event.ConversationCreated:
			if !slices.Equal(h.conv.MemberIDs, []string{"alice", "bob"}) || h.conv.ActorID != "alice" {
				t.Errorf("created %+v", h.conv)
			}
		}
	}

	// Concurrent sends to one conversation are heard in seq order.
	var wg sync.WaitGroup
	for _, u := range []string{"alice", "bob"} {
		wg.Go(func() {
			for i := range 10 {
				var out chatv1.SendMessageResponse
				if err := e.call(u, u[:1]+"1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
					ConversationId: direct, ClientMsgId: fmt.Sprint(u, i), Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "x",
				}, &out); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	got = b.wait(28)
	last := int64(3)
	for _, h := range got[8:] {
		if h.conversation != direct || h.seq != last+1 {
			t.Fatalf("heard seq %d of %d after %d", h.seq, h.conversation, last)
		}
		last = h.seq
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(b.wait(28)); n != 28 {
		t.Errorf("heard %d events, want 28", n)
	}
}

func TestEventsWithoutContent(t *testing.T) {
	t.Parallel()
	e := start(t, settings{extra: "\n[events]\nenabled = true\ninclude_content = false\nsubject_prefix = \"im.events\"\nstream = \"LARK_EVENTS\"\n"})
	var first chatv1.SendMessageResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		PeerId: "bob", ClientMsgId: "m1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "private",
	}, &first)
	eventually(t, "lark's event stream", func() bool {
		s, err := e.js.Stream(t.Context(), "LARK_EVENTS")
		return err == nil && slices.Equal(s.CachedInfo().Config.Subjects, []string{"im.events.>"})
	})
	src, err := dovenats.NewSubscription(dovenats.Config{JS: e.js, Stream: "LARK_EVENTS"},
		dovenats.Subscription{Topic: event.Subject("im.events", appID, event.MessageCreated), Group: "consumer"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = src.Close() })
	ds, err := src.Fetch(t.Context(), 1)
	if err != nil || len(ds) != 1 {
		t.Fatalf("fetch: %v", err)
	}
	m, err := event.Decode[event.MessageData](ds[0].Message().ID, ds[0].Message().Payload)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID == "" || m.Data.Content != nil || m.Data.Seq != 1 || m.Data.ConversationID != first.GetMessage().GetConversationId() {
		t.Fatalf("message %+v", m)
	}
	if err := ds[0].Ack(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// TestMentionsAndReplies follows mentions and a reply through every way
// out of lark: the answer, frames, history, push notifications and events.
func TestMentionsAndReplies(t *testing.T) {
	t.Parallel()
	e := start(t, settings{extra: "\n[events]\nenabled = true\ninterval = \"100ms\"\n"})
	e.ward.setTargets("carol", target("c1", "fcm", "tok-c1", ""))
	g := e.group("alice", "bob", "carol")
	id := g.GetConversationId()
	path := func(s string) string { return fmt.Sprintf("/v1/conversations/%d%s", id, s) }
	if status, _ := e.api("carol", http.MethodPost, path(":setMuted"), &chatv1.SetMutedRequest{Muted: true}, nil); status != http.StatusOK {
		t.Fatal("mute")
	}
	b := e.backend("agents")
	bob := e.connect("bob", "b1")

	// Carol muted the group, but hears of a message that mentions her.
	var sent chatv1.SendMessageResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: id, ClientMsgId: "m1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "@Carol @Helper look",
		Mentions: []string{"carol", "agent:helper", "carol"},
	}, &sent)
	want := []string{"carol", "agent:helper"}
	if m := sent.GetMessage(); m.GetSeq() != 2 || !slices.Equal(m.GetMentions(), want) {
		t.Fatalf("sent %v", m)
	}
	if got := bob.message(2).GetMessage(); !slices.Equal(got.GetMentions(), want) {
		t.Fatalf("frame %v", got)
	}
	if got := e.push.tokens(t, 1); !slices.Equal(got, []string{"fcm:tok-c1"}) {
		t.Fatalf("pushed to %v", got)
	}

	// A reply, over HTTP, mentions no one: carol hears nothing.
	var reply chatv1.SendMessageResponse
	if status, problem := e.api("bob", http.MethodPost, path("/messages"), &chatv1.SendMessageRequest{
		ClientMsgId: "r1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "on it", ReplyToSeq: 2,
	}, &reply); status != http.StatusOK || reply.GetMessage().GetReplyToSeq() != 2 {
		t.Fatalf("reply: %d %v %v", status, problem, &reply)
	}
	e.push.none(t, 200*time.Millisecond)
	err := e.call("bob", "b1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: id, ClientMsgId: "r2", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "@all", MentionAll: true,
	}, nil)
	if code(err) != "LARK_FORBIDDEN" {
		t.Fatalf("a member mentions everyone: %v", err)
	}
	if status, _ := e.api("bob", http.MethodPost, path("/messages"), &chatv1.SendMessageRequest{
		ClientMsgId: "r3", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "re", ReplyToSeq: 1,
	}, nil); status != http.StatusBadRequest {
		t.Fatalf("reply to a system message: %d", status)
	}

	// An edit replaces the mentions.
	var edit chatv1.EditMessageResponse
	if status, problem := e.api("alice", http.MethodPost, path("/messages/2:edit"), &chatv1.EditMessageRequest{
		Text: "@Bob look", Mentions: []string{"bob"},
	}, &edit); status != http.StatusOK || !slices.Equal(edit.GetEvent().GetMentions(), []string{"bob"}) {
		t.Fatalf("edit: %d %v %v", status, problem, &edit)
	}
	var page chatv1.PullMessagesResponse
	e.must("carol", "c1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: id, FromSeq: 2}, &page)
	if ms := page.GetMessages(); len(ms) != 3 || !slices.Equal(ms[0].GetMentions(), []string{"bob"}) || ms[1].GetReplyToSeq() != 2 ||
		!slices.Equal(ms[2].GetMentions(), []string{"bob"}) || ms[2].GetKind() != chatv1.MessageKind_MESSAGE_KIND_EDIT {
		t.Fatalf("history %v", &page)
	}

	// Backends route on mentions and replies without parsing the text.
	got := b.wait(4)
	if want := []event.Type{event.ConversationCreated, event.MessageCreated, event.MessageCreated, event.MessageEdited}; !slices.Equal(types(got, id), want) {
		t.Fatalf("events %v, want %v", types(got, id), want)
	}
	if m := got[1].message; !slices.Equal(m.Mentions, want) || !m.Mentioned("agent:helper") || m.ReplyToSeq != 0 {
		t.Errorf("mentions %+v", m)
	}
	if m := got[2].message; m.Mentions != nil || m.ReplyToSeq != 2 {
		t.Errorf("reply %+v", m)
	}
	if c := got[3].change; !slices.Equal(c.Mentions, []string{"bob"}) || c.TargetSeq != 2 {
		t.Errorf("edit %+v", c)
	}
}
