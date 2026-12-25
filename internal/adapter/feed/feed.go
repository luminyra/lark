// Package feed tells other backends what happens in conversations. It maps
// the domain events that a command raises to the bodies of
// github.com/luminyra/lark/event, which writsql.Commit stages in the events
// outbox, in the command's transaction; the outbox's relay publishes them
// to NATS JetStream once the transaction commits.
package feed

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/luminyra/dove"
	"github.com/luminyra/lark/event"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

// Mapper maps domain events to lark's events, the writsql.Mapper of the
// events outbox. Every event but those of reports, which are keyed by the
// report, is keyed by its conversation, as the delivery outbox keys frames, so that the relay publishes a conversation's events
// in the order they were staged, which, since the use cases lock the
// conversation while they change it, is the order they committed in.
//
// The outbox stamps each message with an ID when it stages it, which the
// relay publishes as Dove-Id, and JetStream deduplicates on, however often
// the relay retries: the event's ID.
type Mapper struct {
	// Prefix comes before the app and the type in each subject; empty is
	// event.DefaultSubjectPrefix.
	Prefix string
	// Content puts what messages say in message.created, the new text in
	// message.edited and the emoji in the reactions' events.
	Content bool
}

// Map returns the message of e: none for an event that tells nothing to
// other backends, such as a message of a kind they do not hear of.
func (f Mapper) Map(_ context.Context, e writ.Event) ([]dove.Message, error) {
	switch e := e.(type) {
	case *chat.MessagePosted:
		return f.message(e.App, e.Type, e.Message)
	case *chat.DirectCreated:
		c := e.Conversation
		conv := conversation(c.App, c.ID, c.Type, e.Actor)
		return f.encode(event.ConversationCreated, conv, e.At, event.ConversationData{Conversation: conv, ActorID: e.Actor, MemberIDs: e.Members, Time: e.At})
	case *chat.Disbanded:
		c := e.Conversation
		conv := conversation(c.App, c.ID, c.Type, e.Actor)
		return f.encode(event.ConversationDisbanded, conv, e.At, event.ConversationData{
			Conversation: conv, ActorID: e.Actor, Name: c.Name, AvatarKey: c.AvatarKey, Time: e.At,
		})
	case *chat.ReportChanged:
		return f.report(e)
	}
	return nil, nil
}

// report maps a report made or settled. Its events are in order among
// themselves, not with those of the conversation, which it does not change.
func (f Mapper) report(e *chat.ReportChanged) ([]dove.Message, error) {
	r := e.Report
	data := event.ReportData{
		Conversation: conversation(r.App, r.ConversationID, r.ConversationType, ""),
		ReportID:     r.ID, Kind: r.Kind, ReporterID: r.ReporterID, UserIDs: []string{}, MessageCount: len(r.Seqs), Time: e.At,
	}
	for _, u := range r.Reported {
		data.UserIDs = append(data.UserIDs, u.UserID)
		if !u.SilencedUntil.IsZero() {
			data.SilencedIDs = append(data.SilencedIDs, u.UserID)
		}
	}
	t := event.ReportCreated
	switch r.State {
	case chat.ReportDismissed:
		t, data.Outcome = event.ReportSettled, event.Dismissed
	case chat.ReportUpheld:
		t, data.Outcome = event.ReportSettled, event.Upheld
	default:
		data.UserID = r.ReporterID
	}
	data.RecalledCount = r.Recalled
	msgs, err := f.encode(t, data.Conversation, e.At, data)
	for i := range msgs {
		msgs[i].Key = "r:" + strconv.FormatInt(r.ID, 10)
	}
	return msgs, err
}

// message maps a numbered message, unless it is of a kind that tells
// nothing to other backends.
func (f Mapper) message(app string, t chat.ConversationType, m chat.Message) ([]dove.Message, error) {
	conv := conversation(app, m.ConversationID, t, m.SenderID)
	switch {
	case m.Kind.Counts():
		data := event.MessageData{
			Conversation: conv, Seq: m.Seq, MessageID: m.ID, SenderID: m.SenderID,
			Kind: kinds[m.Kind], ClientMsgID: m.ClientMsgID, CreateTime: m.CreatedAt,
			Mentions: m.Content.Mentions, MentionAll: m.Content.MentionAll, ReplyToSeq: m.ReplyToSeq, StreamID: m.StreamID,
		}
		if f.Content {
			data.Content = content(m.Content)
		}
		return f.encode(event.MessageCreated, conv, m.CreatedAt, data)
	case m.Kind == chat.Edit || m.Kind == chat.Recall:
		data := event.MessageChangeData{Conversation: conv, Seq: m.Seq, MessageID: m.ID, ActorID: m.SenderID, TargetSeq: m.TargetSeq, Time: m.CreatedAt}
		t := event.MessageRecalled
		if m.Kind == chat.Edit {
			t, data.Mentions, data.MentionAll = event.MessageEdited, m.Content.Mentions, m.Content.MentionAll
			if f.Content {
				data.Content = &event.Content{Text: m.Content.Text}
			}
		}
		return f.encode(t, conv, m.CreatedAt, data)
	case m.Kind == chat.React && m.Content.Reaction != nil:
		r := m.Content.Reaction
		data := event.ReactionData{Conversation: conv, Seq: m.Seq, MessageID: m.ID, ActorID: m.SenderID, TargetSeq: m.TargetSeq, Count: r.Count, Time: m.CreatedAt}
		if f.Content {
			data.Emoji = r.Emoji
		}
		t := event.MessageReactionAdded
		if r.Removed {
			t = event.MessageReactionRemoved
		}
		return f.encode(t, conv, m.CreatedAt, data)
	case m.Kind == chat.System && m.Content.System != nil:
		return f.system(conv, m, *m.Content.System)
	}
	return nil, nil
}

// system maps the event of a System message.
func (f Mapper) system(conv event.Conversation, m chat.Message, s chat.SystemEvent) ([]dove.Message, error) {
	conv.UserID = s.ActorID
	members := event.MembersData{Conversation: conv, Seq: m.Seq, MessageID: m.ID, ActorID: s.ActorID, UserIDs: s.UserIDs, Time: m.CreatedAt}
	var t event.Type
	switch s.Type {
	case chat.Created, chat.Updated:
		data := event.ConversationData{Conversation: conv, Seq: m.Seq, MessageID: m.ID, ActorID: s.ActorID, Name: s.Name, AvatarKey: s.AvatarKey, Time: m.CreatedAt}
		t = event.ConversationUpdated
		if s.Type == chat.Created {
			t, data.MemberIDs, data.Attributes = event.ConversationCreated, append([]string{s.ActorID}, s.UserIDs...), s.Attributes
		}
		return f.encode(t, conv, m.CreatedAt, data)
	case chat.AttributesChanged:
		data := event.ConversationData{Conversation: conv, Seq: m.Seq, MessageID: m.ID, ActorID: s.ActorID, Attributes: s.Attributes, Time: m.CreatedAt}
		return f.encode(event.ConversationAttributesChanged, conv, m.CreatedAt, data)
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
		return nil, nil
	}
	return f.encode(t, conv, m.CreatedAt, members)
}

func (f Mapper) encode(t event.Type, conv event.Conversation, at time.Time, data any) ([]dove.Message, error) {
	payload, err := json.Marshal(event.Message[any]{Type: t, Timestamp: at, Data: data})
	if err != nil {
		return nil, err
	}
	id := strconv.FormatInt(conv.ConversationID, 10)
	return []dove.Message{{
		Topic: event.Subject(f.Prefix, conv.AppID, t), Key: "c:" + id, Payload: payload,
		Headers: map[string]string{
			dove.HeaderContentType: "application/json", event.HeaderType: string(t),
			event.HeaderApp: conv.AppID, event.HeaderConversation: id,
		},
	}}, nil
}

func conversation(app string, id int64, t chat.ConversationType, user string) event.Conversation {
	ct := event.Direct
	if t == chat.Group {
		ct = event.Group
	}
	return event.Conversation{AppID: app, ConversationID: id, ConversationType: ct, UserID: user}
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
