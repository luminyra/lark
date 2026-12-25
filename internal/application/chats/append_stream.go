package chats

import (
	"context"
	"errors"

	"github.com/luminyra/lark/internal/domain/chat"
)

// AppendStream adds Piece, numbered Index, to the end of the caller's
// stream: Index must be the stream's NextIndex. A lower index is a retry,
// which changes nothing; a higher one leaves a piece out and fails with
// chat.ErrStreamOutOfOrder, so the text holds every piece once, in order,
// however the calls are retried or reordered. Appends to a stream take
// turns on its row. The append rate counts it.
//
// The members' connected devices get the text as the word filter lets
// them see it: the new end of it, or, when masking rewrote what they saw,
// the whole of it. A filter that rejects the text ends the stream as
// rejected, and the append fails with chat.ErrRejected. An append that
// finds the stream idle past its expiry ends it as expired. Either end
// commits before the command fails.
type AppendStream struct {
	Caller
	ConversationID int64
	StreamID       int64
	Index          int
	Piece          string
}

// Appended is a stream after an append.
type Appended struct {
	Stream chat.Stream
	// Duplicate reports an index the stream had: a retry, which changed
	// nothing.
	Duplicate bool

	// ended is why the stream ended, which the command returns once the
	// end commits.
	ended error
}

func (a Appended) failure() error { return a.ended }

// Validate checks the conversation.
func (c AppendStream) Validate() error { return checkID(c.ConversationID) }

type appendStreamHandler struct{ s *Service }

func (h appendStreamHandler) Handle(ctx context.Context, in AppendStream) (Appended, error) {
	s := h.s
	c, m, st, err := s.ownStream(ctx, in.Caller, in.ConversationID, in.StreamID)
	if err != nil {
		return Appended{}, err
	}
	if err := s.ongoing(ctx, c, &st); errors.Is(err, chat.ErrStreamEnded) {
		return Appended{ended: err}, nil
	} else if err != nil {
		return Appended{}, err
	}
	if err := s.speakable(ctx, c, m); err != nil {
		return Appended{}, err
	}
	was := st.Text
	duplicate, err := st.Append(in.Index, in.Piece, s.o.Limits)
	if err != nil {
		return Appended{}, err
	}
	if duplicate {
		return Appended{Stream: st, Duplicate: true}, nil
	}
	shown, err := s.check(c.App, st.Text)
	if errors.Is(err, chat.ErrRejected) {
		return Appended{ended: err}, s.end(ctx, c, in.Session, &st, chat.StreamRejected)
	}
	if err != nil {
		return Appended{}, err
	}
	before, _ := s.check(c.App, was)
	now := s.now()
	st.UpdatedAt, st.ExpiresAt = now, now.Add(s.o.Streams.IdleTimeout)
	if err := s.o.Store.UpdateStream(ctx, st); err != nil {
		return Appended{}, err
	}
	text, replace := chat.Grown(before, shown)
	if text == "" && !replace {
		// What the members see did not change.
		return Appended{Stream: st}, nil
	}
	return Appended{Stream: st}, s.tell(ctx, c, in.Session, st, &StreamDelta{Index: in.Index, Text: text, Replace: replace})
}

// AppendStream runs the AppendStream command, and returns the stream, with
// its text as the members see it.
func (s *Service) AppendStream(ctx context.Context, caller Caller, id, stream int64, index int, piece string) (Appended, error) {
	out, err := s.cmd.appendStream.Handle(ctx, AppendStream{caller, id, stream, index, piece})
	if err != nil {
		return Appended{}, err
	}
	out.Stream.Text = s.visible(caller.App, out.Stream.Text)
	return out, nil
}
