package chats

import (
	"context"
	"time"

	"github.com/luminyra/lark/internal/domain/chat"
)

// speakable checks that m may write to c now: in a group, that neither m
// nor the whole group is silenced; in a direct conversation, that the pair
// may talk, without the pair's lock, as directAllowed does.
func (s *Service) speakable(ctx context.Context, c chat.Conversation, m chat.Membership) error {
	if c.IsGroup() {
		return c.CanSpeak(m, s.now())
	}
	return s.directAllowed(ctx, c)
}

// SetMemberSilence silences a member of a group until a time, by the
// server's clock, or lets them speak again with the zero time. The owner
// silences admins and members, admins silence members; nobody silences the
// owner or themselves. The member, the owner and the admins hear of it in
// their change logs; the other members do not. Silencing expires by
// itself: nothing needs to clear it.
func (s *Service) SetMemberSilence(ctx context.Context, caller Caller, id int64, user string, until time.Time) error {
	if err := checkID(id); err != nil {
		return err
	}
	if err := chat.CheckUser("user_id", user); err != nil {
		return err
	}
	if user == caller.User {
		return chat.Invalid("user_id", "user_id must be another member")
	}
	until = until.UTC().Round(time.Microsecond)
	if !until.IsZero() && !until.After(s.now()) {
		return chat.Invalid("until", "until must be in the future, or clear set")
	}
	return s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.group(ctx, caller, id)
		if err != nil {
			return err
		}
		target, err := s.o.Store.Member(ctx, c.ID, user)
		if err != nil {
			return err
		}
		if err := chat.CanSilence(m.Role, target.Role); err != nil {
			return err
		}
		now := s.now()
		was := target.SilencedUntil
		if !was.After(now) {
			was = time.Time{}
		}
		if was.Equal(until) {
			return nil
		}
		if err := s.o.Store.SetSilence(ctx, c.ID, user, until); err != nil {
			return err
		}
		managers, err := s.o.Store.Managers(ctx, c.ID)
		if err != nil {
			return err
		}
		data := chat.ChangeData{UserID: user, SilencedUntil: until}
		changes := []chat.Change{change(c, user, chat.ChangeSilenced, data)}
		for _, manager := range managers {
			if manager.UserID != user {
				changes = append(changes, change(c, manager.UserID, chat.ChangeSilenced, data))
			}
		}
		return s.record(ctx, caller, changes...)
	})
}

// SetGroupSilence silences a group, leaving speaking to its owner and
// admins, or lets every member speak again; its owner alone may. A System
// message tells the members.
func (s *Service) SetGroupSilence(ctx context.Context, caller Caller, id int64, on bool) (chat.View, error) {
	if err := checkID(id); err != nil {
		return chat.View{}, err
	}
	var view chat.View
	err := s.o.Store.Tx(ctx, func(ctx context.Context) error {
		c, m, err := s.group(ctx, caller, id)
		if err != nil {
			return err
		}
		if m.Role != chat.Owner {
			return chat.ErrForbidden
		}
		view = chat.View{Conversation: c, Member: m}
		if c.SilenceAll == on {
			return nil
		}
		c.SilenceAll = on
		if _, err := s.system(ctx, &c, caller, chat.SystemEvent{Type: chat.SilenceChanged, SilenceAll: on}); err != nil {
			return err
		}
		view.Conversation = c
		return nil
	})
	return view, err
}

// checkMentions refuses, with StrictMentions, mentions of anyone who is not
// a member of the conversation.
func (s *Service) checkMentions(ctx context.Context, c chat.Conversation, mentions []string) error {
	if !s.o.StrictMentions || len(mentions) == 0 {
		return nil
	}
	n, err := s.o.Store.CountMembers(ctx, c.ID, mentions)
	if err != nil {
		return err
	}
	if n != len(mentions) {
		return chat.Invalid("mentions", "mentions must be members of the conversation")
	}
	return nil
}

// unsilence lets m, who becomes the owner, speak: an owner is never
// silenced.
func (s *Service) unsilence(ctx context.Context, m *chat.Membership) error {
	if m.SilencedUntil.IsZero() {
		return nil
	}
	m.SilencedUntil = time.Time{}
	return s.o.Store.SetSilence(ctx, m.ConversationID, m.UserID, time.Time{})
}
