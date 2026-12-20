package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// SetDirectAccess records the decision of the admin's app on whether User
// and Peer may talk directly, in either direction, and returns the state
// in force afterwards and whether the decision took effect, as chat.Decide
// rules. It takes the pair's lock, so a message of the pair commits either
// before the decision, under the old one, or after it. Revoking access
// withdraws nothing already sent.
//
// The revision is the backend's own version of the pair's decision: an
// older one changes nothing, and another outcome at the same revision is
// chat.ErrAccessConflict.
type SetDirectAccess struct {
	Admin
	User, Peer string
	Allowed    bool
	Revision   int64
}

// AccessDecided is the outcome of SetDirectAccess.
type AccessDecided struct {
	State DirectAccessState
	// Applied reports that the decision took effect.
	Applied bool
}

// Validate checks the pair and the revision.
func (c SetDirectAccess) Validate() error {
	if _, err := pairKey(c.User, c.Peer); err != nil {
		return err
	}
	if c.Revision <= 0 {
		return chat.Invalid("revision", "revision must be positive")
	}
	return nil
}

type setDirectAccessHandler struct{ s *Service }

func (h setDirectAccessHandler) Handle(ctx context.Context, in SetDirectAccess) (AccessDecided, error) {
	s := h.s
	key, err := pairKey(in.User, in.Peer)
	if err != nil {
		return AccessDecided{}, err
	}
	current, err := s.o.Store.LockPair(ctx, in.App, key)
	if err != nil {
		return AccessDecided{}, err
	}
	decision, changed, err := chat.Decide(current, chat.DirectAccess{App: in.App, Key: key, Allowed: in.Allowed, Revision: in.Revision})
	if err != nil {
		return AccessDecided{}, err
	}
	if changed {
		if decision, err = s.o.Store.PutDirectAccess(ctx, decision); err != nil {
			return AccessDecided{}, err
		}
	}
	return AccessDecided{State: s.accessState(in.App, &decision), Applied: changed}, nil
}

// SetDirectAccess runs the SetDirectAccess command, and returns the state
// in force and whether the decision took effect.
func (s *Service) SetDirectAccess(ctx context.Context, admin Admin, user, peer string, allowed bool, revision int64) (DirectAccessState, bool, error) {
	out, err := s.cmd.setDirectAccess.Handle(ctx, SetDirectAccess{admin, user, peer, allowed, revision})
	return out.State, out.Applied, err
}
