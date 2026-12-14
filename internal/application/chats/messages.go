package chats

import (
	"context"
	"errors"
	"strconv"

	"github.com/luminyra/lark/internal/domain/chat"
)

// SendInput is a message to send: to ConversationID, or to the direct
// conversation with PeerID.
type SendInput struct {
	ConversationID int64
	PeerID         string
	chat.Draft
}

// Send adds a message to a conversation, numbered after every message
// committed before it. A message with a client ID that the sender used in
// the conversation before is not sent again: Send returns the first one,
// and true. Sending reads the conversation up to the new message for the
// sender.
func (s *Service) Send(ctx context.Context, caller Caller, in SendInput) (chat.Message, bool, error) {
	if s.o.SendLimit != nil && !s.o.SendLimit.Allow(ctx, caller.App+":"+caller.User) {
		return chat.Message{}, false, chat.ErrRateLimited
	}
	id := in.ConversationID
	if id == 0 && in.PeerID != "" {
		view, err := s.CreateDirect(ctx, caller, in.PeerID)
		if err != nil {
			return chat.Message{}, false, err
		}
		id = view.Conversation.ID
	}
	if err := checkID(id); err != nil {
		return chat.Message{}, false, err
	}
	if err := in.Validate(s.o.Limits, attachmentPrefix(caller.App, id)); err != nil {
		return chat.Message{}, false, err
	}
	if err := s.filter(&in.Content); err != nil {
		return chat.Message{}, false, err
	}
	var sent chat.Message
	duplicate := false
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.member(ctx, caller, id, true)
		if err != nil {
			return err
		}
		earlier, err := s.o.Store.MessageByClientID(ctx, c.ID, caller.User, in.ClientMsgID)
		if err == nil {
			sent, duplicate = earlier, true
			return nil
		}
		if !errors.Is(err, chat.ErrMessageNotFound) {
			return err
		}
		sent, err = s.post(ctx, &c, chat.Message{SenderID: caller.User, Kind: in.Kind, ClientMsgID: in.ClientMsgID, Content: in.Content}, caller.Session)
		if err != nil {
			return err
		}
		_, err = s.o.Store.MoveRead(ctx, c.ID, m.UserID, sent.Seq, c.MsgCount)
		return err
	})
	return sent, duplicate, err
}

// filter passes every text of content through the word filter.
func (s *Service) filter(content *chat.Content) error {
	if s.o.Filter == nil {
		return nil
	}
	for _, text := range content.Texts() {
		checked, err := s.o.Filter.Check(*text)
		if err != nil {
			return err
		}
		*text = checked
	}
	return nil
}

// attachmentPrefix is the start of the object keys of a conversation's
// uploads.
func attachmentPrefix(app string, conversation int64) string {
	return app + "/" + strconv.FormatInt(conversation, 10) + "/"
}

// Page sizes of PullMessages.
const (
	defaultPull = 50
	maxPull     = 200
)

// PullResult is a range of a conversation's messages.
type PullResult struct {
	Messages []chat.Message
	MaxSeq   int64
	HasMore  bool
}

// Pull reads up to limit messages from seq from, inclusive, up, or down
// when backward, where from 0 starts at the newest. A member reads nothing
// from before they joined.
func (s *Service) Pull(ctx context.Context, caller Caller, id, from int64, limit int, backward bool) (PullResult, error) {
	if err := checkID(id); err != nil {
		return PullResult{}, err
	}
	if from < 0 || limit < 0 {
		return PullResult{}, chat.Invalid("from_seq", "from_seq and limit must not be negative")
	}
	limit = min(limit, maxPull)
	if limit == 0 {
		limit = defaultPull
	}
	c, m, err := s.member(ctx, caller, id, false)
	if err != nil {
		return PullResult{}, err
	}
	floor := max(m.JoinSeq, 1)
	switch {
	case backward && (from == 0 || from > c.MaxSeq):
		from = c.MaxSeq
	case !backward:
		from = max(from, floor)
	}
	result := PullResult{MaxSeq: c.MaxSeq}
	if backward && from < floor || !backward && from > c.MaxSeq {
		return result, nil
	}
	messages, err := s.o.Store.Messages(ctx, c.ID, from, floor, limit+1, backward)
	if err != nil {
		return PullResult{}, err
	}
	if len(messages) > limit {
		messages, result.HasMore = messages[:limit], true
	}
	result.Messages = messages
	return result, nil
}

// MarkRead moves the caller's read position up to seq, or the newest
// message when seq is 0 or beyond it, and returns the position and unread
// count after it. A position never moves back. Moving it is recorded in
// the caller's change log for their other devices, and told to the other
// member of a direct conversation, or of a small group with receipts on.
func (s *Service) MarkRead(ctx context.Context, caller Caller, id, seq int64) (int64, int64, error) {
	if err := checkID(id); err != nil {
		return 0, 0, err
	}
	if seq < 0 {
		return 0, 0, chat.Invalid("seq", "seq must not be negative")
	}
	var readSeq, unread int64
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.member(ctx, caller, id, false)
		if err != nil {
			return err
		}
		if seq == 0 || seq > c.MaxSeq {
			seq = c.MaxSeq
		}
		readSeq, unread = m.ReadSeq, m.Unread(c)
		if seq <= m.ReadSeq {
			return nil
		}
		count, err := s.o.Store.CountAt(ctx, c.ID, seq)
		if err != nil {
			return err
		}
		// Another device may have moved it further meanwhile.
		moved, err := s.o.Store.MoveRead(ctx, c.ID, m.UserID, seq, count)
		if err != nil || !moved {
			return err
		}
		m.ReadSeq, m.ReadCount = seq, count
		readSeq, unread = m.ReadSeq, m.Unread(c)
		if err := s.record(ctx, caller, change(c, caller.User, chat.ChangeRead, chat.ChangeData{ReadSeq: readSeq, Unread: unread})); err != nil {
			return err
		}
		if c.IsGroup() && (!s.o.GroupReceipts || c.MemberCount > s.o.LargeGroup) {
			return nil
		}
		return s.o.Events.Receipt(ctx, ReceiptEvent{App: c.App, ConversationID: c.ID, UserID: caller.User, ReadSeq: readSeq, At: s.now()})
	})
	return readSeq, unread, err
}

// Typing tells the other members that the caller is typing, or stopped.
// Nothing is stored. Groups larger than LargeGroup hear nothing.
func (s *Service) Typing(ctx context.Context, caller Caller, id int64, typing bool) error {
	if err := checkID(id); err != nil {
		return err
	}
	c, _, err := s.member(ctx, caller, id, false)
	if err != nil || s.o.Typing == nil || c.MemberCount > s.o.LargeGroup {
		return err
	}
	members, err := s.o.Store.Members(ctx, c.ID)
	if err != nil {
		return err
	}
	users := make([]string, 0, len(members))
	for _, m := range members {
		if m.UserID != caller.User {
			users = append(users, m.UserID)
		}
	}
	if len(users) == 0 {
		return nil
	}
	return s.o.Typing.Typing(ctx, TypingEvent{
		App: c.App, ConversationID: c.ID, UserID: caller.User, Session: caller.Session,
		Typing: typing, Expires: s.now().Add(s.o.TypingTTL), Users: users,
	})
}

// Recall withdraws the message at seq: its content is erased, and a Recall
// event with a seq of its own tells the members.
func (s *Service) Recall(ctx context.Context, caller Caller, id, seq int64) (chat.Message, error) {
	if err := s.checkChange(ctx, caller, id, seq); err != nil {
		return chat.Message{}, err
	}
	var event chat.Message
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, target, err := s.target(ctx, caller, id, seq)
		if err != nil {
			return err
		}
		if err := target.CanRecall(caller.User, m.Role, c.IsGroup(), s.o.ModeratorsRecall, s.o.RecallWindow, s.now()); err != nil {
			return err
		}
		target.Recalled, target.Content = true, chat.Content{}
		if err := s.o.Store.UpdateMessage(ctx, target); err != nil {
			return err
		}
		event, err = s.post(ctx, &c, chat.Message{SenderID: caller.User, Kind: chat.Recall, TargetSeq: seq}, caller.Session)
		return err
	})
	return event, err
}

// Edit replaces the text of the caller's text message at seq; an Edit event
// with a seq of its own tells the members.
func (s *Service) Edit(ctx context.Context, caller Caller, id, seq int64, text string) (chat.Message, error) {
	if err := s.checkChange(ctx, caller, id, seq); err != nil {
		return chat.Message{}, err
	}
	content := chat.Content{Text: text}
	draft := chat.Draft{ClientMsgID: "edit", Kind: chat.Text, Content: content}
	if err := draft.Validate(s.o.Limits, ""); err != nil {
		return chat.Message{}, err
	}
	if err := s.filter(&content); err != nil {
		return chat.Message{}, err
	}
	var event chat.Message
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, _, target, err := s.target(ctx, caller, id, seq)
		if err != nil {
			return err
		}
		now := s.now()
		if err := target.CanEdit(caller.User, s.o.EditWindow, now); err != nil {
			return err
		}
		target.Content.Text, target.EditedAt = content.Text, now
		if err := s.o.Store.UpdateMessage(ctx, target); err != nil {
			return err
		}
		event, err = s.post(ctx, &c, chat.Message{SenderID: caller.User, Kind: chat.Edit, TargetSeq: seq, Content: content}, caller.Session)
		return err
	})
	return event, err
}

// checkChange validates the arguments of Recall and Edit, and applies the
// send limit to them.
func (s *Service) checkChange(ctx context.Context, caller Caller, id, seq int64) error {
	if err := checkID(id); err != nil {
		return err
	}
	if seq <= 0 {
		return chat.Invalid("seq", "seq is required")
	}
	if s.o.SendLimit != nil && !s.o.SendLimit.Allow(ctx, caller.App+":"+caller.User) {
		return chat.ErrRateLimited
	}
	return nil
}

// target locks a conversation and reads the caller's membership and the
// message at seq, which they must be able to read.
func (s *Service) target(ctx context.Context, caller Caller, id, seq int64) (chat.Conversation, chat.Membership, chat.Message, error) {
	c, m, err := s.member(ctx, caller, id, true)
	if err != nil {
		return c, m, chat.Message{}, err
	}
	if seq < m.JoinSeq {
		return c, m, chat.Message{}, chat.ErrMessageNotFound
	}
	target, err := s.o.Store.Message(ctx, c.ID, seq)
	return c, m, target, err
}
