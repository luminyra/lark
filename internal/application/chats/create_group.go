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
	// ClientGroupID is the creator's ID of the group, which makes creating
	// it idempotent; empty makes a new group each time.
	ClientGroupID string
}

// CreateGroup makes a group owned by the caller, with the members named.
// With a client ID that the caller created a group with before, it returns
// that group as it is now, whatever the rest of the input says. Creations
// with the same ID take turns, also across replicas, so one of them makes
// the group. It fails with chat.ErrNotMember when the caller has left the
// group, and with chat.ErrGroupDisbanded once it is gone, for
// GroupIDRetention.
type CreateGroup struct {
	Caller
	GroupInput
}

// Validate checks the name, the picture, the members and the client ID.
func (c CreateGroup) Validate() error { return c.validate(c.App, c.User) }

func (in GroupInput) validate(app, owner string) error {
	if _, err := chat.CheckName(in.Name); err != nil {
		return err
	}
	if err := checkAvatar(app, 0, in.AvatarKey); err != nil {
		return err
	}
	if err := chat.CheckClientGroupID(in.ClientGroupID); err != nil {
		return err
	}
	_, err := chat.Users("member_ids", in.MemberIDs, owner)
	return err
}

// prepareGroup trims the name, drops repeated members and applies the
// group's size limit.
func (s *Service) prepareGroup(app string, in GroupInput, owner string) (GroupInput, error) {
	var err error
	if in.Name, err = chat.CheckName(in.Name); err != nil {
		return in, err
	}
	if in.MemberIDs, err = chat.Users("member_ids", in.MemberIDs, owner); err != nil {
		return in, err
	}
	return in, s.app(app).Groups.Fits(1, len(in.MemberIDs))
}

type createGroupHandler struct{ s *Service }

// prepare applies the app's rules besides those of every group.
func (h createGroupHandler) prepare(c CreateGroup) (CreateGroup, error) {
	var err error
	if c.GroupInput, err = h.s.prepareGroup(c.App, c.GroupInput, c.User); err != nil {
		return c, err
	}
	if len(c.MemberIDs) > 0 && h.s.app(c.App).AdminAdditions {
		// Members join through the app's backend alone.
		return c, chat.ErrForbidden
	}
	return c, nil
}

// uploads are the picture.
func (createGroupHandler) uploads(c CreateGroup) (string, []upload) {
	return c.App, []upload{{"avatar_key", c.AvatarKey}}
}

func (h createGroupHandler) Handle(ctx context.Context, in CreateGroup) (chat.View, error) {
	view, duplicate, err := h.s.createGroup(ctx, in.Caller, in.User, in.GroupInput, nil)
	if err != nil || !duplicate {
		return view, err
	}
	view.Member, err = h.s.o.Store.Member(ctx, view.Conversation.ID, in.User)
	return view, err
}

// createGroup makes a group owned by owner in the transaction of ctx, or
// finds the one that creator, "" for the app's backends, made with the
// input's client ID before, which it returns without a member and as a
// duplicate.
func (s *Service) createGroup(ctx context.Context, owner Caller, creator string, in GroupInput, attributes map[string]string) (chat.View, bool, error) {
	id, err := s.o.IDs.Next()
	if err != nil {
		return chat.View{}, false, err
	}
	if in.ClientGroupID != "" {
		claim, err := s.o.Store.ClaimGroup(ctx, owner.App, creator, in.ClientGroupID, id)
		switch {
		case err != nil:
			return chat.View{}, false, err
		case claim.Disbanded:
			return chat.View{}, false, chat.ErrGroupDisbanded
		case claim.ConversationID != id:
			c, err := s.o.Store.Conversation(ctx, owner.App, claim.ConversationID)
			return chat.View{Conversation: c}, true, err
		}
	}
	if creator != "" {
		if err := s.withinRates(ctx, owner, 1, len(in.MemberIDs)); err != nil {
			return chat.View{}, false, err
		}
	}
	now := s.now()
	c := chat.Conversation{
		ID: id, App: owner.App, Type: chat.Group, Name: in.Name, AvatarKey: in.AvatarKey, OwnerID: owner.User,
		MemberCount: 1 + len(in.MemberIDs), CreatedAt: now, UpdatedAt: now, Attributes: attributes,
	}
	if err := s.o.Store.InsertConversation(ctx, c); err != nil {
		return chat.View{}, false, err
	}
	members := []chat.Membership{s.newMember(c, owner.User, chat.Owner, 1)}
	for _, user := range in.MemberIDs {
		members = append(members, s.newMember(c, user, chat.Member, 1))
	}
	if err := s.o.Store.InsertMembers(ctx, members); err != nil {
		return chat.View{}, false, err
	}
	created := chat.SystemEvent{Type: chat.Created, UserIDs: in.MemberIDs, Name: in.Name, Attributes: attributes}
	if _, err := s.system(ctx, &c, owner, created); err != nil {
		return chat.View{}, false, err
	}
	changes := make([]chat.Change, len(members))
	for i, m := range members {
		changes[i] = joined(c, m)
	}
	return chat.View{Conversation: c, Member: members[0]}, false, s.record(ctx, owner, changes...)
}

// CreateGroup runs the CreateGroup command.
func (s *Service) CreateGroup(ctx context.Context, caller Caller, in GroupInput) (chat.View, error) {
	return s.cmd.createGroup.Handle(ctx, CreateGroup{caller, in})
}
