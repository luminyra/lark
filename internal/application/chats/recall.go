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
	app := s.app(c.App)
	if err := target.CanRecall(caller.User, m.Role, c.IsGroup(), app.ModeratorsRecall, app.RecallWindow, s.now()); err != nil {
		return chat.Message{}, err
	}
	return s.recall(ctx, caller, &c, target)
}

// recall recalls target, a message of c, which the transaction has locked,
// for actor, and returns the Recall event.
func (s *Service) recall(ctx context.Context, actor Caller, c *chat.Conversation, target chat.Message) (chat.Message, error) {
	target.Recalled, target.Content = true, chat.Content{}
	if err := s.o.Store.UpdateMessage(ctx, target); err != nil {
		return chat.Message{}, err
	}
	return s.post(ctx, c, chat.Message{SenderID: actor.User, Kind: chat.Recall, TargetSeq: target.Seq}, actor.Session)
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
