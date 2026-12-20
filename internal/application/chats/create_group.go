package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// GroupInput describes a new group.
type GroupInput struct {
	Name      string
	AvatarKey string
	MemberIDs []string
}

// CreateGroup makes a group owned by the caller, with the members named.
type CreateGroup struct {
	Caller
	GroupInput
}

// Validate checks the name, the picture and the members.
func (c CreateGroup) Validate() error {
	if _, err := chat.CheckName(c.Name); err != nil {
		return err
	}
	if err := checkAvatar(c.App, 0, c.AvatarKey); err != nil {
		return err
	}
	_, err := chat.Users("member_ids", c.MemberIDs, c.User)
	return err
}

type createGroupHandler struct{ s *Service }

// prepare trims the name, drops repeated members and applies the app's
// rules and the group's size limit.
func (h createGroupHandler) prepare(c CreateGroup) (CreateGroup, error) {
	var err error
	if c.Name, err = chat.CheckName(c.Name); err != nil {
		return c, err
	}
	if c.MemberIDs, err = chat.Users("member_ids", c.MemberIDs, c.User); err != nil {
		return c, err
	}
	if len(c.MemberIDs) > 0 && h.s.policy(c.App).AdminAdditions {
		// Members join through the app's backend alone.
		return c, chat.ErrForbidden
	}
	return c, h.s.o.Groups.Fits(1, len(c.MemberIDs))
}

func (h createGroupHandler) Handle(ctx context.Context, in CreateGroup) (chat.View, error) {
	s, caller, others := h.s, in.Caller, in.MemberIDs
	id, err := s.o.IDs.Next()
	if err != nil {
		return chat.View{}, err
	}
	now := s.now()
	c := chat.Conversation{
		ID: id, App: caller.App, Type: chat.Group, Name: in.Name, AvatarKey: in.AvatarKey, OwnerID: caller.User,
		MemberCount: 1 + len(others), CreatedAt: now, UpdatedAt: now,
	}
	if err := s.o.Store.InsertConversation(ctx, c); err != nil {
		return chat.View{}, err
	}
	members := []chat.Membership{s.newMember(c, caller.User, chat.Owner, 1)}
	for _, user := range others {
		members = append(members, s.newMember(c, user, chat.Member, 1))
	}
	if err := s.o.Store.InsertMembers(ctx, members); err != nil {
		return chat.View{}, err
	}
	if _, err := s.system(ctx, &c, caller, chat.SystemEvent{Type: chat.Created, UserIDs: others, Name: in.Name}); err != nil {
		return chat.View{}, err
	}
	changes := make([]chat.Change, len(members))
	for i, m := range members {
		changes[i] = joined(c, m)
	}
	return chat.View{Conversation: c, Member: members[0]}, s.record(ctx, caller, changes...)
}

// CreateGroup runs the CreateGroup command.
func (s *Service) CreateGroup(ctx context.Context, caller Caller, in GroupInput) (chat.View, error) {
	return s.cmd.createGroup.Handle(ctx, CreateGroup{caller, in})
}
