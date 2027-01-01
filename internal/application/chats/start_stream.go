package chats

import (
	"context"
	"errors"

	"github.com/luminyra/lark/internal/domain/chat"
)

// StreamInput starts a stream: the client ID of the message that finishing
// it posts, and that message's mentions and reply.
type StreamInput struct {
	ConversationID int64
	ClientMsgID    string
	Mentions       []string
	MentionAll     bool
	ReplyToSeq     int64
}

// StartStream starts a text message that the caller writes a piece at a
// time, which the members' connected devices watch grow. It takes no seq,
// counts as unread for nobody and syncs nowhere until FinishStream posts
// it. Starting again with the same client ID returns the same stream, as a
// duplicate. Starting is a send: the caller must be a member who may
// speak, the send rate counts it, and the final message's mentions and
// reply are checked now, as SendMessage checks them, and again when it is
// posted.
type StartStream struct {
	Caller
	StreamInput
}

// Started is the stream that StartStream started, or had started before.
type Started struct {
	Stream    chat.Stream
	Duplicate bool
}

// Validate checks the conversation, the client ID and the reply.
func (c StartStream) Validate() error {
	if err := checkID(c.ConversationID); err != nil {
		return err
	}
	if err := chat.CheckClientMsgID(c.ClientMsgID); err != nil {
		return err
	}
	if c.ReplyToSeq < 0 {
		return chat.Invalid("reply_to_seq", "reply_to_seq must not be negative")
	}
	return nil
}

type startStreamHandler struct{ s *Service }

// prepare checks the mentions.
func (h startStreamHandler) prepare(c StartStream) (StartStream, error) {
	var err error
	c.Mentions, err = chat.Mentions(c.Mentions, h.s.UserLimits(c.App).MaxMentions)
	return c, err
}

func (h startStreamHandler) Handle(ctx context.Context, in StartStream) (Started, error) {
	s, caller := h.s, in.Caller
	// The conversation's lock makes starts of its streams take turns, so
	// that a sender's active streams stay within MaxActive.
	c, m, err := s.member(ctx, caller, in.ConversationID, true)
	if err != nil {
		return Started{}, err
	}
	if st, err := s.o.Store.StreamByClientID(ctx, c.ID, caller.User, in.ClientMsgID); err == nil {
		return Started{Stream: st, Duplicate: true}, nil
	} else if !errors.Is(err, chat.ErrStreamNotFound) {
		return Started{}, err
	}
	if _, err := s.o.Store.MessageByClientID(ctx, c.ID, caller.User, in.ClientMsgID); err == nil {
		return Started{}, chat.Invalid("client_msg_id", "a message has this client_msg_id")
	} else if !errors.Is(err, chat.ErrMessageNotFound) {
		return Started{}, err
	}
	if err := s.speakable(ctx, c, m); err != nil {
		return Started{}, err
	}
	if err := s.checkMentions(ctx, c, in.Mentions); err != nil {
		return Started{}, err
	}
	if in.MentionAll {
		if err := s.app(c.App).Groups.CanMentionAll(c, m.Role); err != nil {
			return Started{}, err
		}
	}
	if in.ReplyToSeq > 0 {
		if err := s.replyable(ctx, c, m, in.ReplyToSeq); err != nil {
			return Started{}, err
		}
	}
	now := s.now()
	live, err := s.o.Store.LiveStreams(ctx, c.ID, caller.User, now)
	if err != nil {
		return Started{}, err
	}
	if len(live) >= s.o.Streams.MaxActive {
		return Started{}, chat.ErrTooManyStreams
	}
	id, err := s.o.IDs.Next()
	if err != nil {
		return Started{}, err
	}
	st := chat.Stream{
		ID: id, ConversationID: c.ID, App: c.App, SenderID: caller.User, ClientMsgID: in.ClientMsgID,
		State: chat.StreamActive, ReplyToSeq: in.ReplyToSeq, Mentions: in.Mentions, MentionAll: in.MentionAll,
		CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(s.o.Streams.IdleTimeout),
	}
	inserted, err := s.o.Store.InsertStream(ctx, st)
	if err != nil {
		return Started{}, err
	}
	if !inserted {
		// Another start of the same client ID won the race.
		st, err = s.o.Store.StreamByClientID(ctx, c.ID, caller.User, in.ClientMsgID)
		return Started{Stream: st, Duplicate: true}, err
	}
	return Started{Stream: st}, s.tell(ctx, c, caller.Session, st, nil)
}

// StartStream runs the StartStream command, and returns the stream, with
// its text as the members see it, and whether it is a duplicate.
func (s *Service) StartStream(ctx context.Context, caller Caller, in StreamInput) (chat.Stream, bool, error) {
	out, err := s.cmd.startStream.Handle(ctx, StartStream{caller, in})
	if err != nil {
		return chat.Stream{}, false, err
	}
	out.Stream.Text = s.visible(caller.App, out.Stream.Text)
	return out.Stream, out.Duplicate, nil
}
