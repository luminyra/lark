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
	if c.SilenceAll == in.On {
		return chat.View{Conversation: c, Member: m}, nil
	}
	c.SilenceAll = in.On
	if _, err := h.s.system(ctx, &c, in.Caller, chat.SystemEvent{Type: chat.SilenceChanged, SilenceAll: in.On}); err != nil {
		return chat.View{}, err
	}
	return chat.View{Conversation: c, Member: m}, nil
}

// SetGroupSilence runs the SetGroupSilence command.
func (s *Service) SetGroupSilence(ctx context.Context, caller Caller, id int64, on bool) (chat.View, error) {
	return s.cmd.setGroupSilence.Handle(ctx, SetGroupSilence{caller, id, on})
}
