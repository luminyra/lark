package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// CreateDirect returns the caller's direct conversation with Peer,
// creating it the first time with both of them as members, when the app
// lets the pair talk. An existing conversation is returned as it is: its
// history stays readable after access is revoked, while writing to it is
// refused.
type CreateDirect struct {
	Caller
	Peer string
}

// Validate checks the peer.
func (c CreateDirect) Validate() error { return checkPeer(c.Caller, c.Peer) }

type createDirectHandler struct{ s *Service }

func (h createDirectHandler) Handle(ctx context.Context, c CreateDirect) (chat.View, error) {
	return h.s.openDirect(ctx, c.Caller, c.Peer)
}

// CreateDirect runs the CreateDirect command.
func (s *Service) CreateDirect(ctx context.Context, caller Caller, peer string) (chat.View, error) {
	return s.cmd.createDirect.Handle(ctx, CreateDirect{caller, peer})
}
