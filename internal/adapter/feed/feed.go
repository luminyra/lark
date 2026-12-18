// Package feed tells other backends what happens in conversations. The use
// cases hand it their events in the transaction that commits them; it
// stages each as a github.com/luminyra/lark/event body in the events
// outbox, whose relay publishes them to NATS JetStream once the
// transaction commits.
package feed

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/lark/event"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// Feed implements chats.Feed by staging each event in an outbox, in the
// transaction of its context. Every event is keyed by its conversation, as
// the delivery outbox keys frames, so that the relay publishes a
// conversation's events in the order they were staged, which, since the use
// cases lock the conversation while they stage, is the order they
// committed in.
//
// The outbox stamps each message with an ID when it stages it, which the
// relay publishes as Dove-Id, and JetStream deduplicates on, however often
// the relay retries: the event's ID.
type Feed struct {
	// Publisher stages messages, such as an outbox.Outbox's TxPublisher.
	Publisher dove.Publisher
	// Prefix comes before the app and the type in each subject; empty is
	// event.DefaultSubjectPrefix.
	Prefix string
	// Content puts what messages say in message.created and the new text in
	// message.edited.
	Content bool
	// AfterCommit runs fn once the transaction of ctx commits, as cask's
	// DB.AfterCommit does. Nil wakes no relay.
	AfterCommit func(ctx context.Context, fn func(context.Context))
	// Wake wakes the relay of the outbox, as outbox.Outbox's Wake does.
	// Nil wakes none.
	Wake func()
}

var _ chats.Feed = Feed{}

// Message stages the event of a numbered message, unless it is of a kind
// that tells nothing to other backends.
func (f Feed) Message(ctx context.Context, e chats.MessageEvent) error {
	m := e.Message
	conv := conversation(e.App, m.ConversationID, e.Type)
	switch {
	case m.Kind.Counts():
		data := event.MessageData{
			Conversation: conv, Seq: m.Seq, MessageID: m.ID, SenderID: m.SenderID,
			Kind: kinds[m.Kind], ClientMsgID: m.ClientMsgID, CreatedAt: m.CreatedAt,
			Mentions: m.Content.Mentions, MentionAll: m.Content.MentionAll, ReplyToSeq: m.ReplyToSeq, StreamID: m.StreamID,
		}
		if f.Content {
			data.Content = content(m.Content)
		}
		return f.stage(ctx, event.MessageCreated, conv, m.CreatedAt, data)
	case m.Kind == chat.Edit || m.Kind == chat.Recall:
		data := event.MessageChangeData{Conversation: conv, Seq: m.Seq, MessageID: m.ID, ActorID: m.SenderID, TargetSeq: m.TargetSeq, At: m.CreatedAt}
		t := event.MessageRecalled
		if m.Kind == chat.Edit {
			t, data.Mentions, data.MentionAll = event.MessageEdited, m.Content.Mentions, m.Content.MentionAll
			if f.Content {
				data.Content = &event.Content{Text: m.Content.Text}
			}
		}
		return f.stage(ctx, t, conv, m.CreatedAt, data)
	case m.Kind == chat.System && m.Content.System != nil:
		return f.system(ctx, conv, m, *m.Content.System)
	}
	return nil
}

// system stages the event of a System message.
func (f Feed) system(ctx context.Context, conv event.Conversation, m chat.Message, s chat.SystemEvent) error {
	members := event.MembersData{Conversation: conv, Seq: m.Seq, MessageID: m.ID, ActorID: s.ActorID, UserIDs: s.UserIDs, At: m.CreatedAt}
	var t event.Type
	switch s.Type {
	case chat.Created, chat.Updated:
		data := event.ConversationData{Conversation: conv, Seq: m.Seq, MessageID: m.ID, ActorID: s.ActorID, Name: s.Name, AvatarKey: s.AvatarKey, At: m.CreatedAt}
		t = event.ConversationUpdated
		if s.Type == chat.Created {
			t, data.MemberIDs = event.ConversationCreated, append([]string{s.ActorID}, s.UserIDs...)
		}
		return f.stage(ctx, t, conv, m.CreatedAt, data)
	case chat.AttributesChanged:
		data := event.ConversationData{Conversation: conv, Seq: m.Seq, MessageID: m.ID, ActorID: s.ActorID, Attributes: s.Attributes, At: m.CreatedAt}
		return f.stage(ctx, event.ConversationAttributesChanged, conv, m.CreatedAt, data)
	case chat.Joined:
		t = event.MembersAdded
	case chat.Left:
		t, members.Reason, members.UserIDs = event.MembersRemoved, event.Left, []string{s.ActorID}
	case chat.Removed:
		t, members.Reason = event.MembersRemoved, event.Removed
	case chat.OwnerChanged:
		t, members.Role = event.MembersRoleChanged, event.Owner
	case chat.RoleChanged:
		t, members.Role = event.MembersRoleChanged, roles[s.Role]
	default:
		return nil
	}
	return f.stage(ctx, t, conv, m.CreatedAt, members)
}

// Conversation stages conversation.created of a direct conversation, or
// conversation.disbanded.
func (f Feed) Conversation(ctx context.Context, e chats.ConversationEvent) error {
	c := e.Conversation
	conv := conversation(c.App, c.ID, c.Type)
	data := event.ConversationData{Conversation: conv, ActorID: e.Actor, MemberIDs: e.Members, At: e.At}
	t := event.ConversationCreated
	if e.Disbanded {
		t, data.Name, data.AvatarKey = event.ConversationDisbanded, c.Name, c.AvatarKey
	}
	return f.stage(ctx, t, conv, e.At, data)
}

func (f Feed) stage(ctx context.Context, t event.Type, conv event.Conversation, at time.Time, data any) error {
	payload, err := json.Marshal(event.Message[any]{Type: t, Timestamp: at, Data: data})
	if err != nil {
		return err
	}
	id := strconv.FormatInt(conv.ConversationID, 10)
	err = f.Publisher.Publish(ctx, dove.Message{
		Topic: event.Subject(f.Prefix, conv.AppID, t), Key: "c:" + id, Payload: payload,
		Headers: map[string]string{
			dove.HeaderContentType: "application/json", event.HeaderType: string(t),
			event.HeaderApp: conv.AppID, event.HeaderConversation: id,
		},
	})
	if err != nil {
		return err
	}
	if f.AfterCommit != nil && f.Wake != nil {
		f.AfterCommit(ctx, func(context.Context) { f.Wake() })
	}
	return nil
}

func conversation(app string, id int64, t chat.ConversationType) event.Conversation {
	ct := event.Direct
	if t == chat.Group {
		ct = event.Group
	}
	return event.Conversation{AppID: app, ConversationID: id, ConversationType: ct}
}

var kinds = map[chat.Kind]event.Kind{
	chat.Text: event.Text, chat.Image: event.Image, chat.File: event.File,
	chat.Audio: event.Audio, chat.Video: event.Video, chat.Custom: event.Custom,
}

var roles = map[chat.Role]event.Role{chat.Owner: event.Owner, chat.Admin: event.Admin, chat.Member: event.Member}

func content(c chat.Content) *event.Content {
	out := &event.Content{Text: c.Text}
	if a := c.Attachment; a != nil {
		out.Attachment = &event.Attachment{
			Key: a.Key, ContentType: a.ContentType, Size: a.Size, Name: a.Name, Width: a.Width, Height: a.Height,
			DurationMS: a.DurationMS, ThumbnailKey: a.ThumbnailKey, Caption: a.Caption,
		}
	}
	if x := c.Custom; x != nil {
		out.Custom = &event.CustomData{Type: x.Type, Data: x.Data, FallbackText: x.FallbackText}
	}
	return out
}
