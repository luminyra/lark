package chats

import (
	"context"
	"errors"

	"github.com/luminyra/lark/internal/domain/chat"
)

// MarkRead moves the caller's read position up to Seq, or the newest
// message when Seq is 0 or beyond it, and returns the position and unread
// count after it. A position never moves back. It also ends the caller's mark
// of MarkUnread, whether the position moves or not. Either is recorded in
// the caller's change log for their other devices; the move alone is told to
// the other member of a direct conversation, or of a small group with
// receipts on.
type MarkRead struct {
	Caller
	ConversationID int64
	Seq            int64
}

// ReadPosition is a member's read position and unread count.
type ReadPosition struct {
	ReadSeq int64
	Unread  int64
}

// Validate checks the conversation and the seq.
func (c MarkRead) Validate() error {
	if err := checkID(c.ConversationID); err != nil {
		return err
	}
	if c.Seq < 0 {
		return chat.Invalid("seq", "seq must not be negative")
	}
	return nil
}

type markReadHandler struct{ s *Service }

func (h markReadHandler) Handle(ctx context.Context, in MarkRead) (ReadPosition, error) {
	s, caller, seq := h.s, in.Caller, in.Seq
	c, m, err := s.member(ctx, caller, in.ConversationID, false)
	if err != nil {
		return ReadPosition{}, err
	}
	if seq == 0 || seq > c.MaxSeq {
		seq = c.MaxSeq
	}
	moved := false
	if seq > m.ReadSeq {
		count, err := s.o.Store.CountAt(ctx, c.ID, seq)
		if err != nil {
			return ReadPosition{}, err
		}
		// Another device may have moved it further meanwhile.
		if moved, err = s.o.Store.MoveRead(ctx, c.ID, m.UserID, seq, count); err != nil {
			return ReadPosition{}, err
		}
		if moved {
			m.ReadSeq, m.ReadCount = seq, count
		}
	}
	ended := false
	if moved || m.MarkedUnread {
		// The change of a move ends the mark on the caller's devices, so it
		// ends here too, even one made since the membership was read.
		if ended, err = s.o.Store.SetMarkedUnread(ctx, c.ID, m.UserID, false); err != nil {
			return ReadPosition{}, err
		}
	}
	if ended && !moved {
		// The row is locked now: its position is the one to record.
		if m, err = s.o.Store.Member(ctx, c.ID, m.UserID); err != nil {
			return ReadPosition{}, err
		}
	}
	read := ReadPosition{m.ReadSeq, m.Unread(c)}
	if !moved && !ended {
		return read, nil
	}
	if err := s.record(ctx, caller, change(c, caller.User, chat.ChangeRead, chat.ChangeData{ReadSeq: read.ReadSeq, Unread: read.Unread})); err != nil {
		return ReadPosition{}, err
	}
	if !moved {
		return read, nil
	}
	if c.IsGroup() && (!s.app(c.App).GroupReceipts || c.MemberCount > s.o.LargeGroup) {
		return read, nil
	}
	if !c.IsGroup() {
		if !s.app(c.App).DirectReceipts {
			return read, nil
		}
		// The pair may no longer talk: the reader's own devices hear of
		// the new position, the other user does not.
		if err := s.directAllowed(ctx, c); errors.Is(err, chat.ErrContactDenied) {
			return read, nil
		} else if err != nil {
			return ReadPosition{}, err
		}
	}
	return read, s.o.Events.Receipt(ctx, ReceiptEvent{App: c.App, ConversationID: c.ID, UserID: caller.User, ReadSeq: read.ReadSeq, At: s.now()})
}

// MarkRead runs the MarkRead command, and returns the read position and
// the unread count.
func (s *Service) MarkRead(ctx context.Context, caller Caller, id, seq int64) (int64, int64, error) {
	read, err := s.cmd.markRead.Handle(ctx, MarkRead{caller, id, seq})
	return read.ReadSeq, read.Unread, err
}
