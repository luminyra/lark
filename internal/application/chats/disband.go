package chats

import (
	"context"
	"slices"

	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

// Disband deletes a group with its messages; its owner alone may. Every
// member's change log records it, and other backends hear of it.
type Disband struct {
	Caller
	ConversationID int64
}

// Validate checks the conversation.
func (c Disband) Validate() error { return checkID(c.ConversationID) }

type disbandHandler struct{ s *Service }

func (h disbandHandler) Handle(ctx context.Context, in Disband) (struct{}, error) {
	c, m, err := h.s.group(ctx, in.Caller, in.ConversationID)
	if err != nil {
		return struct{}{}, err
	}
	if m.Role != chat.Owner {
		return struct{}{}, chat.ErrForbidden
	}
	return struct{}{}, h.s.disband(ctx, in.Caller, c)
}

// Disband runs the Disband command.
func (s *Service) Disband(ctx context.Context, caller Caller, id int64) error {
	_, err := s.cmd.disband.Handle(ctx, Disband{caller, id})
	return err
}

// disband deletes c, which the transaction has locked, for actor, its
// owner, its last member or, without a user, an operator, and raises
// chat.Disbanded.
func (s *Service) disband(ctx context.Context, actor Caller, c chat.Conversation) error {
	members, err := s.o.Store.Members(ctx, c.ID)
	if err != nil {
		return err
	}
	changes := make([]chat.Change, 0, len(members)+1)
	for _, m := range members {
		changes = append(changes, change(c, m.UserID, chat.ChangeDisbanded, chat.ChangeData{}))
	}
	if actor.User != "" && !slices.ContainsFunc(members, func(m chat.Membership) bool { return m.UserID == actor.User }) {
		// The last member, who left.
		changes = append(changes, change(c, actor.User, chat.ChangeLeft, chat.ChangeData{}))
	}
	if err := s.o.Store.DeleteConversation(ctx, c.ID); err != nil {
		return err
	}
	if err := s.record(ctx, actor, changes...); err != nil {
		return err
	}
	writ.Raise(ctx, chat.GroupDisbanded(c, actor.User, s.now()))
	return nil
}
