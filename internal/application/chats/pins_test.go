//go:build integration

package chats_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

func TestSetPinned(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice := caller("alice")
	d, err := fx.svc.CreateDirect(ctx, alice, "bob")
	if err != nil {
		t.Fatal(err)
	}
	id := d.Conversation.ID
	_, err = fx.svc.SetPinned(ctx, caller("zed"), id, true)
	wantErr(t, "a stranger", err, chat.ErrNotMember)
	_, err = fx.svc.SetPinned(ctx, alice, 0, true)
	wantErr(t, "no conversation", err, chat.ErrInvalid)

	bobs, _ := fx.store.LastChange(ctx, "app", "bob")
	at, err := fx.svc.SetPinned(ctx, alice, id, true)
	if err != nil || at.IsZero() {
		t.Fatalf("pin: %v, %v", at, err)
	}
	head, _ := fx.store.LastChange(ctx, "app", "alice")
	again, err := fx.svc.SetPinned(ctx, alice, id, true)
	if err != nil || !again.Equal(at) {
		t.Fatalf("pin again: %v, %v; first %v", again, err, at)
	}
	if now, _ := fx.store.LastChange(ctx, "app", "alice"); now != head {
		t.Error("pinning again was logged")
	}
	if now, _ := fx.store.LastChange(ctx, "app", "bob"); now != bobs {
		t.Error("bob heard of alice's pin")
	}
	view, err := fx.svc.Get(ctx, alice, id)
	if err != nil || !view.Member.PinnedAt.Equal(at) {
		t.Fatalf("view %+v, %v", view.Member, err)
	}
	if theirs, _ := fx.svc.Get(ctx, caller("bob"), id); !theirs.Member.PinnedAt.IsZero() {
		t.Fatal("pinned for bob too")
	}
	off, err := fx.svc.SetPinned(ctx, alice, id, false)
	if err != nil || !off.IsZero() {
		t.Fatalf("unpin: %v, %v", off, err)
	}
	if off, err := fx.svc.SetPinned(ctx, alice, id, false); err != nil || !off.IsZero() {
		t.Fatalf("unpin again: %v, %v", off, err)
	}
	changes, err := fx.store.Changes(ctx, "app", "alice", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var pins []bool
	for _, c := range changes {
		if c.Type == chat.ChangePinned {
			pins = append(pins, !c.Data.PinnedAt.IsZero())
		}
	}
	if !slices.Equal(pins, []bool{true, false}) {
		t.Fatalf("pin changes %v", pins)
	}
	fx.faults(t, "SetPinned", func() error { _, err := fx.svc.SetPinned(ctx, alice, id, true); return err })
}

func TestPinnedFirst(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice := caller("alice")
	var ids []int64
	for i := range 5 {
		m, _, err := fx.svc.Send(ctx, alice, chats.SendInput{PeerID: fmt.Sprint("peer", i), Draft: text("m", "hi")})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ConversationID)
	}
	// By update, the newest first: 4 3 2 1 0. Pin 1, then 3.
	for _, i := range []int{1, 3} {
		if _, err := fx.svc.SetPinned(ctx, alice, ids[i], true); err != nil {
			t.Fatal(err)
		}
	}
	list := func(q chats.ListQuery) []int64 {
		t.Helper()
		var got []int64
		for {
			views, next, err := fx.svc.ListViews(ctx, alice, q)
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range views {
				got = append(got, v.Conversation.ID)
			}
			if next == "" {
				return got
			}
			if q.Order == chats.PinnedFirst != strings.HasPrefix(next, "p1.") {
				t.Fatalf("token %q of order %d", next, q.Order)
			}
			q.Token = next
		}
	}
	want := []int64{ids[3], ids[1], ids[4], ids[2], ids[0]}
	for size := 1; size <= 6; size++ {
		if got := list(chats.ListQuery{Size: size, Order: chats.PinnedFirst}); !slices.Equal(got, want) {
			t.Fatalf("pinned first by %d: %v, want %v", size, got, want)
		}
	}
	if got := list(chats.ListQuery{Size: 2}); !slices.Equal(got, []int64{ids[4], ids[3], ids[2], ids[1], ids[0]}) {
		t.Fatalf("by update %v", got)
	}

	// The tokens of one order do not serve the other.
	_, plain, err := fx.svc.List(ctx, alice, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = fx.svc.ListViews(ctx, alice, chats.ListQuery{Size: 1, Token: plain, Order: chats.PinnedFirst})
	wantErr(t, "a plain token pinned first", err, chat.ErrInvalid)
	_, pinned, err := fx.svc.ListViews(ctx, alice, chats.ListQuery{Size: 1, Order: chats.PinnedFirst})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = fx.svc.List(ctx, alice, 1, pinned)
	wantErr(t, "a pinned token by update", err, chat.ErrInvalid)
	_, _, err = fx.svc.ListViews(ctx, alice, chats.ListQuery{Order: 9})
	wantErr(t, "an unknown order", err, chat.ErrInvalid)
	_, _, err = fx.svc.ListViews(ctx, alice, chats.ListQuery{Order: chats.PinnedFirst, Token: "p1.%%%"})
	wantErr(t, "a broken token", err, chat.ErrInvalid)

	// A message moves an unpinned conversation up among the unpinned only.
	if _, _, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: ids[0], Draft: text("m2", "again")}); err != nil {
		t.Fatal(err)
	}
	if got := list(chats.ListQuery{Size: 2, Order: chats.PinnedFirst}); !slices.Equal(got, []int64{ids[3], ids[1], ids[0], ids[4], ids[2]}) {
		t.Fatalf("after a message %v", got)
	}
	fx.faults(t, "ListViews", func() error {
		_, _, err := fx.svc.ListViews(ctx, alice, chats.ListQuery{Size: 2, Order: chats.PinnedFirst, Summary: true})
		return err
	})
}

func TestSummaries(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob, carol := caller("alice"), caller("bob"), caller("carol")
	g, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: []string{"bob", "carol"}})
	if err != nil {
		t.Fatal(err)
	}
	id := g.Conversation.ID
	summary := func(c chats.Caller) chat.Summary {
		t.Helper()
		v, err := fx.svc.GetView(ctx, c, id, true)
		if err != nil || v.Summary == nil {
			t.Fatalf("summary: %+v, %v", v, err)
		}
		return *v.Summary
	}
	// Only the system message: nothing to show.
	if s := summary(bob); s.Last != nil || s.Mentions != 0 || s.FirstMention != 0 {
		t.Fatalf("empty %+v", s)
	}

	fx.send(t, alice, id, "a1", "hello")
	mention := text("a2", "@bob look")
	mention.Content.Mentions = []string{"bob"}
	direct, _, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, Draft: mention})
	if err != nil {
		t.Fatal(err)
	}
	both := text("a3", "@all and @bob")
	both.Content.Mentions, both.Content.MentionAll = []string{"bob"}, true
	if _, _, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, Draft: both}); err != nil {
		t.Fatal(err)
	}
	// bob mentions himself: his own messages are never unread.
	self := text("b1", "note to @bob")
	self.Content.Mentions = []string{"bob"}
	if _, _, err := fx.svc.Send(ctx, bob, chats.SendInput{ConversationID: id, Draft: self}); err != nil {
		t.Fatal(err)
	}
	// Sending read bob's conversation up to his message; carol's still
	// counts.
	if s := summary(bob); s.Mentions != 0 || s.Last.Content.Text != "note to @bob" {
		t.Fatalf("bob %+v", s)
	}
	if s := summary(carol); s.Mentions != 1 || s.FirstMention != direct.Seq+1 {
		t.Fatalf("carol %+v", s)
	}
	more := text("a4", "@bob again")
	more.Content.Mentions = []string{"bob"}
	again, _, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, Draft: more})
	if err != nil {
		t.Fatal(err)
	}
	if s := summary(bob); s.Mentions != 1 || s.FirstMention != again.Seq || s.Last.Seq != again.Seq {
		t.Fatalf("bob after %+v", s)
	}
	// An edit that drops the mention drops the count; the summary shows
	// the edited text.
	if _, err := fx.svc.Edit(ctx, alice, id, again.Seq, chats.EditInput{Text: "never mind"}); err != nil {
		t.Fatal(err)
	}
	if s := summary(bob); s.Mentions != 0 || s.Last.Seq != again.Seq || s.Last.Content.Text != "never mind" || s.Last.EditedAt.IsZero() {
		t.Fatalf("bob after the edit %+v", s)
	}
	// A recall falls back to the message before it.
	if _, err := fx.svc.Recall(ctx, alice, id, again.Seq); err != nil {
		t.Fatal(err)
	}
	if s := summary(carol); s.Last == nil || s.Last.Content.Text != "note to @bob" {
		t.Fatalf("carol after the recall %+v", s)
	}
	// Clearing leaves nothing to show; reading clears the mentions.
	view, _ := fx.svc.Get(ctx, carol, id)
	if _, err := fx.svc.ClearHistory(ctx, carol, id, view.Conversation.MaxSeq); err != nil {
		t.Fatal(err)
	}
	if s := summary(carol); s.Last != nil || s.Mentions != 0 {
		t.Fatalf("carol after clearing %+v", s)
	}

	// A list summarizes every conversation of the page at once.
	other, _, err := fx.svc.Send(ctx, bob, chats.SendInput{PeerID: "alice", Draft: text("b2", "psst")})
	if err != nil {
		t.Fatal(err)
	}
	views, _, err := fx.svc.ListViews(ctx, alice, chats.ListQuery{Summary: true})
	if err != nil || len(views) != 2 {
		t.Fatalf("list %+v, %v", views, err)
	}
	for _, v := range views {
		switch {
		case v.Summary == nil || v.Summary.Last == nil:
			t.Fatalf("no summary for %d", v.Conversation.ID)
		case v.Conversation.ID == other.ConversationID && v.Summary.Last.Content.Text != "psst":
			t.Fatalf("direct %+v", v.Summary.Last)
		}
	}
	if plainViews, _, _ := fx.svc.List(ctx, alice, 0, ""); plainViews[0].Summary != nil {
		t.Fatal("a summary nobody asked for")
	}
	fx.faults(t, "GetView", func() error { _, err := fx.svc.GetView(ctx, bob, id, true); return err })
}

// TestOldTokens checks that the default order's tokens are as before
// pinning: a token a client kept from an older lark still pages on.
func TestOldTokens(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice := caller("alice")
	for i := range 3 {
		if _, _, err := fx.svc.Send(ctx, alice, chats.SendInput{PeerID: fmt.Sprint("peer", i), Draft: text("m", "hi")}); err != nil {
			t.Fatal(err)
		}
	}
	views, next, err := fx.svc.List(ctx, alice, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	// What lark wrote before ViewPosition had PinnedAt.
	last := views[0].Conversation
	data, err := json.Marshal(struct {
		UpdatedAt time.Time
		ID        int64
	}{last.UpdatedAt, last.ID})
	if err != nil {
		t.Fatal(err)
	}
	old := base64.RawURLEncoding.EncodeToString(data)
	if old != next {
		t.Fatalf("token %q, before %q", next, old)
	}
	rest, _, err := fx.svc.List(ctx, alice, 10, old)
	if err != nil || len(rest) != 2 {
		t.Fatalf("rest %d, %v", len(rest), err)
	}
}
