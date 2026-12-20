package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// AdminAddMembers adds users to a group of the admin's app, on the
// authority of its backend, and returns those who were not members yet.
// The group's size limit applies; the System message has no actor.
type AdminAddMembers struct {
	Admin
	ConversationID int64
	UserIDs        []string
}

// Validate checks the conversation and the users.
func (c AdminAddMembers) Validate() error {
	if err := checkID(c.ConversationID); err != nil {
		return err
	}
	users, err := chat.Users("user_ids", c.UserIDs, "")
	if err != nil {
		return err
	}
	if len(users) == 0 {
		return chat.Invalid("user_ids", "user_ids must name someone")
	}
	return nil
}

type adminAddMembersHandler struct{ s *Service }

// prepare drops repeated users.
func (adminAddMembersHandler) prepare(c AdminAddMembers) (AdminAddMembers, error) {
	var err error
	c.UserIDs, err = chat.Users("user_ids", c.UserIDs, "")
	return c, err
}

func (h adminAddMembersHandler) Handle(ctx context.Context, in AdminAddMembers) ([]string, error) {
	c, err := h.s.o.Store.LockConversation(ctx, in.App, in.ConversationID)
	if err != nil {
		return nil, err
	}
	if !c.IsGroup() {
		return nil, chat.ErrNotGroup
	}
	return h.s.add(ctx, Caller{App: in.App}, c, in.UserIDs)
}

// AdminAddMembers runs the AdminAddMembers command.
func (s *Service) AdminAddMembers(ctx context.Context, admin Admin, id int64, users []string) ([]string, error) {
	return s.cmd.adminAddMembers.Handle(ctx, AdminAddMembers{admin, id, users})
}
