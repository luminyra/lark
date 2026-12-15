package feed_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/lark/event"
	"github.com/luminyra/lark/internal/adapter/feed"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

type capture struct {
	msgs []dove.Message
	err  error
}

func (c *capture) Publish(_ context.Context, msgs ...dove.Message) error {
	if c.err != nil {
		return c.err
	}
	c.msgs = append(c.msgs, msgs...)
	return nil
}

var at = time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)

func message(kind chat.Kind, content chat.Content) chats.MessageEvent {
	return chats.MessageEvent{App: "app-1", Type: chat.Group, Message: chat.Message{
		ID: 900, ConversationID: 42, Seq: 7, SenderID: "ada", Kind: kind, ClientMsgID: "c-7", Content: content, TargetSeq: 3, CreatedAt: at,
	}}
}

func system(e chat.SystemEvent) chats.MessageEvent {
	e.ActorID = "ada"
	return message(chat.System, chat.Content{System: &e})
}

func TestMessages(t *testing.T) {
	ctx := t.Context()
	pub := &capture{}
	woken := 0
	f := feed.Feed{
		Publisher: pub, Prefix: "im.events", Content: true,
		AfterCommit: func(ctx context.Context, fn func(context.Context)) { fn(ctx) },
		Wake:        func() { woken++ },
	}
	attachment := &chat.Attachment{Key: "app-1/42/a.png", ContentType: "image/png", Size: 10, Name: "a.png", Width: 2, Height: 3, ThumbnailKey: "app-1/42/t.png", Caption: "look"}
	custom := &chat.CustomContent{Type: "card", Data: []byte{1, 2}, FallbackText: "a card"}
	events := []chats.MessageEvent{
		message(chat.Text, chat.Content{Text: "hi @helper"}),
		message(chat.Image, chat.Content{Attachment: attachment}),
		message(chat.Custom, chat.Content{Custom: custom}),
		message(chat.Edit, chat.Content{Text: "hello @helper"}),
		message(chat.Recall, chat.Content{}),
		system(chat.SystemEvent{Type: chat.Created, UserIDs: []string{"bob", "eve"}, Name: "team"}),
		system(chat.SystemEvent{Type: chat.Updated, Name: "crew", AvatarKey: "app-1/avatars/x"}),
		system(chat.SystemEvent{Type: chat.Joined, UserIDs: []string{"joe"}}),
		system(chat.SystemEvent{Type: chat.Left}),
		system(chat.SystemEvent{Type: chat.Removed, UserIDs: []string{"joe"}}),
		system(chat.SystemEvent{Type: chat.OwnerChanged, UserIDs: []string{"bob"}}),
		system(chat.SystemEvent{Type: chat.RoleChanged, UserIDs: []string{"eve"}, Role: chat.Admin}),
		// Nothing to tell: a system message of a type lark adds later, and
		// one without its event.
		system(chat.SystemEvent{Type: 99}),
		message(chat.System, chat.Content{}),
	}
	for _, e := range events {
		if err := f.Message(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	types := []event.Type{
		event.MessageCreated, event.MessageCreated, event.MessageCreated, event.MessageEdited, event.MessageRecalled,
		event.ConversationCreated, event.ConversationUpdated, event.MembersAdded, event.MembersRemoved, event.MembersRemoved,
		event.MembersRoleChanged, event.MembersRoleChanged,
	}
	if len(pub.msgs) != len(types) || woken != len(types) {
		t.Fatalf("staged %d, woke %d, want %d", len(pub.msgs), woken, len(types))
	}
	for i, m := range pub.msgs {
		want := "im.events.app-1." + string(types[i])
		if m.Topic != want || m.Key != "c:42" || m.Headers[event.HeaderType] != string(types[i]) || m.Headers[event.HeaderApp] != "app-1" ||
			m.Headers[event.HeaderConversation] != "42" || m.Headers[dove.HeaderContentType] != "application/json" {
			t.Errorf("message %d: %s %s %v", i, m.Topic, m.Key, m.Headers)
		}
	}

	text := decode[event.MessageData](t, pub.msgs[0])
	want := event.Conversation{AppID: "app-1", ConversationID: 42, ConversationType: event.Group}
	if text.Type != event.MessageCreated || !text.Timestamp.Equal(at) || text.Data.Conversation != want || text.Data.Seq != 7 || text.Data.MessageID != 900 ||
		text.Data.SenderID != "ada" || text.Data.Kind != event.Text || text.Data.ClientMsgID != "c-7" || text.Data.Content.Text != "hi @helper" {
		t.Errorf("text: %+v", text)
	}
	if text.Data.Mentions != nil || text.Data.MentionAll || text.Data.ReplyToSeq != 0 || bytes.Contains(pub.msgs[0].Payload, []byte("mention")) || bytes.Contains(pub.msgs[0].Payload, []byte("replyToSeq")) {
		t.Errorf("a message without mentions or a reply: %s", pub.msgs[0].Payload)
	}
	image := decode[event.MessageData](t, pub.msgs[1]).Data
	if a := image.Content.Attachment; image.Kind != event.Image || a == nil || a.Key != attachment.Key || a.Caption != "look" || a.Width != 2 || a.ThumbnailKey != attachment.ThumbnailKey {
		t.Errorf("image: %+v", image.Content)
	}
	if c := decode[event.MessageData](t, pub.msgs[2]).Data.Content.Custom; c == nil || c.Type != "card" || string(c.Data) != "\x01\x02" || c.FallbackText != "a card" {
		t.Errorf("custom: %+v", c)
	}
	edit := decode[event.MessageChangeData](t, pub.msgs[3]).Data
	if edit.ActorID != "ada" || edit.TargetSeq != 3 || edit.Seq != 7 || edit.Content == nil || edit.Content.Text != "hello @helper" {
		t.Errorf("edit: %+v", edit)
	}
	if recall := decode[event.MessageChangeData](t, pub.msgs[4]).Data; recall.TargetSeq != 3 || recall.Content != nil || recall.Mentions != nil {
		t.Errorf("recall: %+v", recall)
	}
	created := decode[event.ConversationData](t, pub.msgs[5]).Data
	if created.Name != "team" || len(created.MemberIDs) != 3 || created.MemberIDs[0] != "ada" || created.Seq != 7 {
		t.Errorf("created: %+v", created)
	}
	if updated := decode[event.ConversationData](t, pub.msgs[6]).Data; updated.Name != "crew" || updated.AvatarKey != "app-1/avatars/x" || updated.MemberIDs != nil {
		t.Errorf("updated: %+v", updated)
	}
	for i, w := range []event.MembersData{
		{UserIDs: []string{"joe"}},
		{UserIDs: []string{"ada"}, Reason: event.Left},
		{UserIDs: []string{"joe"}, Reason: event.Removed},
		{UserIDs: []string{"bob"}, Role: event.Owner},
		{UserIDs: []string{"eve"}, Role: event.Admin},
	} {
		got := decode[event.MembersData](t, pub.msgs[7+i]).Data
		if got.ActorID != "ada" || len(got.UserIDs) != 1 || got.UserIDs[0] != w.UserIDs[0] || got.Reason != w.Reason || got.Role != w.Role || got.Seq != 7 {
			t.Errorf("members %d: %+v", i, got)
		}
	}
}

func TestContentLeftOut(t *testing.T) {
	pub := &capture{}
	f := feed.Feed{Publisher: pub}
	reply := message(chat.Text, chat.Content{Text: "secret", Mentions: []string{"helper", "bob"}, MentionAll: true})
	reply.Message.ReplyToSeq = 5
	edit := message(chat.Edit, chat.Content{Text: "secret", Mentions: []string{"helper"}})
	for _, e := range []chats.MessageEvent{reply, edit} {
		e.Type = chat.Direct
		if err := f.Message(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	if pub.msgs[0].Topic != "lark.events.app-1.message.created" {
		t.Errorf("default subject: %s", pub.msgs[0].Topic)
	}
	text := decode[event.MessageData](t, pub.msgs[0]).Data
	if text.Content != nil || text.ConversationType != event.Direct || text.Kind != event.Text {
		t.Errorf("text: %+v", text)
	}
	// Mentions and replies are not content: they are told all the same.
	if len(text.Mentions) != 2 || !text.Mentioned("bob") || !text.MentionAll || text.ReplyToSeq != 5 {
		t.Errorf("text mentions: %+v", text)
	}
	if !bytes.Contains(pub.msgs[0].Payload, []byte(`"mentions":["helper","bob"],"mentionAll":true,"replyToSeq":"5"`)) {
		t.Errorf("text JSON: %s", pub.msgs[0].Payload)
	}
	if edit := decode[event.MessageChangeData](t, pub.msgs[1]).Data; edit.Content != nil || len(edit.Mentions) != 1 || edit.Mentions[0] != "helper" || edit.MentionAll {
		t.Errorf("edit: %+v", edit)
	}
	for _, m := range pub.msgs {
		if string(m.Payload) == "" || bytes.Contains(m.Payload, []byte("secret")) {
			t.Errorf("content in %s", m.Payload)
		}
	}
}

func TestConversations(t *testing.T) {
	pub := &capture{}
	f := feed.Feed{Publisher: pub}
	direct := chat.Conversation{ID: 5, App: "app-1", Type: chat.Direct}
	group := chat.Conversation{ID: 6, App: "app-1", Type: chat.Group, Name: "team", AvatarKey: "k"}
	ctx := t.Context()
	if err := f.Conversation(ctx, chats.ConversationEvent{Conversation: direct, Actor: "ada", Members: []string{"ada", "bob"}, At: at}); err != nil {
		t.Fatal(err)
	}
	if err := f.Conversation(ctx, chats.ConversationEvent{Conversation: group, Disbanded: true, Actor: "ada", At: at}); err != nil {
		t.Fatal(err)
	}
	created := decode[event.ConversationData](t, pub.msgs[0])
	if created.Type != event.ConversationCreated || created.Data.ConversationType != event.Direct || created.Data.Seq != 0 || len(created.Data.MemberIDs) != 2 || pub.msgs[0].Key != "c:5" {
		t.Errorf("created: %+v", created)
	}
	if bytes.Contains(pub.msgs[0].Payload, []byte(`"seq"`)) {
		t.Errorf("a direct conversation's creation has no seq: %s", pub.msgs[0].Payload)
	}
	disbanded := decode[event.ConversationData](t, pub.msgs[1])
	if disbanded.Type != event.ConversationDisbanded || disbanded.Data.Name != "team" || disbanded.Data.ActorID != "ada" || disbanded.Data.ConversationType != event.Group {
		t.Errorf("disbanded: %+v", disbanded)
	}
}

func TestPublishFails(t *testing.T) {
	failure := errors.New("no transaction")
	f := feed.Feed{Publisher: &capture{err: failure}, Wake: func() { t.Error("woken") }, AfterCommit: func(context.Context, func(context.Context)) { t.Error("after commit") }}
	if err := f.Message(t.Context(), message(chat.Text, chat.Content{Text: "x"})); !errors.Is(err, failure) {
		t.Fatalf("got %v", err)
	}
	if err := f.Conversation(t.Context(), chats.ConversationEvent{Conversation: chat.Conversation{ID: 1, App: "a", Type: chat.Direct}}); !errors.Is(err, failure) {
		t.Fatalf("got %v", err)
	}
}

func decode[D any](t *testing.T, m dove.Message) event.Message[D] {
	t.Helper()
	out, err := event.Decode[D](m.ID, m.Payload)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
