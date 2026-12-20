package chats

import (
	"context"
	"errors"

	"github.com/luminyra/lark/internal/domain/chat"
)

// FinishStream posts the text of the caller's stream as a Text message,
// with the client ID, mentions and reply it started with, and ends it.
// NextIndex is the number of pieces the caller appended, so a stream that
// lacks one fails with chat.ErrStreamOutOfOrder instead of posting a text
// with a hole. The message is checked as SendMessage checks a message: the
// word filter, the pair's access, silence and the mentions and reply, which
// may have changed since the start. Finishing again returns the message,
// as a duplicate. A stream that the filter rejects, or that is found idle,
// ends, and the command fails once that commits.
type FinishStream struct {
	Caller
	ConversationID int64
	StreamID       int64
	NextIndex      int
}

// Finished is the message that FinishStream posted, or had posted before.
type Finished struct {
	Message   chat.Message
	Duplicate bool

	// ended is why the stream ended without a message.
	ended error
}

func (f Finished) failure() error { return f.ended }

// Validate checks the conversation.
func (c FinishStream) Validate() error { return checkID(c.ConversationID) }

type finishStreamHandler struct{ s *Service }

func (h finishStreamHandler) Handle(ctx context.Context, in FinishStream) (Finished, error) {
	s, caller := h.s, in.Caller
	// The conversation first, as every write of a seq locks it, then the
	// stream.
	c, m, err := s.member(ctx, caller, in.ConversationID, true)
	if err != nil {
		return Finished{}, err
	}
	st, err := s.o.Store.LockStream(ctx, c.ID, in.StreamID)
	if err != nil {
		return Finished{}, err
	}
	if st.SenderID != caller.User {
		return Finished{}, chat.ErrStreamNotFound
	}
	if st.State == chat.StreamFinished {
		sent, err := s.o.Store.Message(ctx, c.ID, st.Seq)
		return Finished{Message: sent, Duplicate: true}, err
	}
	if err := s.ongoing(ctx, c, &st); errors.Is(err, chat.ErrStreamEnded) {
		return Finished{ended: err}, nil
	} else if err != nil {
		return Finished{}, err
	}
	if in.NextIndex != st.NextIndex {
		return Finished{}, chat.ErrStreamOutOfOrder
	}
	draft := chat.Draft{
		ClientMsgID: st.ClientMsgID, Kind: chat.Text, ReplyToSeq: st.ReplyToSeq,
		Content: chat.Content{Text: st.Text, Mentions: st.Mentions, MentionAll: st.MentionAll},
	}
	if err := draft.Validate(s.o.Limits, ""); err != nil {
		return Finished{}, err
	}
	if err := s.filter(&draft.Content); errors.Is(err, chat.ErrRejected) {
		return Finished{ended: err}, s.end(ctx, c, caller.Session, &st, chat.StreamRejected)
	} else if err != nil {
		return Finished{}, err
	}
	if err := s.writable(ctx, c); err != nil {
		return Finished{}, err
	}
	if c.IsGroup() {
		if err := c.CanSpeak(m, s.now()); err != nil {
			return Finished{}, err
		}
	}
	if err := s.checkMentions(ctx, c, draft.Content.Mentions); err != nil {
		return Finished{}, err
	}
	if draft.Content.MentionAll {
		if err := s.o.Groups.CanMentionAll(c, m.Role); err != nil {
			return Finished{}, err
		}
	}
	if draft.ReplyToSeq > 0 {
		if err := s.replyable(ctx, c, m, draft.ReplyToSeq); err != nil {
			return Finished{}, err
		}
	}
	if _, err := s.o.Store.MessageByClientID(ctx, c.ID, caller.User, st.ClientMsgID); err == nil {
		return Finished{}, chat.Invalid("client_msg_id", "a message has this client_msg_id")
	} else if !errors.Is(err, chat.ErrMessageNotFound) {
		return Finished{}, err
	}
	sent, err := s.post(ctx, &c, chat.Message{
		SenderID: caller.User, Kind: chat.Text, ClientMsgID: st.ClientMsgID, Content: draft.Content,
		ReplyToSeq: draft.ReplyToSeq, StreamID: st.ID,
	}, caller.Session)
	if err != nil {
		return Finished{}, err
	}
	if _, err := s.o.Store.MoveRead(ctx, c.ID, m.UserID, sent.Seq, c.MsgCount); err != nil {
		return Finished{}, err
	}
	st.Seq = sent.Seq
	return Finished{Message: sent}, s.end(ctx, c, caller.Session, &st, chat.StreamFinished)
}

// FinishStream runs the FinishStream command, and returns the message and
// whether it is a duplicate.
func (s *Service) FinishStream(ctx context.Context, caller Caller, id, stream int64, nextIndex int) (chat.Message, bool, error) {
	out, err := s.cmd.finishStream.Handle(ctx, FinishStream{caller, id, stream, nextIndex})
	return out.Message, out.Duplicate, err
}
