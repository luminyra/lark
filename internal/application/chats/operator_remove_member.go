package chats

import (
	"context"

	"github.com/luminyra/lark/internal/application/audit"
	"github.com/luminyra/lark/internal/domain/chat"
)

// OperatorRemoveMember is RemoveMember by an operator, who may remove the
// owner too: the group then passes on as if they had left. The last member
// stays, since removing them would delete the group.
type OperatorRemoveMember struct {
	Operator
	ConversationID int64
	UserID         string
	Reason         string
}

// Validate checks the conversation, the member and the reason.
func (c OperatorRemoveMember) Validate() error {
	return checkOperatedMember(c.ConversationID, c.UserID, c.Reason)
}

type operatorRemoveMemberHandler struct{ s *Service }

func (h operatorRemoveMemberHandler) Handle(ctx context.Context, in OperatorRemoveMember) (struct{}, error) {
	c, err := h.s.operated(ctx, in.Operator, in.ConversationID)
	if err != nil {
		return struct{}{}, err
	}
	target, err := h.s.operatedMember(ctx, c.ID, in.UserID)
	if err != nil {
		return struct{}{}, err
	}
	if c.MemberCount <= 1 {
		return struct{}{}, chat.ErrLastMember
	}
	if err := h.s.remove(ctx, in.actor(), c, target); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, in.record(ctx, h.s, audit.RemoveMember, audit.Group, c.ID, in.Reason, map[string]any{"user": in.UserID})
}

// OperatorRemoveMember runs the OperatorRemoveMember command.
func (s *Service) OperatorRemoveMember(ctx context.Context, op Operator, id int64, user, reason string) error {
	_, err := s.cmd.operatorRemoveMember.Handle(ctx, OperatorRemoveMember{op, id, user, reason})
	return err
}
