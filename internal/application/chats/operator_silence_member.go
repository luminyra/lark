package chats

import (
	"context"
	"time"

	"github.com/luminyra/lark/internal/application/audit"
	"github.com/luminyra/lark/internal/domain/chat"
)

// OperatorSilenceMember is SetMemberSilence by an operator, who may silence
// the owner too. The owner and admins who may silence the member can lift
// the silence, as any other.
type OperatorSilenceMember struct {
	Operator
	ConversationID int64
	UserID         string
	Until          time.Time
	Reason         string
}

// Validate checks the conversation, the member and the reason.
func (c OperatorSilenceMember) Validate() error {
	return checkOperatedMember(c.ConversationID, c.UserID, c.Reason)
}

type operatorSilenceMemberHandler struct{ s *Service }

// prepare checks that the time is in the future, by the server's clock.
func (h operatorSilenceMemberHandler) prepare(c OperatorSilenceMember) (OperatorSilenceMember, error) {
	var err error
	c.Until, err = h.s.silenceTime(c.Until)
	return c, err
}

func (h operatorSilenceMemberHandler) Handle(ctx context.Context, in OperatorSilenceMember) (chat.Membership, error) {
	c, err := h.s.operated(ctx, in.Operator, in.ConversationID)
	if err != nil {
		return chat.Membership{}, err
	}
	target, err := h.s.operatedMember(ctx, c.ID, in.UserID)
	if err != nil {
		return chat.Membership{}, err
	}
	changed, err := h.s.silence(ctx, in.actor(), c, target, in.Until)
	if err != nil {
		return chat.Membership{}, err
	}
	target.SilencedUntil = in.Until
	if !changed {
		return target, nil
	}
	action, attrs := audit.UnsilenceMember, map[string]any{"user": in.UserID}
	if !in.Until.IsZero() {
		action, attrs["until"] = audit.SilenceMember, in.Until.Format(time.RFC3339)
	}
	return target, in.record(ctx, h.s, action, audit.Group, c.ID, in.Reason, attrs)
}

// OperatorSilenceMember runs the OperatorSilenceMember command, and returns
// the member as they are after it.
func (s *Service) OperatorSilenceMember(ctx context.Context, op Operator, id int64, user string, until time.Time, reason string) (chat.Membership, error) {
	return s.cmd.operatorSilenceMember.Handle(ctx, OperatorSilenceMember{op, id, user, until, reason})
}
