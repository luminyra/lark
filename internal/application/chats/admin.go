package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Admin is a trusted backend of one app, as its admin key names it. It
// acts on the app's users and conversations but is none of their members.
type Admin struct {
	App string
	// Name is the key's name, for logs.
	Name string
}

// DirectAccessState is whether a pair of users may talk directly, and why.
type DirectAccessState struct {
	// Mode is the app's policy for pairs without a decision.
	Mode chat.AccessMode
	// Decision is the pair's decision, nil when there is none.
	Decision *chat.DirectAccess
	// Allowed is the outcome of Mode and Decision.
	Allowed bool
}

func (s *Service) accessState(app string, d *chat.DirectAccess) DirectAccessState {
	mode := s.policy(app).DirectAccess
	return DirectAccessState{Mode: mode, Decision: d, Allowed: mode.Permits(d)}
}

// pairKey validates the two users of a pair and returns their DirectKey.
func pairKey(user, peer string) (string, error) {
	if err := chat.CheckUser("user_id", user); err != nil {
		return "", err
	}
	if err := chat.CheckUser("peer_id", peer); err != nil {
		return "", err
	}
	if user == peer {
		return "", chat.Invalid("peer_id", "peer_id must be another user than user_id")
	}
	return chat.DirectKey(user, peer), nil
}

// GetDirectAccess returns whether user and peer may talk directly in the
// admin's app, and the decision behind it, for a backend that lost the
// answer of SetDirectAccess.
func (s *Service) GetDirectAccess(ctx context.Context, admin Admin, user, peer string) (DirectAccessState, error) {
	key, err := pairKey(user, peer)
	if err != nil {
		return DirectAccessState{}, err
	}
	d, err := s.o.Store.DirectAccess(ctx, admin.App, key)
	if err != nil {
		return DirectAccessState{}, err
	}
	return s.accessState(admin.App, d), nil
}
