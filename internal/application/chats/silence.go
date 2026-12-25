package chats

import (
	"context"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// speakable checks that m may write to c now: in a group, that neither m
// nor the whole group is silenced; in a direct conversation, that the pair
// may talk, without the pair's lock, as directAllowed does.
func (s *Service) speakable(ctx context.Context, c chat.Conversation, m chat.Membership) error {
	if c.IsGroup() {
		return c.CanSpeak(m, s.now())
	}
	return s.directAllowed(ctx, c)
}

// checkMentions refuses, with StrictMentions, mentions of anyone who is not
// a member of the conversation.
func (s *Service) checkMentions(ctx context.Context, c chat.Conversation, mentions []string) error {
	if !s.app(c.App).StrictMentions || len(mentions) == 0 {
		return nil
	}
	n, err := s.o.Store.CountMembers(ctx, c.ID, mentions)
	if err != nil {
		return err
	}
	if n != len(mentions) {
		return chat.Invalid("mentions", "mentions must be members of the conversation")
	}
	return nil
}

// unsilence lets m, who becomes the owner, speak: an owner is never
// silenced.
func (s *Service) unsilence(ctx context.Context, m *chat.Membership) error {
	if m.SilencedUntil.IsZero() {
		return nil
	}
	m.SilencedUntil = time.Time{}
	return s.o.Store.SetSilence(ctx, m.ConversationID, m.UserID, time.Time{})
}
