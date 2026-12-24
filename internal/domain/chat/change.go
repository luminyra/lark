package chat

import "time"

// ChangeType says what happened to a user, as opposed to the messages of
// their conversations.
type ChangeType int8

const (
	ChangeJoined      ChangeType = 1
	ChangeLeft        ChangeType = 2
	ChangeRemoved     ChangeType = 3
	ChangeRoleChanged ChangeType = 4
	ChangeMuted       ChangeType = 5
	ChangeRead        ChangeType = 6
	ChangeHidden      ChangeType = 7
	ChangeDisbanded   ChangeType = 8
	// ChangeSilenced tells the member silenced, or let speak again, and the
	// owner and admins of the group, of the member's new SilencedUntil.
	ChangeSilenced ChangeType = 9
	// ChangeCleared tells the user's devices that they cleared their
	// history of a conversation through ClearedThrough.
	ChangeCleared ChangeType = 10
	// ChangePinned tells the user's devices that they pinned the
	// conversation at PinnedAt, or, with it zero, unpinned it.
	ChangePinned ChangeType = 11
	// ChangeMarkedUnread tells the user's devices that they marked the
	// conversation unread. The next ChangeRead of it ends the mark.
	ChangeMarkedUnread ChangeType = 12
	// ChangeUnhidden tells the user's devices that they put a conversation
	// they had hidden back on their list.
	ChangeUnhidden ChangeType = 13
)

// Change is an entry of a user's change log, numbered per user by Seq.
type Change struct {
	App            string
	UserID         string
	Seq            int64
	Type           ChangeType
	ConversationID int64
	At             time.Time
	Data           ChangeData
}

// ChangeData is what a change says beyond its type.
type ChangeData struct {
	// View is the conversation as the user saw it after a ChangeJoined or
	// ChangeRoleChanged.
	View    *View `json:"view,omitempty"`
	ReadSeq int64 `json:"read_seq,omitempty"`
	Unread  int64 `json:"unread,omitempty"`
	Muted   bool  `json:"muted,omitempty"`
	Role    Role  `json:"role,omitempty"`
	// UserID is the member a ChangeSilenced is about, who may be another
	// than the user of the log.
	UserID string `json:"user_id,omitempty"`
	// SilencedUntil is the member's after a ChangeSilenced; zero when they
	// may speak.
	SilencedUntil time.Time `json:"silenced_until,omitzero"`
	// ClearedThrough is the user's after a ChangeCleared.
	ClearedThrough int64 `json:"cleared_through,omitempty"`
	// PinnedAt is the user's after a ChangePinned; zero when unpinned.
	PinnedAt time.Time `json:"pinned_at,omitzero"`
}
