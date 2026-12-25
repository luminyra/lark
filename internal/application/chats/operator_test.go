//go:build integration

package chats_test

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
	"github.com/luminyra/wake"
)

var root = chats.Operator{App: "app", ID: "root"}

// trail returns the audit log of app, the oldest first, as "action
// type:id reason".
func (fx *fixture) trail(t *testing.T) []string {
	t.Helper()
	page, err := fx.audit.Query(t.Context(), wake.Query{Stream: "app", Ascending: true, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range page.Events {
		if e.Actor.Kind != wake.User || e.Actor.ID != "root" || e.Outcome != wake.Success {
			t.Errorf("recorded %+v", e)
		}
		out = append(out, e.Action+" "+e.Resource.Type+":"+e.Resource.ID+" "+e.Reason)
	}
	return out
}

// newest returns the newest message of a conversation.
func (fx *fixture) newest(t *testing.T, id int64) chat.Message {
	t.Helper()
	list, err := fx.store.Messages(t.Context(), id, 1<<40, 1, 1, true)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	return list[0]
}

func (fx *fixture) change(t *testing.T, user string, typ chat.ChangeType) bool {
	t.Helper()
	list, err := fx.store.Changes(t.Context(), "app", user, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(list, func(c chat.Change) bool { return c.Type == typ })
}

// TestOperatorChangesGroups makes each change an operator may, failing at
// every call in turn: the members hear of it from nobody, and it is recorded
// once, with the change or not at all.
func TestOperatorChangesGroups(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	id := team(t, fx)
	group := " group:" + strconv.FormatInt(id, 10) + " "
	until := time.Now().Add(time.Hour).UTC().Round(time.Microsecond)

	fx.faults(t, "silence a group", func() error { return fx.svc.OperatorSilenceGroup(ctx, root, id, true, "a flood") })
	if m := fx.newest(t, id); m.SenderID != "" || m.Content.System == nil || m.Content.System.Type != chat.SilenceChanged || m.Content.System.ActorID != "" || !m.Content.System.SilenceAll {
		t.Errorf("silenced with %+v", m)
	}
	_, _, err := fx.svc.Send(ctx, caller("carol"), chats.SendInput{ConversationID: id, Draft: text("c", "hi")})
	wantErr(t, "send in a silenced group", err, chat.ErrGroupSilenced)
	// Again, which changes and records nothing.
	seq := fx.newest(t, id).Seq
	if err := fx.svc.OperatorSilenceGroup(ctx, root, id, true, "again"); err != nil || fx.newest(t, id).Seq != seq {
		t.Errorf("again: %v", err)
	}
	fx.faults(t, "let a group speak", func() error { return fx.svc.OperatorSilenceGroup(ctx, root, id, false, "calm") })

	// The owner too, whom no member can silence.
	fx.faults(t, "silence a member", func() error {
		m, err := fx.svc.OperatorSilenceMember(ctx, root, id, "alice", until, "insults")
		if err == nil && !m.SilencedUntil.Equal(until) {
			t.Errorf("member %+v", m)
		}
		return err
	})
	if !fx.change(t, "alice", chat.ChangeSilenced) || !fx.change(t, "bob", chat.ChangeSilenced) || fx.change(t, "carol", chat.ChangeSilenced) {
		t.Error("the owner and the admin hear of a silence, and members do not")
	}
	_, _, err = fx.svc.Send(ctx, caller("alice"), chats.SendInput{ConversationID: id, Draft: text("a", "hi")})
	wantErr(t, "send while silenced", err, chat.ErrMemberSilenced)
	if _, err := fx.svc.OperatorSilenceMember(ctx, root, id, "alice", until, "again"); err != nil {
		t.Error(err)
	}
	fx.faults(t, "let a member speak", func() error {
		_, err := fx.svc.OperatorSilenceMember(ctx, root, id, "alice", time.Time{}, "sorry")
		return err
	})

	fx.faults(t, "remove a member", func() error { return fx.svc.OperatorRemoveMember(ctx, root, id, "dave", "spam") })
	if m := fx.newest(t, id); m.Content.System.Type != chat.Removed || m.Content.System.ActorID != "" || !slices.Equal(m.Content.System.UserIDs, []string{"dave"}) || !fx.change(t, "dave", chat.ChangeRemoved) {
		t.Errorf("removed with %+v", m)
	}
	// The owner's group passes to the admin.
	fx.faults(t, "remove the owner", func() error { return fx.svc.OperatorRemoveMember(ctx, root, id, "alice", "fraud") })
	c, err := fx.store.Conversation(ctx, "app", id)
	if err != nil || c.OwnerID != "bob" || c.MemberCount != 2 || !fx.change(t, "bob", chat.ChangeRoleChanged) {
		t.Errorf("group %+v, %v", c, err)
	}
	if err := fx.svc.OperatorRemoveMember(ctx, root, id, "carol", "spam"); err != nil {
		t.Fatal(err)
	}
	wantErr(t, "remove the last member", fx.svc.OperatorRemoveMember(ctx, root, id, "bob", "spam"), chat.ErrLastMember)

	fx.faults(t, "disband", func() error { return fx.svc.OperatorDisband(ctx, root, id, "illegal") })
	if _, err := fx.store.Conversation(ctx, "app", id); err == nil || !fx.change(t, "bob", chat.ChangeDisbanded) {
		t.Errorf("after disbanding: %v", err)
	}
	if n, err := fx.store.LastChange(ctx, "app", ""); err != nil || n != 0 {
		t.Errorf("nobody's change log has %d entries, %v", n, err)
	}
	want := []string{
		"group.silence" + group + "a flood", "group.unsilence" + group + "calm", "member.silence" + group + "insults", "member.unsilence" + group + "sorry",
		"member.remove" + group + "spam", "member.remove" + group + "fraud", "member.remove" + group + "spam", "group.disband" + group + "illegal",
	}
	if got := fx.trail(t); !slices.Equal(got, want) {
		t.Errorf("audit log\n got %q\nwant %q", got, want)
	}
}

// TestOperatorRefusals checks what operators cannot reach: direct
// conversations, other apps, and anything without an audit log.
func TestOperatorRefusals(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	id := team(t, fx)
	d, err := fx.svc.CreateDirect(ctx, caller("alice"), "bob")
	if err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	for name, x := range map[string]struct {
		op chats.Operator
		id int64
	}{"a direct conversation": {root, d.Conversation.ID}, "none": {root, 999}, "another app": {chats.Operator{App: "other", ID: "root"}, id}} {
		wantErr(t, name, fx.svc.OperatorSilenceGroup(ctx, x.op, x.id, true, "why"), chat.ErrNotFound)
		wantErr(t, name, fx.svc.OperatorDisband(ctx, x.op, x.id, "why"), chat.ErrNotFound)
		wantErr(t, name, fx.svc.OperatorRemoveMember(ctx, x.op, x.id, "bob", "why"), chat.ErrNotFound)
		_, err := fx.svc.OperatorSilenceMember(ctx, x.op, x.id, "bob", later, "why")
		wantErr(t, name, err, chat.ErrNotFound)
	}
	_, err = fx.svc.OperatorSilenceMember(ctx, root, id, "zed", later, "why")
	wantErr(t, "a stranger", err, chat.ErrMemberNotFound)
	wantErr(t, "a stranger", fx.svc.OperatorRemoveMember(ctx, root, id, "zed", "why"), chat.ErrMemberNotFound)
	_, err = fx.svc.OperatorSilenceMember(ctx, root, id, "carol", time.Now().Add(-time.Hour), "why")
	wantErr(t, "in the past", err, chat.ErrInvalid)
	if got := fx.trail(t); len(got) != 0 {
		t.Errorf("recorded %q", got)
	}

	// Without a log to record it in, nothing changes.
	unlogged := setup(t, func(o *chats.Options) { o.Audit = nil })
	id = team(t, unlogged)
	if err := unlogged.svc.OperatorDisband(ctx, root, id, "why"); err == nil {
		t.Error("disbanded without a record")
	}
	if _, err := unlogged.store.Conversation(ctx, "app", id); err != nil {
		t.Errorf("the group is gone: %v", err)
	}
}
