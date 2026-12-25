// Package event is what lark tells other backends: the body of the message
// that lark publishes to NATS JetStream when a conversation gets a message,
// an edit, a recall or a reaction, when its members change, when it is created,
// renamed or disbanded, and when a member reports messages and an operator
// settles the report.
//
// It depends on the standard library and github.com/luminyra/dove/envelope
// alone, which itself needs no other module, so that any service can decode
// lark's events. Handlers gives each event to a function of its type; Decode
// and TypeOf decode a body by hand.
package event

import (
	"cmp"
	"slices"
	"time"

	"github.com/luminyra/dove/envelope"
)

// Type says what an event tells of. lark may add types, which a receiver
// acknowledges and ignores.
type Type = envelope.Type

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
	// with its first members and attributes. Its data is ConversationData.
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
	// ReportCreated tells of a member who reported messages of others to the
	// app's operators, and ReportSettled of an operator who dismissed the
	// report or acted on it. Their data is ReportData.
	ReportCreated Type = "report.created"
	ReportSettled Type = "report.settled"
)

// Types lists every type lark sends.
var Types = []Type{
	MessageCreated, MessageEdited, MessageRecalled, MessageReactionAdded, MessageReactionRemoved,
	MembersAdded, MembersRemoved, MembersRoleChanged,
	ConversationCreated, ConversationUpdated, ConversationDisbanded, ConversationAttributesChanged,
	ReportCreated, ReportSettled,
}

// DefaultSubjectPrefix comes before the app and the type in the NATS
// subject of an event, when lark's events.subject_prefix is not set.
const DefaultSubjectPrefix = "lark.events"

// Subject returns the NATS subject that lark publishes the events of type t
// of app on: prefix, the app and the type, joined by dots, such as
// lark.events.<app>.message.created. An empty prefix means
// DefaultSubjectPrefix.
func Subject(prefix, app string, t Type) string {
	return envelope.Subject(cmp.Or(prefix, DefaultSubjectPrefix), app, t)
}

// Subjects returns the NATS subject filter of every event of app under
// prefix: lark.events.<app>.> by default. An empty app takes every app's,
// prefix and ".>". Filter on Subject(prefix, app, t) for one type alone, or
// a pattern such as lark.events.<app>.message.> for some.
func Subjects(prefix, app string) string {
	return envelope.Subjects(cmp.Or(prefix, DefaultSubjectPrefix), app)
}

// The headers of an event published to NATS, besides dove's envelope:
// Dove-Id, the event's ID, and Dove-Key, which names the conversation, or the
// report, and orders its events.
const (
	// HeaderType holds the event's Type.
	HeaderType = "Lark-Event-Type"
	// HeaderApp holds the ID of the app whose conversation it is about.
	HeaderApp = "Lark-App-Id"
	// HeaderConversation holds the conversation's ID, in decimal.
	HeaderConversation = "Lark-Conversation-Id"
)

// Message is the body of an event, whose Data is that of its Type. Its ID,
// the Dove-Id header of the NATS message, identifies the event: a
// redelivery, or a publication repeated after a crash, carries the same ID,
// so use it to drop an event already handled. It is not part of the body.
type Message[D any] = envelope.Message[D]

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
	// UserID is who did what the event tells of: the SenderID or ActorID of
	// its data, under the name that every service's events share. It is
	// absent when the app's backend or an operator of lark did it.
	UserID string `json:"userId,omitempty"`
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
	CreateTime  time.Time `json:"createTime"`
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
	// a moderator of the group. It is empty when an operator recalled it.
	ActorID string `json:"actorId"`
	// TargetSeq is the seq of the message edited or recalled.
	TargetSeq int64     `json:"targetSeq,string"`
	Time      time.Time `json:"time"`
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
	Time  time.Time `json:"time"`
}

// Reason says why members left a group.
type Reason string

// The reasons of members.removed.
const (
	// Left is a member leaving, or a user deleted in ward, whose groups
	// lark leaves for them.
	Left Reason = "left"
	// Removed is an owner or admin, or an operator, removing a member.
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
	// ActorID made the change, or left. It is empty when the app's backend
	// or an operator made it.
	ActorID string `json:"actorId"`
	// UserIDs are the users added, removed or given the role.
	UserIDs []string `json:"userIds"`
	// Reason says why members.removed's users went.
	Reason Reason `json:"reason,omitempty"`
	// Role is what members.role_changed's users became. A new owner is
	// told alone; the former owner became an admin, or left.
	Role Role      `json:"role,omitempty"`
	Time time.Time `json:"time"`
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
	// last member and left. It is empty when the app's backend or an
	// operator did it.
	ActorID string `json:"actorId"`
	// Name and AvatarKey are a group's after the change.
	Name      string `json:"name,omitempty"`
	AvatarKey string `json:"avatarKey,omitempty"`
	// MemberIDs are the members of a conversation created, its creator
	// first.
	MemberIDs []string `json:"memberIds,omitempty"`
	// Attributes are every attribute of the conversation after
	// conversation.attributes_changed, which replace those it had: none
	// when empty. Of a group created, they are those that the app's backend
	// made it with.
	Attributes map[string]string `json:"attributes,omitempty"`
	Time       time.Time         `json:"time"`
}

// Outcome says what an operator made of a report.
type Outcome string

// The outcomes of report.settled.
const (
	// Dismissed is an operator finding nothing to do.
	Dismissed Outcome = "dismissed"
	// Upheld is an operator recalling the messages, or silencing members, or
	// both.
	Upheld Outcome = "upheld"
)

// ReportData is the data of report.created and report.settled. It says
// nothing of what the messages, the reporter's note or the operator's reason
// say. Its UserID is the reporter of report.created, and absent from
// report.settled, which no user did.
type ReportData struct {
	Conversation
	// ReportID is the report's snowflake.
	ReportID int64 `json:"reportId,string"`
	// Kind is what the reporter chose of the kinds in lark's configuration,
	// such as spam.
	Kind string `json:"kind"`
	// ReporterID reported the messages, and is empty once ward deleted them.
	ReporterID string `json:"reporterId,omitempty"`
	// UserIDs sent the messages, without those whom ward deleted.
	UserIDs []string `json:"userIds"`
	// MessageCount is how many messages the report is of.
	MessageCount int `json:"messageCount"`
	// Outcome is that of report.settled.
	Outcome Outcome `json:"outcome,omitempty"`
	// RecalledCount is how many of the messages operators recalled, and
	// SilencedIDs are the users of UserIDs whom settling the report silenced.
	RecalledCount int       `json:"recalledCount,omitempty"`
	SilencedIDs   []string  `json:"silencedIds,omitempty"`
	Time          time.Time `json:"time"`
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
