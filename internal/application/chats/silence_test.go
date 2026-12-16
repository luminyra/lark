//go:build integration

package chats_test

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// clock is a settable clock for Options.Now.
type clock struct{ t atomic.Pointer[time.Time] }

func newClock() *clock {
	c := &clock{}
	now := time.Now().UTC()
	c.t.Store(&now)
	return c
}

func (c *clock) now() time.Time { return *c.t.Load() }

func (c *clock) advance(d time.Duration) {
	next := c.now().Add(d)
	c.t.Store(&next)
}

// team makes a group of alice, its owner, with bob as an admin and carol
// and dave as members.
func team(t *testing.T, fx *fixture) int64 {
	t.Helper()
	ctx := t.Context()
	g, err := fx.svc.CreateGroup(ctx, caller("alice"), chats.GroupInput{Name: "Team", MemberIDs: []string{"bob", "carol", "dave"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.SetRole(ctx, caller("alice"), g.Conversation.ID, "bob", chat.Admin); err != nil {
		t.Fatal(err)
	}
	return g.Conversation.ID
}

func TestSilenceRoles(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	id := team(t, fx)
	later := time.Now().Add(time.Hour)
	for _, c := range []struct {
		actor, target string
		want          error
	}{
		{"carol", "dave", chat.ErrForbidden}, // members silence nobody
		{"bob", "alice", chat.ErrForbidden},  // nobody silences the owner
		{"bob", "bob", chat.ErrInvalid},      // nor themselves
		{"alice", "alice", chat.ErrInvalid},  //
		{"bob", "zed", chat.ErrNotMember},    // nor strangers
		{"zed", "carol", chat.ErrNotMember},  //
		{"bob", "carol", nil},                // admins silence members
		{"alice", "bob", nil},                // the owner silences admins
		{"carol", "dave", chat.ErrForbidden}, //
		{"bob", "alice", chat.ErrForbidden},  //
	} {
		err := fx.svc.SetMemberSilence(ctx, caller(c.actor), id, c.target, later)
		if !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
			t.Errorf("%s silences %s: %v, want %v", c.actor, c.target, err, c.want)
		}
	}
	// A silenced admin may still silence members: silence is about speaking.
	if err := fx.svc.SetMemberSilence(ctx, caller("bob"), id, "dave", later); err != nil {
		t.Errorf("silenced admin silences: %v", err)
	}
	err := fx.svc.SetMemberSilence(ctx, caller("alice"), id, "carol", time.Now().Add(-time.Minute))
	wantErr(t, "until in the past", err, chat.ErrInvalid)
	err = fx.svc.SetMemberSilence(ctx, caller("alice"), id, "", later)
	wantErr(t, "nobody", err, chat.ErrInvalid)
	err = fx.svc.SetMemberSilence(ctx, caller("alice"), 0, "carol", later)
	wantErr(t, "no conversation", err, chat.ErrInvalid)
	d, err := fx.svc.CreateDirect(ctx, caller("alice"), "bob")
	if err != nil {
		t.Fatal(err)
	}
	err = fx.svc.SetMemberSilence(ctx, caller("alice"), d.Conversation.ID, "bob", later)
	wantErr(t, "in a direct conversation", err, chat.ErrNotGroup)
	_, err = fx.svc.SetGroupSilence(ctx, caller("alice"), d.Conversation.ID, true)
	wantErr(t, "silence a direct conversation", err, chat.ErrNotGroup)
	_, err = fx.svc.SetGroupSilence(ctx, caller("bob"), id, true)
	wantErr(t, "an admin silences the group", err, chat.ErrForbidden)
	_, err = fx.svc.SetGroupSilence(ctx, caller("alice"), 0, true)
	wantErr(t, "no group", err, chat.ErrInvalid)
}

func TestSilencedMembers(t *testing.T) {
	clk := newClock()
	fx := setup(t, func(o *chats.Options) { o.Now = clk.now })
	ctx := t.Context()
	id := team(t, fx)
	carol := caller("carol")
	m, _, err := fx.svc.Send(ctx, carol, chats.SendInput{ConversationID: id, Draft: text("c1", "hi")})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := fx.store.LastChange(ctx, "app", "dave")
	if err := fx.svc.SetMemberSilence(ctx, caller("bob"), id, "carol", clk.now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	_, _, err = fx.svc.Send(ctx, carol, chats.SendInput{ConversationID: id, Draft: text("c2", "hello?")})
	wantErr(t, "send", err, chat.ErrMemberSilenced)
	_, _, err = fx.svc.Send(ctx, carol, chats.SendInput{ConversationID: id, Draft: chat.Draft{ClientMsgID: "c3", Kind: chat.Custom, Content: chat.Content{Custom: &chat.CustomContent{Type: "card"}}}})
	wantErr(t, "custom", err, chat.ErrMemberSilenced)
	_, err = fx.svc.Edit(ctx, carol, id, m.Seq, chats.EditInput{Text: "edited"})
	wantErr(t, "edit", err, chat.ErrMemberSilenced)
	err = fx.svc.Typing(ctx, carol, id, true)
	wantErr(t, "typing", err, chat.ErrMemberSilenced)
	_, err = fx.svc.CreateUpload(ctx, carol, chats.UploadInput{ConversationID: id, Kind: chat.Image, ContentType: "image/png", Size: 1})
	wantErr(t, "upload", err, chat.ErrMemberSilenced)
	// A retry of what was sent before is answered.
	if again, dup, err := fx.svc.Send(ctx, carol, chats.SendInput{ConversationID: id, Draft: text("c1", "hi")}); err != nil || !dup || again.Seq != m.Seq {
		t.Fatalf("retry: %+v %v %v", again, dup, err)
	}
	// Reading, own recalls, own state and leaving stay open.
	if _, err := fx.svc.Pull(ctx, carol, id, 0, 0, true); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if _, _, err := fx.svc.MarkRead(ctx, carol, id, 0); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if err := fx.svc.SetMuted(ctx, carol, id, true); err != nil {
		t.Fatalf("mute: %v", err)
	}
	if _, err := fx.svc.Recall(ctx, carol, id, m.Seq); err != nil {
		t.Fatalf("recall: %v", err)
	}

	// The member, the owner and the admin hear of it; dave does not.
	for _, user := range []string{"carol", "alice", "bob"} {
		changes, err := fx.store.Changes(ctx, "app", user, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(changes, func(c chat.Change) bool {
			return c.Type == chat.ChangeSilenced && c.Data.UserID == "carol" && !c.Data.SilencedUntil.IsZero()
		}) {
			t.Errorf("%s did not hear of carol's silence", user)
		}
	}
	if after, _ := fx.store.LastChange(ctx, "app", "dave"); after != before {
		t.Error("dave heard of carol's silence")
	}
	// Setting it again changes nothing and logs nothing.
	head, _ := fx.store.LastChange(ctx, "app", "alice")
	view, err := fx.svc.Get(ctx, carol, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.SetMemberSilence(ctx, caller("alice"), id, "carol", view.Member.SilencedUntil); err != nil {
		t.Fatal(err)
	}
	if again, _ := fx.store.LastChange(ctx, "app", "alice"); again != head {
		t.Error("the same silence was logged twice")
	}

	// Only the owner, the admins and carol see the silence in the list.
	seen := func(user string) bool {
		members, _, err := fx.svc.ListMembers(ctx, caller(user), id, 0, "")
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(members, func(m chat.Membership) bool { return m.UserID == "carol" })
		return !members[i].SilencedUntil.IsZero()
	}
	if !seen("alice") || !seen("bob") || !seen("carol") || seen("dave") {
		t.Error("silence shown to the wrong members")
	}

	// It runs out by the server's clock, with nothing to clear it.
	clk.advance(2 * time.Minute)
	if _, _, err := fx.svc.Send(ctx, carol, chats.SendInput{ConversationID: id, Draft: text("c4", "back")}); err != nil {
		t.Fatalf("after it ran out: %v", err)
	}
	// Clearing an expired silence is no change.
	head, _ = fx.store.LastChange(ctx, "app", "carol")
	if err := fx.svc.SetMemberSilence(ctx, caller("bob"), id, "carol", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if again, _ := fx.store.LastChange(ctx, "app", "carol"); again != head {
		t.Error("clearing an expired silence was logged")
	}
	// Clearing a running one lets the member speak at once.
	if err := fx.svc.SetMemberSilence(ctx, caller("bob"), id, "dave", clk.now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.SetMemberSilence(ctx, caller("bob"), id, "dave", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.svc.Send(ctx, caller("dave"), chats.SendInput{ConversationID: id, Draft: text("d1", "free")}); err != nil {
		t.Fatalf("after the clear: %v", err)
	}
	if err := fx.svc.Leave(ctx, carol, id); err != nil {
		t.Fatalf("leave: %v", err)
	}
}

func TestGroupSilence(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	id := team(t, fx)
	staged := len(fx.events.messages)
	view, err := fx.svc.SetGroupSilence(ctx, caller("alice"), id, true)
	if err != nil || !view.Conversation.SilenceAll {
		t.Fatalf("silence: %+v, %v", view, err)
	}
	last := fx.events.messages[len(fx.events.messages)-1].Message
	if len(fx.events.messages) != staged+1 || last.Kind != chat.System || last.Content.System.Type != chat.SilenceChanged || !last.Content.System.SilenceAll {
		t.Fatalf("system message %+v", last)
	}
	if _, err := fx.svc.SetGroupSilence(ctx, caller("alice"), id, true); err != nil || len(fx.events.messages) != staged+1 {
		t.Fatalf("again: %v, %d staged", err, len(fx.events.messages)-staged)
	}
	_, _, err = fx.svc.Send(ctx, caller("carol"), chats.SendInput{ConversationID: id, Draft: text("c1", "hi")})
	wantErr(t, "member in a silenced group", err, chat.ErrGroupSilenced)
	err = fx.svc.Typing(ctx, caller("dave"), id, true)
	wantErr(t, "typing in a silenced group", err, chat.ErrGroupSilenced)
	for _, who := range []string{"alice", "bob"} {
		if _, _, err := fx.svc.Send(ctx, caller(who), chats.SendInput{ConversationID: id, Draft: text(who, "we speak")}); err != nil {
			t.Fatalf("%s in a silenced group: %v", who, err)
		}
	}
	// An admin silenced on their own stays silenced.
	if err := fx.svc.SetMemberSilence(ctx, caller("alice"), id, "bob", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, _, err = fx.svc.Send(ctx, caller("bob"), chats.SendInput{ConversationID: id, Draft: text("b2", "me too")})
	wantErr(t, "silenced admin", err, chat.ErrMemberSilenced)
	got, err := fx.svc.Get(ctx, caller("carol"), id)
	if err != nil || !got.Conversation.SilenceAll {
		t.Fatalf("members see the setting: %+v, %v", got, err)
	}
	// Handing the group over clears the new owner's silence.
	if err := fx.svc.Transfer(ctx, caller("alice"), id, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.svc.Send(ctx, caller("bob"), chats.SendInput{ConversationID: id, Draft: text("b3", "my group")}); err != nil {
		t.Fatalf("new owner: %v", err)
	}
	if _, err := fx.svc.SetGroupSilence(ctx, caller("bob"), id, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.svc.Send(ctx, caller("carol"), chats.SendInput{ConversationID: id, Draft: text("c2", "finally")}); err != nil {
		t.Fatalf("after the group speaks again: %v", err)
	}
	fx.faults(t, "SetGroupSilence", func() error { _, err := fx.svc.SetGroupSilence(ctx, caller("bob"), id, true); return err })
	fx.faults(t, "SetMemberSilence", func() error {
		return fx.svc.SetMemberSilence(ctx, caller("bob"), id, "carol", time.Now().Add(time.Hour))
	})
}

func TestSilenceEndsWithMembership(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	id := team(t, fx)
	if err := fx.svc.SetMemberSilence(ctx, caller("bob"), id, "carol", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.RemoveMember(ctx, caller("bob"), id, "carol"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.AddMembers(ctx, caller("alice"), id, []string{"carol"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.svc.Send(ctx, caller("carol"), chats.SendInput{ConversationID: id, Draft: text("c1", "new start")}); err != nil {
		t.Fatalf("a member who came back: %v", err)
	}
	// An owner who leaves hands over to bob, the admin, silenced or not.
	if err := fx.svc.SetMemberSilence(ctx, caller("alice"), id, "bob", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := fx.svc.Leave(ctx, caller("alice"), id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.svc.Send(ctx, caller("bob"), chats.SendInput{ConversationID: id, Draft: text("b1", "mine now")}); err != nil {
		t.Fatalf("the heir: %v", err)
	}
}

func TestAdminAdditions(t *testing.T) {
	fx := setup(t, func(o *chats.Options) {
		o.Apps = map[string]chats.AppPolicy{"app": {AdminAdditions: true}}
	})
	ctx := t.Context()
	alice := caller("alice")
	_, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: []string{"bob"}})
	wantErr(t, "a group with members", err, chat.ErrForbidden)
	g, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: []string{"alice"}})
	if err != nil {
		t.Fatalf("a group of the owner alone: %v", err)
	}
	id := g.Conversation.ID
	_, err = fx.svc.AddMembers(ctx, alice, id, []string{"bob"})
	wantErr(t, "the owner adds", err, chat.ErrForbidden)

	added, err := fx.svc.AdminAddMembers(ctx, admin, id, []string{"bob", "carol", "bob"})
	if err != nil || !slices.Equal(added, []string{"bob", "carol"}) {
		t.Fatalf("admin adds: %v, %v", added, err)
	}
	last := fx.events.messages[len(fx.events.messages)-1].Message
	if last.SenderID != "" || last.Content.System.ActorID != "" || last.Content.System.Type != chat.Joined {
		t.Fatalf("the system message has an actor: %+v", last)
	}
	if again, err := fx.svc.AdminAddMembers(ctx, admin, id, []string{"bob"}); err != nil || len(again) != 0 {
		t.Fatalf("again: %v, %v", again, err)
	}
	_, err = fx.svc.AdminAddMembers(ctx, admin, id, []string{"1", "2", "3"})
	wantErr(t, "over the limit", err, chat.ErrGroupFull)
	_, err = fx.svc.AdminAddMembers(ctx, chats.Admin{App: "other"}, id, []string{"dave"})
	wantErr(t, "another app's group", err, chat.ErrNotFound)
	d, _, err := fx.svc.Send(ctx, alice, chats.SendInput{PeerID: "bob", Draft: text("m1", "hi")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.AdminAddMembers(ctx, admin, d.ConversationID, []string{"dave"})
	wantErr(t, "a direct conversation", err, chat.ErrNotGroup)
	_, err = fx.svc.AdminAddMembers(ctx, admin, id, nil)
	wantErr(t, "nobody", err, chat.ErrInvalid)
	_, err = fx.svc.AdminAddMembers(ctx, admin, 0, []string{"x"})
	wantErr(t, "no group", err, chat.ErrInvalid)
	_, err = fx.svc.AdminAddMembers(ctx, admin, id, []string{"a b"})
	wantErr(t, "a bad user", err, chat.ErrInvalid)
	fx.faults(t, "AdminAddMembers", func() error { _, err := fx.svc.AdminAddMembers(ctx, admin, id, []string{"dave"}); return err })
}

// TestLastPlaceRace adds two users at once to a group with room for one,
// through both entries: one lands, the other finds the group full.
func TestLastPlaceRace(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	for round := range 5 {
		g, err := fx.svc.CreateGroup(ctx, caller("alice"), chats.GroupInput{Name: "Team", MemberIDs: []string{"bob", "carol", "dave"}})
		if err != nil {
			t.Fatal(err)
		}
		id := g.Conversation.ID
		var wg sync.WaitGroup
		errs := make([]error, 2)
		wg.Go(func() { _, errs[0] = fx.svc.AddMembers(ctx, caller("alice"), id, []string{"erin"}) })
		wg.Go(func() { _, errs[1] = fx.svc.AdminAddMembers(ctx, admin, id, []string{"frank"}) })
		wg.Wait()
		full := 0
		for _, err := range errs {
			switch {
			case errors.Is(err, chat.ErrGroupFull):
				full++
			case err != nil:
				t.Fatal(err)
			}
		}
		view, err := fx.svc.Get(ctx, caller("alice"), id)
		if err != nil || full != 1 || view.Conversation.MemberCount != 5 {
			t.Fatalf("round %d: %d full, %d members, %v", round, full, view.Conversation.MemberCount, err)
		}
	}
}

func TestStrictMentions(t *testing.T) {
	fx := setup(t, func(o *chats.Options) { o.StrictMentions = true })
	ctx := t.Context()
	id := team(t, fx)
	d := text("c1", "hey")
	d.Content.Mentions = []string{"bob", "agent:1"}
	_, _, err := fx.svc.Send(ctx, caller("carol"), chats.SendInput{ConversationID: id, Draft: d})
	wantErr(t, "an agent who is no member", err, chat.ErrInvalid)
	d.Content.Mentions = []string{"bob", "dave"}
	m, _, err := fx.svc.Send(ctx, caller("carol"), chats.SendInput{ConversationID: id, Draft: d})
	if err != nil {
		t.Fatalf("members: %v", err)
	}
	_, err = fx.svc.Edit(ctx, caller("carol"), id, m.Seq, chats.EditInput{Text: "hey you", Mentions: []string{"zed"}})
	wantErr(t, "edit to a stranger", err, chat.ErrInvalid)
	if _, err := fx.svc.Edit(ctx, caller("carol"), id, m.Seq, chats.EditInput{Text: "hey you", Mentions: []string{"alice"}}); err != nil {
		t.Fatalf("edit to a member: %v", err)
	}
	// Off, as by default, anyone may be mentioned.
	loose := setup(t, nil)
	lid := team(t, loose)
	d.ClientMsgID, d.Content.Mentions = "c2", []string{"agent:1"}
	if _, _, err := loose.svc.Send(ctx, caller("carol"), chats.SendInput{ConversationID: lid, Draft: d}); err != nil {
		t.Fatalf("without strict mentions: %v", err)
	}
}

// TestSilenceSurvivesOwnFlags silences carol while she mutes and unmutes
// the group at the same time: neither write undoes the other.
func TestSilenceSurvivesOwnFlags(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	id := team(t, fx)
	for round := range 20 {
		muted := round%2 == 0
		var wg sync.WaitGroup
		var silenceErr, muteErr error
		wg.Go(func() {
			silenceErr = fx.svc.SetMemberSilence(ctx, caller("alice"), id, "carol", time.Now().Add(time.Hour))
		})
		wg.Go(func() { muteErr = fx.svc.SetMuted(ctx, caller("carol"), id, muted) })
		wg.Wait()
		if silenceErr != nil || muteErr != nil {
			t.Fatal(silenceErr, muteErr)
		}
		view, err := fx.svc.Get(ctx, caller("carol"), id)
		if err != nil || view.Member.SilencedUntil.IsZero() || view.Member.Muted != muted {
			t.Fatalf("round %d: %+v, %v", round, view.Member, err)
		}
		if err := fx.svc.SetMemberSilence(ctx, caller("alice"), id, "carol", time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
}
