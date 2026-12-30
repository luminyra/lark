package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// AdminCreateGroup makes a group of the admin's app for OwnerID, in their
// name, with its members and Attributes, so that nobody sees the group
// without them. Both are the backend's to give, whoever may add members in
// the app. The client ID works as that of CreateGroup, but names one group
// among those that the app's backends made, and finds it whoever is in it.
type AdminCreateGroup struct {
	Admin
	OwnerID string
	GroupInput
	Attributes map[string]string
}

// GroupCreated is the group that AdminCreateGroup made, or had made before.
type GroupCreated struct {
	Conversation chat.Conversation
	// Duplicate reports a client ID used before: Conversation is the first.
	Duplicate bool
}

// Validate checks the owner, the name, the picture, the members and the
// client ID.
func (c AdminCreateGroup) Validate() error {
	if err := chat.CheckUser("owner_id", c.OwnerID); err != nil {
		return err
	}
	return c.validate(c.App, c.OwnerID)
}

type adminCreateGroupHandler struct{ s *Service }

// prepare applies the limits of groups and of attributes.
func (h adminCreateGroupHandler) prepare(c AdminCreateGroup) (AdminCreateGroup, error) {
	if err := h.s.o.Attributes.CheckAttributes("attributes", c.Attributes); err != nil {
		return c, err
	}
	var err error
	c.GroupInput, err = h.s.prepareGroup(c.App, c.GroupInput, c.OwnerID)
	return c, err
}

// uploads are the picture.
func (adminCreateGroupHandler) uploads(c AdminCreateGroup) (string, []upload) {
	return c.App, []upload{{"avatar_key", c.AvatarKey}}
}

func (h adminCreateGroupHandler) Handle(ctx context.Context, in AdminCreateGroup) (GroupCreated, error) {
	view, duplicate, err := h.s.createGroup(ctx, Caller{App: in.App, User: in.OwnerID}, "", in.GroupInput, in.Attributes)
	return GroupCreated{Conversation: view.Conversation, Duplicate: duplicate}, err
}

// AdminCreateGroup runs the AdminCreateGroup command, and returns the group
// and whether it is a duplicate.
func (s *Service) AdminCreateGroup(ctx context.Context, admin Admin, owner string, in GroupInput, attributes map[string]string) (chat.Conversation, bool, error) {
	out, err := s.cmd.adminCreateGroup.Handle(ctx, AdminCreateGroup{admin, owner, in, attributes})
	return out.Conversation, out.Duplicate, err
}
