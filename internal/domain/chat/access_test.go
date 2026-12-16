package chat

import (
	"errors"
	"testing"
	"time"
)

func TestDirectAccess(t *testing.T) {
	allow, deny := &DirectAccess{Allowed: true, Revision: 2}, &DirectAccess{Revision: 2}
	for _, c := range []struct {
		mode AccessMode
		a    *DirectAccess
		want bool
	}{
		{AccessOpen, nil, true}, {AccessOpen, allow, true}, {AccessOpen, deny, false},
		{AccessRestricted, nil, false}, {AccessRestricted, allow, true}, {AccessRestricted, deny, false},
	} {
		err := c.mode.CheckDirect(c.a)
		if c.mode.Permits(c.a) != c.want || (err == nil) != c.want || err != nil && !errors.Is(err, ErrContactDenied) {
			t.Errorf("mode %d with %+v: %v", c.mode, c.a, err)
		}
	}

	if _, _, err := Decide(nil, DirectAccess{Revision: 0}); !errors.Is(err, ErrInvalid) {
		t.Errorf("revision 0: %v", err)
	}
	for _, c := range []struct {
		current *DirectAccess
		next    DirectAccess
		allowed bool
		applied bool
		err     error
	}{
		{nil, DirectAccess{Allowed: true, Revision: 1}, true, true, nil},
		{deny, DirectAccess{Allowed: true, Revision: 3}, true, true, nil},
		{deny, DirectAccess{Allowed: true, Revision: 1}, false, false, nil},
		{deny, DirectAccess{Revision: 2}, false, false, nil},
		{deny, DirectAccess{Allowed: true, Revision: 2}, false, false, ErrAccessConflict},
	} {
		got, applied, err := Decide(c.current, c.next)
		if got.Allowed != c.allowed || applied != c.applied || !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("%+v then %+v: %+v %v %v", c.current, c.next, got, applied, err)
		}
	}
}

func TestSpeaking(t *testing.T) {
	now := time.Now()
	later, earlier := now.Add(time.Minute), now.Add(-time.Minute)
	open, silenced := Conversation{}, Conversation{SilenceAll: true}
	for _, c := range []struct {
		c    Conversation
		m    Membership
		want error
	}{
		{open, Membership{Role: Member}, nil},
		{open, Membership{Role: Member, SilencedUntil: earlier}, nil},
		{open, Membership{Role: Member, SilencedUntil: later}, ErrMemberSilenced},
		{silenced, Membership{Role: Member}, ErrGroupSilenced},
		{silenced, Membership{Role: Admin}, nil},
		{silenced, Membership{Role: Owner}, nil},
		{silenced, Membership{Role: Admin, SilencedUntil: later}, ErrMemberSilenced},
	} {
		if err := c.c.CanSpeak(c.m, now); !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
			t.Errorf("%+v in %+v: %v", c.m, c.c, err)
		}
	}
	for _, c := range []struct {
		actor, target Role
		ok            bool
	}{
		{Owner, Admin, true}, {Owner, Member, true}, {Admin, Member, true},
		{Admin, Admin, false}, {Admin, Owner, false}, {Member, Member, false}, {Owner, Owner, false},
	} {
		if err := CanSilence(c.actor, c.target); (err == nil) != c.ok {
			t.Errorf("%v silences %v: %v", c.actor, c.target, err)
		}
	}
}

func TestFloors(t *testing.T) {
	for _, c := range []struct {
		m    Membership
		want int64
	}{
		{Membership{}, 1}, {Membership{JoinSeq: 5}, 5}, {Membership{JoinSeq: 5, ClearedThrough: 3}, 5},
		{Membership{JoinSeq: 5, ClearedThrough: 9}, 10},
	} {
		if got := c.m.Floor(); got != c.want {
			t.Errorf("floor of %+v: %d", c.m, got)
		}
	}
	edit := Message{Kind: Edit, TargetSeq: 4, Content: Content{Text: "new", Mentions: []string{"a"}}}
	if got := edit.SeenFrom(5); got.Content.Text != "" || got.Content.Mentions != nil || got.TargetSeq != 4 {
		t.Errorf("edit below the floor %+v", got)
	}
	if got := edit.SeenFrom(4); got.Content.Text != "new" {
		t.Errorf("edit at the floor %+v", got)
	}
	text := Message{Kind: Text, TargetSeq: 0, Content: Content{Text: "x"}}
	if got := text.SeenFrom(9); got.Content.Text != "x" {
		t.Errorf("a text %+v", got)
	}
}
