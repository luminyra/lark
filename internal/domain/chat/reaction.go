package chat

import (
	"slices"
	"strconv"
	"time"
)

// Reaction is one member's emoji on a message. A member may have several
// on one message, each emoji once.
type Reaction struct {
	// ID grows with each reaction to a message. The Store gives it.
	ID             int64
	ConversationID int64
	// Seq is the message's.
	Seq int64
	// UserID is empty for an anonymized user.
	UserID string
	// Emoji is as the function Emoji returns it.
	Emoji string
	At    time.Time
}

// ReactionCount is how many members reacted to a message with an emoji,
// and whether the one who reads it did.
type ReactionCount struct {
	Emoji string
	Count int
	Mine  bool
}

// ReactionChange is the content of a React message.
type ReactionChange struct {
	Emoji string `json:"emoji"`
	// Removed says that the member took the emoji back.
	Removed bool `json:"removed,omitempty"`
	// Count is how many members have the emoji on the message after the
	// change, rather than a difference, so that a device that applies a
	// change twice still ends with the right count.
	Count int `json:"count"`
}

// ReactionLimits bound the reactions to one message.
type ReactionLimits struct {
	// MaxPerUser bounds the emoji of one member.
	MaxPerUser int
	// MaxEmojis bounds the different emoji of all members.
	MaxEmojis int
}

// Check refuses emoji as a new reaction of the reader of on, the
// reactions that the message has.
func (l ReactionLimits) Check(on []ReactionCount, emoji string) error {
	mine := 0
	for _, r := range on {
		if r.Mine {
			mine++
		}
	}
	if mine >= l.MaxPerUser {
		return tooManyReactions("You can add at most " + strconv.Itoa(l.MaxPerUser) + " reactions to a message.")
	}
	if len(on) >= l.MaxEmojis && !slices.ContainsFunc(on, func(r ReactionCount) bool { return r.Emoji == emoji }) {
		return tooManyReactions("A message can have at most " + strconv.Itoa(l.MaxEmojis) + " different reactions.")
	}
	return nil
}

// CanReact reports whether members may react to m: a message that a member
// sent and nobody recalled.
func (m Message) CanReact() error {
	if !m.Kind.Counts() || m.Recalled {
		return ErrNotReactable
	}
	return nil
}
