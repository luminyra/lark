package chats

import (
	"context"
	"strconv"

	"github.com/luminyra/lark/internal/domain/chat"
)

// replyable checks that m, a member of c, may answer the message at seq:
// one that a member sent, that m can read and that is not recalled.
func (s *Service) replyable(ctx context.Context, c chat.Conversation, m chat.Membership, seq int64) error {
	if seq < m.Floor() || seq > c.MaxSeq {
		return chat.ErrMessageNotFound
	}
	target, err := s.o.Store.Message(ctx, c.ID, seq)
	if err != nil {
		return err
	}
	switch {
	case !target.Kind.Counts():
		return chat.Invalid("reply_to_seq", "a reply answers a message that a member sent")
	case target.Recalled:
		return chat.Invalid("reply_to_seq", "the message was recalled")
	}
	return nil
}

// filter passes every text of content through the word filter of app.
func (s *Service) filter(app string, content *chat.Content) error {
	filter := s.app(app).Filter
	if filter == nil {
		return nil
	}
	for _, text := range content.Texts() {
		checked, err := filter.Check(*text)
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
// before their floor, from before they joined or what they cleared, and
// an edit of such a message, or a reaction to one, comes without its
// content.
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
	floor := m.Floor()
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
	for i := range messages {
		messages[i] = messages[i].SeenFrom(floor)
	}
	if err := s.addReactions(ctx, caller, messages); err != nil {
		return PullResult{}, err
	}
	result.Messages = messages
	return result, nil
}

// Typing tells the other members that the caller is typing, or stopped.
// Nothing is stored. Groups larger than LargeGroup hear nothing, and
// neither does anyone of a caller beyond the typing rate, whose notices are
// dropped before any lookup.
func (s *Service) Typing(ctx context.Context, caller Caller, id int64, typing bool) error {
	if err := checkID(id); err != nil {
		return err
	}
	if !s.allow(ctx, s.o.TypingLimit, caller, s.UserLimits(caller.App).Typing) {
		return nil
	}
	c, m, err := s.member(ctx, caller, id, false)
	if err != nil {
		return err
	}
	if err := s.speakable(ctx, c, m); err != nil {
		return err
	}
	if s.o.Typing == nil || c.MemberCount > s.o.LargeGroup {
		return nil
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

// target locks a conversation and reads the caller's membership and the
// message at seq, which they must be able to read.
func (s *Service) target(ctx context.Context, caller Caller, id, seq int64) (chat.Conversation, chat.Membership, chat.Message, error) {
	c, m, err := s.member(ctx, caller, id, true)
	if err != nil {
		return c, m, chat.Message{}, err
	}
	// Clearing hides history from the member's own view only: an admin who
	// cleared it may still recall a message, and a sender edit their own.
	if seq < m.JoinSeq {
		return c, m, chat.Message{}, chat.ErrMessageNotFound
	}
	target, err := s.o.Store.Message(ctx, c.ID, seq)
	return c, m, target, err
}
