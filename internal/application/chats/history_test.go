//go:build integration

package chats_test

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

func TestClearHistory(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob, carol := caller("alice"), caller("bob"), caller("carol")
	g, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: []string{"bob", "carol"}})
	if err != nil {
		t.Fatal(err)
	}
	id := g.Conversation.ID
	key := fmt.Sprintf("app/%d/photo", id)
	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, Draft: chat.Draft{
		ClientMsgID: "img", Kind: chat.Image, Content: chat.Content{Attachment: &chat.Attachment{Key: key}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	first := fx.send(t, alice, id, "a1", "one")
	last := fx.send(t, bob, id, "b1", "two")

	_, err = fx.svc.ClearHistory(ctx, carol, id, 0)
	wantErr(t, "nothing", err, chat.ErrInvalid)
	_, err = fx.svc.ClearHistory(ctx, carol, id, last.Seq+1)
	wantErr(t, "past the newest", err, chat.ErrInvalid)
	_, err = fx.svc.ClearHistory(ctx, caller("zed"), id, 1)
	wantErr(t, "a stranger", err, chat.ErrNotMember)
	_, err = fx.svc.ClearHistory(ctx, carol, 0, 1)
	wantErr(t, "no conversation", err, chat.ErrInvalid)

	receipts := len(fx.events.receipts)
	before, _ := fx.store.LastChange(ctx, "app", "bob")
	cleared, err := fx.svc.ClearHistory(ctx, carol, id, first.Seq)
	if err != nil || cleared.ClearedThrough != first.Seq || cleared.ReadSeq != first.Seq || cleared.Unread != 1 {
		t.Fatalf("clear: %+v, %v", cleared, err)
	}
	if len(fx.events.receipts) != receipts {
		t.Error("clearing sent a receipt")
	}
	if after, _ := fx.store.LastChange(ctx, "app", "bob"); after != before {
		t.Error("bob heard of carol's clearing")
	}
	changes, err := fx.store.Changes(ctx, "app", "carol", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if c := changes[len(changes)-1]; c.Type != chat.ChangeCleared || c.Data.ClearedThrough != first.Seq || c.Data.ReadSeq != first.Seq || c.Data.Unread != 1 {
		t.Fatalf("change %+v", c)
	}

	// carol reads from after what she cleared; bob still reads it all.
	pulled, err := fx.svc.Pull(ctx, carol, id, 0, 0, false)
	if err != nil || len(pulled.Messages) != 1 || pulled.Messages[0].Seq != last.Seq {
		t.Fatalf("carol pulls %+v, %v", pulled, err)
	}
	back, err := fx.svc.Pull(ctx, carol, id, 0, 0, true)
	if err != nil || len(back.Messages) != 1 || back.HasMore {
		t.Fatalf("carol pulls back %+v, %v", back, err)
	}
	if theirs, err := fx.svc.Pull(ctx, bob, id, 0, 0, false); err != nil || len(theirs.Messages) != int(last.Seq) {
		t.Fatalf("bob pulls %d, %v", len(theirs.Messages), err)
	}
	view, err := fx.svc.Get(ctx, carol, id)
	if err != nil || view.Member.ClearedThrough != first.Seq || view.Member.Floor() != first.Seq+1 {
		t.Fatalf("view %+v, %v", view.Member, err)
	}
	// What she cleared she cannot answer or download.
	reply := text("c1", "re")
	reply.ReplyToSeq = first.Seq
	_, _, err = fx.svc.Send(ctx, carol, chats.SendInput{ConversationID: id, Draft: reply})
	wantErr(t, "reply to a cleared message", err, chat.ErrMessageNotFound)
	_, _, err = fx.svc.DownloadURL(ctx, carol, id, key)
	wantErr(t, "a cleared attachment", err, chat.ErrNotFound)
	if _, _, err := fx.svc.DownloadURL(ctx, bob, id, key); err != nil {
		t.Fatalf("bob downloads: %v", err)
	}

	// An edit of a cleared message reaches her without its text.
	edit, err := fx.svc.Edit(ctx, alice, id, first.Seq, chats.EditInput{Text: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	pulled, err = fx.svc.Pull(ctx, carol, id, edit.Seq, 0, false)
	if err != nil || len(pulled.Messages) != 1 || pulled.Messages[0].Kind != chat.Edit || pulled.Messages[0].TargetSeq != first.Seq || pulled.Messages[0].Content.Text != "" {
		t.Fatalf("carol pulls the edit %+v, %v", pulled, err)
	}
	theirs, err := fx.svc.Pull(ctx, bob, id, edit.Seq, 0, false)
	if err != nil || theirs.Messages[0].Content.Text != "secret" {
		t.Fatalf("bob pulls the edit %+v, %v", theirs, err)
	}
	// An admin who cleared may still recall.
	if _, err := fx.svc.ClearHistory(ctx, alice, id, edit.Seq); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.Recall(ctx, alice, id, last.Seq); err != nil {
		t.Fatalf("the owner recalls what she cleared: %v", err)
	}

	// Clearing less, or the same, changes nothing and logs nothing.
	head, _ := fx.store.LastChange(ctx, "app", "carol")
	again, err := fx.svc.ClearHistory(ctx, carol, id, 1)
	if err != nil || again.ClearedThrough != first.Seq {
		t.Fatalf("clear less: %+v, %v", again, err)
	}
	if now, _ := fx.store.LastChange(ctx, "app", "carol"); now != head {
		t.Error("clearing less was logged")
	}
	// Clearing what she already read moves no read position back.
	if _, _, err := fx.svc.MarkRead(ctx, carol, id, 0); err != nil {
		t.Fatal(err)
	}
	read, err := fx.svc.ClearHistory(ctx, carol, id, last.Seq)
	if err != nil || read.ClearedThrough != last.Seq || read.ReadSeq <= last.Seq || read.Unread != 0 {
		t.Fatalf("clear what was read: %+v, %v", read, err)
	}

	// Leaving and coming back starts over at the join.
	if err := fx.svc.Leave(ctx, carol, id); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.AddMembers(ctx, alice, id, []string{"carol"}); err != nil {
		t.Fatal(err)
	}
	view, err = fx.svc.Get(ctx, carol, id)
	if err != nil || view.Member.ClearedThrough != 0 || view.Member.Floor() != view.Member.JoinSeq {
		t.Fatalf("back: %+v, %v", view.Member, err)
	}
	fx.faults(t, "ClearHistory", func() error {
		_, err := fx.svc.ClearHistory(ctx, bob, id, view.Member.JoinSeq)
		return err
	})
}

// TestClearHistoryOfDirect clears a direct conversation on one side.
func TestClearHistoryOfDirect(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	m, _, err := fx.svc.Send(ctx, caller("alice"), chats.SendInput{PeerID: "bob", Draft: text("a1", "hi")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fx.svc.ClearHistory(ctx, caller("bob"), m.ConversationID, m.Seq); err != nil {
		t.Fatal(err)
	}
	if p, err := fx.svc.Pull(ctx, caller("bob"), m.ConversationID, 0, 0, true); err != nil || len(p.Messages) != 0 || p.MaxSeq != m.Seq {
		t.Fatalf("bob %+v, %v", p, err)
	}
	if p, err := fx.svc.Pull(ctx, caller("alice"), m.ConversationID, 0, 0, true); err != nil || len(p.Messages) != 1 {
		t.Fatalf("alice %+v, %v", p, err)
	}
	// New messages show as before.
	if _, _, err := fx.svc.Send(ctx, caller("alice"), chats.SendInput{PeerID: "bob", Draft: text("a2", "still there?")}); err != nil {
		t.Fatal(err)
	}
	if p, err := fx.svc.Pull(ctx, caller("bob"), m.ConversationID, 0, 0, true); err != nil || len(p.Messages) != 1 || p.Messages[0].Content.Text != "still there?" {
		t.Fatalf("bob after %+v, %v", p, err)
	}
}

// TestConcurrentClears clears from several devices at once while others
// send: the highest wins, the read position follows, and nothing sent
// after a clear disappears.
func TestConcurrentClears(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")
	d, err := fx.svc.CreateDirect(ctx, alice, "bob")
	if err != nil {
		t.Fatal(err)
	}
	id := d.Conversation.ID
	for i := range 10 {
		fx.send(t, alice, id, fmt.Sprint("m", i), "x")
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 10 {
		wg.Go(func() {
			_, err := fx.svc.ClearHistory(ctx, bob, id, int64(i+1))
			errs <- err
		})
		wg.Go(func() {
			_, _, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: id, Draft: text(fmt.Sprint("n", i), "y")})
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	view, err := fx.svc.Get(ctx, bob, id)
	if err != nil || view.Member.ClearedThrough != 10 || view.Member.ReadSeq < 10 {
		t.Fatalf("bob %+v, %v", view.Member, err)
	}
	p, err := fx.svc.Pull(ctx, bob, id, 0, 100, false)
	if err != nil || len(p.Messages) != 10 || slices.ContainsFunc(p.Messages, func(m chat.Message) bool { return m.Seq <= 10 }) {
		t.Fatalf("bob pulls %d, %v", len(p.Messages), err)
	}
	changes, err := fx.store.Changes(ctx, "app", "bob", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	// Each logged clear moved it further.
	var through int64
	for _, c := range changes {
		if c.Type == chat.ChangeCleared {
			if c.Data.ClearedThrough <= through {
				t.Fatalf("clear logged out of order: %d after %d", c.Data.ClearedThrough, through)
			}
			through = c.Data.ClearedThrough
		}
	}
	if through != 10 {
		t.Fatalf("last logged clear %d", through)
	}
}

// send sends a text and fails the test if it cannot.
func (fx *fixture) send(t *testing.T, c chats.Caller, id int64, client, s string) chat.Message {
	t.Helper()
	m, _, err := fx.svc.Send(t.Context(), c, chats.SendInput{ConversationID: id, Draft: text(client, s)})
	if err != nil {
		t.Fatal(err)
	}
	return m
}
