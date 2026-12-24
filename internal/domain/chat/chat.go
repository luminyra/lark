// Package chat holds lark's domain: conversations, their members and
// messages, and the change log of each user, with the rules that decide
// who may do what. It knows nothing of storage, transports or protobuf.
package chat

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// ConversationType says who talks in a conversation.
type ConversationType int8

const (
	// Direct is a conversation of two users; each pair has at most one.
	Direct ConversationType = 1
	// Group is a named conversation with an owner, admins and members.
	Group ConversationType = 2
)

// Enum converts a number from outside, a protobuf enum or a database
// column, to one of chat's enum types: ConversationType, Role, Kind or
// ChangeType. A number out of their range becomes 0, which none of them
// uses, so it fails validation like any other unknown number instead of
// wrapping around to a known one.
func Enum[E ~int8, N ~int16 | ~int32](n N) E {
	if n < math.MinInt8 || n > math.MaxInt8 {
		return 0
	}
	return E(n)
}

// Role is a member's standing in a group. Both users of a direct
// conversation are members.
type Role int8

const (
	Owner  Role = 1
	Admin  Role = 2
	Member Role = 3
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return r >= Owner && r <= Member }

// Conversation is a direct conversation or a group of one app.
type Conversation struct {
	ID   int64
	App  string
	Type ConversationType
	// DirectKey is the canonical pair of a direct conversation, from
	// DirectKey; empty for groups.
	DirectKey string
	Name      string
	AvatarKey string
	OwnerID   string
	// MaxSeq is the highest sequence number committed.
	MaxSeq int64
	// MsgCount counts the messages that count as unread: those of the
	// kinds for which Kind.Counts is true.
	MsgCount    int64
	MemberCount int
	CreatedAt   time.Time
	// UpdatedAt is when a message, or a change to the name, picture or
	// members, last happened, in the database's clock.
	UpdatedAt time.Time
	// SilenceAll leaves speaking in a group to its owner and admins.
	SilenceAll bool
	// Attributes are the app backend's metadata of the conversation, such
	// as agent=helper; nil when it has none.
	Attributes map[string]string
}

// IsGroup reports whether c is a group.
func (c Conversation) IsGroup() bool { return c.Type == Group }

// DirectKey returns the key that names the direct conversation of two
// users, the same whichever of them asks.
func DirectKey(a, b string) string {
	if b < a {
		a, b = b, a
	}
	return strconv.Itoa(len(a)) + ":" + a + "|" + b
}

// Peer returns the other user of a direct conversation, as its key names
// them.
func (c Conversation) Peer(user string) string {
	if c.Type != Direct {
		return ""
	}
	n, rest, ok := strings.Cut(c.DirectKey, ":")
	size, err := strconv.Atoi(n)
	if !ok || err != nil || size > len(rest) || len(rest) < size+1 {
		return ""
	}
	a, b := rest[:size], rest[size+1:]
	if a == user {
		return b
	}
	return a
}

// Membership is one user's state in a conversation.
type Membership struct {
	ConversationID int64
	App            string
	UserID         string
	Role           Role
	// ReadSeq is the highest sequence number the user has read.
	ReadSeq int64
	// ReadCount is the conversation's MsgCount as of ReadSeq.
	ReadCount int64
	// JoinSeq is the first sequence number the user may read.
	JoinSeq int64
	// ClearedThrough is the last sequence number the user cleared from
	// their own history, 0 for none. It only moves up.
	ClearedThrough int64
	// PinnedAt is when the user pinned the conversation, zero when they did
	// not. Pinning again keeps the first time.
	PinnedAt time.Time
	// MarkedUnread is set while the user keeps the conversation marked
	// unread, whatever they have read: until they mark it read or send a
	// message in it.
	MarkedUnread bool
	Muted        bool
	Hidden       bool
	JoinedAt     time.Time
	// SilencedUntil is when a member of a group whom its owner or an admin
	// silenced may speak again; zero, or a time past, when they may.
	SilencedUntil time.Time
}

// Floor returns the first sequence number the user may read: neither
// before they joined nor what they cleared.
func (m Membership) Floor() int64 { return max(1, m.JoinSeq, m.ClearedThrough+1) }

// Unread returns how many messages of others the member has not read in c:
// the messages that count, after ReadSeq. Sending a message reads the
// conversation up to it, so every counted message after ReadSeq is
// someone else's.
func (m Membership) Unread(c Conversation) int64 { return max(0, c.MsgCount-m.ReadCount) }

// View is a conversation as one of its members sees it.
type View struct {
	Conversation Conversation
	Member       Membership
	// Summary, when asked for, is what the member's list shows of it.
	Summary *Summary
}

// Summary is what a member's list of conversations shows of one: the last
// message they may read, and the messages after their read position that
// mention them.
type Summary struct {
	// Last is the newest message from the member's floor on that members
	// sent and nobody recalled, as edited; nil when there is none.
	Last *Message
	// Mentions counts the unread messages of others that mention the
	// member, by ID or all at once, once each.
	Mentions int64
	// FirstMention is the seq of the first of them, 0 when there are none.
	FirstMention int64
}

// canManage reports whether a member with the role actor may remove, or
// change the role of, a member with the role target.
func canManage(actor, target Role) bool {
	switch actor {
	case Owner:
		return target != Owner
	case Admin:
		return target == Member
	}
	return false
}
