package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// withinRates counts the groups that a user makes and the people they add
// against the app's GroupRates, and fails with chat.ErrRateLimited beyond
// them. It is asked for what is really done alone: not for the retry of a
// group that is there, or for people who are members.
func (s *Service) withinRates(ctx context.Context, c Caller, created, added int) error {
	if s.o.Quota == nil || c.User == "" { // the app's backend
		return nil
	}
	rates := s.app(c.App).GroupRates
	for _, x := range []struct {
		what     string
		n, limit int
	}{{"added", added, rates.Added}, {"created", created, rates.Created}} {
		if x.n > 0 && x.limit > 0 && !s.o.Quota.Take(ctx, x.what+":"+c.limitKey(), x.n, x.limit) {
			return chat.ErrRateLimited
		}
	}
	return nil
}
