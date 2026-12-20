package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// SetRole makes a member of a group an admin or a plain member; the owner
// alone may.
type SetRole struct {
	Caller
	ConversationID int64
	UserID         string
	Role           chat.Role
}

// Validate checks the conversation and the member.
func (c SetRole) Validate() error {
	if err := checkID(c.ConversationID); err != nil {
		return err
	}
	return chat.CheckUser("user_id", c.UserID)
}

type setRoleHandler struct{ s *Service }

func (h setRoleHandler) Handle(ctx context.Context, in SetRole) (struct{}, error) {
	s, user, role := h.s, in.UserID, in.Role
	c, m, err := s.group(ctx, in.Caller, in.ConversationID)
	if err != nil {
		return struct{}{}, err
	}
	target, err := s.o.Store.Member(ctx, c.ID, user)
	if err != nil {
		return struct{}{}, err
	}
	if err := chat.CanSetRole(m.Role, target.Role, role); err != nil || target.Role == role {
		return struct{}{}, err
	}
	target.Role = role
	if err := s.o.Store.UpdateMember(ctx, target); err != nil {
		return struct{}{}, err
	}
	if _, err := s.system(ctx, &c, in.Caller, chat.SystemEvent{Type: chat.RoleChanged, UserIDs: []string{user}, Role: role}); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, s.record(ctx, in.Caller, change(c, user, chat.ChangeRoleChanged, chat.ChangeData{Role: role, View: &chat.View{Conversation: c, Member: target}}))
}

// SetRole runs the SetRole command.
func (s *Service) SetRole(ctx context.Context, caller Caller, id int64, user string, role chat.Role) error {
	_, err := s.cmd.setRole.Handle(ctx, SetRole{caller, id, user, role})
	return err
}
