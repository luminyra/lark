package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// SetMuted turns push notifications of a conversation off or on for the
// caller.
type SetMuted struct {
	Caller
	ConversationID int64
	Muted          bool
}

// Validate checks the conversation.
func (c SetMuted) Validate() error { return checkID(c.ConversationID) }

type setMutedHandler struct{ s *Service }

func (h setMutedHandler) Handle(ctx context.Context, in SetMuted) (struct{}, error) {
	return struct{}{}, h.s.setFlag(ctx, in.Caller, in.ConversationID, chat.ChangeMuted, func(m *chat.Membership) bool {
		changed := m.Muted != in.Muted
		m.Muted = in.Muted
		return changed
	})
}

// SetMuted runs the SetMuted command.
func (s *Service) SetMuted(ctx context.Context, caller Caller, id int64, muted bool) error {
	_, err := s.cmd.setMuted.Handle(ctx, SetMuted{caller, id, muted})
	return err
}
