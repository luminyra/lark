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

// SetDirectAccess records the decision of the admin's app on whether user
// and peer may talk directly, in either direction, and returns the state
// in force afterwards and whether the decision took effect, as
// chat.Decide rules. It takes the pair's lock, so a message of the pair
// commits either before the decision, under the old one, or after it.
// Revoking access withdraws nothing already sent.
func (s *Service) SetDirectAccess(ctx context.Context, admin Admin, user, peer string, allowed bool, revision int64) (DirectAccessState, bool, error) {
	key, err := pairKey(user, peer)
	if err != nil {
		return DirectAccessState{}, false, err
	}
	if revision <= 0 {
		return DirectAccessState{}, false, chat.Invalid("revision", "revision must be positive")
	}
	var state DirectAccessState
	var applied bool
	err = s.o.Store.Tx(ctx, func(ctx context.Context) error {
		current, err := s.o.Store.LockPair(ctx, admin.App, key)
		if err != nil {
			return err
		}
		decision, changed, err := chat.Decide(current, chat.DirectAccess{App: admin.App, Key: key, Allowed: allowed, Revision: revision})
		if err != nil {
			return err
		}
		if changed {
			if decision, err = s.o.Store.PutDirectAccess(ctx, decision); err != nil {
				return err
			}
		}
		state, applied = s.accessState(admin.App, &decision), changed
		return nil
	})
	return state, applied, err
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
