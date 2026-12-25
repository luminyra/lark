package chats

import (
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Apps are the apps that lark serves at the moment, with the rules that the
// operators gave them. Both may change between two calls.
type Apps interface {
	// App returns an app. Of one that lark does not serve, or whose rules
	// cannot be read, it allows nothing and lets no text through.
	App(id string) App
	// IDs lists the apps whose rules are known, those that are turned off
	// among them.
	IDs() []string
}

// App is an app as the use cases need it.
type App struct {
	Rules
	// Filter checks texts; nil lets everything through.
	Filter Filter
}

// Rules are what the operators decide for an app alone.
type Rules struct {
	// DirectAccess is whether pairs without an access decision may talk
	// directly.
	DirectAccess chat.AccessMode
	// DirectReceipts sends read receipts in direct conversations, and
	// GroupReceipts in groups of at most LargeGroup members. Without them
	// read positions still move and reach the reader's other devices.
	DirectReceipts, GroupReceipts bool
	// AdminAdditions leaves adding members to groups to the app's trusted
	// backend: users create groups alone and add no one.
	AdminAdditions bool
	Groups         chat.GroupRules
	// StrictMentions refuses messages and edits that mention anyone who is
	// not a member of the conversation, such as an agent's ID.
	StrictMentions bool
	// RecallWindow is how long after sending a sender may recall, and
	// EditWindow how long they may edit; zero means always.
	RecallWindow, EditWindow time.Duration
	// ModeratorsRecall lets the owner and admins of a group recall anyone's
	// message at any time.
	ModeratorsRecall bool
	Reactions        ReactionRules
	Reports          ReportRules
	// HidePreviews keeps names and message content out of push
	// notifications.
	HidePreviews bool
}

// ReportRules are the rules of members' reports of messages to the operators.
type ReportRules struct {
	Enabled bool
	// Kinds are the kinds of report that members choose from.
	Kinds []string
	// CopyRetention is how long the copies of a report's messages are kept
	// after it was settled.
	CopyRetention time.Duration
}
