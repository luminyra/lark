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
	c, m, err := h.s.group(ctx, in.Caller, in.ConversationID)
	if err != nil {
		return struct{}{}, err
	}
	target, err := h.s.o.Store.Member(ctx, c.ID, in.UserID)
	if err != nil {
		return struct{}{}, err
	}
	if err := chat.CanRemove(m.Role, target.Role); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, h.s.remove(ctx, in.Caller, c, target)
}

// remove removes target from c, a group with other members that the
// transaction has locked, for actor. The group of an owner passes on, as when
// they leave.
func (s *Service) remove(ctx context.Context, actor Caller, c chat.Conversation, target chat.Membership) error {
	user := target.UserID
	if err := s.o.Store.DeleteMember(ctx, c.ID, user); err != nil {
		return err
	}
	c.MemberCount--
	changes := []chat.Change{change(c, user, chat.ChangeRemoved, chat.ChangeData{})}
	if target.Role == chat.Owner {
		succession, err := s.passOn(ctx, actor, &c, user)
		if err != nil {
			return err
		}
		changes = append(changes, succession)
	}
	if _, err := s.system(ctx, &c, actor, chat.SystemEvent{Type: chat.Removed, UserIDs: []string{user}}, user); err != nil {
		return err
	}
	return s.record(ctx, actor, changes...)
}

// RemoveMember runs the RemoveMember command.
func (s *Service) RemoveMember(ctx context.Context, caller Caller, id int64, user string) error {
	_, err := s.cmd.removeMember.Handle(ctx, RemoveMember{caller, id, user})
	return err
}
