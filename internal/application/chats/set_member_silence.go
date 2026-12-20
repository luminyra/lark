package chats

import (
	"context"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// SetMemberSilence silences a member of a group until a time, by the
// server's clock, or lets them speak again with the zero time. The owner
// silences admins and members, admins silence members; nobody silences the
// owner or themselves. The member, the owner and the admins hear of it in
// their change logs; the other members do not. Silencing expires by
// itself: nothing needs to clear it.
type SetMemberSilence struct {
	Caller
	ConversationID int64
	UserID         string
	Until          time.Time
}

// Validate checks the conversation and the member.
func (c SetMemberSilence) Validate() error {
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

type setMemberSilenceHandler struct{ s *Service }

// prepare checks that the time is in the future, by the server's clock.
func (h setMemberSilenceHandler) prepare(c SetMemberSilence) (SetMemberSilence, error) {
	c.Until = c.Until.UTC().Round(time.Microsecond)
	if !c.Until.IsZero() && !c.Until.After(h.s.now()) {
		return c, chat.Invalid("until", "until must be in the future, or clear set")
	}
	return c, nil
}

func (h setMemberSilenceHandler) Handle(ctx context.Context, in SetMemberSilence) (struct{}, error) {
	s, user, until := h.s, in.UserID, in.Until
	c, m, err := s.group(ctx, in.Caller, in.ConversationID)
	if err != nil {
		return struct{}{}, err
	}
	target, err := s.o.Store.Member(ctx, c.ID, user)
	if err != nil {
		return struct{}{}, err
	}
	if err := chat.CanSilence(m.Role, target.Role); err != nil {
		return struct{}{}, err
	}
	was := target.SilencedUntil
	if !was.After(s.now()) {
		was = time.Time{}
	}
	if was.Equal(until) {
		return struct{}{}, nil
	}
	if err := s.o.Store.SetSilence(ctx, c.ID, user, until); err != nil {
		return struct{}{}, err
	}
	managers, err := s.o.Store.Managers(ctx, c.ID)
	if err != nil {
		return struct{}{}, err
	}
	data := chat.ChangeData{UserID: user, SilencedUntil: until}
	changes := []chat.Change{change(c, user, chat.ChangeSilenced, data)}
	for _, manager := range managers {
		if manager.UserID != user {
			changes = append(changes, change(c, manager.UserID, chat.ChangeSilenced, data))
		}
	}
	return struct{}{}, s.record(ctx, in.Caller, changes...)
}

// SetMemberSilence runs the SetMemberSilence command.
func (s *Service) SetMemberSilence(ctx context.Context, caller Caller, id int64, user string, until time.Time) error {
	_, err := s.cmd.setMemberSilence.Handle(ctx, SetMemberSilence{caller, id, user, until})
	return err
}
