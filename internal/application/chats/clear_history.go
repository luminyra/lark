package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// ClearHistory clears the caller's own history of a conversation through
// seq Through, which must not be past its newest message, so a retry never
// clears what arrived since. What the caller cleared only grows; clearing
// also reads the conversation up to Through, without a receipt to anyone.
// Other members keep their history. The caller's devices hear of it in
// their change log.
type ClearHistory struct {
	Caller
	ConversationID int64
	Through        int64
}

// Cleared is a member's state after ClearHistory.
type Cleared struct {
	ClearedThrough int64
	ReadSeq        int64
	Unread         int64
}

// Validate checks the conversation and the seq.
func (c ClearHistory) Validate() error {
	if err := checkID(c.ConversationID); err != nil {
		return err
	}
	if c.Through <= 0 {
		return chat.Invalid("through_seq", "through_seq is required")
	}
	return nil
}

type clearHistoryHandler struct{ s *Service }

func (h clearHistoryHandler) Handle(ctx context.Context, in ClearHistory) (Cleared, error) {
	s, through := h.s, in.Through
	c, m, err := s.member(ctx, in.Caller, in.ConversationID, false)
	if err != nil {
		return Cleared{}, err
	}
	if through > c.MaxSeq {
		return Cleared{}, chat.Invalid("through_seq", "through_seq is past the newest message")
	}
	// Like MarkRead, the moves are conditional updates of the member's row,
	// so devices clearing at once end at the highest.
	cleared, err := s.o.Store.MoveCleared(ctx, c.ID, m.UserID, through)
	if err != nil {
		return Cleared{}, err
	}
	if through > m.ReadSeq {
		count, err := s.o.Store.CountAt(ctx, c.ID, through)
		if err != nil {
			return Cleared{}, err
		}
		if _, err := s.o.Store.MoveRead(ctx, c.ID, m.UserID, through, count); err != nil {
			return Cleared{}, err
		}
	}
	if m, err = s.o.Store.Member(ctx, c.ID, m.UserID); err != nil {
		return Cleared{}, err
	}
	out := Cleared{ClearedThrough: m.ClearedThrough, ReadSeq: m.ReadSeq, Unread: m.Unread(c)}
	if !cleared {
		return out, nil
	}
	return out, s.record(ctx, in.Caller, change(c, in.User, chat.ChangeCleared, chat.ChangeData{
		ClearedThrough: out.ClearedThrough, ReadSeq: out.ReadSeq, Unread: out.Unread,
	}))
}

// ClearHistory runs the ClearHistory command.
func (s *Service) ClearHistory(ctx context.Context, caller Caller, id, through int64) (Cleared, error) {
	return s.cmd.clearHistory.Handle(ctx, ClearHistory{caller, id, through})
}
