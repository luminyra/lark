package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// EditInput is the new text of a message, with its mentions, which replace
// the message's.
type EditInput struct {
	Text       string
	Mentions   []string
	MentionAll bool
}

// Edit replaces the text and the mentions of the caller's text message at
// Seq; an Edit event with a seq of its own, which the command returns,
// tells the members. The send rate counts it.
type Edit struct {
	Caller
	ConversationID int64
	Seq            int64
	EditInput
}

// Validate checks the conversation and the seq.
func (c Edit) Validate() error { return checkTarget(c.ConversationID, c.Seq) }

type editHandler struct{ s *Service }

// prepare checks the new text and its mentions, and passes the text
// through the word filter.
func (h editHandler) prepare(c Edit) (Edit, error) {
	mentions, err := chat.Mentions(c.Mentions, h.s.UserLimits(c.App).MaxMentions)
	if err != nil {
		return c, err
	}
	content := chat.Content{Text: c.Text, Mentions: mentions, MentionAll: c.MentionAll}
	draft := chat.Draft{ClientMsgID: "edit", Kind: chat.Text, Content: content}
	if err := draft.Validate(h.s.o.Limits, ""); err != nil {
		return c, err
	}
	if err := h.s.filter(c.App, &content); err != nil {
		return c, err
	}
	c.Text, c.Mentions = content.Text, content.Mentions
	return c, nil
}

func (h editHandler) Handle(ctx context.Context, in Edit) (chat.Message, error) {
	s, caller := h.s, in.Caller
	content := chat.Content{Text: in.Text, Mentions: in.Mentions, MentionAll: in.MentionAll}
	c, m, target, err := s.target(ctx, caller, in.ConversationID, in.Seq)
	if err != nil {
		return chat.Message{}, err
	}
	now := s.now()
	if err := target.CanEdit(caller.User, s.app(c.App).EditWindow, now); err != nil {
		return chat.Message{}, err
	}
	if err := s.writable(ctx, c); err != nil {
		return chat.Message{}, err
	}
	if c.IsGroup() {
		if err := c.CanSpeak(m, now); err != nil {
			return chat.Message{}, err
		}
	}
	if err := s.checkMentions(ctx, c, content.Mentions); err != nil {
		return chat.Message{}, err
	}
	if content.MentionAll {
		if err := s.app(c.App).Groups.CanMentionAll(c, m.Role); err != nil {
			return chat.Message{}, err
		}
	}
	target.Content.Text, target.EditedAt = content.Text, now
	target.Content.Mentions, target.Content.MentionAll = content.Mentions, content.MentionAll
	if err := s.o.Store.UpdateMessage(ctx, target); err != nil {
		return chat.Message{}, err
	}
	return s.post(ctx, &c, chat.Message{SenderID: caller.User, Kind: chat.Edit, TargetSeq: in.Seq, Content: content}, caller.Session)
}

// Edit runs the Edit command.
func (s *Service) Edit(ctx context.Context, caller Caller, id, seq int64, in EditInput) (chat.Message, error) {
	return s.cmd.edit.Handle(ctx, Edit{caller, id, seq, in})
}
