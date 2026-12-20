package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Recall withdraws the message at Seq: its content is erased, and a Recall
// event with a seq of its own, which the command returns, tells the
// members. The send rate counts it.
type Recall struct {
	Caller
	ConversationID int64
	Seq            int64
}

// Validate checks the conversation and the seq.
func (c Recall) Validate() error { return checkTarget(c.ConversationID, c.Seq) }

type recallHandler struct{ s *Service }

func (h recallHandler) Handle(ctx context.Context, in Recall) (chat.Message, error) {
	s, caller := h.s, in.Caller
	c, m, target, err := s.target(ctx, caller, in.ConversationID, in.Seq)
	if err != nil {
		return chat.Message{}, err
	}
	if err := target.CanRecall(caller.User, m.Role, c.IsGroup(), s.o.ModeratorsRecall, s.o.RecallWindow, s.now()); err != nil {
		return chat.Message{}, err
	}
	target.Recalled, target.Content = true, chat.Content{}
	if err := s.o.Store.UpdateMessage(ctx, target); err != nil {
		return chat.Message{}, err
	}
	return s.post(ctx, &c, chat.Message{SenderID: caller.User, Kind: chat.Recall, TargetSeq: in.Seq}, caller.Session)
}

// Recall runs the Recall command.
func (s *Service) Recall(ctx context.Context, caller Caller, id, seq int64) (chat.Message, error) {
	return s.cmd.recall.Handle(ctx, Recall{caller, id, seq})
}

// checkTarget validates the message that Recall and Edit change.
func checkTarget(id, seq int64) error {
	if err := checkID(id); err != nil {
		return err
	}
	if seq <= 0 {
		return chat.Invalid("seq", "seq is required")
	}
	return nil
}
