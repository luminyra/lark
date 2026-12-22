package event

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// ErrMalformed marks a body that is not an event, which no retry can
// handle: a consumer should drop it, such as by wrapping the error in
// dove.Permanent.
var ErrMalformed = errors.New("lark/event: malformed event body")

// TypeOf returns the type of the event in body.
func TypeOf(body []byte) (Type, error) {
	var head struct {
		Type Type `json:"type"`
	}
	if err := json.Unmarshal(body, &head); err != nil {
		return "", fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	return head.Type, nil
}

// Decode decodes body, the event whose ID is id, as a Message of D, the data
// of its type.
func Decode[D any](id string, body []byte) (Message[D], error) {
	var m Message[D]
	if err := json.Unmarshal(body, &m); err != nil {
		return Message[D]{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	m.ID = id
	return m, nil
}

// Handlers are the functions told of lark's events. A function's error
// makes the broker deliver the event again, so an event may arrive twice,
// always with the same ID: drop one already handled. A nil function drops
// its events, as do the types lark adds later.
type Handlers struct {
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
}

// Handle gives the event of body, whose ID is id, to the function of its
// type. A body that is not an event fails with an error matching
// ErrMalformed.
func (h Handlers) Handle(ctx context.Context, id string, body []byte) error {
	t, err := TypeOf(body)
	if err != nil {
		return err
	}
	switch t {
	case MessageCreated:
		return deliver(ctx, id, body, h.Message)
	case MessageEdited, MessageRecalled:
		return deliver(ctx, id, body, h.MessageChanged)
	case MessageReactionAdded, MessageReactionRemoved:
		return deliver(ctx, id, body, h.Reaction)
	case MembersAdded, MembersRemoved, MembersRoleChanged:
		return deliver(ctx, id, body, h.Members)
	case ConversationCreated, ConversationUpdated, ConversationDisbanded, ConversationAttributesChanged:
		return deliver(ctx, id, body, h.Conversation)
	}
	return nil
}

func deliver[D any](ctx context.Context, id string, body []byte, fn func(context.Context, Message[D]) error) error {
	if fn == nil {
		return nil
	}
	m, err := Decode[D](id, body)
	if err != nil {
		return err
	}
	return fn(ctx, m)
}
