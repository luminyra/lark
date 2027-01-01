package chat

import (
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Kind says what a message holds.
type Kind int8

const (
	Text   Kind = 1
	Image  Kind = 2
	File   Kind = 3
	Audio  Kind = 4
	Video  Kind = 5
	Custom Kind = 6
	// System tells of a change to the conversation.
	System Kind = 7
	// Recall withdraws the message at TargetSeq.
	Recall Kind = 8
	// Edit replaces the text of the message at TargetSeq.
	Edit Kind = 9
	// React tells that the sender added an emoji to the message at
	// TargetSeq, or took it back.
	React Kind = 10
)

// Counts reports whether messages of the kind count as unread: those that
// users send, as opposed to events.
func (k Kind) Counts() bool { return k >= Text && k <= Custom }

// HasAttachment reports whether messages of the kind carry an attachment.
func (k Kind) HasAttachment() bool { return k >= Image && k <= Video }

// Attachment is an uploaded file that a message refers to.
type Attachment struct {
	Key          string `json:"key"`
	ContentType  string `json:"content_type,omitempty"`
	Size         int64  `json:"size,omitempty"`
	Name         string `json:"name,omitempty"`
	Width        int32  `json:"width,omitempty"`
	Height       int32  `json:"height,omitempty"`
	DurationMS   int32  `json:"duration_ms,omitempty"`
	ThumbnailKey string `json:"thumbnail_key,omitempty"`
	Caption      string `json:"caption,omitempty"`
}

// CustomContent is the payload of a message kind that the app defines.
type CustomContent struct {
	Type         string `json:"type"`
	Data         []byte `json:"data,omitempty"`
	FallbackText string `json:"fallback_text,omitempty"`
}

// SystemType says what changed in a conversation.
type SystemType int8

const (
	Created      SystemType = 1
	Joined       SystemType = 2
	Left         SystemType = 3
	Removed      SystemType = 4
	Updated      SystemType = 5
	OwnerChanged SystemType = 6
	RoleChanged  SystemType = 7
	// SilenceChanged tells that the owner silenced the group, or let it
	// speak again.
	SilenceChanged SystemType = 8
	// AttributesChanged tells that the app's backend changed the
	// conversation's attributes.
	AttributesChanged SystemType = 9
)

// SystemEvent is the content of a System message.
type SystemEvent struct {
	Type      SystemType `json:"type"`
	ActorID   string     `json:"actor_id,omitempty"`
	UserIDs   []string   `json:"user_ids,omitempty"`
	Name      string     `json:"name,omitempty"`
	AvatarKey string     `json:"avatar_key,omitempty"`
	Role      Role       `json:"role,omitempty"`
	// SilenceAll is the group's setting after a SilenceChanged.
	SilenceAll bool `json:"silence_all,omitempty"`
	// Attributes are every attribute of the conversation after an
	// AttributesChanged, and those a group was Created with.
	Attributes map[string]string `json:"attributes,omitempty"`
}

// Content is what a message says. Which fields are set depends on its kind.
type Content struct {
	Text       string         `json:"text,omitempty"`
	Attachment *Attachment    `json:"attachment,omitempty"`
	Custom     *CustomContent `json:"custom,omitempty"`
	System     *SystemEvent   `json:"system,omitempty"`
	// Reaction is what a React changed.
	Reaction *ReactionChange `json:"reaction,omitempty"`
	// Mentions are the IDs of the users, or agents, that the message
	// addresses, without repeats, in the order the sender gave. lark does
	// not check that they are members, or ward users: they are opaque IDs
	// in the form of user IDs. A message of any kind that members send may
	// mention; an edit replaces the mentions with its own, and a recall
	// erases them with the rest of the content.
	Mentions []string `json:"mentions,omitempty"`
	// MentionAll addresses every member of a group.
	MentionAll bool `json:"mention_all,omitempty"`
}

// Mentioned reports whether the content addresses user: by ID, or as a
// member of a group mentioned all at once.
func (c Content) Mentioned(user string) bool {
	return c.MentionAll || slices.Contains(c.Mentions, user)
}

// Message is one entry of a conversation, numbered by Seq.
type Message struct {
	ID             int64
	ConversationID int64
	Seq            int64
	// SenderID is empty for a System message without an actor and for the
	// messages of an anonymized user.
	SenderID    string
	Kind        Kind
	ClientMsgID string
	Content     Content
	// TargetSeq is the message a Recall, Edit or React changes.
	TargetSeq int64
	// ReplyToSeq is the earlier message of the conversation that this one
	// answers, 0 for none. Only messages that members send reply.
	ReplyToSeq int64
	// StreamID is the stream that this message finished, 0 for a message
	// sent at once.
	StreamID int64
	// MsgCount is the conversation's MsgCount after this message.
	MsgCount  int64
	Recalled  bool
	EditedAt  time.Time
	CreatedAt time.Time
	// Reactions are the reactions to the message, in the order of each
	// emoji's oldest, where a use case that reads it for a member adds
	// them. They are neither stored nor delivered with it.
	Reactions []ReactionCount `json:",omitempty"`
}

// Limits bound what a message may hold.
type Limits struct {
	// MaxTextBytes bounds a text, a caption and a custom fallback text.
	MaxTextBytes int
	// MaxCustomBytes bounds the data of a custom message.
	MaxCustomBytes int
}

// MaxClientMsgID is the longest client message ID, and the longest client
// ID of a group.
const MaxClientMsgID = 64

// Draft is a message as its sender gives it.
type Draft struct {
	ClientMsgID string
	Kind        Kind
	Content     Content
	// ReplyToSeq is the message the draft answers, 0 for none.
	ReplyToSeq int64
}

// Validate checks a draft against limits, and that its attachments lie
// under prefix, the object keys of its conversation.
func (d Draft) Validate(limits Limits, prefix string) error {
	if err := CheckClientMsgID(d.ClientMsgID); err != nil {
		return err
	}
	c := d.Content
	if c.System != nil || c.Reaction != nil {
		return Invalid("kind", "system messages and events are lark's own")
	}
	if d.ReplyToSeq < 0 {
		return Invalid("reply_to_seq", "reply_to_seq must not be negative")
	}
	switch {
	case d.Kind == Text:
		if c.Attachment != nil || c.Custom != nil {
			return Invalid("kind", "a text message has only text")
		}
		if strings.TrimSpace(c.Text) == "" {
			return Invalid("text", "text is required")
		}
		return checkText("text", c.Text, limits)
	case d.Kind.HasAttachment():
		if c.Custom != nil || c.Text != "" {
			return Invalid("kind", "an attachment message has only the attachment")
		}
		return c.Attachment.validate(limits, prefix)
	case d.Kind == Custom:
		if c.Attachment != nil || c.Text != "" {
			return Invalid("kind", "a custom message has only its custom payload")
		}
		if c.Custom == nil || c.Custom.Type == "" || len(c.Custom.Type) > 64 {
			return Invalid("custom.type", "custom.type must be 1 to 64 characters")
		}
		if len(c.Custom.Data) > limits.MaxCustomBytes {
			return TooLarge("custom.data")
		}
		return checkText("custom.fallback_text", c.Custom.FallbackText, limits)
	}
	return Invalid("kind", "kind must be text, image, file, audio, video or custom")
}

// Mentions validates the IDs that a message mentions, each in the form of a
// user ID, and drops repeats, keeping the order of first mention. More than
// limit different IDs are refused.
func Mentions(ids []string, limit int) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out := make([]string, 0, min(len(ids), limit))
	for _, id := range ids {
		if id == "" || len(id) > MaxUserID || strings.ContainsFunc(id, isSpaceOrControl) {
			return nil, Invalid("mentions", "mentions must be user IDs")
		}
		if slices.Contains(out, id) {
			continue
		}
		if len(out) == limit {
			return nil, Invalid("mentions", "a message mentions at most "+strconv.Itoa(limit)+" users")
		}
		out = append(out, id)
	}
	return out, nil
}

// ValidObjectKey accepts relative object keys without empty or dot segments.
func ValidObjectKey(key string) bool {
	return key != "." && fs.ValidPath(key) && !strings.ContainsAny(key, "\\\x00")
}

func (a *Attachment) validate(limits Limits, prefix string) error {
	if a == nil || a.Key == "" {
		return Invalid("attachment.key", "attachment.key is required")
	}
	if !ValidObjectKey(a.Key) || !strings.HasPrefix(a.Key, prefix) {
		return Invalid("attachment.key", "attachment.key must be an upload of this conversation")
	}
	if a.ThumbnailKey != "" && (!ValidObjectKey(a.ThumbnailKey) || !strings.HasPrefix(a.ThumbnailKey, prefix)) {
		return Invalid("attachment.thumbnail_key", "attachment.thumbnail_key must be an upload of this conversation")
	}
	if a.Size < 0 || a.Width < 0 || a.Height < 0 || a.DurationMS < 0 {
		return Invalid("attachment", "sizes and lengths must not be negative")
	}
	if len(a.Name) > 255 || len(a.ContentType) > 255 {
		return Invalid("attachment.name", "attachment.name and content_type must be at most 255 bytes")
	}
	return checkText("attachment.caption", a.Caption, limits)
}

func checkText(field, text string, limits Limits) error {
	if len(text) > limits.MaxTextBytes {
		return TooLarge(field)
	}
	if !utf8.ValidString(text) {
		return Invalid(field, field+" must be UTF-8")
	}
	return nil
}

func isSpaceOrControl(r rune) bool { return r <= ' ' || r == 0x7f }

// Preview returns what a push notification may show of the message: its
// text, caption or fallback text. Attachments without a caption have none.
func (c Content) Preview() string {
	switch {
	case c.Text != "":
		return c.Text
	case c.Attachment != nil:
		return c.Attachment.Caption
	case c.Custom != nil:
		return c.Custom.FallbackText
	}
	return ""
}

// FileName returns the name of the attachment, if it has one.
func (c Content) FileName() string {
	if c.Attachment == nil {
		return ""
	}
	return c.Attachment.Name
}

// Texts returns the texts of the content that a word filter checks, by
// field.
func (c *Content) Texts() map[string]*string {
	texts := map[string]*string{}
	if c.Text != "" {
		texts["text"] = &c.Text
	}
	if c.Attachment != nil && c.Attachment.Caption != "" {
		texts["attachment.caption"] = &c.Attachment.Caption
	}
	if c.Custom != nil && c.Custom.FallbackText != "" {
		texts["custom.fallback_text"] = &c.Custom.FallbackText
	}
	return texts
}

// CanRecall reports whether user, a member with role, may recall m at now:
// its sender within window, or the owner or an admin of a group when
// moderators may.
func (m Message) CanRecall(user string, role Role, group, moderators bool, window time.Duration, now time.Time) error {
	if !m.Kind.Counts() {
		return ErrNotRecallable
	}
	if m.Recalled {
		return ErrNotRecallable
	}
	if group && moderators && (role == Owner || role == Admin) {
		return nil
	}
	if m.SenderID != user {
		return ErrForbidden
	}
	if window > 0 && now.Sub(m.CreatedAt) > window {
		return ErrRecallExpired
	}
	return nil
}

// CanEdit reports whether user may edit m at now: their own text message,
// not recalled, within window.
func (m Message) CanEdit(user string, window time.Duration, now time.Time) error {
	if m.Kind != Text || m.Recalled {
		return ErrNotEditable
	}
	if m.SenderID != user {
		return ErrForbidden
	}
	if window > 0 && now.Sub(m.CreatedAt) > window {
		return ErrEditExpired
	}
	return nil
}

// Conceals reports whether m tells of a message before floor, which a
// member who reads from floor may not: its new text, or a reaction to it.
func (m Message) Conceals(floor int64) bool {
	return (m.Kind == Edit || m.Kind == React) && m.TargetSeq < floor
}

// SeenFrom returns m as a member who reads from floor sees it: an Edit of a
// message before floor, or a reaction to one, keeps its number and target
// but not its content.
func (m Message) SeenFrom(floor int64) Message {
	if m.Conceals(floor) {
		m.Content = Content{}
	}
	return m
}
