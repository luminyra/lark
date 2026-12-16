package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Cleared is a member's state after ClearHistory.
type Cleared struct {
	ClearedThrough int64
	ReadSeq        int64
	Unread         int64
}

// ClearHistory clears the caller's own history of a conversation through
// seq through, which must not be past its newest message, so a retry
// never clears what arrived since. What the caller cleared only grows;
// clearing also reads the conversation up to through, without a receipt
// to anyone. Other members keep their history. The caller's devices hear
// of it in their change log.
func (s *Service) ClearHistory(ctx context.Context, caller Caller, id, through int64) (Cleared, error) {
	if err := checkID(id); err != nil {
		return Cleared{}, err
	}
	if through <= 0 {
		return Cleared{}, chat.Invalid("through_seq", "through_seq is required")
	}
	var out Cleared
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.member(ctx, caller, id, false)
		if err != nil {
			return err
		}
		if through > c.MaxSeq {
			return chat.Invalid("through_seq", "through_seq is past the newest message")
		}
		// Like MarkRead, the moves are conditional updates of the member's
		// row, so devices clearing at once end at the highest.
		cleared, err := s.o.Store.MoveCleared(ctx, c.ID, m.UserID, through)
		if err != nil {
			return err
		}
		if through > m.ReadSeq {
			count, err := s.o.Store.CountAt(ctx, c.ID, through)
			if err != nil {
				return err
			}
			if _, err := s.o.Store.MoveRead(ctx, c.ID, m.UserID, through, count); err != nil {
				return err
			}
		}
		if m, err = s.o.Store.Member(ctx, c.ID, m.UserID); err != nil {
			return err
		}
		out = Cleared{ClearedThrough: m.ClearedThrough, ReadSeq: m.ReadSeq, Unread: m.Unread(c)}
		if !cleared {
			return nil
		}
		return s.record(ctx, caller, change(c, caller.User, chat.ChangeCleared, chat.ChangeData{
			ClearedThrough: out.ClearedThrough, ReadSeq: out.ReadSeq, Unread: out.Unread,
		}))
	})
	return out, err
}
