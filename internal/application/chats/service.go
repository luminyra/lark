// Package chats holds lark's use cases: sending and reading messages,
// managing conversations and their members, syncing devices and handing
// out uploads. It declares what it needs from storage, delivery and other
// adapters as interfaces, and knows nothing of transports.
package chats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Options configure a Service. Store, Sequencer, IDs and Events are
// required; the rest have defaults or turn their feature off when nil.
type Options struct {
	Store     Store
	Sequencer Sequencer
	IDs       IDs
	Events    Events
	// Typing delivers typing notices; nil drops them.
	Typing Typing
	// Filter checks texts; nil lets everything through.
	Filter Filter
	// SendLimit bounds how often a user sends, edits and recalls; nil
	// does not.
	SendLimit Limiter
	// Storage presigns attachments; nil turns uploads off.
	Storage Storage
	// PushTargets is told when a user's push tokens may have changed.
	PushTargets PushTargets

	Limits chat.Limits
	Groups chat.GroupRules
	// RecallWindow is how long after sending a sender may recall; zero
	// means always.
	RecallWindow time.Duration
	// EditWindow is how long after sending a sender may edit; zero means
	// always.
	EditWindow time.Duration
	// ModeratorsRecall lets the owner and admins of a group recall anyone's
	// message at any time.
	ModeratorsRecall bool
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

// Service runs lark's use cases.
type Service struct {
	o Options
}

// New returns a Service.
func New(o Options) (*Service, error) {
	if o.Store == nil || o.Sequencer == nil || o.IDs == nil || o.Events == nil {
		return nil, errors.New("chats: Store, Sequencer, IDs and Events are required")
	}
	o.Limits.MaxTextBytes = cmp.Or(o.Limits.MaxTextBytes, 16<<10)
	o.Limits.MaxCustomBytes = cmp.Or(o.Limits.MaxCustomBytes, 32<<10)
	o.LargeGroup = cmp.Or(o.LargeGroup, 200)
	o.SyncMargin = cmp.Or(o.SyncMargin, time.Minute)
	o.SyncRetention = cmp.Or(o.SyncRetention, 30*24*time.Hour)
	o.TypingTTL = cmp.Or(o.TypingTTL, 6*time.Second)
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Service{o: o}, nil
}

func (s *Service) now() time.Time { return s.o.Now().UTC().Round(time.Microsecond) }

// conversationKey and userKey are the sequencer's keys of a conversation's
// messages and of a user's change log.
func conversationKey(id int64) string { return "c:" + strconv.FormatInt(id, 10) }
func userKey(app, user string) string { return "u:" + app + ":" + user }

// errRegressed reports a sequence number at or below one committed, which
// would break every client's order.
var errRegressed = errors.New("chats: sequence number went back")

// post appends m to c, which the transaction has locked or just created:
// it numbers the message, counts it, stores it with the conversation's new
// counters and stages its delivery, and its push notifications when it
// counts as unread. session is the sender's, which does not get it back;
// also are users who should get it although they are not members.
func (s *Service) post(ctx context.Context, c *chat.Conversation, m chat.Message, session string, also ...string) (chat.Message, error) {
	seq, err := s.o.Sequencer.Next(ctx, conversationKey(c.ID))
	if err != nil {
		return chat.Message{}, err
	}
	if seq <= c.MaxSeq {
		return chat.Message{}, fmt.Errorf("%w: %d after %d in conversation %d", errRegressed, seq, c.MaxSeq, c.ID)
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
	if err := s.o.Store.Unhide(ctx, c.ID); err != nil {
		return chat.Message{}, err
	}
	if err := s.o.Events.Message(ctx, MessageEvent{App: c.App, Type: c.Type, Message: m, Session: session, Also: also}); err != nil {
		return chat.Message{}, err
	}
	if !m.Kind.Counts() {
		return m, nil
	}
	notice := NotifyEvent{App: c.App, ConversationID: c.ID, Seq: m.Seq, SenderID: m.SenderID, Kind: m.Kind, At: m.CreatedAt}
	if !s.o.HidePreviews {
		notice.Preview = m.Content.Preview()
	}
	return m, s.o.Events.Notify(ctx, notice)
}

// system posts a System message by actor.
func (s *Service) system(ctx context.Context, c *chat.Conversation, actor Caller, e chat.SystemEvent, also ...string) (chat.Message, error) {
	e.ActorID = actor.User
	return s.post(ctx, c, chat.Message{SenderID: actor.User, Kind: chat.System, Content: chat.Content{System: &e}}, actor.Session, also...)
}

// record appends changes to the logs of their users, which it locks first,
// in order, and stages a notice to the users' devices, except the session
// of actor.
func (s *Service) record(ctx context.Context, actor Caller, changes ...chat.Change) error {
	if len(changes) == 0 {
		return nil
	}
	users := make([]string, 0, len(changes))
	for _, c := range changes {
		users = append(users, c.UserID)
	}
	slices.Sort(users)
	users = slices.Compact(users)
	if err := s.o.Store.LockUsers(ctx, actor.App, users); err != nil {
		return err
	}
	at := s.now()
	for i := range changes {
		seq, err := s.o.Sequencer.Next(ctx, userKey(actor.App, changes[i].UserID))
		if err != nil {
			return err
		}
		changes[i].App, changes[i].Seq, changes[i].At = actor.App, seq, at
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
