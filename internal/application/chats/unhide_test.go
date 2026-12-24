//go:build integration

package chats_test

import (
	"slices"
	"testing"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

func TestUnhide(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")
	sent, _, err := fx.svc.Send(ctx, alice, chats.SendInput{PeerID: "bob", Draft: text("1", "hi")})
	if err != nil {
		t.Fatal(err)
	}
	id := sent.ConversationID
	listed := func(c chats.Caller) bool {
		t.Helper()
		views, _, err := fx.svc.List(ctx, c, 0, "")
		if err != nil {
			t.Fatal(err)
		}
		return len(views) == 1
	}
	wantErr(t, "a stranger", fx.svc.Unhide(ctx, caller("zed"), id), chat.ErrNotMember)
	wantErr(t, "another app", fx.svc.Unhide(ctx, chats.Caller{App: "other", User: "bob"}, id), chat.ErrNotFound)

	// One that is not hidden stays as it is, and its devices hear nothing.
	bobs, alices := last(t, fx, "bob"), last(t, fx, "alice")
	if err := fx.svc.Unhide(ctx, bob, id); err != nil || last(t, fx, "bob") != bobs {
		t.Fatalf("not hidden: %v, log %d after %d", err, last(t, fx, "bob"), bobs)
	}
	for _, c := range []chats.Caller{alice, bob} {
		if err := fx.svc.Hide(ctx, c, id); err != nil || listed(c) {
			t.Fatalf("%s hides: %v", c.User, err)
		}
	}
	for range 2 {
		if err := fx.svc.Unhide(ctx, bob, id); err != nil || !listed(bob) {
			t.Fatalf("bob shows it again: %v", err)
		}
	}
	// For bob alone, once, and without reading anything.
	if listed(alice) {
		t.Error("alice sees what she hid")
	}
	var types []chat.ChangeType
	for _, c := range fx.changes(t, "bob", bobs) {
		types = append(types, c.Type)
	}
	if !slices.Equal(types, []chat.ChangeType{chat.ChangeHidden, chat.ChangeUnhidden}) {
		t.Errorf("bob's log %v", types)
	}
	if got := fx.changes(t, "alice", alices); len(got) != 1 {
		t.Errorf("alice's log %+v", got)
	}
	v, err := fx.svc.Get(ctx, bob, id)
	if err != nil || v.Member.Hidden || v.Member.Unread(v.Conversation) != 1 {
		t.Errorf("bob's membership %+v, %v", v.Member, err)
	}
}
