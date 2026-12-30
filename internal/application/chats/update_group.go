package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// UpdateGroup renames a group or changes its picture; nil leaves either as
// it is. A System message tells the members.
type UpdateGroup struct {
	Caller
	ConversationID int64
	Name, Avatar   *string
}

// Validate checks the conversation, the name and the picture.
func (c UpdateGroup) Validate() error {
	if err := checkID(c.ConversationID); err != nil {
		return err
	}
	if c.Name != nil {
		if _, err := chat.CheckName(*c.Name); err != nil {
			return err
		}
	}
	if c.Avatar != nil {
		return checkAvatar(c.App, c.ConversationID, *c.Avatar)
	}
	return nil
}

type updateGroupHandler struct{ s *Service }

// prepare trims the name.
func (updateGroupHandler) prepare(c UpdateGroup) (UpdateGroup, error) {
	if c.Name != nil {
		checked, err := chat.CheckName(*c.Name)
		if err != nil {
			return c, err
		}
		c.Name = &checked
	}
	return c, nil
}

// uploads are the picture.
func (updateGroupHandler) uploads(c UpdateGroup) (string, []upload) {
	if c.Avatar == nil {
		return "", nil
	}
	return c.App, []upload{{"avatar_key", *c.Avatar}}
}

func (h updateGroupHandler) Handle(ctx context.Context, in UpdateGroup) (chat.View, error) {
	s, name, avatar := h.s, in.Name, in.Avatar
	c, m, err := s.group(ctx, in.Caller, in.ConversationID)
	if err != nil {
		return chat.View{}, err
	}
	if err := chat.CanUpdate(m.Role); err != nil {
		return chat.View{}, err
	}
	if (name == nil || *name == c.Name) && (avatar == nil || *avatar == c.AvatarKey) {
		return chat.View{Conversation: c, Member: m}, nil
	}
	if name != nil {
		c.Name = *name
	}
	if avatar != nil {
		c.AvatarKey = *avatar
	}
	_, err = s.system(ctx, &c, in.Caller, chat.SystemEvent{Type: chat.Updated, Name: c.Name, AvatarKey: c.AvatarKey})
	return chat.View{Conversation: c, Member: m}, err
}

// UpdateGroup runs the UpdateGroup command.
func (s *Service) UpdateGroup(ctx context.Context, caller Caller, id int64, name, avatar *string) (chat.View, error) {
	return s.cmd.updateGroup.Handle(ctx, UpdateGroup{Caller: caller, ConversationID: id, Name: name, Avatar: avatar})
}
