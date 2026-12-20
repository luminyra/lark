package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// SetAttributes sets and removes attributes of a conversation of the
// admin's app, and returns its attributes after it and the seq of the
// AttributesChanged System message that tells the members, 0 when nothing
// changed. Only the app's backend changes attributes: they are its own
// metadata, such as which agent answers in a conversation, which its users
// must not be able to redirect.
type SetAttributes struct {
	Admin
	ConversationID int64
	Set            map[string]string
	Remove         []string
}

// AttributesSet is a conversation's attributes after SetAttributes.
type AttributesSet struct {
	Attributes map[string]string
	// Seq is the seq of the System message that told of the change, 0
	// when nothing changed.
	Seq int64
}

// Validate checks the conversation.
func (c SetAttributes) Validate() error { return checkID(c.ConversationID) }

type setAttributesHandler struct{ s *Service }

// prepare checks the change against the limits of attributes.
func (h setAttributesHandler) prepare(c SetAttributes) (SetAttributes, error) {
	return c, h.s.o.Attributes.CheckChange(c.Set, c.Remove)
}

func (h setAttributesHandler) Handle(ctx context.Context, in SetAttributes) (AttributesSet, error) {
	s := h.s
	c, err := s.o.Store.LockConversation(ctx, in.App, in.ConversationID)
	if err != nil {
		return AttributesSet{}, err
	}
	next, changed, err := s.o.Attributes.ChangeAttributes(c.Attributes, in.Set, in.Remove)
	if err != nil || !changed {
		return AttributesSet{Attributes: next}, err
	}
	c.Attributes = next
	m, err := s.system(ctx, &c, Caller{App: in.App}, chat.SystemEvent{Type: chat.AttributesChanged, Attributes: next})
	return AttributesSet{Attributes: next, Seq: m.Seq}, err
}

// SetAttributes runs the SetAttributes command, and returns the attributes
// and the seq.
func (s *Service) SetAttributes(ctx context.Context, admin Admin, id int64, set map[string]string, remove []string) (map[string]string, int64, error) {
	out, err := s.cmd.setAttributes.Handle(ctx, SetAttributes{admin, id, set, remove})
	if err != nil {
		return nil, 0, err
	}
	return out.Attributes, out.Seq, nil
}
