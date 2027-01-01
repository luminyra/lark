package chats

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/lark/internal/domain/words"
)

// Page sizes of Search.
const (
	defaultHits = 20
	maxHits     = 50
)

// SearchInput asks for a page of the messages that match a query.
type SearchInput struct {
	// Query are the words to find, all of them.
	Query string
	// ConversationID, unless 0, is the only conversation to search.
	ConversationID int64
	// SenderID, unless empty, is the only sender.
	SenderID string
	// Kinds are the kinds to find; none finds every kind that members send.
	Kinds []chat.Kind
	// From and Until, unless zero, bound the time of sending: at or after
	// From, and before Until.
	From, Until time.Time
	Size        int
	// Token names the page, from the one before it. It holds no query: a
	// caller passes the same input with each.
	Token string
}

// hitPosition is a place in a list of messages, the newest first by ID.
type hitPosition struct {
	ID int64 `json:"m"`
}

// AfterHit returns the token of the page after m.
func AfterHit(m chat.Message) (string, error) { return encodeToken(hitPosition{m.ID}) }

// filter checks the input and returns the filter of its page, and its size.
func (in SearchInput) filter() (words.Query, MessageFilter, int, error) {
	f := MessageFilter{ConversationID: in.ConversationID, SenderID: in.SenderID, Kinds: in.Kinds, From: in.From, Until: in.Until}
	size, err := pageSize(in.Size, defaultHits, maxHits)
	if err != nil {
		return words.Query{}, f, 0, err
	}
	q, err := words.Parse(in.Query)
	if err != nil {
		return q, f, 0, err
	}
	f.Phrases = q.Phrases()
	if in.ConversationID < 0 {
		return q, f, 0, chat.Invalid("conversation_id", "conversation_id must not be negative")
	}
	if in.SenderID != "" {
		if err := chat.CheckUser("sender_id", in.SenderID); err != nil {
			return q, f, 0, err
		}
	}
	for _, k := range in.Kinds {
		if !k.Counts() {
			return q, f, 0, chat.Invalid("kinds", "kinds must be text, image, file, audio, video or custom")
		}
	}
	if !in.From.IsZero() && !in.Until.IsZero() && !in.From.Before(in.Until) {
		return q, f, 0, chat.Invalid("end_time", "end_time must be after start_time")
	}
	if in.Token != "" {
		var after hitPosition
		if err := decodeToken(in.Token, &after); err != nil {
			return q, f, 0, err
		}
		if after.ID <= 0 {
			return q, f, 0, chat.Invalid("page_token", "page_token is invalid")
		}
		f.Before = after.ID
	}
	return q, f, size, nil
}

// Search returns the messages that match in among those the caller may
// read, the newest first, and the token of the next page, or "" after the
// last. What a member may read is what Pull gives them: the messages of the
// conversations they are in, from their floor in each, as edited, without
// those recalled.
func (s *Service) Search(ctx context.Context, caller Caller, in SearchInput) ([]chat.Found, string, error) {
	if !s.o.Search.Enabled {
		return nil, "", chat.ErrSearchOff
	}
	q, f, size, err := in.filter()
	if err != nil {
		return nil, "", err
	}
	if !s.allow(ctx, s.o.SearchLimit, caller, s.UserLimits(caller.App).Search) {
		return nil, "", chat.ErrRateLimited
	}
	if in.ConversationID != 0 {
		if _, _, err := s.member(ctx, caller, in.ConversationID, false); err != nil {
			return nil, "", err
		}
	}
	limited, cancel := context.WithTimeout(ctx, s.o.Search.Timeout)
	defer cancel()
	messages, err := s.o.Store.SearchMessages(limited, caller.App, caller.User, f, size+1)
	if err != nil {
		if ctx.Err() == nil && errors.Is(limited.Err(), context.DeadlineExceeded) {
			err = chat.ErrSearchTooBroad
		}
		return nil, "", err
	}
	next := ""
	if len(messages) > size {
		messages = messages[:size]
		if next, err = AfterHit(messages[size-1]); err != nil {
			return nil, "", err
		}
	}
	if err := s.addReactions(ctx, caller, messages); err != nil {
		return nil, "", err
	}
	found := make([]chat.Found, len(messages))
	for i, m := range messages {
		found[i] = chat.Found{Message: m, Highlights: q.Highlights(m.Content)}
	}
	return found, next, nil
}

// IndexMessages indexes up to limit messages that are not indexed, such as
// those from before search was on, and returns how many it did.
func (s *Service) IndexMessages(ctx context.Context, limit int) (int, error) {
	n, err := s.o.Store.IndexMessages(ctx, limit)
	if n > 0 && err == nil {
		s.o.Logger.DebugContext(ctx, "indexed messages for search", slog.Int("count", n))
	}
	return n, err
}
