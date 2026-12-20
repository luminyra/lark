package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// RemoveMember removes another member from a group: the owner removes
// anyone, admins remove members. The removed user hears of it through the
// System message and their change log.
type RemoveMember struct {
	Caller
	ConversationID int64
	UserID         string
}

// Validate checks the conversation and the member.
func (c RemoveMember) Validate() error {
	if err := checkID(c.ConversationID); err != nil {
		return err
	}
	if err := chat.CheckUser("user_id", c.UserID); err != nil {
		return err
	}
	if c.UserID == c.User {
		return chat.Invalid("user_id", "leave the conversation instead")
	}
	return nil
}

type removeMemberHandler struct{ s *Service }

func (h removeMemberHandler) Handle(ctx context.Context, in RemoveMember) (struct{}, error) {
	s, user := h.s, in.UserID
	c, m, err := s.group(ctx, in.Caller, in.ConversationID)
	if err != nil {
		return struct{}{}, err
	}
	target, err := s.o.Store.Member(ctx, c.ID, user)
	if err != nil {
		return struct{}{}, err
	}
	if err := chat.CanRemove(m.Role, target.Role); err != nil {
		return struct{}{}, err
	}
	if err := s.o.Store.DeleteMember(ctx, c.ID, user); err != nil {
		return struct{}{}, err
	}
	c.MemberCount--
	if _, err := s.system(ctx, &c, in.Caller, chat.SystemEvent{Type: chat.Removed, UserIDs: []string{user}}, user); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, s.record(ctx, in.Caller, change(c, user, chat.ChangeRemoved, chat.ChangeData{}))
}

// RemoveMember runs the RemoveMember command.
func (s *Service) RemoveMember(ctx context.Context, caller Caller, id int64, user string) error {
	_, err := s.cmd.removeMember.Handle(ctx, RemoveMember{caller, id, user})
	return err
}
