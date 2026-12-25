package chats

import (
	"context"

	"github.com/luminyra/lark/internal/application/audit"
)

// OperatorDisband is Disband by an operator.
type OperatorDisband struct {
	Operator
	ConversationID int64
	Reason         string
}

// Validate checks the conversation and the reason.
func (c OperatorDisband) Validate() error { return checkOperated(c.ConversationID, c.Reason) }

type operatorDisbandHandler struct{ s *Service }

func (h operatorDisbandHandler) Handle(ctx context.Context, in OperatorDisband) (struct{}, error) {
	c, err := h.s.operated(ctx, in.Operator, in.ConversationID)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.disband(ctx, in.actor(), c); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, in.record(ctx, h.s, audit.DisbandGroup, audit.Group, c.ID, in.Reason,
		map[string]any{"name": c.Name, "owner": c.OwnerID, "members": c.MemberCount})
}

// OperatorDisband runs the OperatorDisband command.
func (s *Service) OperatorDisband(ctx context.Context, op Operator, id int64, reason string) error {
	_, err := s.cmd.operatorDisband.Handle(ctx, OperatorDisband{op, id, reason})
	return err
}
