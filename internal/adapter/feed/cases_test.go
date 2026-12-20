package feed_test

import (
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// goldenCase is one event that a use case raises, with the feed's
// settings: the cases of messages.golden.json, which holds what lark
// v0.13.1 staged for each of them.
type goldenCase struct {
	Name    string
	Prefix  string
	Content bool
	// App, Type and Message make a posted message; Conversation, with
	// Disbanded, Actor, Members and At, an announcement.
	App          string
	Type         chat.ConversationType
	Message      *chat.Message
	Conversation *chat.Conversation
	Disbanded    bool
	Actor        string
	Members      []string
	At           time.Time
}

func goldenCases() []goldenCase {
	at := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)
	msg := func(kind chat.Kind, content chat.Content) *chat.Message {
		return &chat.Message{ID: 900, ConversationID: 42, Seq: 7, SenderID: "ada", Kind: kind, ClientMsgID: "c-7", Content: content, TargetSeq: 3, CreatedAt: at}
	}
	sys := func(e chat.SystemEvent) *chat.Message {
		e.ActorID = "ada"
		return msg(chat.System, chat.Content{System: &e})
	}
	attachment := &chat.Attachment{Key: "app-1/42/a.png", ContentType: "image/png", Size: 10, Name: "a.png", Width: 2, Height: 3, DurationMS: 4, ThumbnailKey: "app-1/42/t.png", Caption: "look"}
	custom := &chat.CustomContent{Type: "card", Data: []byte{1, 2}, FallbackText: "a card"}
	reply := msg(chat.Text, chat.Content{Text: "secret", Mentions: []string{"helper", "bob"}, MentionAll: true})
	reply.ReplyToSeq, reply.StreamID = 5, 77
	messages := []struct {
		name string
		m    *chat.Message
	}{
		{"text", msg(chat.Text, chat.Content{Text: "hi @helper"})},
		{"reply", reply},
		{"image", msg(chat.Image, chat.Content{Attachment: attachment})},
		{"file", msg(chat.File, chat.Content{Attachment: attachment})},
		{"audio", msg(chat.Audio, chat.Content{Attachment: attachment})},
		{"video", msg(chat.Video, chat.Content{Attachment: attachment})},
		{"custom", msg(chat.Custom, chat.Content{Custom: custom})},
		{"edit", msg(chat.Edit, chat.Content{Text: "hello @helper", Mentions: []string{"helper"}, MentionAll: true})},
		{"recall", msg(chat.Recall, chat.Content{})},
		{"created", sys(chat.SystemEvent{Type: chat.Created, UserIDs: []string{"bob", "eve"}, Name: "team", AvatarKey: "app-1/avatars/a"})},
		{"updated", sys(chat.SystemEvent{Type: chat.Updated, Name: "crew", AvatarKey: "app-1/avatars/x"})},
		{"attributes", sys(chat.SystemEvent{Type: chat.AttributesChanged, Attributes: map[string]string{"agent": "helper", "topic": "billing"}})},
		{"joined", sys(chat.SystemEvent{Type: chat.Joined, UserIDs: []string{"joe"}})},
		{"left", sys(chat.SystemEvent{Type: chat.Left})},
		{"removed", sys(chat.SystemEvent{Type: chat.Removed, UserIDs: []string{"joe"}})},
		{"owner", sys(chat.SystemEvent{Type: chat.OwnerChanged, UserIDs: []string{"bob"}})},
		{"role", sys(chat.SystemEvent{Type: chat.RoleChanged, UserIDs: []string{"eve"}, Role: chat.Admin})},
		{"member role", sys(chat.SystemEvent{Type: chat.RoleChanged, UserIDs: []string{"eve"}, Role: chat.Member})},
		{"silence", sys(chat.SystemEvent{Type: chat.SilenceChanged, SilenceAll: true})},
		{"unknown system", sys(chat.SystemEvent{Type: 99})},
		{"system without event", msg(chat.System, chat.Content{})},
	}
	var out []goldenCase
	for _, content := range []bool{true, false} {
		prefix, label := "im.events", "content"
		if !content {
			prefix, label = "", "no content"
		}
		for _, typ := range []chat.ConversationType{chat.Group, chat.Direct} {
			for _, m := range messages {
				out = append(out, goldenCase{Name: label + " " + m.name, Prefix: prefix, Content: content, App: "app-1", Type: typ, Message: m.m})
			}
		}
		out = append(out,
			goldenCase{Name: label + " direct created", Prefix: prefix, Content: content,
				Conversation: &chat.Conversation{ID: 5, App: "app-1", Type: chat.Direct}, Actor: "ada", Members: []string{"ada", "bob"}, At: at},
			goldenCase{Name: label + " disbanded", Prefix: prefix, Content: content,
				Conversation: &chat.Conversation{ID: 6, App: "app-1", Type: chat.Group, Name: "team", AvatarKey: "k"}, Disbanded: true, Actor: "ada", At: at},
		)
	}
	return out
}

// golden is a staged message as messages.golden.json keeps it.
type golden struct {
	Name    string
	Topic   string
	Key     string
	Headers map[string]string
	Payload string
}
