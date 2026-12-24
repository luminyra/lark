package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Unhide puts a conversation that the caller hid back on their list, on all
// their devices. One that is not hidden stays as it is.
type Unhide struct {
	Caller
	ConversationID int64
}

// Validate checks the conversation.
func (c Unhide) Validate() error { return checkID(c.ConversationID) }

type unhideHandler struct{ s *Service }

func (h unhideHandler) Handle(ctx context.Context, in Unhide) (struct{}, error) {
	return struct{}{}, h.s.setFlag(ctx, in.Caller, in.ConversationID, chat.ChangeUnhidden, func(m *chat.Membership) bool {
		changed := m.Hidden
		m.Hidden = false
		return changed
	})
}

// Unhide runs the Unhide command.
func (s *Service) Unhide(ctx context.Context, caller Caller, id int64) error {
	_, err := s.cmd.unhide.Handle(ctx, Unhide{caller, id})
	return err
}
