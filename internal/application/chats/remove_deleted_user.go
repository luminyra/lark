package chats

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// RemoveDeletedUser takes a user whom ward deleted out of one
// conversation, as if they had left: a group they owned passes on, and a
// direct conversation stays with the other user. With AnonymizeDeleted
// their messages there lose their sender.
type RemoveDeletedUser struct {
	App, User      string
	ConversationID int64
}

type removeDeletedUserHandler struct{ s *Service }

func (h removeDeletedUserHandler) Handle(ctx context.Context, in RemoveDeletedUser) (struct{}, error) {
	s, actor := h.s, Caller{App: in.App, User: in.User}
	c, m, err := s.member(ctx, actor, in.ConversationID, true)
	if err != nil {
		return struct{}{}, err
	}
	if s.o.AnonymizeDeleted {
		if err := s.o.Store.Anonymize(ctx, c.ID, in.User); err != nil {
			return struct{}{}, err
		}
	}
	if c.IsGroup() {
		return struct{}{}, s.leave(ctx, actor, c, m)
	}
	if err := s.o.Store.DeleteMember(ctx, c.ID, in.User); err != nil {
		return struct{}{}, err
	}
	c.MemberCount--
	return struct{}{}, s.o.Store.UpdateConversation(ctx, c, false)
}

// UserDeleted takes a deleted user out of every conversation, each with
// the RemoveDeletedUser command, in a transaction of its own. Then their ID,
// their notes and what is kept of their messages leave the reports, and their
// change log and push tokens are forgotten. Running it again finishes what
// a failure left undone. at is when ward deleted them.
func (s *Service) UserDeleted(ctx context.Context, app, user string, at time.Time) error {
	ids, err := s.o.Store.ConversationIDs(ctx, app, user)
	if err != nil {
		return err
	}
	for _, id := range ids {
		_, err := s.cmd.removeDeletedUser.Handle(ctx, RemoveDeletedUser{app, user, id})
		if err != nil && !errors.Is(err, chat.ErrNotFound) && !errors.Is(err, chat.ErrNotMember) {
			return err
		}
	}
	if err := s.o.Store.ForgetReports(ctx, app, user); err != nil {
		return err
	}
	if err := s.o.Store.DeleteUser(ctx, app, user, at); err != nil {
		return err
	}
	return s.SessionEnded(ctx, app, user)
}
