//go:build integration

package chats_test

import (
	"slices"
	"sync"
	"testing"

	"github.com/luminyra/lark/internal/adapter/persistence"
	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// marked returns c's own membership of a conversation, and their badge as
// both of its queries read it.
func (fx *fixture) marked(t *testing.T, c chats.Caller, id int64) (chat.Membership, int64) {
	t.Helper()
	v, err := fx.svc.Get(t.Context(), c, id)
	if err != nil {
		t.Fatal(err)
	}
	badge, err := fx.store.Badge(t.Context(), c.App, c.User)
	if err != nil {
		t.Fatal(err)
	}
	badges, err := fx.store.(*persistence.Store).Badges(t.Context(), c.App, []string{c.User})
	if err != nil || badges[c.User] != badge {
		t.Fatalf("badges %v, badge %d, %v", badges, badge, err)
	}
	return v.Member, badge
}

// changes returns the types of the changes of user's log after seq.
func (fx *fixture) changes(t *testing.T, user string, after int64) []chat.Change {
	t.Helper()
	list, err := fx.store.Changes(t.Context(), "app", user, after, 100)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestMarkUnread(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")
	sent, _, err := fx.svc.Send(ctx, alice, chats.SendInput{PeerID: "bob", Draft: text("1", "hi")})
	if err != nil {
		t.Fatal(err)
	}
	id := sent.ConversationID
	if _, _, err := fx.svc.MarkRead(ctx, bob, id, 0); err != nil {
		t.Fatal(err)
	}
	wantErr(t, "a stranger", fx.svc.MarkUnread(ctx, caller("zed"), id), chat.ErrNotMember)
	wantErr(t, "another app", fx.svc.MarkUnread(ctx, chats.Caller{App: "other", User: "bob"}, id), chat.ErrNotFound)
	wantErr(t, "no conversation", fx.svc.MarkUnread(ctx, bob, 0), chat.ErrInvalid)

	receipts, alices := len(fx.events.receipts), last(t, fx, "alice")
	views := func() []int64 {
		list, _, err := fx.svc.List(ctx, bob, 0, "")
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, v := range list {
			ids = append(ids, v.Conversation.ID)
		}
		return ids
	}
	if _, _, err := fx.svc.Send(ctx, bob, chats.SendInput{PeerID: "carol", Draft: text("1", "hi")}); err != nil {
		t.Fatal(err)
	}
	order := views()
	bobs := last(t, fx, "bob")
	for range 2 {
		if err := fx.svc.MarkUnread(ctx, bob, id); err != nil {
			t.Fatal(err)
		}
	}
	// Marked once, for bob alone, in place and without moving anything.
	m, badge := fx.marked(t, bob, id)
	if !m.MarkedUnread || m.ReadSeq != sent.Seq || badge != 1 {
		t.Errorf("marked %+v, badge %d", m, badge)
	}
	if got := fx.changes(t, "bob", bobs); len(got) != 1 || got[0].Type != chat.ChangeMarkedUnread || got[0].ConversationID != id {
		t.Errorf("bob's log %+v", got)
	}
	notice := fx.events.changes[len(fx.events.changes)-1]
	if notice.Type != chat.ChangeMarkedUnread || !slices.Equal(notice.Users, []string{"bob"}) || notice.Session != "s-bob" {
		t.Errorf("notice %+v", notice)
	}
	if hers, _ := fx.marked(t, alice, id); hers.MarkedUnread || last(t, fx, "alice") != alices || len(fx.events.receipts) != receipts {
		t.Error("alice heard of it")
	}
	if !slices.Equal(views(), order) {
		t.Errorf("order %v, was %v", views(), order)
	}
	// Muted, it adds nothing to the badge.
	if err := fx.svc.SetMuted(ctx, bob, id, true); err != nil {
		t.Fatal(err)
	}
	if m, badge := fx.marked(t, bob, id); !m.MarkedUnread || badge != 0 {
		t.Errorf("muted %+v, badge %d", m, badge)
	}
	if err := fx.svc.SetMuted(ctx, bob, id, false); err != nil {
		t.Fatal(err)
	}

	// Marking read ends it although the position stays, without a receipt.
	bobs = last(t, fx, "bob")
	for range 2 {
		seq, unread, err := fx.svc.MarkRead(ctx, bob, id, 0)
		if err != nil || seq != sent.Seq || unread != 0 {
			t.Fatalf("read: %d, %d, %v", seq, unread, err)
		}
	}
	if m, badge := fx.marked(t, bob, id); m.MarkedUnread || badge != 0 || len(fx.events.receipts) != receipts {
		t.Errorf("read: %+v, badge %d, %d receipts", m, badge, len(fx.events.receipts)-receipts)
	}
	if got := fx.changes(t, "bob", bobs); len(got) != 1 || got[0].Type != chat.ChangeRead || got[0].Data.ReadSeq != sent.Seq {
		t.Errorf("bob's log %+v", got)
	}

	// With unread messages, the badge counts those alone, and another's
	// message leaves the mark.
	if err := fx.svc.MarkUnread(ctx, bob, id); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"2", "3"} {
		if sent, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, Draft: text(n, "more")}); err != nil {
			t.Fatal(err)
		}
	}
	if m, badge := fx.marked(t, bob, id); !m.MarkedUnread || badge != 2 {
		t.Errorf("with messages %+v, badge %d", m, badge)
	}
	// Reading some of them ends the mark, and tells alice of the position.
	if _, unread, err := fx.svc.MarkRead(ctx, bob, id, sent.Seq-1); err != nil || unread != 1 {
		t.Fatalf("read some: %d, %v", unread, err)
	}
	if m, badge := fx.marked(t, bob, id); m.MarkedUnread || badge != 1 || len(fx.events.receipts) != receipts+1 {
		t.Errorf("read some: %+v, badge %d", m, badge)
	}
}

func TestOwnMessageEndsTheMark(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	bob := caller("bob")
	id := team(t, fx)
	stream := func(client string) error {
		st, _, err := fx.svc.StartStream(ctx, bob, chats.StreamInput{ConversationID: id, ClientMsgID: client})
		if err != nil {
			return err
		}
		if _, err := fx.svc.AppendStream(ctx, bob, id, st.ID, 0, "hello"); err != nil {
			return err
		}
		_, _, err = fx.svc.FinishStream(ctx, bob, id, st.ID, 1)
		return err
	}
	for what, send := range map[string]func() error{
		"a message": func() error {
			_, _, err := fx.svc.Send(ctx, bob, chats.SendInput{ConversationID: id, Draft: text("b", "hi")})
			return err
		},
		"a stream": func() error { return stream("s") },
	} {
		if err := fx.svc.MarkUnread(ctx, bob, id); err != nil {
			t.Fatal(err)
		}
		head := last(t, fx, "bob")
		if err := send(); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		m, badge := fx.marked(t, bob, id)
		if m.MarkedUnread || badge != 0 {
			t.Errorf("%s: %+v, badge %d", what, m, badge)
		}
		if got := fx.changes(t, "bob", head); len(got) != 1 || got[0].Type != chat.ChangeRead || got[0].Data.ReadSeq != m.ReadSeq {
			t.Errorf("%s: log %+v", what, got)
		}
	}
	// Without a mark, a message logs nothing, and a retry of one sent before
	// the mark leaves it.
	if err := fx.svc.MarkUnread(ctx, bob, id); err != nil {
		t.Fatal(err)
	}
	if _, duplicate, err := fx.svc.Send(ctx, bob, chats.SendInput{ConversationID: id, Draft: text("b", "hi")}); err != nil || !duplicate {
		t.Fatal(duplicate, err)
	}
	if m, _ := fx.marked(t, bob, id); !m.MarkedUnread {
		t.Error("a retry ended the mark")
	}
	fx.faults(t, "Send", func() error {
		_, _, err := fx.svc.Send(ctx, bob, chats.SendInput{ConversationID: id, Draft: text("b2", "hi")})
		return err
	})
	head := last(t, fx, "bob")
	if _, _, err := fx.svc.Send(ctx, bob, chats.SendInput{ConversationID: id, Draft: text("b3", "hi")}); err != nil || last(t, fx, "bob") != head {
		t.Errorf("logged without a mark: %v", err)
	}
	fx.faults(t, "MarkUnread", func() error { return fx.svc.MarkUnread(ctx, bob, id) })
	fx.faults(t, "MarkRead", func() error { _, _, err := fx.svc.MarkRead(ctx, bob, id, 0); return err })
}

// TestConcurrentMarks marks and reads from several devices at once: the log
// that the devices replay ends as the membership does.
func TestConcurrentMarks(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	bob := caller("bob")
	id := team(t, fx)
	head := last(t, fx, "bob")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for range 10 {
				var err error
				if i%2 == 0 {
					err = fx.svc.MarkUnread(ctx, bob, id)
				} else {
					_, _, err = fx.svc.MarkRead(ctx, bob, id, 0)
				}
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	replayed := false
	list, err := fx.store.Changes(ctx, "app", "bob", head, 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		replayed = c.Type == chat.ChangeMarkedUnread
	}
	if m, _ := fx.marked(t, bob, id); m.MarkedUnread != replayed {
		t.Errorf("marked %v, replayed %v", m.MarkedUnread, replayed)
	}
}
