package chats

import (
	"context"

	"github.com/luminyra/lark/internal/application/audit"
)

// OperatorSilenceGroup is SetGroupSilence by an operator. A group that is so
// already stays as it is, and nothing is recorded.
type OperatorSilenceGroup struct {
	Operator
	ConversationID int64
	On             bool
	Reason         string
}

// Validate checks the conversation and the reason.
func (c OperatorSilenceGroup) Validate() error { return checkOperated(c.ConversationID, c.Reason) }

type operatorSilenceGroupHandler struct{ s *Service }

func (h operatorSilenceGroupHandler) Handle(ctx context.Context, in OperatorSilenceGroup) (struct{}, error) {
	c, err := h.s.operated(ctx, in.Operator, in.ConversationID)
	if err != nil {
		return struct{}{}, err
	}
	changed, err := h.s.silenceAll(ctx, in.actor(), &c, in.On)
	if err != nil || !changed {
		return struct{}{}, err
	}
	action := audit.SilenceGroup
	if !in.On {
		action = audit.UnsilenceGroup
	}
	return struct{}{}, in.record(ctx, h.s, action, audit.Group, c.ID, in.Reason, map[string]any{"name": c.Name})
}

// OperatorSilenceGroup runs the OperatorSilenceGroup command.
func (s *Service) OperatorSilenceGroup(ctx context.Context, op Operator, id int64, on bool, reason string) error {
	_, err := s.cmd.operatorSilenceGroup.Handle(ctx, OperatorSilenceGroup{op, id, on, reason})
	return err
}
