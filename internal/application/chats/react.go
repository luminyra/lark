package chats

import (
	"context"
	"slices"

	"github.com/luminyra/lark/internal/domain/chat"
)

// ReactionRules are the operator's rules of reactions.
type ReactionRules struct {
	// Enabled turns them on.
	Enabled bool
	chat.ReactionLimits
}

// React adds the caller's Emoji to the message at Seq, or, with Remove,
// takes it back; a React event with a seq of its own tells the members.
// A call that changes nothing posts nothing, so a retry is harmless. The
// send rate counts it.
type React struct {
	Caller
	ConversationID int64
	Seq            int64
	Emoji          string
	Remove         bool
}

// Validate checks the conversation and the seq.
func (c React) Validate() error { return checkTarget(c.ConversationID, c.Seq) }

// Reacted is what a React left: its event, nil when it changed nothing,
// and the reactions to the message.
type Reacted struct {
	Event     *chat.Message
	Reactions []chat.ReactionCount
}

type reactHandler struct{ s *Service }

// prepare gives the emoji its one form.
func (h reactHandler) prepare(c React) (React, error) {
	emoji, err := chat.Emoji(c.Emoji)
	c.Emoji = emoji
	return c, err
}

// Handle holds the conversation locked, so that the reactions to its
// messages change one at a time: the limits hold, and the counts of the
// events are those at their seq.
func (h reactHandler) Handle(ctx context.Context, in React) (Reacted, error) {
	s, caller := h.s, in.Caller
	c, m, target, err := s.target(ctx, caller, in.ConversationID, in.Seq)
	if err != nil {
		return Reacted{}, err
	}
	// Unlike an edit, a reaction is to something the member sees.
	if in.Seq < m.Floor() {
		return Reacted{}, chat.ErrMessageNotFound
	}
	on, err := s.reactionsTo(ctx, caller.User, target)
	if err != nil {
		return Reacted{}, err
	}
	have := slices.ContainsFunc(on, func(r chat.ReactionCount) bool { return r.Mine && r.Emoji == in.Emoji })
	if have != in.Remove {
		return Reacted{Reactions: on}, nil
	}
	if in.Remove {
		// A member who may not write any more may still take back.
		err = s.o.Store.DeleteReaction(ctx, c.ID, in.Seq, caller.User, in.Emoji)
	} else {
		err = h.add(ctx, c, m, target, on, in.Emoji)
	}
	if err != nil {
		return Reacted{}, err
	}
	if on, err = s.reactionsTo(ctx, caller.User, target); err != nil {
		return Reacted{}, err
	}
	change := chat.ReactionChange{Emoji: in.Emoji, Removed: in.Remove}
	if i := slices.IndexFunc(on, func(r chat.ReactionCount) bool { return r.Emoji == in.Emoji }); i >= 0 {
		change.Count = on[i].Count
	}
	event, err := s.post(ctx, &c, chat.Message{
		SenderID: caller.User, Kind: chat.React, TargetSeq: in.Seq, Content: chat.Content{Reaction: &change},
	}, caller.Session)
	if err != nil {
		return Reacted{}, err
	}
	return Reacted{Event: &event, Reactions: on}, nil
}

func (h reactHandler) add(ctx context.Context, c chat.Conversation, m chat.Membership, target chat.Message, on []chat.ReactionCount, emoji string) error {
	s := h.s
	if err := target.CanReact(); err != nil {
		return err
	}
	if err := s.writable(ctx, c); err != nil {
		return err
	}
	now := s.now()
	if c.IsGroup() {
		if err := c.CanSpeak(m, now); err != nil {
			return err
		}
	}
	if err := s.app(c.App).Reactions.Check(on, emoji); err != nil {
		return err
	}
	return s.o.Store.InsertReaction(ctx, chat.Reaction{ConversationID: c.ID, Seq: target.Seq, UserID: m.UserID, Emoji: emoji, At: now})
}

// reactionsTo reads the reactions to one message.
func (s *Service) reactionsTo(ctx context.Context, user string, m chat.Message) ([]chat.ReactionCount, error) {
	counts, err := s.o.Store.ReactionCounts(ctx, user, []chat.Message{m})
	if err != nil {
		return nil, err
	}
	return counts[0], nil
}

// addReactions gives each of messages that members may react to its
// reactions, as the caller sees them.
func (s *Service) addReactions(ctx context.Context, caller Caller, messages []chat.Message) error {
	if !s.app(caller.App).Reactions.Enabled {
		return nil
	}
	var at []int
	var ask []chat.Message
	for i, m := range messages {
		if m.CanReact() == nil {
			at, ask = append(at, i), append(ask, m)
		}
	}
	if len(ask) == 0 {
		return nil
	}
	counts, err := s.o.Store.ReactionCounts(ctx, caller.User, ask)
	if err != nil {
		return err
	}
	for i, c := range counts {
		messages[at[i]].Reactions = c
	}
	return nil
}

// AddReaction runs a React command that adds.
func (s *Service) AddReaction(ctx context.Context, caller Caller, id, seq int64, emoji string) (Reacted, error) {
	if !s.app(caller.App).Reactions.Enabled {
		return Reacted{}, chat.ErrReactionsOff
	}
	return s.cmd.addReaction.Handle(ctx, React{Caller: caller, ConversationID: id, Seq: seq, Emoji: emoji})
}

// RemoveReaction runs a React command that removes.
func (s *Service) RemoveReaction(ctx context.Context, caller Caller, id, seq int64, emoji string) (Reacted, error) {
	if !s.app(caller.App).Reactions.Enabled {
		return Reacted{}, chat.ErrReactionsOff
	}
	return s.cmd.removeReaction.Handle(ctx, React{Caller: caller, ConversationID: id, Seq: seq, Emoji: emoji, Remove: true})
}

// Page sizes of ListReactions.
const (
	defaultReactions = 50
	maxReactions     = 200
)

// reactionPosition is a place in the list of a message's reactions.
type reactionPosition struct {
	ID int64 `json:"r"`
}

// ListReactions returns up to size reactions to a message that the caller
// may read, the oldest first, all of them or those with emoji, after the
// one that token names, and the token of the next page, or "" after the
// last. A recalled message has none.
func (s *Service) ListReactions(ctx context.Context, caller Caller, id, seq int64, emoji string, size int, token string) ([]chat.Reaction, string, error) {
	if !s.app(caller.App).Reactions.Enabled {
		return nil, "", chat.ErrReactionsOff
	}
	if err := checkTarget(id, seq); err != nil {
		return nil, "", err
	}
	size, err := pageSize(size, defaultReactions, maxReactions)
	if err != nil {
		return nil, "", err
	}
	if emoji != "" {
		if emoji, err = chat.Emoji(emoji); err != nil {
			return nil, "", err
		}
	}
	var after reactionPosition
	if token != "" {
		if err := decodeToken(token, &after); err != nil {
			return nil, "", err
		}
		if after.ID <= 0 {
			return nil, "", chat.Invalid("page_token", "page_token is invalid")
		}
	}
	c, m, err := s.member(ctx, caller, id, false)
	if err != nil {
		return nil, "", err
	}
	if seq < m.Floor() || seq > c.MaxSeq {
		return nil, "", chat.ErrMessageNotFound
	}
	list, err := s.o.Store.Reactions(ctx, c.ID, seq, emoji, after.ID, size+1)
	if err != nil || len(list) <= size {
		return list, "", err
	}
	list = list[:size]
	next, err := encodeToken(reactionPosition{list[size-1].ID})
	return list, next, err
}
