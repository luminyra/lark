package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// UpdateNotificationSettings replaces the caller's settings of push
// notifications.
type UpdateNotificationSettings struct {
	Caller
	Settings chat.NotificationSettings
}

// Validate checks the settings.
func (c UpdateNotificationSettings) Validate() error { return c.Settings.WithDefaults().Validate() }

type updateNotificationSettingsHandler struct{ s *Service }

func (h updateNotificationSettingsHandler) Handle(ctx context.Context, in UpdateNotificationSettings) (chat.NotificationSettings, error) {
	settings := in.Settings.WithDefaults()
	return settings, h.s.o.Store.PutNotificationSettings(ctx, in.App, in.User, settings)
}

// UpdateNotificationSettings runs the UpdateNotificationSettings command.
func (s *Service) UpdateNotificationSettings(ctx context.Context, caller Caller, settings chat.NotificationSettings) (chat.NotificationSettings, error) {
	return s.cmd.updateNotificationSettings.Handle(ctx, UpdateNotificationSettings{caller, settings})
}

// NotificationSettings returns the caller's settings of push notifications,
// the defaults for one who never set any.
func (s *Service) NotificationSettings(ctx context.Context, caller Caller) (chat.NotificationSettings, error) {
	found, err := s.o.Store.NotificationSettings(ctx, caller.App, []string{caller.User})
	return found[caller.User].WithDefaults(), err
}
