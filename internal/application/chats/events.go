package chats

import (
	"slices"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Caller is who makes a request: a user of an app on a session of one of
// their devices, as ward's access token or pier's headers say.
type Caller struct {
	App      string
	User     string
	Session  string
	Device   string
	Platform string
}

// MessageEvent is a committed message or event, to be delivered to the
// members of its conversation, and to Also, users who are no longer
// members but should hear of it, such as one who was removed. The
// sender's devices get it too, except the session it came from.
type MessageEvent struct {
	App     string                `json:"app"`
	Type    chat.ConversationType `json:"type"`
	Message chat.Message          `json:"message"`
	Session string                `json:"session,omitempty"`
	Also    []string              `json:"also,omitempty"`
	// Notify, for a message that counts as unread, asks for push
	// notifications to the members who do not have the app open, as the
	// delivery finds them.
	Notify *NotifyEvent `json:"notify,omitempty"`
}

// ReceiptEvent tells the other members of a conversation that a member
// read up to a seq.
type ReceiptEvent struct {
	App            string    `json:"app"`
	ConversationID int64     `json:"conversation_id"`
	UserID         string    `json:"user_id"`
	ReadSeq        int64     `json:"read_seq"`
	At             time.Time `json:"at"`
}

// ChangeEvent tells users that their change logs grew, so that their
// devices sync. The session it came from, if any, is left out.
type ChangeEvent struct {
	App            string          `json:"app"`
	Users          []string        `json:"users"`
	ConversationID int64           `json:"conversation_id"`
	Type           chat.ChangeType `json:"type"`
	Actor          string          `json:"actor,omitempty"`
	Session        string          `json:"session,omitempty"`
}

// NotifyEvent asks for push notifications of a message to the members who
// do not have the app open. It travels with its MessageEvent.
type NotifyEvent struct {
	App            string    `json:"app"`
	ConversationID int64     `json:"conversation_id"`
	Seq            int64     `json:"seq"`
	SenderID       string    `json:"sender_id"`
	Kind           chat.Kind `json:"kind"`
	// Preview is the text a notification may show, empty when the
	// operator hides message content.
	Preview string    `json:"preview,omitempty"`
	At      time.Time `json:"at"`
	// Mentions and MentionAll are the message's: a mentioned member gets
	// the notification even with the conversation muted.
	Mentions   []string `json:"mentions,omitempty"`
	MentionAll bool     `json:"mention_all,omitempty"`
}

// Mentioned reports whether the message mentions user, by ID or with
// everyone.
func (e NotifyEvent) Mentioned(user string) bool {
	return e.MentionAll || slices.Contains(e.Mentions, user)
}

// ConversationEvent tells other backends of a direct conversation created,
// with Members, or of a group disbanded by Actor, its owner or its last
// member.
type ConversationEvent struct {
	Conversation chat.Conversation
	Disbanded    bool
	Actor        string
	Members      []string
	At           time.Time
}

// TypingEvent tells Users that a member is typing, or stopped.
type TypingEvent struct {
	App            string
	ConversationID int64
	UserID         string
	Session        string
	Typing         bool
	Expires        time.Time
	Users          []string
}

// StreamEvent tells the members of a conversation that a stream grew,
// with Delta, or started or ended, without. The session it came from, if
// any, is left out.
type StreamEvent struct {
	App     string                `json:"app"`
	Type    chat.ConversationType `json:"type"`
	Session string                `json:"session,omitempty"`
	// Stream is the stream after the change, without its text.
	Stream chat.Stream  `json:"stream"`
	Delta  *StreamDelta `json:"delta,omitempty"`
}

// StreamDelta is how a stream's text, as the word filter lets the members
// see it, grew: Text follows what they had, or, with Replace, is the whole
// of it.
type StreamDelta struct {
	Index   int    `json:"index"`
	Text    string `json:"text,omitempty"`
	Replace bool   `json:"replace,omitempty"`
}
