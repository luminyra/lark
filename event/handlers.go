package event

import (
	"context"

	"github.com/luminyra/dove/envelope"
)

// ErrMalformed marks a body that is not an event, which no retry can
// handle: a consumer should drop it, such as by wrapping the error in
// dove.Permanent.
var ErrMalformed = envelope.ErrMalformed

// TypeOf returns the type of the event in body.
func TypeOf(body []byte) (Type, error) { return envelope.TypeOf(body) }

// Decode decodes body, the event whose ID is id, as a Message of D, the data
// of its type.
func Decode[D any](id string, body []byte) (Message[D], error) {
	return envelope.Decode[D](id, body)
}

// Handlers are the functions told of lark's events. A function's error
// makes the broker deliver the event again, so an event may arrive twice,
// always with the same ID: drop one already handled. A nil function drops
// its events, as do the types lark adds later.
type Handlers struct {
	// AppID is the app that the receiver serves. An event of any other fails
	// with ErrMalformed, so that it is logged and dropped. Empty takes
	// the events of every app.
	AppID string
	// Message is told of message.created.
	Message func(ctx context.Context, m Message[MessageData]) error
	// MessageChanged is told of message.edited and message.recalled, as the
	// event's Type says.
	MessageChanged func(ctx context.Context, m Message[MessageChangeData]) error
	// Reaction is told of message.reaction_added and
	// message.reaction_removed.
	Reaction func(ctx context.Context, m Message[ReactionData]) error
	// Members is told of members.added, members.removed and
	// members.role_changed.
	Members func(ctx context.Context, m Message[MembersData]) error
	// Conversation is told of conversation.created, conversation.updated,
	// conversation.disbanded and conversation.attributes_changed.
	Conversation func(ctx context.Context, m Message[ConversationData]) error
	// Report is told of report.created and report.settled.
	Report func(ctx context.Context, m Message[ReportData]) error
}

// Handle gives the event of body, whose ID is id, to the function of its
// type. A body that is not an event fails with an error matching
// ErrMalformed.
func (h Handlers) Handle(ctx context.Context, id string, body []byte) error {
	t, err := TypeOf(body)
	if err != nil {
		return err
	}
	if err := envelope.ForApp(body, h.AppID); err != nil {
		return err
	}
	switch t {
	case MessageCreated:
		return envelope.Deliver(ctx, id, body, h.Message)
	case MessageEdited, MessageRecalled:
		return envelope.Deliver(ctx, id, body, h.MessageChanged)
	case MessageReactionAdded, MessageReactionRemoved:
		return envelope.Deliver(ctx, id, body, h.Reaction)
	case MembersAdded, MembersRemoved, MembersRoleChanged:
		return envelope.Deliver(ctx, id, body, h.Members)
	case ConversationCreated, ConversationUpdated, ConversationDisbanded, ConversationAttributesChanged:
		return envelope.Deliver(ctx, id, body, h.Conversation)
	case ReportCreated, ReportSettled:
		return envelope.Deliver(ctx, id, body, h.Report)
	}
	return nil
}
