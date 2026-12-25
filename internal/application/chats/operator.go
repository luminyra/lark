package chats

import (
	"context"
	"errors"
	"strconv"

	"github.com/luminyra/lark/internal/application/audit"
	"github.com/luminyra/lark/internal/domain/chat"
)

// Operator is a person who operates lark, acting in one of its apps from the
// console. They are a user of the console's ward app and of none that lark
// serves, and so no member of anything: what they do reaches devices and
// other backends without an actor. Each of their commands is recorded in the
// audit log, in its transaction.
type Operator struct {
	App string
	// ID is their ward user ID, for the audit log.
	ID string
}

// actor is whom devices and other backends hear of: nobody.
func (o Operator) actor() Caller { return Caller{App: o.App} }

// record records what o did to a resource, for reason, in the transaction of
// ctx.
func (o Operator) record(ctx context.Context, s *Service, action, resource string, id int64, reason string, attrs map[string]any) error {
	return audit.Record(ctx, s.o.Audit, audit.Entry{
		App: o.App, Operator: o.ID, Action: action, Resource: resource, ID: strconv.FormatInt(id, 10), Reason: reason, Attrs: attrs,
	})
}

// operated locks a group of the operator's app. A direct conversation is not
// found: operators learn nothing of those.
func (s *Service) operated(ctx context.Context, op Operator, id int64) (chat.Conversation, error) {
	c, err := s.o.Store.LockConversation(ctx, op.App, id)
	if err != nil {
		return chat.Conversation{}, err
	}
	if !c.IsGroup() {
		return chat.Conversation{}, chat.ErrNotFound
	}
	return c, nil
}

// operatedMember reads a member for an operator, who is told of another
// person than themselves when there is none.
func (s *Service) operatedMember(ctx context.Context, conversation int64, user string) (chat.Membership, error) {
	m, err := s.o.Store.Member(ctx, conversation, user)
	if errors.Is(err, chat.ErrNotMember) {
		err = chat.ErrMemberNotFound
	}
	return m, err
}

// checkOperated validates the conversation and the reason of an operator's
// command.
func checkOperated(id int64, reason string) error {
	if err := checkID(id); err != nil {
		return err
	}
	return chat.CheckReason(reason)
}

// checkOperatedMember is checkOperated with the member it is about.
func checkOperatedMember(id int64, user, reason string) error {
	if err := chat.CheckUser("user_id", user); err != nil {
		return err
	}
	return checkOperated(id, reason)
}

// checkReport validates the ID of a report.
func checkReport(id int64) error {
	if id <= 0 {
		return chat.Invalid("report_id", "report_id is required")
	}
	return nil
}
