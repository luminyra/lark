package chats

import (
	"context"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// SetPinned pins a conversation to the top of the caller's list, or unpins
// it, and returns the pin time after it, zero when unpinned. Pinning again
// keeps the first time, so the order stays. The caller's devices hear of
// it in their change log.
type SetPinned struct {
	Caller
	ConversationID int64
	Pinned         bool
}

// Validate checks the conversation.
func (c SetPinned) Validate() error { return checkID(c.ConversationID) }

type setPinnedHandler struct{ s *Service }

func (h setPinnedHandler) Handle(ctx context.Context, in SetPinned) (time.Time, error) {
	s := h.s
	c, m, err := s.member(ctx, in.Caller, in.ConversationID, false)
	if err != nil {
		return time.Time{}, err
	}
	at, changed, err := s.o.Store.SetPinned(ctx, c.ID, m.UserID, in.Pinned)
	if err != nil {
		return time.Time{}, err
	}
	if !changed {
		// As it was, or as another device left it meanwhile.
		m, err = s.o.Store.Member(ctx, c.ID, m.UserID)
		return m.PinnedAt, err
	}
	return at, s.record(ctx, in.Caller, change(c, in.User, chat.ChangePinned, chat.ChangeData{PinnedAt: at}))
}

// SetPinned runs the SetPinned command.
func (s *Service) SetPinned(ctx context.Context, caller Caller, id int64, pinned bool) (time.Time, error) {
	return s.cmd.setPinned.Handle(ctx, SetPinned{caller, id, pinned})
}
