package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Hide takes a conversation off the caller's list until its next message, or
// Unhide.
type Hide struct {
	Caller
	ConversationID int64
}

// Validate checks the conversation.
func (c Hide) Validate() error { return checkID(c.ConversationID) }

type hideHandler struct{ s *Service }

func (h hideHandler) Handle(ctx context.Context, in Hide) (struct{}, error) {
	return struct{}{}, h.s.setFlag(ctx, in.Caller, in.ConversationID, chat.ChangeHidden, func(m *chat.Membership) bool {
		changed := !m.Hidden
		m.Hidden = true
		return changed
	})
}

// Hide runs the Hide command.
func (s *Service) Hide(ctx context.Context, caller Caller, id int64) error {
	_, err := s.cmd.hide.Handle(ctx, Hide{caller, id})
	return err
}
