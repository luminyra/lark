package chats

import (
	"context"
	"errors"

	"github.com/luminyra/lark/internal/domain/chat"
)

// ExpireStream ends a stream that its sender left idle past its expiry,
// telling the members' devices, and reports whether it did. It takes the
// stream's lock first, so replicas that sweep at once end each stream
// once, and an append that comes meanwhile either renews the stream first
// or finds it ended.
type ExpireStream struct {
	ConversationID int64
	StreamID       int64
}

type expireStreamHandler struct{ s *Service }

func (h expireStreamHandler) Handle(ctx context.Context, in ExpireStream) (bool, error) {
	s := h.s
	st, err := s.o.Store.LockStream(ctx, in.ConversationID, in.StreamID)
	if errors.Is(err, chat.ErrStreamNotFound) {
		return false, nil
	}
	if err != nil || st.State != chat.StreamActive || st.Live(s.now()) {
		return false, err
	}
	c, err := s.o.Store.Conversation(ctx, st.App, st.ConversationID)
	if err != nil {
		return false, err
	}
	return true, s.end(ctx, c, "", &st, chat.StreamExpired)
}

// ExpireStreams ends up to limit streams whose senders left them idle past
// their expiry, each with the ExpireStream command, in a transaction of
// its own, and returns how many it ended.
func (s *Service) ExpireStreams(ctx context.Context, limit int) (int, error) {
	idle, err := s.o.Store.IdleStreams(ctx, s.now(), limit)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, candidate := range idle {
		ended, err := s.cmd.expireStream.Handle(ctx, ExpireStream{candidate.ConversationID, candidate.ID})
		if err != nil {
			return n, err
		}
		if ended {
			n++
		}
	}
	return n, nil
}
