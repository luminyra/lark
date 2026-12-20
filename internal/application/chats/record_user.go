package chats

import "context"

// RecordUser records a user's display name, which push notifications show,
// from ward's user.created and user.updated events.
type RecordUser struct {
	App, User, Name string
}

type recordUserHandler struct{ s *Service }

func (h recordUserHandler) Handle(ctx context.Context, in RecordUser) (struct{}, error) {
	return struct{}{}, h.s.o.Store.PutUser(ctx, in.App, in.User, in.Name)
}

// UserChanged runs the RecordUser command.
func (s *Service) UserChanged(ctx context.Context, app, user, name string) error {
	_, err := s.cmd.recordUser.Handle(ctx, RecordUser{app, user, name})
	return err
}
