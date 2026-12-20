package chats

import (
	"context"

	"github.com/luminyra/lark/internal/domain/chat"
)

// Transfer hands a group to another member and makes the caller, its
// owner, an admin.
type Transfer struct {
	Caller
	ConversationID int64
	UserID         string
}

// Validate checks the conversation and the heir.
func (c Transfer) Validate() error {
	if err := checkID(c.ConversationID); err != nil {
		return err
	}
	if err := chat.CheckUser("user_id", c.UserID); err != nil {
		return err
	}
	if c.UserID == c.User {
		return chat.Invalid("user_id", "user_id must be another member")
	}
	return nil
}

type transferHandler struct{ s *Service }

func (h transferHandler) Handle(ctx context.Context, in Transfer) (struct{}, error) {
	s, caller, user := h.s, in.Caller, in.UserID
	c, m, err := s.group(ctx, caller, in.ConversationID)
	if err != nil {
		return struct{}{}, err
	}
	if m.Role != chat.Owner {
		return struct{}{}, chat.ErrForbidden
	}
	heir, err := s.o.Store.Member(ctx, c.ID, user)
	if err != nil {
		return struct{}{}, err
	}
	heir.Role, m.Role, c.OwnerID = chat.Owner, chat.Admin, user
	for _, member := range []chat.Membership{heir, m} {
		if err := s.o.Store.UpdateMember(ctx, member); err != nil {
			return struct{}{}, err
		}
	}
	if err := s.unsilence(ctx, &heir); err != nil {
		return struct{}{}, err
	}
	if _, err := s.system(ctx, &c, caller, chat.SystemEvent{Type: chat.OwnerChanged, UserIDs: []string{user}}); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, s.record(ctx, caller,
		change(c, user, chat.ChangeRoleChanged, chat.ChangeData{Role: chat.Owner, View: &chat.View{Conversation: c, Member: heir}}),
		change(c, caller.User, chat.ChangeRoleChanged, chat.ChangeData{Role: chat.Admin, View: &chat.View{Conversation: c, Member: m}}))
}

// Transfer runs the Transfer command.
func (s *Service) Transfer(ctx context.Context, caller Caller, id int64, user string) error {
	_, err := s.cmd.transfer.Handle(ctx, Transfer{caller, id, user})
	return err
}
