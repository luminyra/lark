package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// setFlag changes a flag of the caller's own membership of a conversation
// with set, which reports whether it changed, and records the change for
// the caller's devices: what Hide, Unhide and SetMuted share.
func (s *Service) setFlag(ctx context.Context, caller Caller, id int64, t chat.ChangeType, set func(*chat.Membership) bool) error {
	c, m, err := s.member(ctx, caller, id, false)
	if err != nil || !set(&m) {
		return err
	}
	if err := s.o.Store.UpdateMember(ctx, m); err != nil {
		return err
	}
	return s.record(ctx, caller, change(c, caller.User, t, chat.ChangeData{Muted: m.Muted}))
}
