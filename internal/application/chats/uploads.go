package chats

import (
	"context"
	"path"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/lark/internal/domain/chat"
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
// size and type against the rules of its kind.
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
	key := prefix + uuid.NewV7().String()
	if in.Post {
		return s.o.Storage.PresignPost(key, in.Size, contentType)
	}
	return s.o.Storage.PresignPut(key, in.Size, contentType)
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
