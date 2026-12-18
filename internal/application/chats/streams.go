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
// it. Starting again with the same client ID returns the same stream, and
// true. Starting is a send: the caller must be a member who may speak, the
// send rate counts it, and the final message's mentions and reply are
// checked now, as Send checks them, and again when it is posted.
func (s *Service) StartStream(ctx context.Context, caller Caller, in StreamInput) (chat.Stream, bool, error) {
	if err := checkID(in.ConversationID); err != nil {
		return chat.Stream{}, false, err
	}
	if err := chat.CheckClientMsgID(in.ClientMsgID); err != nil {
		return chat.Stream{}, false, err
	}
	if in.ReplyToSeq < 0 {
		return chat.Stream{}, false, chat.Invalid("reply_to_seq", "reply_to_seq must not be negative")
	}
	mentions, err := chat.Mentions(in.Mentions, s.o.Limits.MaxMentions)
	if err != nil {
		return chat.Stream{}, false, err
	}
	if s.o.SendLimit != nil && !s.o.SendLimit.Allow(ctx, caller.App+":"+caller.User) {
		return chat.Stream{}, false, chat.ErrRateLimited
	}
	var st chat.Stream
	duplicate := false
	err = s.o.Store.Tx(ctx, func(ctx context.Context) error {
		duplicate = false
		// The conversation's lock makes starts of its streams take turns,
		// so that a sender's active streams stay within MaxActive.
		c, m, err := s.member(ctx, caller, in.ConversationID, true)
		if err != nil {
			return err
		}
		if st, err = s.o.Store.StreamByClientID(ctx, c.ID, caller.User, in.ClientMsgID); err == nil {
			duplicate = true
			return nil
		} else if !errors.Is(err, chat.ErrStreamNotFound) {
			return err
		}
		if _, err := s.o.Store.MessageByClientID(ctx, c.ID, caller.User, in.ClientMsgID); err == nil {
			return chat.Invalid("client_msg_id", "a message has this client_msg_id")
		} else if !errors.Is(err, chat.ErrMessageNotFound) {
			return err
		}
		if err := s.speakable(ctx, c, m); err != nil {
			return err
		}
		if err := s.checkMentions(ctx, c, mentions); err != nil {
			return err
		}
		if in.MentionAll {
			if err := s.o.Groups.CanMentionAll(c, m.Role); err != nil {
				return err
			}
		}
		if in.ReplyToSeq > 0 {
			if err := s.replyable(ctx, c, m, in.ReplyToSeq); err != nil {
				return err
			}
		}
		now := s.now()
		live, err := s.o.Store.LiveStreams(ctx, c.ID, caller.User, now)
		if err != nil {
			return err
		}
		if len(live) >= s.o.Streams.MaxActive {
			return chat.ErrTooManyStreams
		}
		id, err := s.o.IDs.Next()
		if err != nil {
			return err
		}
		st = chat.Stream{
			ID: id, ConversationID: c.ID, App: c.App, SenderID: caller.User, ClientMsgID: in.ClientMsgID,
			State: chat.StreamActive, ReplyToSeq: in.ReplyToSeq, Mentions: mentions, MentionAll: in.MentionAll,
			CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(s.o.Streams.IdleTimeout),
		}
		inserted, err := s.o.Store.InsertStream(ctx, st)
		if err != nil {
			return err
		}
		if !inserted {
			// Another start of the same client ID won the race.
			st, err = s.o.Store.StreamByClientID(ctx, c.ID, caller.User, in.ClientMsgID)
			duplicate = true
			return err
		}
		return s.tell(ctx, c, caller.Session, st, nil)
	})
	if err != nil {
		return chat.Stream{}, false, err
	}
	st.Text = s.visible(st.Text)
	return st, duplicate, nil
}

// Appended is a stream after an append.
type Appended struct {
	Stream chat.Stream
	// Duplicate reports an index the stream had: a retry, which changed
	// nothing.
	Duplicate bool
}

// AppendStream adds piece, numbered index, to the end of the caller's
// stream: index must be the stream's NextIndex. A lower index is a retry,
// which changes nothing; a higher one leaves a piece out and fails with
// chat.ErrStreamOutOfOrder, so the text holds every piece once, in order,
// however the calls are retried or reordered. Appends to a stream take
// turns on its row.
//
// The members' connected devices get the text as the word filter lets
// them see it: the new end of it, or, when masking rewrote what they saw,
// the whole of it. A filter that rejects the text ends the stream as
// rejected, and the append fails with chat.ErrRejected. An append that
// finds the stream idle past its expiry ends it as expired.
func (s *Service) AppendStream(ctx context.Context, caller Caller, id, stream int64, index int, piece string) (Appended, error) {
	if err := checkID(id); err != nil {
		return Appended{}, err
	}
	if s.o.AppendLimit != nil && !s.o.AppendLimit.Allow(ctx, caller.App+":"+caller.User) {
		return Appended{}, chat.ErrRateLimited
	}
	var out Appended
	var ended error
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		out, ended = Appended{}, nil
		c, m, st, err := s.ownStream(ctx, caller, id, stream)
		if err != nil {
			return err
		}
		if err := s.ongoing(ctx, c, &st); err != nil {
			ended = err
			return nil
		}
		if err := s.speakable(ctx, c, m); err != nil {
			return err
		}
		was := st.Text
		duplicate, err := st.Append(index, piece, s.o.Limits)
		if err != nil {
			return err
		}
		out.Duplicate = duplicate
		if duplicate {
			out.Stream = st
			return nil
		}
		shown, err := s.check(st.Text)
		if errors.Is(err, chat.ErrRejected) {
			ended = err
			return s.end(ctx, c, caller.Session, &st, chat.StreamRejected)
		}
		if err != nil {
			return err
		}
		before, _ := s.check(was)
		now := s.now()
		st.UpdatedAt, st.ExpiresAt = now, now.Add(s.o.Streams.IdleTimeout)
		if err := s.o.Store.UpdateStream(ctx, st); err != nil {
			return err
		}
		out.Stream = st
		text, replace := chat.Grown(before, shown)
		if text == "" && !replace {
			// What the members see did not change.
			return nil
		}
		return s.tell(ctx, c, caller.Session, st, &StreamDelta{Index: index, Text: text, Replace: replace})
	})
	if err == nil {
		err = ended
	}
	if err != nil {
		return Appended{}, err
	}
	out.Stream.Text = s.visible(out.Stream.Text)
	return out, nil
}

// FinishStream posts the text of the caller's stream as a Text message,
// with the client ID, mentions and reply it started with, and ends it.
// nextIndex is the number of pieces the caller appended, so a stream that
// lacks one fails with chat.ErrStreamOutOfOrder instead of posting a text
// with a hole. The message is checked as Send checks a message: the word
// filter, the pair's access, silence and the mentions and reply, which may
// have changed since the start. Finishing again returns the message, and
// true.
func (s *Service) FinishStream(ctx context.Context, caller Caller, id, stream int64, nextIndex int) (chat.Message, bool, error) {
	if err := checkID(id); err != nil {
		return chat.Message{}, false, err
	}
	var sent chat.Message
	duplicate := false
	var ended error
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		sent, duplicate, ended = chat.Message{}, false, nil
		// The conversation first, as every write of a seq locks it, then
		// the stream.
		c, m, err := s.member(ctx, caller, id, true)
		if err != nil {
			return err
		}
		st, err := s.o.Store.LockStream(ctx, c.ID, stream)
		if err != nil {
			return err
		}
		if st.SenderID != caller.User {
			return chat.ErrStreamNotFound
		}
		if st.State == chat.StreamFinished {
			sent, err = s.o.Store.Message(ctx, c.ID, st.Seq)
			duplicate = true
			return err
		}
		if err := s.ongoing(ctx, c, &st); err != nil {
			ended = err
			return nil
		}
		if nextIndex != st.NextIndex {
			return chat.ErrStreamOutOfOrder
		}
		draft := chat.Draft{
			ClientMsgID: st.ClientMsgID, Kind: chat.Text, ReplyToSeq: st.ReplyToSeq,
			Content: chat.Content{Text: st.Text, Mentions: st.Mentions, MentionAll: st.MentionAll},
		}
		if err := draft.Validate(s.o.Limits, ""); err != nil {
			return err
		}
		if err := s.filter(&draft.Content); errors.Is(err, chat.ErrRejected) {
			ended = err
			return s.end(ctx, c, caller.Session, &st, chat.StreamRejected)
		} else if err != nil {
			return err
		}
		if err := s.writable(ctx, c); err != nil {
			return err
		}
		if c.IsGroup() {
			if err := c.CanSpeak(m, s.now()); err != nil {
				return err
			}
		}
		if err := s.checkMentions(ctx, c, draft.Content.Mentions); err != nil {
			return err
		}
		if draft.Content.MentionAll {
			if err := s.o.Groups.CanMentionAll(c, m.Role); err != nil {
				return err
			}
		}
		if draft.ReplyToSeq > 0 {
			if err := s.replyable(ctx, c, m, draft.ReplyToSeq); err != nil {
				return err
			}
		}
		if _, err := s.o.Store.MessageByClientID(ctx, c.ID, caller.User, st.ClientMsgID); err == nil {
			return chat.Invalid("client_msg_id", "a message has this client_msg_id")
		} else if !errors.Is(err, chat.ErrMessageNotFound) {
			return err
		}
		sent, err = s.post(ctx, &c, chat.Message{
			SenderID: caller.User, Kind: chat.Text, ClientMsgID: st.ClientMsgID, Content: draft.Content,
			ReplyToSeq: draft.ReplyToSeq, StreamID: st.ID,
		}, caller.Session)
		if err != nil {
			return err
		}
		if _, err := s.o.Store.MoveRead(ctx, c.ID, m.UserID, sent.Seq, c.MsgCount); err != nil {
			return err
		}
		st.Seq = sent.Seq
		return s.end(ctx, c, caller.Session, &st, chat.StreamFinished)
	})
	if err == nil {
		err = ended
	}
	return sent, duplicate, err
}

// AbortStream ends the caller's stream without a message, and returns it.
// Aborting a stream that has ended returns it as it ended.
func (s *Service) AbortStream(ctx context.Context, caller Caller, id, stream int64) (chat.Stream, error) {
	if err := checkID(id); err != nil {
		return chat.Stream{}, err
	}
	var st chat.Stream
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, _, own, err := s.ownStream(ctx, caller, id, stream)
		if err != nil {
			return err
		}
		st = own
		if st.State != chat.StreamActive {
			return nil
		}
		state := chat.StreamAborted
		if !st.Live(s.now()) {
			state = chat.StreamExpired
		}
		return s.end(ctx, c, caller.Session, &st, state)
	})
	st.Text = s.visible(st.Text)
	return st, err
}

// Streams returns the streams of a conversation of the caller that are
// being written, the oldest first, with their text so far as the word
// filter lets members see it, for a device that comes in mid-stream.
func (s *Service) Streams(ctx context.Context, caller Caller, id int64) ([]chat.Stream, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	c, _, err := s.member(ctx, caller, id, false)
	if err != nil {
		return nil, err
	}
	list, err := s.o.Store.LiveStreams(ctx, c.ID, "", s.now())
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Text = s.visible(list[i].Text)
	}
	return list, nil
}

// GetStream returns a stream of a conversation of the caller, as Streams
// shows it, also once ended, until the housekeeping deletes it.
func (s *Service) GetStream(ctx context.Context, caller Caller, id, stream int64) (chat.Stream, error) {
	if err := checkID(id); err != nil {
		return chat.Stream{}, err
	}
	c, _, err := s.member(ctx, caller, id, false)
	if err != nil {
		return chat.Stream{}, err
	}
	st, err := s.o.Store.Stream(ctx, c.ID, stream)
	if err != nil {
		return chat.Stream{}, err
	}
	if st.State == chat.StreamActive && !st.Live(s.now()) {
		// Idle past its expiry, which the sweep has yet to record.
		st.State = chat.StreamExpired
	}
	st.Text = s.visible(st.Text)
	return st, nil
}

// ExpireStreams ends up to limit streams whose senders left them idle past
// their expiry, telling the members' devices, and returns how many it
// ended. Each ends in a transaction of its own, which takes the stream's
// lock first, so replicas that sweep at once end each stream once, and an
// append that comes meanwhile either renews the stream first or finds it
// ended.
func (s *Service) ExpireStreams(ctx context.Context, limit int) (int, error) {
	idle, err := s.o.Store.IdleStreams(ctx, s.now(), limit)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, candidate := range idle {
		ended := false
		err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
			ended = false
			st, err := s.o.Store.LockStream(ctx, candidate.ConversationID, candidate.ID)
			if errors.Is(err, chat.ErrStreamNotFound) {
				return nil
			}
			if err != nil || st.State != chat.StreamActive || st.Live(s.now()) {
				return err
			}
			c, err := s.o.Store.Conversation(ctx, st.App, st.ConversationID)
			if err != nil {
				return err
			}
			ended = true
			return s.end(ctx, c, "", &st, chat.StreamExpired)
		})
		if err != nil {
			return n, err
		}
		if ended {
			n++
		}
	}
	return n, nil
}

// ownStream reads the caller's membership of a conversation and locks
// their stream in it. Another member's stream is not found.
func (s *Service) ownStream(ctx context.Context, caller Caller, id, stream int64) (chat.Conversation, chat.Membership, chat.Stream, error) {
	c, m, err := s.member(ctx, caller, id, false)
	if err != nil {
		return c, m, chat.Stream{}, err
	}
	st, err := s.o.Store.LockStream(ctx, c.ID, stream)
	if err != nil {
		return c, m, chat.Stream{}, err
	}
	if st.SenderID != caller.User {
		return c, m, chat.Stream{}, chat.ErrStreamNotFound
	}
	return c, m, st, nil
}

// ongoing checks that st, locked, is still being written. One idle past
// its expiry is ended as expired here, which the sweep would do later.
// Either way it returns chat.ErrStreamEnded for an ended stream, for the
// caller to return once the transaction commits what it recorded.
func (s *Service) ongoing(ctx context.Context, c chat.Conversation, st *chat.Stream) error {
	if st.State != chat.StreamActive {
		return chat.ErrStreamEnded
	}
	if st.Live(s.now()) {
		return nil
	}
	if err := s.end(ctx, c, "", st, chat.StreamExpired); err != nil {
		return err
	}
	return chat.ErrStreamEnded
}

// end records that st ended in state and tells the members' devices.
func (s *Service) end(ctx context.Context, c chat.Conversation, session string, st *chat.Stream, state chat.StreamState) error {
	st.State, st.UpdatedAt = state, s.now()
	if err := s.o.Store.UpdateStream(ctx, *st); err != nil {
		return err
	}
	return s.tell(ctx, c, session, *st, nil)
}

// tell stages a StreamEvent of st, without its text, which the delta
// carries as much of as the devices need.
func (s *Service) tell(ctx context.Context, c chat.Conversation, session string, st chat.Stream, delta *StreamDelta) error {
	st.Text = ""
	return s.o.Events.Stream(ctx, StreamEvent{App: c.App, Type: c.Type, Session: session, Stream: st, Delta: delta})
}

// check returns text as the word filter lets members see it, or fails
// with chat.ErrRejected.
func (s *Service) check(text string) (string, error) {
	if s.o.Filter == nil || text == "" {
		return text, nil
	}
	return s.o.Filter.Check(text)
}

// visible returns text as members see it: masked, or empty when the
// filter rejects it.
func (s *Service) visible(text string) string {
	shown, err := s.check(text)
	if err != nil {
		return ""
	}
	return shown
}
