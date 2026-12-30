package chats

import (
	"context"
	"slices"

	"github.com/luminyra/lark/internal/domain/chat"
)

// AddMembers adds users to a group and returns those who were not members
// yet. They read the group from the System message that tells of them. In
// an app whose backend adds members, users add none.
type AddMembers struct {
	Caller
	ConversationID int64
	UserIDs        []string
}

// Validate checks the conversation and the users.
func (c AddMembers) Validate() error {
	if err := checkID(c.ConversationID); err != nil {
		return err
	}
	users, err := chat.Users("user_ids", c.UserIDs, c.User)
	if err != nil {
		return err
	}
	if len(users) == 0 {
		return chat.Invalid("user_ids", "user_ids must name someone else")
	}
	return nil
}

type addMembersHandler struct{ s *Service }

// prepare drops repeated users and applies the app's rules.
func (h addMembersHandler) prepare(c AddMembers) (AddMembers, error) {
	var err error
	if c.UserIDs, err = chat.Users("user_ids", c.UserIDs, c.User); err != nil {
		return c, err
	}
	if h.s.app(c.App).AdminAdditions {
		return c, chat.ErrForbidden
	}
	return c, nil
}

func (h addMembersHandler) Handle(ctx context.Context, in AddMembers) ([]string, error) {
	c, m, err := h.s.group(ctx, in.Caller, in.ConversationID)
	if err != nil {
		return nil, err
	}
	if err := h.s.app(c.App).Groups.CanAdd(m.Role); err != nil {
		return nil, err
	}
	return h.s.add(ctx, in.Caller, c, in.UserIDs)
}

// AddMembers runs the AddMembers command.
func (s *Service) AddMembers(ctx context.Context, caller Caller, id int64, users []string) ([]string, error) {
	return s.cmd.addMembers.Handle(ctx, AddMembers{caller, id, users})
}

// add adds those of users who are not members yet to c, a group that the
// transaction has locked, for actor, and returns them.
func (s *Service) add(ctx context.Context, actor Caller, c chat.Conversation, users []string) ([]string, error) {
	members, err := s.o.Store.Members(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	there := make(map[string]struct{}, len(members))
	for _, m := range members {
		there[m.UserID] = struct{}{}
	}
	// A copy: the transaction may run again with the same input.
	added := slices.DeleteFunc(slices.Clone(users), func(user string) bool {
		_, ok := there[user]
		return ok
	})
	if len(added) == 0 {
		return nil, nil
	}
	if err := s.app(c.App).Groups.Fits(c.MemberCount, len(added)); err != nil {
		return nil, err
	}
	if err := s.withinRates(ctx, actor, 0, len(added)); err != nil {
		return nil, err
	}
	c.MemberCount += len(added)
	event, err := s.system(ctx, &c, actor, chat.SystemEvent{Type: chat.Joined, UserIDs: added})
	if err != nil {
		return nil, err
	}
	fresh := make([]chat.Membership, len(added))
	changes := make([]chat.Change, len(added))
	for i, user := range added {
		fresh[i] = s.newMember(c, user, chat.Member, event.Seq)
		changes[i] = joined(c, fresh[i])
	}
	if err := s.o.Store.InsertMembers(ctx, fresh); err != nil {
		return nil, err
	}
	return added, s.record(ctx, actor, changes...)
}
