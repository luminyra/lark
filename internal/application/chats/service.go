// Package chats holds lark's use cases: sending and reading messages,
// managing conversations and their members, syncing devices and handing
// out uploads. Each use case that writes is a command of
// github.com/luminyra/writ, in a file of its own; commands.go tells how
// they are built. It declares what it needs from storage, delivery and
// other adapters as interfaces, and knows nothing of transports.
package chats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/luminyra/lark/internal/application/audit"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/writ"
)

// Options configure a Service. Store, IDs and Events are required; the rest have defaults or turn their feature off when nil.
type Options struct {
	Store  Store
	IDs    IDs
	Events Events
	// Typing delivers typing notices; nil drops them.
	Typing Typing
	// Filter checks texts; nil lets everything through.
	Filter Filter
	// SendLimit bounds how often a user sends, edits, recalls and reacts;
	// nil does not.
	SendLimit Limiter
	// TypingLimit bounds how often a user sends typing notices, which
	// are dropped beyond it; nil does not.
	TypingLimit Limiter
	// Storage presigns attachments; nil turns uploads off.
	Storage Storage
	// PushTargets is told when a user's push tokens may have changed.
	PushTargets PushTargets
	// Layers are the outermost layers of every command, such as otelwrit's
	// middleware and writ.Log; nil adds none.
	Layers []writ.Layer
	// Commit runs each command in a transaction of the Store and stages
	// the domain events it raised, such as writsql.Commit with the feed's
	// mapper does in the events outbox. Nil runs commands in a transaction
	// of the Store alone, and lark's events go nowhere.
	Commit writ.Middleware

	Limits chat.Limits
	// Attributes bound the attributes of conversations.
	Attributes chat.AttributeLimits
	// Streams are the rules of streams.
	Streams StreamRules
	// Search are the rules of searching messages.
	Search SearchRules
	// SearchLimit bounds how often a user searches; nil does not.
	SearchLimit Limiter
	// Reactions are the rules of reactions.
	Reactions ReactionRules
	// Reports are the rules of members' reports of messages.
	Reports ReportRules
	// ReportLimit bounds how often a user reports messages; nil does not.
	ReportLimit Limiter
	// Audit records what operators do; nil refuses all they ask for.
	Audit audit.Recorder
	// AppendLimit bounds how often a user appends to streams; nil does
	// not.
	AppendLimit Limiter
	Groups      chat.GroupRules
	// GroupIDRetention is how long the client ID of a group is remembered
	// after the group was disbanded.
	GroupIDRetention time.Duration
	// Apps are the rules of each app; an app without an entry has the
	// zero AppPolicy, lark's behaviour before apps had rules.
	Apps map[string]AppPolicy
	// RecallWindow is how long after sending a sender may recall; zero
	// means always.
	RecallWindow time.Duration
	// EditWindow is how long after sending a sender may edit; zero means
	// always.
	EditWindow time.Duration
	// ModeratorsRecall lets the owner and admins of a group recall anyone's
	// message at any time.
	ModeratorsRecall bool
	// StrictMentions refuses messages and edits that mention anyone who is
	// not a member of the conversation, such as an agent's ID.
	StrictMentions bool
	// GroupReceipts sends read receipts in groups of at most LargeGroup
	// members, as in direct conversations.
	GroupReceipts bool
	// LargeGroup is the member count above which typing notices and
	// receipts are not sent.
	LargeGroup int
	// HidePreviews keeps message content out of push notifications.
	HidePreviews bool
	// AnonymizeDeleted removes a deleted user's ID from their messages.
	AnonymizeDeleted bool

	// SyncMargin is how far before a sync cursor's time conversations are
	// looked at again, to see writes that committed late.
	SyncMargin time.Duration
	// SyncRetention is how long change logs are kept; an older cursor is
	// expired.
	SyncRetention time.Duration
	// TypingTTL is how long a typing notice lasts.
	TypingTTL time.Duration

	Uploads UploadRules

	// Now is the clock of message times. Nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger
}

// AppPolicy is what an app's operator decides for it alone. Its zero value
// keeps lark's behaviour from before these rules.
type AppPolicy struct {
	// DirectAccess is whether pairs without an access decision may talk
	// directly.
	DirectAccess chat.AccessMode
	// NoDirectReceipts stops read receipts in direct conversations; read
	// positions still move and reach the reader's other devices.
	NoDirectReceipts bool
	// AdminAdditions leaves adding members to groups to the app's trusted
	// backend: users create groups alone and add no one.
	AdminAdditions bool
	// Reports lets members report messages to the operators.
	Reports bool
}

// ReportRules are the operator's rules of reports.
type ReportRules struct {
	// Kinds are the kinds of report that members choose from.
	Kinds []string
	// CopyRetention is how long the copies of a report's messages are kept
	// after it was settled.
	CopyRetention time.Duration
}

// StreamRules are the operator's rules of streams.
type StreamRules struct {
	// IdleTimeout is how long a stream stays active after its last start
	// or append.
	IdleTimeout time.Duration
	// Retention is how long an ended stream stays readable, and a retry of
	// its operations answers as before.
	Retention time.Duration
	// MaxActive bounds the active streams of one sender in one
	// conversation.
	MaxActive int
}

// SearchRules are the operator's rules of searching messages.
type SearchRules struct {
	// Enabled turns it on; the Store must index what it writes then.
	Enabled bool
	// Timeout ends a search that takes longer.
	Timeout time.Duration
}

// Service runs lark's use cases. Its methods are what the transports
// call: those that write run the commands of commands.go, and reads read
// the Store.
type Service struct {
	o   Options
	cmd commands
}

// New returns a Service.
func New(o Options) (*Service, error) {
	if o.Store == nil || o.IDs == nil || o.Events == nil {
		return nil, errors.New("chats: Store, IDs and Events are required")
	}
	o.Limits.MaxTextBytes = cmp.Or(o.Limits.MaxTextBytes, 16<<10)
	o.Limits.MaxCustomBytes = cmp.Or(o.Limits.MaxCustomBytes, 32<<10)
	o.Limits.MaxMentions = cmp.Or(o.Limits.MaxMentions, 50)
	o.LargeGroup = cmp.Or(o.LargeGroup, 200)
	o.SyncMargin = cmp.Or(o.SyncMargin, time.Minute)
	o.SyncRetention = cmp.Or(o.SyncRetention, 30*24*time.Hour)
	o.TypingTTL = cmp.Or(o.TypingTTL, 6*time.Second)
	o.Attributes.MaxCount = cmp.Or(o.Attributes.MaxCount, 16)
	o.Attributes.MaxKeyBytes = cmp.Or(o.Attributes.MaxKeyBytes, 64)
	o.Attributes.MaxValueBytes = cmp.Or(o.Attributes.MaxValueBytes, 512)
	o.Streams.IdleTimeout = cmp.Or(o.Streams.IdleTimeout, time.Minute)
	o.Streams.Retention = cmp.Or(o.Streams.Retention, time.Hour)
	o.Streams.MaxActive = cmp.Or(o.Streams.MaxActive, 4)
	o.Search.Timeout = cmp.Or(o.Search.Timeout, 3*time.Second)
	o.GroupIDRetention = cmp.Or(o.GroupIDRetention, 30*24*time.Hour)
	o.Reactions.MaxPerUser = cmp.Or(o.Reactions.MaxPerUser, 10)
	o.Reactions.MaxEmojis = cmp.Or(o.Reactions.MaxEmojis, 50)
	o.Reports.CopyRetention = cmp.Or(o.Reports.CopyRetention, 90*24*time.Hour)
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Commit == nil {
		o.Commit = writ.Transaction(o.Store)
	}
	s := &Service{o: o}
	s.build()
	return s, nil
}

// policy returns the rules of app.
func (s *Service) policy(app string) AppPolicy { return s.o.Apps[app] }

func (s *Service) now() time.Time { return s.o.Now().UTC().Round(time.Microsecond) }

// errSkipped reports a sequence number other than the one after the
// conversation's max_seq, which would break every client's order.
var errSkipped = errors.New("chats: sequence number out of order")

// post appends m to c, which the transaction has locked or just created:
// it numbers the message with the conversation's next seq, counts it,
// stores it with the conversation's new counters, stages its delivery,
// with its push notifications when it counts as unread, and raises
// chat.MessagePosted for lark's events. session is the sender's, which
// does not get it back; also are users who should get it although they
// are not members.
func (s *Service) post(ctx context.Context, c *chat.Conversation, m chat.Message, session string, also ...string) (chat.Message, error) {
	seq, err := s.o.Store.NextSeq(ctx, c.ID)
	if err != nil {
		return chat.Message{}, err
	}
	if seq != c.MaxSeq+1 {
		return chat.Message{}, fmt.Errorf("%w: %d after %d in conversation %d", errSkipped, seq, c.MaxSeq, c.ID)
	}
	if m.ID, err = s.o.IDs.Next(); err != nil {
		return chat.Message{}, err
	}
	m.ConversationID, m.Seq, m.CreatedAt = c.ID, seq, s.now()
	if m.Kind.Counts() {
		c.MsgCount++
	}
	m.MsgCount, c.MaxSeq = c.MsgCount, seq
	if err := s.o.Store.InsertMessage(ctx, m); err != nil {
		return chat.Message{}, err
	}
	if err := s.o.Store.UpdateConversation(ctx, *c, true); err != nil {
		return chat.Message{}, err
	}
	// The backend's metadata changing, or a reaction, is no news to show a
	// hidden conversation again for.
	if sys := m.Content.System; m.Kind != chat.React && (sys == nil || sys.Type != chat.AttributesChanged) {
		if err := s.o.Store.Unhide(ctx, c.ID); err != nil {
			return chat.Message{}, err
		}
	}
	event := MessageEvent{App: c.App, Type: c.Type, Message: m, Session: session, Also: also}
	if m.Kind.Counts() {
		event.Notify = &NotifyEvent{
			App: c.App, ConversationID: c.ID, Seq: m.Seq, SenderID: m.SenderID, Kind: m.Kind, At: m.CreatedAt,
			Mentions: m.Content.Mentions, MentionAll: m.Content.MentionAll,
		}
		if !s.o.HidePreviews {
			event.Notify.Preview = m.Content.Preview()
		}
	}
	if err := s.o.Events.Message(ctx, event); err != nil {
		return chat.Message{}, err
	}
	writ.Raise(ctx, chat.Posted(c.App, c.Type, m))
	return m, nil
}

// system posts a System message by actor.
func (s *Service) system(ctx context.Context, c *chat.Conversation, actor Caller, e chat.SystemEvent, also ...string) (chat.Message, error) {
	e.ActorID = actor.User
	return s.post(ctx, c, chat.Message{SenderID: actor.User, Kind: chat.System, Content: chat.Content{System: &e}}, actor.Session, also...)
}

// record appends changes to the logs of their users and stages a notice
// to the users' devices, except the session of actor. It takes the users'
// next numbers in the order of their IDs, so that transactions recording
// for several users cannot deadlock, and each user's changes are numbered
// in the order given.
func (s *Service) record(ctx context.Context, actor Caller, changes ...chat.Change) error {
	if len(changes) == 0 {
		return nil
	}
	counts := map[string]int{}
	users := make([]string, 0, len(changes))
	for _, c := range changes {
		if counts[c.UserID] == 0 {
			users = append(users, c.UserID)
		}
		counts[c.UserID]++
	}
	slices.Sort(users)
	next := make(map[string]int64, len(users))
	for _, user := range users {
		last, err := s.o.Store.NextChanges(ctx, actor.App, user, counts[user])
		if err != nil {
			return err
		}
		next[user] = last - int64(counts[user]) + 1
	}
	at := s.now()
	for i := range changes {
		user := changes[i].UserID
		changes[i].App, changes[i].Seq, changes[i].At = actor.App, next[user], at
		next[user]++
	}
	if err := s.o.Store.InsertChanges(ctx, changes); err != nil {
		return err
	}
	last := changes[len(changes)-1]
	return s.o.Events.Changes(ctx, ChangeEvent{
		App: actor.App, Users: users, ConversationID: last.ConversationID, Type: last.Type,
		Actor: actor.User, Session: actor.Session,
	})
}

// change returns a change of the user about c.
func change(c chat.Conversation, user string, t chat.ChangeType, data chat.ChangeData) chat.Change {
	return chat.Change{UserID: user, Type: t, ConversationID: c.ID, Data: data}
}

// joined returns the ChangeJoined of m, with the conversation as m sees it.
func joined(c chat.Conversation, m chat.Membership) chat.Change {
	return change(c, m.UserID, chat.ChangeJoined, chat.ChangeData{View: &chat.View{Conversation: c, Member: m}, Role: m.Role})
}

// member reads the caller's membership of a conversation of their app.
func (s *Service) member(ctx context.Context, caller Caller, id int64, lock bool) (chat.Conversation, chat.Membership, error) {
	var c chat.Conversation
	var err error
	if lock {
		c, err = s.o.Store.LockConversation(ctx, caller.App, id)
	} else {
		c, err = s.o.Store.Conversation(ctx, caller.App, id)
	}
	if err != nil {
		return chat.Conversation{}, chat.Membership{}, err
	}
	m, err := s.o.Store.Member(ctx, c.ID, caller.User)
	if err != nil {
		return chat.Conversation{}, chat.Membership{}, err
	}
	return c, m, nil
}

// group is member for the methods of groups alone.
func (s *Service) group(ctx context.Context, caller Caller, id int64) (chat.Conversation, chat.Membership, error) {
	c, m, err := s.member(ctx, caller, id, true)
	if err == nil && !c.IsGroup() {
		err = chat.ErrNotGroup
	}
	return c, m, err
}

// checkID refuses a conversation ID that cannot exist.
func checkID(id int64) error {
	if id <= 0 {
		return chat.Invalid("conversation_id", "conversation_id is required")
	}
	return nil
}
