package chats

import (
	"context"
	"time"
)

// RecordUser records a user's display name, which push notifications show,
// from ward's user.created and user.updated events. At is when it changed:
// an earlier event that was held up does not replace a later one.
type RecordUser struct {
	App, User, Name string
	At              time.Time
}

type recordUserHandler struct{ s *Service }

func (h recordUserHandler) Handle(ctx context.Context, in RecordUser) (struct{}, error) {
	return struct{}{}, h.s.o.Store.PutUser(ctx, in.App, in.User, in.Name, in.At)
}

// UserChanged runs the RecordUser command.
func (s *Service) UserChanged(ctx context.Context, app, user, name string, at time.Time) error {
	_, err := s.cmd.recordUser.Handle(ctx, RecordUser{app, user, name, at})
	return err
}
