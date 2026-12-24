package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// MarkUnread marks a conversation unread for the caller, on all their
// devices, which hear of it in their change log. The mark moves no read
// position, so nobody else learns of it, and ends with the caller's next
// MarkRead or message in the conversation. Marking again changes nothing.
type MarkUnread struct {
	Caller
	ConversationID int64
}

// Validate checks the conversation.
func (c MarkUnread) Validate() error { return checkID(c.ConversationID) }

type markUnreadHandler struct{ s *Service }

func (h markUnreadHandler) Handle(ctx context.Context, in MarkUnread) (struct{}, error) {
	s := h.s
	c, m, err := s.member(ctx, in.Caller, in.ConversationID, false)
	if err != nil {
		return struct{}{}, err
	}
	changed, err := s.o.Store.SetMarkedUnread(ctx, c.ID, m.UserID, true)
	if err != nil || !changed {
		return struct{}{}, err
	}
	return struct{}{}, s.record(ctx, in.Caller, change(c, in.User, chat.ChangeMarkedUnread, chat.ChangeData{}))
}

// MarkUnread runs the MarkUnread command.
func (s *Service) MarkUnread(ctx context.Context, caller Caller, id int64) error {
	_, err := s.cmd.markUnread.Handle(ctx, MarkUnread{caller, id})
	return err
}

// readOwn reads c up to the message at seq, which m, the caller's
// membership, just sent, and ends their mark of MarkUnread. The message
// tells the caller's devices that they read up to it; that the mark ended,
// a ChangeRead does.
func (s *Service) readOwn(ctx context.Context, caller Caller, c chat.Conversation, m chat.Membership, seq int64) error {
	if _, err := s.o.Store.MoveRead(ctx, c.ID, m.UserID, seq, c.MsgCount); err != nil || !m.MarkedUnread {
		return err
	}
	ended, err := s.o.Store.SetMarkedUnread(ctx, c.ID, m.UserID, false)
	if err != nil || !ended {
		return err
	}
	return s.record(ctx, caller, change(c, m.UserID, chat.ChangeRead, chat.ChangeData{ReadSeq: seq}))
}
