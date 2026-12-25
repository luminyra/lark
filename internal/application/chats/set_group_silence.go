package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// SetGroupSilence silences a group, leaving speaking to its owner and
// admins, or lets every member speak again; its owner alone may. A System
// message tells the members.
type SetGroupSilence struct {
	Caller
	ConversationID int64
	On             bool
}

// Validate checks the conversation.
func (c SetGroupSilence) Validate() error { return checkID(c.ConversationID) }

type setGroupSilenceHandler struct{ s *Service }

func (h setGroupSilenceHandler) Handle(ctx context.Context, in SetGroupSilence) (chat.View, error) {
	c, m, err := h.s.group(ctx, in.Caller, in.ConversationID)
	if err != nil {
		return chat.View{}, err
	}
	if m.Role != chat.Owner {
		return chat.View{}, chat.ErrForbidden
	}
	if _, err := h.s.silenceAll(ctx, in.Caller, &c, in.On); err != nil {
		return chat.View{}, err
	}
	return chat.View{Conversation: c, Member: m}, nil
}

// silenceAll silences c, a group that the transaction has locked, or lets
// its members speak again, for actor. It reports whether that changed
// anything.
func (s *Service) silenceAll(ctx context.Context, actor Caller, c *chat.Conversation, on bool) (bool, error) {
	if c.SilenceAll == on {
		return false, nil
	}
	c.SilenceAll = on
	_, err := s.system(ctx, c, actor, chat.SystemEvent{Type: chat.SilenceChanged, SilenceAll: on})
	return err == nil, err
}

// SetGroupSilence runs the SetGroupSilence command.
func (s *Service) SetGroupSilence(ctx context.Context, caller Caller, id int64, on bool) (chat.View, error) {
	return s.cmd.setGroupSilence.Handle(ctx, SetGroupSilence{caller, id, on})
}
