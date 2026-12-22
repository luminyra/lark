// Package event is what lark tells other backends: the body of the message
// that lark publishes to NATS JetStream when a conversation gets a message,
// an edit, a recall or a reaction, when its members change, and when it is created,
// renamed or disbanded.
//
// It imports nothing but the standard library, so that any service can
// decode lark's events. Handlers gives each event to a function of its
// type; Decode and TypeOf decode a body by hand.
package event

import (
	"slices"
	"strings"
	"time"
)

// Type says what an event tells of. lark may add types, which a receiver
// acknowledges and ignores.
type Type string

// Matches reports whether t is one that pattern names: the type itself, a
// prefix ending in "*", such as "message.*", or "*" for every type.
func (t Type) Matches(pattern string) bool {
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(string(t), prefix)
	}
	return string(t) == pattern
}

// MatchesAny reports whether t matches one of patterns, or patterns is
// empty, which takes every type.
func (t Type) MatchesAny(patterns []string) bool {
	if len(patterns) == 0 {
		return true
	}
	return slices.ContainsFunc(patterns, t.Matches)
}

// The types of event.
const (
	// MessageCreated tells of a message that a member sent: text, an
	// attachment or a custom kind. Its data is MessageData.
	MessageCreated Type = "message.created"
	// MessageEdited tells of a text replaced by its sender. Its data is
	// MessageChangeData.
	MessageEdited Type = "message.edited"
	// MessageRecalled tells of a message withdrawn, its content erased. Its
	// data is MessageChangeData.
	MessageRecalled Type = "message.recalled"
	// MessageReactionAdded and MessageReactionRemoved tell of a member who
	// reacted to a message with an emoji, or took one back. Their data is
	// ReactionData.
	MessageReactionAdded   Type = "message.reaction_added"
	MessageReactionRemoved Type = "message.reaction_removed"
	// MembersAdded tells of users added to a group. Its data is MembersData.
	MembersAdded Type = "members.added"
	// MembersRemoved tells of members who left a group or were removed from
	// it. Its data is MembersData.
	MembersRemoved Type = "members.removed"
	// MembersRoleChanged tells of members of a group given another role,
	// the owner's included. Its data is MembersData.
	MembersRoleChanged Type = "members.role_changed"
	// ConversationCreated tells of a direct conversation or group created,
	// with its first members. Its data is ConversationData.
	ConversationCreated Type = "conversation.created"
	// ConversationUpdated tells of a group renamed or given another
	// picture. Its data is ConversationData.
	ConversationUpdated Type = "conversation.updated"
	// ConversationDisbanded tells of a group deleted with its messages, by
	// its owner or when its last member left. Its data is ConversationData.
	ConversationDisbanded Type = "conversation.disbanded"
	// ConversationAttributesChanged tells of the attributes of a direct
	// conversation or group changed by the app's backend. Its data is
	// ConversationData, with every attribute after the change.
	ConversationAttributesChanged Type = "conversation.attributes_changed"
)

// Types lists every type lark sends.
var Types = []Type{
	MessageCreated, MessageEdited, MessageRecalled, MessageReactionAdded, MessageReactionRemoved,
	MembersAdded, MembersRemoved, MembersRoleChanged,
	ConversationCreated, ConversationUpdated, ConversationDisbanded, ConversationAttributesChanged,
}

// DefaultSubjectPrefix comes before the app and the type in the NATS
// subject of an event, when lark's events.subject_prefix is not set.
const DefaultSubjectPrefix = "lark.events"

// Subject returns the NATS subject that lark publishes the events of type t
// of app on: prefix, the app and the type, joined by dots, such as
// lark.events.<app>.message.created. An empty prefix means
// DefaultSubjectPrefix.
func Subject(prefix, app string, t Type) string {
	return orDefault(prefix) + "." + app + "." + string(t)
}

// Subjects returns the NATS subject filter of every event of app under
// prefix: lark.events.<app>.> by default. An empty app takes every app's,
// prefix and ".>". Filter on Subject(prefix, app, t) for one type alone, or
// a pattern such as lark.events.<app>.message.> for some.
func Subjects(prefix, app string) string {
	if app == "" {
		return orDefault(prefix) + ".>"
	}
	return orDefault(prefix) + "." + app + ".>"
}

func orDefault(prefix string) string {
	if prefix == "" {
		return DefaultSubjectPrefix
	}
	return prefix
}

// The headers of an event published to NATS, besides dove's envelope:
// Dove-Id, the event's ID, and Dove-Key, which names the conversation and
// orders its events.
const (
	// HeaderType holds the event's Type.
	HeaderType = "Lark-Event-Type"
	// HeaderApp holds the ID of the app whose conversation it is about.
	HeaderApp = "Lark-App-Id"
	// HeaderConversation holds the conversation's ID, in decimal.
	HeaderConversation = "Lark-Conversation-Id"
)

// Message is the body of an event, whose Data is that of its Type.
type Message[D any] struct {
	// ID identifies the event: the Dove-Id header of the NATS message. A
	// redelivery, or a publication repeated after a crash, carries the same
	// ID, so use it to drop an event already handled. It is not part of the
	// body.
	ID        string    `json:"-"`
	Type      Type      `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      D         `json:"data"`
}

// ConversationType says who talks in a conversation.
type ConversationType string

// The types of conversation.
const (
	// Direct is the conversation of two users; each pair has at most one.
	Direct ConversationType = "direct"
	// Group is a named conversation with an owner, admins and members.
	Group ConversationType = "group"
)

// Conversation names the conversation an event is about. The data of every
// event embeds it, so its fields come first in each.
type Conversation struct {
	AppID string `json:"appId"`
	// ConversationID is a snowflake, unique across apps. JSON carries it as
	// a string, as lark's HTTP API does.
	ConversationID   int64            `json:"conversationId,string"`
	ConversationType ConversationType `json:"conversationType"`
}

// Kind says what a message holds.
type Kind string

// The kinds of message that members send.
const (
	Text   Kind = "text"
	Image  Kind = "image"
	File   Kind = "file"
	Audio  Kind = "audio"
	Video  Kind = "video"
	Custom Kind = "custom"
)

// MessageData is the data of message.created.
type MessageData struct {
	Conversation
	// Seq numbers the message in its conversation: 1, 2, 3, … without gaps
	// across every event that carries a seq, edits, recalls, reactions
	// and member changes included. A receiver that sees a seq skip may have missed an
	// event.
	Seq int64 `json:"seq,string"`
	// MessageID is the message's snowflake, unique across conversations.
	MessageID   int64     `json:"messageId,string"`
	SenderID    string    `json:"senderId"`
	Kind        Kind      `json:"kind"`
	ClientMsgID string    `json:"clientMsgId"`
	CreatedAt   time.Time `json:"createdAt"`
	// Content is what the message says, nil when lark's
	// events.include_content is off.
	Content *Content `json:"content,omitempty"`
	// Mentions are the IDs of the users, or agents, that the message
	// addresses, without repeats, in the order the sender gave. lark does
	// not check that they are members or ward users. They are sent even
	// with events.include_content off, so that a receiver can route on them
	// without reading the text.
	Mentions []string `json:"mentions,omitempty"`
	// MentionAll addresses every member of the group.
	MentionAll bool `json:"mentionAll,omitempty"`
	// ReplyToSeq is the seq of the earlier message of the conversation that
	// this one answers, 0 for none.
	ReplyToSeq int64 `json:"replyToSeq,string,omitempty"`
	// StreamID is the stream that the sender wrote the message in, piece by
	// piece, before finishing it; 0 for a message sent at once.
	StreamID int64 `json:"streamId,string,omitempty"`
}

// Mentioned reports whether the message addresses id: by its ID, or with
// everyone.
func (d MessageData) Mentioned(id string) bool {
	return d.MentionAll || slices.Contains(d.Mentions, id)
}

// MessageChangeData is the data of message.edited and message.recalled.
type MessageChangeData struct {
	Conversation
	// Seq and MessageID are those of the edit or recall itself, which the
	// conversation numbers like a message.
	Seq       int64 `json:"seq,string"`
	MessageID int64 `json:"messageId,string"`
	// ActorID edited the message, its sender, or recalled it, its sender or
	// a moderator of the group.
	ActorID string `json:"actorId"`
	// TargetSeq is the seq of the message edited or recalled.
	TargetSeq int64     `json:"targetSeq,string"`
	At        time.Time `json:"at"`
	// Content is the new text of an edited message, nil for a recall and
	// when lark's events.include_content is off.
	Content *Content `json:"content,omitempty"`
	// Mentions and MentionAll are an edited message's mentions after the
	// edit, which replace those it had: none when both are empty. They are
	// sent even with events.include_content off, and are empty for a
	// recall.
	Mentions   []string `json:"mentions,omitempty"`
	MentionAll bool     `json:"mentionAll,omitempty"`
}

// ReactionData is the data of message.reaction_added and
// message.reaction_removed.
type ReactionData struct {
	Conversation
	// Seq and MessageID are those of the event itself, which the
	// conversation numbers like a message.
	Seq       int64 `json:"seq,string"`
	MessageID int64 `json:"messageId,string"`
	// ActorID reacted, or took their reaction back.
	ActorID string `json:"actorId"`
	// TargetSeq is the seq of the message reacted to.
	TargetSeq int64 `json:"targetSeq,string"`
	// Emoji is one emoji, fully qualified, as Unicode calls it, so that
	// the same emoji is the same string. It is empty when lark's
	// events.include_content is off.
	Emoji string `json:"emoji,omitempty"`
	// Count is how many members have the emoji on the message after the
	// change.
	Count int       `json:"count"`
	At    time.Time `json:"at"`
}

// Reason says why members left a group.
type Reason string

// The reasons of members.removed.
const (
	// Left is a member leaving, or a user deleted in ward, whose groups
	// lark leaves for them.
	Left Reason = "left"
	// Removed is an owner or admin removing a member.
	Removed Reason = "removed"
)

// Role is a member's standing in a group.
type Role string

// The roles of members.role_changed.
const (
	Owner  Role = "owner"
	Admin  Role = "admin"
	Member Role = "member"
)

// MembersData is the data of members.added, members.removed and
// members.role_changed.
type MembersData struct {
	Conversation
	// Seq and MessageID are those of the system message that tells the
	// members.
	Seq       int64 `json:"seq,string"`
	MessageID int64 `json:"messageId,string"`
	// ActorID made the change, or left.
	ActorID string `json:"actorId"`
	// UserIDs are the users added, removed or given the role.
	UserIDs []string `json:"userIds"`
	// Reason says why members.removed's users went.
	Reason Reason `json:"reason,omitempty"`
	// Role is what members.role_changed's users became. A new owner is
	// told alone; the former owner became an admin, or left.
	Role Role      `json:"role,omitempty"`
	At   time.Time `json:"at"`
}

// ConversationData is the data of conversation.created,
// conversation.updated, conversation.disbanded and
// conversation.attributes_changed.
type ConversationData struct {
	Conversation
	// Seq and MessageID are those of the system message that tells the
	// members, absent where none does: of a direct conversation created and
	// of a group disbanded.
	Seq       int64 `json:"seq,string,omitempty"`
	MessageID int64 `json:"messageId,string,omitempty"`
	// ActorID created, updated or disbanded the conversation, or was its
	// last member and left.
	ActorID string `json:"actorId"`
	// Name and AvatarKey are a group's after the change.
	Name      string `json:"name,omitempty"`
	AvatarKey string `json:"avatarKey,omitempty"`
	// MemberIDs are the members of a conversation created, its creator
	// first.
	MemberIDs []string `json:"memberIds,omitempty"`
	// Attributes are every attribute of the conversation after
	// conversation.attributes_changed, which replace those it had: none
	// when empty.
	Attributes map[string]string `json:"attributes,omitempty"`
	At         time.Time         `json:"at"`
}

// Content is what a message says. Which field is set depends on its Kind.
type Content struct {
	Text       string      `json:"text,omitempty"`
	Attachment *Attachment `json:"attachment,omitempty"`
	Custom     *CustomData `json:"custom,omitempty"`
}

// Attachment is an uploaded file that a message refers to. Its bytes are in
// lark's bucket: ask lark's GetDownloadURL for them.
type Attachment struct {
	Key          string `json:"key"`
	ContentType  string `json:"contentType,omitempty"`
	Size         int64  `json:"size,omitempty"`
	Name         string `json:"name,omitempty"`
	Width        int32  `json:"width,omitempty"`
	Height       int32  `json:"height,omitempty"`
	DurationMS   int32  `json:"durationMs,omitempty"`
	ThumbnailKey string `json:"thumbnailKey,omitempty"`
	Caption      string `json:"caption,omitempty"`
}

// CustomData is the payload of a message kind that the app defines.
type CustomData struct {
	Type string `json:"type"`
	// Data travels in base64, as encoding/json carries bytes.
	Data         []byte `json:"data,omitempty"`
	FallbackText string `json:"fallbackText,omitempty"`
}
