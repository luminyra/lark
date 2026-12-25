//go:build integration

package chats_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

var admin = chats.Admin{App: "app", Name: "backend"}

func TestDirectAccessDecisions(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()

	for name, args := range map[string][3]string{
		"no user":  {"", "bob"},
		"no peer":  {"alice", ""},
		"oneself":  {"alice", "alice"},
		"bad user": {"a b", "bob"},
	} {
		_, _, err := fx.svc.SetDirectAccess(ctx, admin, args[0], args[1], true, 1)
		wantErr(t, name, err, chat.ErrInvalid)
		_, err = fx.svc.GetDirectAccess(ctx, admin, args[0], args[1])
		wantErr(t, name+" read", err, chat.ErrInvalid)
	}
	_, _, err := fx.svc.SetDirectAccess(ctx, admin, "alice", "bob", true, 0)
	wantErr(t, "revision 0", err, chat.ErrInvalid)

	state, err := fx.svc.GetDirectAccess(ctx, admin, "alice", "bob")
	if err != nil || state.Decision != nil || !state.Allowed || state.Mode != chat.AccessOpen {
		t.Fatalf("no decision yet: %+v, %v", state, err)
	}
	steps := []struct {
		allow    bool
		revision int64
		applied  bool
		allowed  bool
		revInEff int64
		err      error
	}{
		{false, 5, true, false, 5, nil},
		{false, 5, false, false, 5, nil},                   // a replay
		{true, 4, false, false, 5, nil},                    // late: the denial stays
		{true, 5, false, false, 5, chat.ErrAccessConflict}, // same revision, other outcome
		{true, 6, true, true, 6, nil},                      // a newer allowance
		{false, 7, true, false, 7, nil},                    // and a newer denial
	}
	for i, step := range steps {
		// The pair in either order is the same pair.
		user, peer := "alice", "bob"
		if i%2 == 1 {
			user, peer = peer, user
		}
		state, applied, err := fx.svc.SetDirectAccess(ctx, admin, user, peer, step.allow, step.revision)
		if !errors.Is(err, step.err) || (step.err == nil) != (err == nil) {
			t.Fatalf("step %d: %v, want %v", i, err, step.err)
		}
		if err != nil {
			continue
		}
		if applied != step.applied || state.Allowed != step.allowed || state.Decision.Revision != step.revInEff {
			t.Fatalf("step %d: %+v applied=%v", i, state, applied)
		}
	}
	got, err := fx.svc.GetDirectAccess(ctx, admin, "bob", "alice")
	if err != nil || got.Allowed || got.Decision.Revision != 7 || got.Decision.UpdatedAt.IsZero() {
		t.Fatalf("read back %+v, %v", got, err)
	}
	// Apps are apart: the same pair elsewhere has no decision.
	other, err := fx.svc.GetDirectAccess(ctx, chats.Admin{App: "other"}, "alice", "bob")
	if err != nil || other.Decision != nil || !other.Allowed {
		t.Fatalf("other app %+v, %v", other, err)
	}
	fx.faults(t, "SetDirectAccess", func() error {
		_, _, err := fx.svc.SetDirectAccess(ctx, admin, "carol", "dave", true, 1)
		return err
	})
	fx.faults(t, "GetDirectAccess", func() error {
		_, err := fx.svc.GetDirectAccess(ctx, admin, "carol", "dave")
		return err
	})
}

// TestRevokedPairsCannotWrite checks every write path of a direct
// conversation against a denial, in an existing conversation and a new one,
// and that reading, recalling and the reader's own state still work.
func TestRevokedPairsCannotWrite(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")
	first, _, err := fx.svc.Send(ctx, alice, chats.SendInput{PeerID: "bob", Draft: text("m1", "hello")})
	if err != nil {
		t.Fatal(err)
	}
	d := first.ConversationID
	if _, _, err := fx.svc.SetDirectAccess(ctx, admin, "alice", "bob", false, 1); err != nil {
		t.Fatal(err)
	}

	_, _, err = fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: d, Draft: text("m2", "still there?")})
	wantErr(t, "send in the existing conversation", err, chat.ErrContactDenied)
	_, _, err = fx.svc.Send(ctx, bob, chats.SendInput{PeerID: "alice", Draft: text("b1", "hi")})
	wantErr(t, "send by peer_id", err, chat.ErrContactDenied)
	_, err = fx.svc.Edit(ctx, alice, d, first.Seq, chats.EditInput{Text: "edited"})
	wantErr(t, "edit", err, chat.ErrContactDenied)
	err = fx.svc.Typing(ctx, bob, d, true)
	wantErr(t, "typing", err, chat.ErrContactDenied)
	_, err = fx.svc.CreateUpload(ctx, alice, chats.UploadInput{ConversationID: d, Kind: chat.File, ContentType: "text/plain", Size: 1})
	wantErr(t, "upload", err, chat.ErrContactDenied)

	// A retry of the message sent before the denial gets that message, and
	// stages nothing.
	staged := len(fx.events.messages)
	again, dup, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: d, Draft: text("m1", "hello")})
	if err != nil || !dup || again.Seq != first.Seq || len(fx.events.messages) != staged {
		t.Fatalf("retry after the denial: %+v dup=%v %v", again, dup, err)
	}
	// The existing conversation still opens, and its history reads.
	view, err := fx.svc.CreateDirect(ctx, bob, "alice")
	if err != nil || view.Conversation.ID != d {
		t.Fatalf("open the existing conversation: %+v, %v", view, err)
	}
	pulled, err := fx.svc.Pull(ctx, bob, d, 0, 0, true)
	if err != nil || len(pulled.Messages) != 1 {
		t.Fatalf("history: %+v, %v", pulled, err)
	}
	// Reading moves bob's own position without a receipt to alice.
	receipts := len(fx.events.receipts)
	if seq, _, err := fx.svc.MarkRead(ctx, bob, d, 0); err != nil || seq != first.Seq {
		t.Fatalf("mark read: %d, %v", seq, err)
	}
	if len(fx.events.receipts) != receipts {
		t.Error("a receipt went to a revoked pair")
	}
	// Recalling one's own message stays possible.
	if _, err := fx.svc.Recall(ctx, alice, d, first.Seq); err != nil {
		t.Fatalf("recall: %v", err)
	}
	// A pair that never talked cannot start.
	if _, _, err := fx.svc.SetDirectAccess(ctx, admin, "alice", "carol", false, 1); err != nil {
		t.Fatal(err)
	}
	_, err = fx.svc.CreateDirect(ctx, alice, "carol")
	wantErr(t, "create a denied conversation", err, chat.ErrContactDenied)
	if views, _, _ := fx.svc.List(ctx, caller("carol"), 0, ""); len(views) != 0 {
		t.Fatal("a denied conversation was created")
	}
	// Groups are not direct conversations: a denied pair still talks there.
	g, err := fx.svc.CreateGroup(ctx, alice, chats.GroupInput{Name: "Team", MemberIDs: []string{"bob"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.svc.Send(ctx, bob, chats.SendInput{ConversationID: g.Conversation.ID, Draft: text("g1", "hi")}); err != nil {
		t.Fatalf("group send: %v", err)
	}

	// Allowed again with a newer revision, both conversations work.
	if _, _, err := fx.svc.SetDirectAccess(ctx, admin, "alice", "bob", true, 2); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fx.svc.Send(ctx, bob, chats.SendInput{PeerID: "alice", Draft: text("b2", "back")}); err != nil {
		t.Fatalf("send after the allowance: %v", err)
	}
	if err := fx.svc.Typing(ctx, bob, d, true); err != nil {
		t.Fatalf("typing after the allowance: %v", err)
	}
	fx.faults(t, "MarkRead with a receipt", func() error {
		_, _, err := fx.svc.MarkRead(ctx, alice, d, 0)
		return err
	})
}

func TestRestrictedApps(t *testing.T) {
	fx := setup(t, func(o *chats.Options) {
		rules(o).DirectAccess, rules(o).DirectReceipts = chat.AccessRestricted, false
		o.Apps.(*served).plain = &serving().app
	})
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")
	_, _, err := fx.svc.Send(ctx, alice, chats.SendInput{PeerID: "bob", Draft: text("m1", "hi")})
	wantErr(t, "a pair without a decision", err, chat.ErrContactDenied)
	_, err = fx.svc.CreateDirect(ctx, alice, "bob")
	wantErr(t, "create without a decision", err, chat.ErrContactDenied)
	state, err := fx.svc.GetDirectAccess(ctx, admin, "alice", "bob")
	if err != nil || state.Allowed || state.Mode != chat.AccessRestricted {
		t.Fatalf("state %+v, %v", state, err)
	}
	if _, _, err := fx.svc.SetDirectAccess(ctx, admin, "bob", "alice", true, 1); err != nil {
		t.Fatal(err)
	}
	m, _, err := fx.svc.Send(ctx, alice, chats.SendInput{PeerID: "bob", Draft: text("m1", "hi")})
	if err != nil {
		t.Fatal(err)
	}
	// Receipts are off in this app's direct conversations; the reader's
	// change log still records the position.
	if _, _, err := fx.svc.MarkRead(ctx, bob, m.ConversationID, 0); err != nil {
		t.Fatal(err)
	}
	if len(fx.events.receipts) != 0 {
		t.Error("a receipt with direct receipts off")
	}
	changes, err := fx.store.Changes(ctx, "app", "bob", 0, 10)
	if err != nil || changes[len(changes)-1].Type != chat.ChangeRead {
		t.Fatalf("bob's changes %+v, %v", changes, err)
	}
	// Other apps keep their own, open, rules.
	if _, _, err := fx.svc.Send(ctx, chats.Caller{App: "other", User: "alice"}, chats.SendInput{PeerID: "bob", Draft: text("m1", "hi")}); err != nil {
		t.Fatalf("other app: %v", err)
	}
}

// TestRevocationWaitsForSends holds a revocation's transaction open with
// the pair locked: a send on another connection waits for it, and then
// fails, since the decision it reads is the one that committed.
func TestRevocationWaitsForSends(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	first, _, err := fx.svc.Send(ctx, caller("alice"), chats.SendInput{PeerID: "bob", Draft: text("m1", "hi")})
	if err != nil {
		t.Fatal(err)
	}
	locked, release := make(chan struct{}), make(chan struct{})
	revoked := make(chan error, 1)
	go func() {
		revoked <- fx.store.Tx(ctx, func(ctx context.Context) error {
			if _, err := fx.store.LockPair(ctx, "app", chat.DirectKey("alice", "bob")); err != nil {
				return err
			}
			if _, err := fx.store.PutDirectAccess(ctx, chat.DirectAccess{App: "app", Key: chat.DirectKey("alice", "bob"), Revision: 1}); err != nil {
				return err
			}
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	sent := make(chan error, 1)
	go func() {
		_, _, err := fx.svc.Send(ctx, caller("bob"), chats.SendInput{ConversationID: first.ConversationID, Draft: text("b1", "racing")})
		sent <- err
	}()
	select {
	case err := <-sent:
		t.Fatalf("the send did not wait for the revocation: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-revoked; err != nil {
		t.Fatal(err)
	}
	wantErr(t, "send after the revocation committed", <-sent, chat.ErrContactDenied)
}

// TestConcurrentSendsAndRevocation races sends of both users, over many
// connections, with a revocation: each send either committed before the
// revocation, and is in the history, or is refused; none starts after it
// and lands.
func TestConcurrentSendsAndRevocation(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	first, _, err := fx.svc.Send(ctx, caller("alice"), chats.SendInput{PeerID: "bob", Draft: text("m0", "hi")})
	if err != nil {
		t.Fatal(err)
	}
	var (
		wg              sync.WaitGroup
		revokedAt       atomic.Int64
		sentAfter, sent atomic.Int64
		denied          atomic.Int64
	)
	for w := range 6 {
		who := []string{"alice", "bob"}[w%2]
		wg.Go(func() {
			for i := range 15 {
				start := time.Now().UnixNano()
				_, _, err := fx.svc.Send(ctx, caller(who), chats.SendInput{ConversationID: first.ConversationID, Draft: text(fmt.Sprintf("%d-%d", w, i), "x")})
				switch {
				case err == nil:
					sent.Add(1)
					if at := revokedAt.Load(); at != 0 && start > at {
						sentAfter.Add(1)
					}
				case errors.Is(err, chat.ErrContactDenied):
					denied.Add(1)
				default:
					t.Error(err)
					return
				}
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	if _, _, err := fx.svc.SetDirectAccess(ctx, admin, "alice", "bob", false, 1); err != nil {
		t.Fatal(err)
	}
	revokedAt.Store(time.Now().UnixNano())
	wg.Wait()
	if sentAfter.Load() != 0 {
		t.Fatalf("%d sends that started after the revocation landed", sentAfter.Load())
	}
	if denied.Load() == 0 {
		t.Fatal("no send was refused")
	}
	pulled, err := fx.svc.Pull(ctx, caller("bob"), first.ConversationID, 1, 200, false)
	if err != nil || int64(len(pulled.Messages)) != 1+sent.Load() {
		t.Fatalf("history holds %d messages, %d were sent: %v", len(pulled.Messages), 1+sent.Load(), err)
	}
}
