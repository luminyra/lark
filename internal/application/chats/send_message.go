package chats

import (
	"context"
	"errors"

	"github.com/luminyra/lark/internal/domain/chat"
)

// SendInput is a message to send: to ConversationID, or to the direct
// conversation with PeerID.
type SendInput struct {
	ConversationID int64
	PeerID         string
	chat.Draft
}

// SendMessage adds a message to a conversation, numbered after every
// message committed before it. A message with a client ID that the sender
// used in the conversation before is not sent again: the first one is
// returned, as a duplicate. Sending reads the conversation up to the new
// message for the sender, and ends their mark of MarkUnread.
//
// Sent to PeerID, the first message creates the direct conversation in the
// same transaction: a message that turns out invalid leaves no conversation
// behind. With ConversationID set, PeerID is ignored.
type SendMessage struct {
	Caller
	SendInput
}

// Sent is the message that SendMessage sent, or had sent before.
type Sent struct {
	Message chat.Message
	// Duplicate reports a client ID sent before: Message is the first.
	Duplicate bool
}

// byPeer reports whether c sends to the direct conversation with its peer.
func (c SendMessage) byPeer() bool { return c.ConversationID == 0 && c.PeerID != "" }

// Validate checks the conversation or the peer.
func (c SendMessage) Validate() error {
	if c.byPeer() {
		return checkPeer(c.Caller, c.PeerID)
	}
	return checkID(c.ConversationID)
}

type sendHandler struct{ s *Service }

// prepare checks the mentions and the draft, which, sent to a conversation
// to be created, is checked once its ID is known, in the transaction, and
// passes the texts through the word filter.
func (h sendHandler) prepare(c SendMessage) (SendMessage, error) {
	var err error
	if c.Content.Mentions, err = chat.Mentions(c.Content.Mentions, h.s.UserLimits(c.App).MaxMentions); err != nil {
		return c, err
	}
	if !c.byPeer() {
		// A conversation to be created has no uploads yet.
		if err := c.Draft.Validate(h.s.o.Limits, attachmentPrefix(c.App, c.ConversationID)); err != nil {
			return c, err
		}
	}
	return c, h.s.filter(c.App, &c.Content)
}

// uploads are the files of the message.
func (sendHandler) uploads(c SendMessage) (string, []upload) {
	a := c.Content.Attachment
	if a == nil {
		return "", nil
	}
	files := []upload{{"attachment.key", a.Key}}
	if a.ThumbnailKey != "" {
		files = append(files, upload{"attachment.thumbnail_key", a.ThumbnailKey})
	}
	return c.App, files
}

func (h sendHandler) Handle(ctx context.Context, in SendMessage) (Sent, error) {
	s, caller, id := h.s, in.Caller, in.ConversationID
	if in.byPeer() {
		view, err := s.openDirect(ctx, caller, in.PeerID)
		if err != nil {
			return Sent{}, err
		}
		id = view.Conversation.ID
		if err := in.Draft.Validate(s.o.Limits, attachmentPrefix(caller.App, id)); err != nil {
			return Sent{}, err
		}
	}
	c, m, err := s.member(ctx, caller, id, true)
	if err != nil {
		return Sent{}, err
	}
	earlier, err := s.o.Store.MessageByClientID(ctx, c.ID, caller.User, in.ClientMsgID)
	if err == nil {
		// A retry gets the message it sent, even if it may not send any
		// more: it is delivered once.
		return Sent{Message: earlier, Duplicate: true}, nil
	}
	if !errors.Is(err, chat.ErrMessageNotFound) {
		return Sent{}, err
	}
	if err := s.writable(ctx, c); err != nil {
		return Sent{}, err
	}
	if c.IsGroup() {
		if err := c.CanSpeak(m, s.now()); err != nil {
			return Sent{}, err
		}
	}
	if err := s.checkMentions(ctx, c, in.Content.Mentions); err != nil {
		return Sent{}, err
	}
	if in.Content.MentionAll {
		if err := s.app(c.App).Groups.CanMentionAll(c, m.Role); err != nil {
			return Sent{}, err
		}
	}
	if in.ReplyToSeq > 0 {
		if err := s.replyable(ctx, c, m, in.ReplyToSeq); err != nil {
			return Sent{}, err
		}
	}
	sent, err := s.post(ctx, &c, chat.Message{
		SenderID: caller.User, Kind: in.Kind, ClientMsgID: in.ClientMsgID, Content: in.Content, ReplyToSeq: in.ReplyToSeq,
	}, caller.Session)
	if err != nil {
		return Sent{}, err
	}
	return Sent{Message: sent}, s.readOwn(ctx, caller, c, m, sent.Seq)
}

// Send runs the SendMessage command, and returns the message and whether
// it is a duplicate.
func (s *Service) Send(ctx context.Context, caller Caller, in SendInput) (chat.Message, bool, error) {
	sent, err := s.cmd.send.Handle(ctx, SendMessage{caller, in})
	return sent.Message, sent.Duplicate, err
}
