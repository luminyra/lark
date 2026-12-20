package chats

import "context"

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
