package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// AbortStream ends the caller's stream without a message, and returns it.
// Aborting a stream that has ended returns it as it ended.
type AbortStream struct {
	Caller
	ConversationID int64
	StreamID       int64
}

// Validate checks the conversation.
func (c AbortStream) Validate() error { return checkID(c.ConversationID) }

type abortStreamHandler struct{ s *Service }

func (h abortStreamHandler) Handle(ctx context.Context, in AbortStream) (chat.Stream, error) {
	s := h.s
	c, _, st, err := s.ownStream(ctx, in.Caller, in.ConversationID, in.StreamID)
	if err != nil {
		return chat.Stream{}, err
	}
	if st.State != chat.StreamActive {
		return st, nil
	}
	state := chat.StreamAborted
	if !st.Live(s.now()) {
		state = chat.StreamExpired
	}
	err = s.end(ctx, c, in.Session, &st, state)
	return st, err
}

// AbortStream runs the AbortStream command, and returns the stream with
// its text as the members see it.
func (s *Service) AbortStream(ctx context.Context, caller Caller, id, stream int64) (chat.Stream, error) {
	st, err := s.cmd.abortStream.Handle(ctx, AbortStream{caller, id, stream})
	st.Text = s.visible(caller.App, st.Text)
	return st, err
}
