// Package webhook receives ward's webhooks, which pier forwards as they
// came, and acts on those about lark's users.
package webhook

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/luminyra/hail"
)

// Users acts on changes to users, as *chats.Service does.
type Users interface {
	UserChanged(ctx context.Context, app, user, name string) error
	UserDeleted(ctx context.Context, app, user string) error
	SessionEnded(ctx context.Context, app, user string)
	PushTokensChanged(ctx context.Context, app, user string)
}

// Handler verifies ward's webhooks with the secrets of the app they name
// and acts on them:
//
//   - user.created and user.updated record the user's display name, which
//     push notifications show;
//   - user.deleted removes the user from their conversations, or keeps
//     their messages without their ID, as users.on_delete says;
//   - session.ended drops the user's cached push tokens on every replica,
//     and so does session.push_tokens_changed, if ward sends it, when a
//     session's push tokens change.
//
// Others are acknowledged and ignored. A failure answers 503, and ward
// sends the webhook again; acting twice is harmless.
type Handler struct {
	Users Users
	// Secrets are the webhook secrets of each app, by app ID.
	Secrets map[string][]hail.Secret
	Logger  *slog.Logger
}

// event is what lark reads of a webhook.
type event struct {
	Type string `json:"type"`
	Data struct {
		AppID  string `json:"appId"`
		UserID string `json:"userId"`
		User   struct {
			UserID      string `json:"userId"`
			DisplayName string `json:"displayName"`
			Name        string `json:"name"`
			Username    string `json:"username"`
		} `json:"user"`
	} `json:"data"`
}

const maxBody = 1 << 20

func (h *Handler) logger() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}
	return slog.Default()
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := readBody(w, r)
	if err != nil {
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
		return
	}
	// The app is known only from the body, which is trusted only once a
	// signature of that app's secrets matches.
	var e event
	if err := json.Unmarshal(body, &e); err != nil || e.Data.AppID == "" {
		http.Error(w, "invalid webhook", http.StatusUnauthorized)
		return
	}
	secrets := h.Secrets[e.Data.AppID]
	if len(secrets) == 0 || hail.Verify(r.Header, body, secrets...) != nil {
		h.logger().WarnContext(ctx, "webhook refused", slog.String("app", e.Data.AppID))
		http.Error(w, "invalid webhook", http.StatusUnauthorized)
		return
	}
	if err := h.act(ctx, e); err != nil {
		h.logger().ErrorContext(ctx, "webhook not acted on", slog.String("type", e.Type), slog.Any("error", err))
		http.Error(w, "try again", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	return io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
}

func (h *Handler) act(ctx context.Context, e event) error {
	app := e.Data.AppID
	switch e.Type {
	case "user.created", "user.updated":
		u := e.Data.User
		if u.UserID == "" {
			return nil
		}
		name := u.DisplayName
		if name == "" {
			name = u.Name
		}
		if name == "" {
			name = u.Username
		}
		return h.Users.UserChanged(ctx, app, u.UserID, name)
	case "user.deleted":
		user := e.Data.User.UserID
		if user == "" {
			user = e.Data.UserID
		}
		if user == "" {
			return nil
		}
		return h.Users.UserDeleted(ctx, app, user)
	case "session.ended":
		if e.Data.UserID != "" {
			h.Users.SessionEnded(ctx, app, e.Data.UserID)
		}
	case "session.push_tokens_changed":
		if e.Data.UserID != "" {
			h.Users.PushTokensChanged(ctx, app, e.Data.UserID)
		}
	}
	return nil
}
