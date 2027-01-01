package chats

import (
	"context"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Store keeps conversations, members, messages and change logs. Methods
// run in the transaction that their context carries, if any.
type Store interface {
	// Tx runs fn in a transaction, which may be retried as a whole after a
	// serialization failure or deadlock.
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
	// Now returns the database's clock, the time that UpdatedAt and sync
	// watermarks are in.
	Now(ctx context.Context) (time.Time, error)

	// LockConversation reads a conversation of app and locks it until the
	// transaction ends, so that its writers take turns: sequence numbers
	// are then committed in the order they were taken. It fails with
	// chat.ErrNotFound.
	LockConversation(ctx context.Context, app string, id int64) (chat.Conversation, error)
	// Conversation reads a conversation of app, or fails with
	// chat.ErrNotFound.
	Conversation(ctx context.Context, app string, id int64) (chat.Conversation, error)
	// CreateDirect inserts a direct conversation unless the pair has one,
	// and returns the pair's conversation and whether it is the new one.
	CreateDirect(ctx context.Context, c chat.Conversation) (chat.Conversation, bool, error)
	// InsertConversation inserts a group.
	InsertConversation(ctx context.Context, c chat.Conversation) error
	// NextSeq takes the next sequence number of a conversation by
	// incrementing its max_seq in the transaction, and returns it. The
	// row stays locked until the transaction ends, so a conversation's
	// numbers commit one after another, in order and without gaps: a
	// transaction that rolls back gives its number back.
	NextSeq(ctx context.Context, conversation int64) (int64, error)
	// UpdateConversation writes the name, picture, owner, sequence and
	// message counters, member count and SilenceAll of c, and sets
	// UpdatedAt to the transaction's time when touch is set.
	UpdateConversation(ctx context.Context, c chat.Conversation, touch bool) error
	// DeleteConversation deletes a conversation with its members and
	// messages, and records in its claim, if it has one, that it is gone.
	DeleteConversation(ctx context.Context, id int64) error
	// ClaimGroup claims clientID, the ID that creator, or with "" a backend
	// of app, gives a group, for the group with id, unless it is claimed
	// already, and returns the claim in force: with id when it is the new
	// one. Claims of the same ID take turns, each until its transaction ends,
	// and the group of the claim returned is not disbanded until then.
	ClaimGroup(ctx context.Context, app, creator, clientID string, id int64) (chat.GroupClaim, error)
	// DeleteGroupClaimsBefore deletes the claims of the groups disbanded
	// before t.
	DeleteGroupClaimsBefore(ctx context.Context, t time.Time) (int64, error)

	// Member reads a membership, or fails with chat.ErrNotMember.
	Member(ctx context.Context, conversation int64, user string) (chat.Membership, error)
	// Members reads every membership of a conversation, in the order they
	// joined.
	Members(ctx context.Context, conversation int64) ([]chat.Membership, error)
	// Managers reads the owner and admins of a conversation, in the order
	// they joined.
	Managers(ctx context.Context, conversation int64) ([]chat.Membership, error)
	// CountMembers counts how many of users are members of a conversation.
	CountMembers(ctx context.Context, conversation int64, users []string) (int, error)
	// MemberPage reads up to limit memberships in the order they joined,
	// after the supplied position, if any.
	MemberPage(ctx context.Context, conversation int64, after MemberPosition, limit int) ([]chat.Membership, error)
	InsertMembers(ctx context.Context, members []chat.Membership) error
	// UpdateMember writes the role and the muted and hidden flags of m.
	UpdateMember(ctx context.Context, m chat.Membership) error
	// SetSilence writes a member's SilencedUntil alone, so that it neither
	// undoes nor is undone by a member changing their own flags meanwhile;
	// zero lets them speak.
	SetSilence(ctx context.Context, conversation int64, user string, until time.Time) error
	// MoveRead sets a member's read position to seq, with the conversation's
	// message count at it, unless it is at or past seq already, and reports
	// whether it moved.
	MoveRead(ctx context.Context, conversation int64, user string, seq, count int64) (bool, error)
	// MoveCleared sets the last sequence number a member cleared to through,
	// unless it is at or past through already, and reports whether it moved.
	MoveCleared(ctx context.Context, conversation int64, user string, through int64) (bool, error)
	DeleteMember(ctx context.Context, conversation int64, user string) error
	// Unhide shows a conversation again to the members who hid it.
	Unhide(ctx context.Context, conversation int64) error
	// Views reads up to limit of the user's conversations that they did not
	// hide, most recently updated first, after the given position, if any,
	// and with the attribute of filter, if any.
	Views(ctx context.Context, app, user string, order ListOrder, filter *AttributeFilter, after *ViewPosition, limit int) ([]chat.View, error)
	// Summaries reads the summary of each of views, which are one user's,
	// in as many queries whatever their number.
	Summaries(ctx context.Context, views []chat.View) ([]chat.Summary, error)
	// SetPinned pins a conversation for a member at the database's time, or
	// unpins it, unless it is so already, and reports the pin time after it
	// and whether it changed.
	SetPinned(ctx context.Context, conversation int64, user string, pinned bool) (time.Time, bool, error)
	// SetMarkedUnread marks a conversation unread for a member, or ends
	// their mark, and reports whether that changed it.
	SetMarkedUnread(ctx context.Context, conversation int64, user string, marked bool) (bool, error)
	// ConversationIDs returns the IDs of every conversation the user is in.
	ConversationIDs(ctx context.Context, app, user string) ([]int64, error)
	// Badge sums the unread counts of the user's conversations that are not
	// muted, where one without unread messages that the user marked unread
	// counts as one.
	Badge(ctx context.Context, app, user string) (int64, error)

	InsertMessage(ctx context.Context, m chat.Message) error
	// Message reads a message by its sequence number, or fails with
	// chat.ErrMessageNotFound.
	Message(ctx context.Context, conversation, seq int64) (chat.Message, error)
	// MessageByClientID finds a sender's message by its client ID, or fails
	// with chat.ErrMessageNotFound.
	MessageByClientID(ctx context.Context, conversation int64, sender, clientID string) (chat.Message, error)
	// UpdateMessage writes the content, recalled flag and edit time of m.
	// UpdateMessage also erases all edits of a recalled message, and the
	// reactions to it.
	UpdateMessage(ctx context.Context, m chat.Message) error
	// AttachmentType returns what its sender says is the type of the attachment
	// key of a message from seq floor that nobody recalled, "" for a preview,
	// or fails with chat.ErrNotFound.
	AttachmentType(ctx context.Context, conversation, floor int64, key string) (string, error)
	// Messages reads up to limit messages from seq from, inclusive, up, or
	// down when backward, never below floor.
	Messages(ctx context.Context, conversation, from, floor int64, limit int, backward bool) ([]chat.Message, error)
	// SearchMessages reads up to limit messages that match f, the newest
	// first by ID, of those that user may read: of the conversations of app
	// that they are in, from their floor in each.
	SearchMessages(ctx context.Context, app, user string, f MessageFilter, limit int) ([]chat.Message, error)
	// IndexMessages gives up to limit messages that have no search terms
	// theirs, the newest first, skipping those that another transaction
	// holds, and returns how many it did.
	IndexMessages(ctx context.Context, limit int) (int, error)
	// InsertReaction adds a reaction, which its member does not have on the
	// message yet, and DeleteReaction takes one away.
	InsertReaction(ctx context.Context, r chat.Reaction) error
	DeleteReaction(ctx context.Context, conversation, seq int64, user, emoji string) error
	// ReactionCounts reads the reactions to each of messages, as user sees
	// them, in the order of each emoji's oldest, in one query whatever their
	// number.
	ReactionCounts(ctx context.Context, user string, messages []chat.Message) ([][]chat.ReactionCount, error)
	// Reactions reads up to limit reactions to a message in the order they
	// were added, after the one with ID after, and, unless emoji is empty,
	// those with emoji alone.
	Reactions(ctx context.Context, conversation, seq int64, emoji string, after int64, limit int) ([]chat.Reaction, error)
	// CountAt returns the MsgCount of the newest message at or below seq.
	CountAt(ctx context.Context, conversation, seq int64) (int64, error)
	// Anonymize removes the user's ID from their messages and reactions in
	// a conversation.
	Anonymize(ctx context.Context, conversation int64, user string) error

	// NextChanges takes the next n sequence numbers of a user's change log
	// by incrementing its head in the transaction, and returns the last of
	// them. The head stays locked until the transaction ends, so each
	// log's entries commit in order and without gaps.
	NextChanges(ctx context.Context, app, user string, n int) (int64, error)
	InsertChanges(ctx context.Context, changes []chat.Change) error
	// Changes reads up to limit of a user's changes after seq after.
	Changes(ctx context.Context, app, user string, after int64, limit int) ([]chat.Change, error)
	// LastChange returns the seq of the user's newest committed change, or
	// 0.
	LastChange(ctx context.Context, app, user string) (int64, error)
	// Activity reads up to limit of the user's conversations updated after
	// since and at most until, in the order of UpdatedAt and ID, after the
	// position after, if any.
	Activity(ctx context.Context, app, user string, since, until time.Time, after *ViewPosition, limit int) ([]chat.Conversation, error)
	// DeleteChangesBefore deletes the change log entries older than t.
	DeleteChangesBefore(ctx context.Context, t time.Time) (int64, error)

	// LockPair takes the lock of a pair of users of app, by their
	// DirectKey, until the transaction ends, and reads the pair's access
	// decision, nil when there is none. Decisions and the writes of the
	// pair's direct conversation take the lock first, so that each write
	// sees the decision in force when it commits.
	LockPair(ctx context.Context, app, key string) (*chat.DirectAccess, error)
	// DirectAccess reads a pair's access decision without the lock, nil
	// when there is none.
	DirectAccess(ctx context.Context, app, key string) (*chat.DirectAccess, error)
	// PutDirectAccess writes a pair's decision and returns it with the
	// database's time.
	PutDirectAccess(ctx context.Context, a chat.DirectAccess) (chat.DirectAccess, error)

	// InsertStream inserts a new stream, unless the sender has one of its
	// client ID in the conversation, and reports whether it did.
	InsertStream(ctx context.Context, st chat.Stream) (bool, error)
	// LockStream reads a stream of a conversation and locks it until the
	// transaction ends, so that its appends take turns. It fails with
	// chat.ErrStreamNotFound.
	LockStream(ctx context.Context, conversation, id int64) (chat.Stream, error)
	// Stream reads a stream of a conversation, or fails with
	// chat.ErrStreamNotFound.
	Stream(ctx context.Context, conversation, id int64) (chat.Stream, error)
	// StreamByClientID finds a sender's stream by the client ID of its
	// message, or fails with chat.ErrStreamNotFound.
	StreamByClientID(ctx context.Context, conversation int64, sender, clientID string) (chat.Stream, error)
	// UpdateStream writes the text, next index, state, seq and expiry of
	// st.
	UpdateStream(ctx context.Context, st chat.Stream) error
	// LiveStreams reads the streams of a conversation that are active and
	// not idle past now, the oldest first; with sender set, that sender's
	// alone.
	LiveStreams(ctx context.Context, conversation int64, sender string, now time.Time) ([]chat.Stream, error)
	// IdleStreams reads up to limit active streams of any conversation
	// that are idle past now and locks them, skipping those that another
	// transaction holds.
	IdleStreams(ctx context.Context, now time.Time, limit int) ([]chat.Stream, error)
	// DeleteStreamsBefore deletes the ended streams last changed before t.
	DeleteStreamsBefore(ctx context.Context, t time.Time) (int64, error)

	// MessagesAt reads the messages of a conversation at seqs, in the order
	// of their seqs, leaving out those that there are not.
	MessagesAt(ctx context.Context, conversation int64, seqs []int64) ([]chat.Message, error)
	// InsertReport inserts an open report with copies of messages, unless
	// its reporter has one of the same messages open, and returns the ID of
	// the open one, that of r when it is new.
	InsertReport(ctx context.Context, r chat.Report, messages []chat.Message) (int64, error)
	// Report reads a report of app without its note, or fails with
	// chat.ErrReportNotFound.
	Report(ctx context.Context, app string, id int64) (chat.Report, error)
	// LockReport is Report with the note, and locks the report until the
	// transaction ends. Who also locks its conversation does that first.
	LockReport(ctx context.Context, app string, id int64) (chat.Report, error)
	// ReportCopies reads the copies of the messages of a report, in the order
	// of their seqs.
	ReportCopies(ctx context.Context, id int64) ([]chat.Message, error)
	// UpdateReport writes the state, the settlement, the recalled count and
	// the silences of r. Once it is not open, the copies of messages whose
	// sender was deleted go.
	UpdateReport(ctx context.Context, r chat.Report) error
	// ForgetReports takes a deleted user out of the reports: as a reporter,
	// with their notes, and as a sender. The copies of their messages in
	// settled reports are deleted; those in open ones stay without their ID
	// until the report is settled.
	ForgetReports(ctx context.Context, app, user string) error
	// DeleteReportCopiesBefore deletes the copies and notes of the reports
	// settled before t, and returns of how many reports.
	DeleteReportCopiesBefore(ctx context.Context, app string, t time.Time) (int64, error)

	// AdmitUpload counts an upload of size bytes against what user may upload
	// on the day of now, in UTC, or fails with chat.ErrUploadQuota.
	AdmitUpload(ctx context.Context, app, user string, size int64, quota UploadQuota, now time.Time) error
	// DeleteUploadQuotasBefore deletes the counts of the days before that of t.
	DeleteUploadQuotasBefore(ctx context.Context, t time.Time) (int64, error)
	// ClaimUpload claims the storing of an uploaded file for d, unless another
	// claim of it lasts, and reports whether it did. ReleaseUpload ends a claim
	// early, and DeleteUploadClaims deletes those that ended.
	ClaimUpload(ctx context.Context, key string, d time.Duration) (bool, error)
	ReleaseUpload(ctx context.Context, key string) error
	DeleteUploadClaims(ctx context.Context) error

	// PutUser records a user's display name, from ward, unless one is
	// recorded that changed after at, or the user was deleted at that time
	// or later.
	PutUser(ctx context.Context, app, user, name string, at time.Time) error
	// UserName returns a user's display name, or "".
	UserName(ctx context.Context, app, user string) (string, error)
	// NotificationSettings returns the settings of push notifications of
	// those of users who set any.
	NotificationSettings(ctx context.Context, app string, users []string) (map[string]chat.NotificationSettings, error)
	// PutNotificationSettings replaces those of user.
	PutNotificationSettings(ctx context.Context, app, user string, settings chat.NotificationSettings) error
	// DeleteUser forgets a user, their change log, their notification settings
	// and the client IDs of the groups they made. The log's head stays, so that its numbers never
	// repeat, and so does a mark that they were deleted at, for PutUser,
	// until DeleteUserMarksBefore.
	DeleteUser(ctx context.Context, app, user string, at time.Time) error
	// DeleteUserMarksBefore deletes what DeleteUser left of the users
	// deleted before t.
	DeleteUserMarksBefore(ctx context.Context, t time.Time) (int64, error)
}

// ListOrder is the order of a list of conversations.
type ListOrder int8

const (
	// ByUpdate lists the most recently updated first.
	ByUpdate ListOrder = 0
	// PinnedFirst lists the pinned first, the most recently pinned first,
	// then the rest by update.
	PinnedFirst ListOrder = 1
)

// ViewPosition is a place in a list of conversations ordered by UpdatedAt
// and ID, after PinnedAt for PinnedFirst.
type ViewPosition struct {
	UpdatedAt time.Time
	ID        int64
	// PinnedAt is zero for a conversation that is not pinned, and in the
	// positions of ByUpdate, whose tokens stay as they were.
	PinnedAt time.Time `json:",omitzero"`
}

// AttributeFilter keeps the conversations whose attribute Key is Value.
type AttributeFilter struct {
	Key, Value string
}

// MessageFilter says which messages SearchMessages finds.
type MessageFilter struct {
	// Phrases must all be in a message: each is terms at consecutive
	// positions.
	Phrases [][]string
	// ConversationID, unless 0, is the only conversation to search.
	ConversationID int64
	// SenderID, unless empty, is the only sender.
	SenderID string
	// Kinds are the kinds to find; none finds all of them.
	Kinds []chat.Kind
	// From and Until, unless zero, bound the time of sending: at or after
	// From, and before Until.
	From, Until time.Time
	// Before, unless 0, finds only messages with a lower ID.
	Before int64
}

// IDs issues unique, time-ordered IDs, as ordo.Generator does.
type IDs interface {
	Next() (int64, error)
}

// Events stages what is to be delivered once the transaction of ctx
// commits, in commit order per conversation.
type Events interface {
	// Message delivers a message or event to the conversation's members,
	// and sends its push notifications, if any.
	Message(ctx context.Context, e MessageEvent) error
	// Receipt tells the other members that a member read up to a seq.
	Receipt(ctx context.Context, e ReceiptEvent) error
	// Changes tells users that their change logs grew.
	Changes(ctx context.Context, e ChangeEvent) error
	// Stream tells the members' connected devices that a stream grew,
	// started or ended. It is not stored for them: a device that misses
	// it reads the stream.
	Stream(ctx context.Context, e StreamEvent) error
}

// Typing delivers typing notices, which are not stored, at once.
type Typing interface {
	Typing(ctx context.Context, e TypingEvent) error
}

// Filter checks texts for words that are not allowed.
type Filter interface {
	// Check returns the text to store, masked when the filter masks, or
	// fails with chat.ErrRejected when it rejects.
	Check(text string) (string, error)
}

// Limiter admits a key's calls up to a rate.
type Limiter interface {
	Allow(ctx context.Context, key string) bool
}

// RateLimiter admits a key's calls up to the rate it is asked with, which may
// change from one call to the next.
type RateLimiter interface {
	AllowAt(ctx context.Context, key string, rate Rate) bool
}

// Storage keeps attachments, and presigns their uploads and downloads. What was
// uploaded for a key is there only once Store was called, and stays the same.
type Storage interface {
	// Stored reports whether Store was called for key.
	Stored(ctx context.Context, key string) (bool, error)
	// Store keeps what was uploaded for key, so that no later upload changes
	// it. It fails with chat.ErrNotFound when nothing was. It is called once.
	Store(ctx context.Context, key string) error
	// DeletePending deletes what was uploaded before t and never stored, and
	// returns how many files that were.
	DeletePending(ctx context.Context, before time.Time) (int, error)
	PresignPut(key string, size int64, contentType string) (Upload, error)
	PresignPost(key string, size int64, contentType string) (Upload, error)
	// PresignGet signs a download, which a browser shows if contentType, that
	// may be wrong or empty, is of an image, a sound or a video, and otherwise
	// saves.
	PresignGet(key, contentType string) (string, time.Time, error)
}

// Upload is a presigned upload.
type Upload struct {
	Key     string
	Method  string
	URL     string
	Headers map[string]string
	Fields  map[string]string
	Expires time.Time
}

// PushTargets caches the push tokens of users.
type PushTargets interface {
	// Forget drops local tokens and broadcasts the key to the other replicas.
	Forget(ctx context.Context, app, user string) error
}
