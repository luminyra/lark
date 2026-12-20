package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Leave takes the caller out of a group. An owner who leaves hands the
// group to the admin who joined first, or else the member who joined
// first; the last member to leave disbands it.
type Leave struct {
	Caller
	ConversationID int64
}

// Validate checks the conversation.
func (c Leave) Validate() error { return checkID(c.ConversationID) }

type leaveHandler struct{ s *Service }

func (h leaveHandler) Handle(ctx context.Context, in Leave) (struct{}, error) {
	c, m, err := h.s.group(ctx, in.Caller, in.ConversationID)
	if err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.leave(ctx, in.Caller, c, m)
}

// Leave runs the Leave command.
func (s *Service) Leave(ctx context.Context, caller Caller, id int64) error {
	_, err := s.cmd.leave.Handle(ctx, Leave{caller, id})
	return err
}

// leave takes m, actor's membership, out of c, a group that the
// transaction has locked.
func (s *Service) leave(ctx context.Context, actor Caller, c chat.Conversation, m chat.Membership) error {
	if err := s.o.Store.DeleteMember(ctx, c.ID, m.UserID); err != nil {
		return err
	}
	if c.MemberCount <= 1 {
		return s.disband(ctx, actor, c)
	}
	c.MemberCount--
	changes := []chat.Change{change(c, m.UserID, chat.ChangeLeft, chat.ChangeData{})}
	if m.Role == chat.Owner {
		members, err := s.o.Store.Members(ctx, c.ID)
		if err != nil {
			return err
		}
		heir, ok := chat.Successor(members, m.UserID)
		if !ok {
			return s.disband(ctx, actor, c)
		}
		heir.Role, c.OwnerID = chat.Owner, heir.UserID
		if err := s.o.Store.UpdateMember(ctx, heir); err != nil {
			return err
		}
		if err := s.unsilence(ctx, &heir); err != nil {
			return err
		}
		if _, err := s.system(ctx, &c, actor, chat.SystemEvent{Type: chat.OwnerChanged, UserIDs: []string{heir.UserID}}); err != nil {
			return err
		}
		changes = append(changes, change(c, heir.UserID, chat.ChangeRoleChanged, chat.ChangeData{Role: chat.Owner, View: &chat.View{Conversation: c, Member: heir}}))
	}
	if _, err := s.system(ctx, &c, actor, chat.SystemEvent{Type: chat.Left}, m.UserID); err != nil {
		return err
	}
	return s.record(ctx, actor, changes...)
}
