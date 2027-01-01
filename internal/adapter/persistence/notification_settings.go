package persistence

import (
	"context"

	"github.com/luminyra/cask"
	"github.com/luminyra/lark/internal/domain/chat"
)

// NotificationSettings reads those of the users who set any.
func (s *Store) NotificationSettings(ctx context.Context, app string, users []string) (map[string]chat.NotificationSettings, error) {
	type row struct {
		User         string `db:"user_id"`
		Level        int16  `db:"level"`
		Preview      int16  `db:"preview"`
		Silent       bool   `db:"silent"`
		MuteMachines bool   `db:"mute_machines"`
		Language     string `db:"language"`
	}
	out := map[string]chat.NotificationSettings{}
	for len(users) > 0 {
		n := min(1000, len(users))
		rows, err := s.db.List[row](ctx, `SELECT user_id, level, preview, silent, mute_machines, language
			FROM notification_settings WHERE app_id = @app AND user_id IN (@users)`, cask.Args{"app": app, "users": users[:n]})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[r.User] = chat.NotificationSettings{
				Level: chat.Enum[chat.NotificationLevel](r.Level), Preview: chat.Enum[chat.NotificationPreview](r.Preview),
				Silent: r.Silent, MuteMachines: r.MuteMachines, Language: r.Language,
			}
		}
		users = users[n:]
	}
	return out, nil
}

// PutNotificationSettings replaces those of user.
func (s *Store) PutNotificationSettings(ctx context.Context, app, user string, v chat.NotificationSettings) error {
	if err := s.served(ctx, app); err != nil {
		return err
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO notification_settings (app_id, user_id, level, preview, silent, mute_machines, language, updated_at)
		VALUES (@app, @u, @level, @preview, @silent, @mute, @language, now())
		ON CONFLICT (app_id, user_id) DO UPDATE SET level = excluded.level, preview = excluded.preview, silent = excluded.silent,
			mute_machines = excluded.mute_machines, language = excluded.language, updated_at = excluded.updated_at`,
		cask.Args{"app": app, "u": user, "level": int16(v.Level), "preview": int16(v.Preview), "silent": v.Silent, "mute": v.MuteMachines, "language": v.Language})
	return err
}
