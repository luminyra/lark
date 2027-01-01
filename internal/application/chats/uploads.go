package chats

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

// UploadRules are the limits of uploads, by message kind.
type UploadRules map[chat.Kind]UploadRule

// UploadRule limits the uploads of one kind of attachment.
type UploadRule struct {
	// MaxSize bounds the size in bytes.
	MaxSize int64
	// ContentTypes are the media types accepted, such as image/png, or
	// image/* for any image. Empty accepts any. Files that can run script in
	// a browser are never accepted.
	ContentTypes []string
}

// allows reports whether the rule accepts a file of the size and type, and
// returns the canonical form of the type.
func (r UploadRule) allows(size int64, contentType string) (string, bool) {
	contentType, ok := chat.ContentType(contentType)
	if !ok || size <= 0 || size > r.MaxSize {
		return "", false
	}
	if len(r.ContentTypes) == 0 {
		return contentType, true
	}
	for _, pattern := range r.ContentTypes {
		if ok, _ := path.Match(strings.ToLower(pattern), contentType); ok {
			return contentType, true
		}
	}
	return "", false
}

// UploadQuota is what each user may upload a day. What they announce counts,
// whether or not they send it. Zero is no limit.
type UploadQuota struct{ Uploads, Bytes int64 }

// UploadInput describes a file a client wants to upload: to a conversation,
// or, with ConversationID 0, as the picture of a group to be made.
type UploadInput struct {
	ConversationID int64
	Kind           chat.Kind
	ContentType    string
	Size           int64
	// Post asks for a presigned POST form instead of a PUT.
	Post bool
}

// CreateUpload presigns the upload of an attachment under a new key of the
// conversation, which a message can then refer to, after checking the
// size and type against the rules of its kind, and the user's quota.
func (s *Service) CreateUpload(ctx context.Context, caller Caller, in UploadInput) (Upload, error) {
	if s.o.Storage == nil {
		return Upload{}, chat.ErrUploadsOff
	}
	if !in.Kind.HasAttachment() {
		return Upload{}, chat.Invalid("kind", "kind must be image, file, audio or video")
	}
	// A kind without a rule has no size that it allows.
	contentType, ok := s.o.Uploads[in.Kind].allows(in.Size, in.ContentType)
	if !ok {
		return Upload{}, chat.ErrUploadRefused
	}
	prefix := avatarPrefix(caller.App)
	switch {
	case in.ConversationID < 0:
		return Upload{}, chat.Invalid("conversation_id", "conversation_id must not be negative")
	case in.ConversationID == 0 && in.Kind != chat.Image:
		return Upload{}, chat.Invalid("conversation_id", "only a group picture is uploaded without a conversation")
	case in.ConversationID != 0:
		c, m, err := s.member(ctx, caller, in.ConversationID, false)
		if err != nil {
			return Upload{}, err
		}
		if err := s.speakable(ctx, c, m); err != nil {
			return Upload{}, err
		}
		prefix = attachmentPrefix(caller.App, in.ConversationID)
	}
	if q := s.UserLimits(caller.App).Uploads; q != (UploadQuota{}) {
		if err := s.o.Store.AdmitUpload(ctx, caller.App, caller.User, in.Size, q, s.now()); err != nil {
			return Upload{}, err
		}
	}
	key := prefix + uuid.NewV7().String()
	if in.Post {
		return s.o.Storage.PresignPost(key, in.Size, contentType)
	}
	return s.o.Storage.PresignPut(key, in.Size, contentType)
}

// upload is a key that a command names, and the field that it is in.
type upload struct{ field, key string }

const (
	// storeTimeout bounds the storing of a file, and storeClaim, which is longer,
	// how long nobody else tries when it did not end.
	storeTimeout = 30 * time.Second
	storeClaim   = 2 * time.Minute
)

// store has the storage keep an uploaded file, once: of commands at the same time,
// on any replica, one does and the others wait. A second copy could be of what
// the uploader has replaced it with meanwhile.
func (s *Service) store(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	for {
		if stored, err := s.o.Storage.Stored(ctx, key); err != nil || stored {
			return err
		}
		if claimed, err := s.o.Store.ClaimUpload(ctx, key, storeClaim); err != nil {
			return err
		} else if claimed {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	// Who had the claim before may have stored it since.
	stored, err := s.o.Storage.Stored(ctx, key)
	if err == nil && !stored {
		err = s.o.Storage.Store(ctx, key)
	}
	if err != nil && ctx.Err() == nil { // else the storage may still be at it
		if err := s.o.Store.ReleaseUpload(ctx, key); err != nil {
			s.o.Logger.WarnContext(ctx, "an upload stays claimed", slog.Any("error", err))
		}
	}
	return err
}

// stores has the storage keep the files that a command names, before its
// transaction. The command itself refuses the keys that are not its to name.
func stores[In, Out any](s *Service, names func(In) (app string, uploads []upload)) writ.Decorator[In, Out] {
	return func(_ writ.Info, next writ.Handler[In, Out]) writ.Handler[In, Out] {
		return writ.Func[In, Out](func(ctx context.Context, in In) (Out, error) {
			app, uploads := names(in)
			for _, u := range uploads {
				if s.o.Storage == nil || !chat.ValidObjectKey(u.key) || !strings.HasPrefix(u.key, app+"/") {
					continue
				}
				if err := s.store(ctx, u.key); err != nil {
					var zero Out
					if errors.Is(err, chat.ErrNotFound) {
						err = chat.Invalid(u.field, u.field+" must be a file that was uploaded")
					}
					return zero, err
				}
			}
			return next.Handle(ctx, in)
		})
	}
}

// pendingRetention is how long a file waits for a message that names it, which a
// client may send only once it is online again.
const pendingRetention = 7 * 24 * time.Hour

// DeletePendingUploads deletes the files uploaded long ago that no message or
// group names.
func (s *Service) DeletePendingUploads(ctx context.Context) error {
	if s.o.Storage == nil {
		return nil
	}
	n, err := s.o.Storage.DeletePending(ctx, time.Now().Add(-pendingRetention))
	if n > 0 {
		s.o.Logger.InfoContext(ctx, "deleted unused uploads", slog.Int("count", n))
	}
	return err
}

// DownloadURL presigns the download of an attachment of a conversation of
// the caller, or of its picture.
func (s *Service) DownloadURL(ctx context.Context, caller Caller, id int64, key string) (string, time.Time, error) {
	if s.o.Storage == nil {
		return "", time.Time{}, chat.ErrUploadsOff
	}
	if err := checkID(id); err != nil {
		return "", time.Time{}, err
	}
	c, member, err := s.member(ctx, caller, id, false)
	if err != nil {
		return "", time.Time{}, err
	}
	if !chat.ValidObjectKey(key) || !strings.HasPrefix(key, attachmentPrefix(c.App, c.ID)) && key != c.AvatarKey {
		return "", time.Time{}, chat.Invalid("key", "key must be an attachment of this conversation")
	}
	contentType := ""
	if key != c.AvatarKey {
		if contentType, err = s.o.Store.AttachmentType(ctx, id, member.Floor(), key); err != nil {
			return "", time.Time{}, err
		}
	}
	return s.o.Storage.PresignGet(key, contentType)
}
