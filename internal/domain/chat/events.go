package chat

import (
	"strconv"
	"time"

	"github.com/luminyra/writ"
)

// The domain events that the use cases raise, with writ.Raise, in the
// transaction of the change they tell of. Each is about one conversation,
// its aggregate. What leaves lark, the bodies of
// github.com/luminyra/lark/event, is mapped from them when the command
// commits; delivery to devices is staged apart, as the use cases go.
const (
	// EventPosted names a MessagePosted.
	EventPosted = "conversation.message_posted"
	// EventDirectCreated names a DirectCreated.
	EventDirectCreated = "conversation.direct_created"
	// EventDisbanded names a Disbanded.
	EventDisbanded = "conversation.disbanded"
)

// MessagePosted tells that a conversation numbered a message: one a member
// sent, an edit, a recall, a reaction or a System message. Its version is the
// message's seq, which numbers every change of the conversation in order.
type MessagePosted struct {
	writ.EventMeta
	App     string
	Type    ConversationType
	Message Message
}

// Posted returns the MessagePosted of m, committed in a conversation of app
// of type t.
func Posted(app string, t ConversationType, m Message) *MessagePosted {
	return &MessagePosted{
		EventMeta: meta(EventPosted, m.ConversationID, m.Seq, m.CreatedAt),
		App:       app, Type: t, Message: m,
	}
}

// DirectCreated tells that a direct conversation was created, by Actor,
// with Members, the pair. It numbers no message.
type DirectCreated struct {
	writ.EventMeta
	Conversation Conversation
	Actor        string
	Members      []string
}

// DirectOpened returns the DirectCreated of c, created by actor at at.
func DirectOpened(c Conversation, actor string, members []string, at time.Time) *DirectCreated {
	return &DirectCreated{EventMeta: meta(EventDirectCreated, c.ID, 0, at), Conversation: c, Actor: actor, Members: members}
}

// Disbanded tells that a group was deleted with its messages, by Actor,
// its owner or its last member. Conversation is the group as it was.
type Disbanded struct {
	writ.EventMeta
	Conversation Conversation
	Actor        string
}

// GroupDisbanded returns the Disbanded of c, by actor at at.
func GroupDisbanded(c Conversation, actor string, at time.Time) *Disbanded {
	return &Disbanded{EventMeta: meta(EventDisbanded, c.ID, 0, at), Conversation: c, Actor: actor}
}

func meta(name string, conversation, version int64, at time.Time) writ.EventMeta {
	return writ.EventMeta{Name: name, Aggregate: strconv.FormatInt(conversation, 10), Version: version, At: at}
}
