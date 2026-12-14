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
}
