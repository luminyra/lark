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
func (s *Service) SetAttributes(ctx context.Context, admin Admin, id int64, set map[string]string, remove []string) (map[string]string, int64, error) {
	if err := checkID(id); err != nil {
		return nil, 0, err
	}
	if err := s.o.Attributes.CheckChange(set, remove); err != nil {
		return nil, 0, err
	}
	var attributes map[string]string
	var seq int64
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, err := s.o.Store.LockConversation(ctx, admin.App, id)
		if err != nil {
			return err
		}
		next, changed, err := s.o.Attributes.ChangeAttributes(c.Attributes, set, remove)
		if err != nil {
			return err
		}
		attributes = next
		if !changed {
			return nil
		}
		c.Attributes = next
		m, err := s.system(ctx, &c, Caller{App: admin.App}, chat.SystemEvent{Type: chat.AttributesChanged, Attributes: next})
		seq = m.Seq
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	return attributes, seq, nil
}

// Attributes returns the attributes of a conversation of the admin's app.
func (s *Service) Attributes(ctx context.Context, admin Admin, id int64) (map[string]string, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	c, err := s.o.Store.Conversation(ctx, admin.App, id)
	if err != nil {
		return nil, err
	}
	if c.Attributes == nil {
		return map[string]string{}, nil
	}
	return c.Attributes, nil
}

// checkFilter validates the attribute filter of a list: both or neither of
// its key and value.
func (s *Service) checkFilter(f *AttributeFilter) error {
	if f == nil {
		return nil
	}
	if err := s.o.Attributes.CheckAttributeKey("attribute_key", f.Key); err != nil {
		return err
	}
	return s.o.Attributes.CheckAttributeValue("attribute_value", f.Value)
}
