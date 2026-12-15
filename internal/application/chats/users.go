package chats

import (
	"context"
	"errors"

	"github.com/luminyra/lark/internal/domain/chat"
)

// UserChanged records a user's display name, which push notifications
// show, from ward's user.created and user.updated webhooks.
func (s *Service) UserChanged(ctx context.Context, app, user, name string) error {
	return s.o.Store.PutUser(ctx, app, user, name)
}

// UserDeleted takes a deleted user out of every conversation, one
// conversation per transaction, as if they had left: a group they owned
// passes on, and a direct conversation stays with the other user. With
// AnonymizeDeleted their messages lose their sender. Then their change log
// and push tokens are forgotten. Running it again finishes what a failure
// left undone.
func (s *Service) UserDeleted(ctx context.Context, app, user string) error {
	ids, err := s.o.Store.ConversationIDs(ctx, app, user)
	if err != nil {
		return err
	}
	actor := Caller{App: app, User: user}
	for _, id := range ids {
		err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
			c, m, err := s.member(ctx, actor, id, true)
			if err != nil {
				return err
			}
			if s.o.AnonymizeDeleted {
				if err := s.o.Store.Anonymize(ctx, c.ID, user); err != nil {
					return err
				}
			}
			if c.IsGroup() {
				return s.leave(ctx, actor, c, m)
			}
			if err := s.o.Store.DeleteMember(ctx, c.ID, user); err != nil {
				return err
			}
			c.MemberCount--
			return s.o.Store.UpdateConversation(ctx, c, false)
		})
		if err != nil && !errors.Is(err, chat.ErrNotFound) && !errors.Is(err, chat.ErrNotMember) {
			return err
		}
	}
	if err := s.o.Store.DeleteUser(ctx, app, user); err != nil {
		return err
	}
	return s.SessionEnded(ctx, app, user)
}

// SessionEnded forgets the push tokens cached for the user, one of whose
// sessions ended, so that its device gets no more notifications.
func (s *Service) SessionEnded(ctx context.Context, app, user string) error {
	if s.o.PushTargets != nil {
		return s.o.PushTargets.Forget(ctx, app, user)
	}
	return nil
}

// PushTokensChanged forgets the push tokens cached for the user, one of
// whose sessions registered or cleared a token, so that the next
// notification reads them from ward again.
func (s *Service) PushTokensChanged(ctx context.Context, app, user string) error {
	if s.o.PushTargets != nil {
		return s.o.PushTargets.Forget(ctx, app, user)
	}
	return nil
}
