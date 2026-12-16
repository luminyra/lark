//go:build integration

package chats_test

import (
	"sync"
	"testing"

	"github.com/luminyra/lark/internal/application/chats"
	"github.com/luminyra/lark/internal/domain/chat"
)

// TestFirstMessageIsAtomic checks that a first message sent by peer_id
// creates the direct conversation in its own transaction: an invalid one
// leaves no conversation, membership, change or announcement behind.
func TestFirstMessageIsAtomic(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	alice, bob := caller("alice"), caller("bob")

	bad := []chat.Draft{
		// An attachment of another conversation fails once the new
		// conversation's ID is known.
		{ClientMsgID: "a1", Kind: chat.Image, Content: chat.Content{Attachment: &chat.Attachment{Key: "app/999999/x"}}},
		{ClientMsgID: "a2", Kind: chat.Text, Content: chat.Content{Text: "hi"}, ReplyToSeq: 5},
	}
	for _, d := range bad {
		if _, _, err := fx.svc.Send(ctx, alice, chats.SendInput{PeerID: "bob", Draft: d}); err == nil {
			t.Fatalf("invalid first message %q sent", d.ClientMsgID)
		}
	}
	for _, who := range []chats.Caller{alice, bob} {
		views, _, err := fx.svc.List(ctx, who, 0, "")
		if err != nil || len(views) != 0 {
			t.Fatalf("%s lists %d conversations after failed first messages: %v", who.User, len(views), err)
		}
		head, err := fx.store.LastChange(ctx, "app", who.User)
		if err != nil || head != 0 {
			t.Fatalf("%s's change log reached %d after failed first messages: %v", who.User, head, err)
		}
	}

	// The same message, valid, creates the conversation and posts as seq 1.
	m, dup, err := fx.svc.Send(ctx, alice, chats.SendInput{PeerID: "bob", Draft: text("a3", "hello")})
	if err != nil || dup || m.Seq != 1 {
		t.Fatalf("first message %+v dup=%v: %v", m, dup, err)
	}
	// The peer_id of a request that names the conversation is ignored.
	m2, _, err := fx.svc.Send(ctx, alice, chats.SendInput{ConversationID: m.ConversationID, PeerID: "carol", Draft: text("a4", "again")})
	if err != nil || m2.ConversationID != m.ConversationID || m2.Seq != 2 {
		t.Fatalf("second message %+v: %v", m2, err)
	}
	if _, err := fx.svc.Get(ctx, caller("carol"), m.ConversationID); err == nil {
		t.Fatal("carol became a member through peer_id")
	}
}

// TestConcurrentFirstMessagesShareOneConversation sends the first messages
// of both users of a pair at once, by peer_id: both land, numbered, in one
// conversation.
func TestConcurrentFirstMessagesShareOneConversation(t *testing.T) {
	fx := setup(t, nil)
	ctx := t.Context()
	const rounds = 8
	for i := range rounds {
		a, b := caller("a"+string(rune('0'+i))), caller("b"+string(rune('0'+i)))
		var wg sync.WaitGroup
		results := make([]chat.Message, 2)
		failures := make([]error, 2)
		for j, pair := range [][2]chats.Caller{{a, b}, {b, a}} {
			wg.Go(func() {
				results[j], _, failures[j] = fx.svc.Send(ctx, pair[0], chats.SendInput{PeerID: pair[1].User, Draft: text("first", "hi")})
			})
		}
		wg.Wait()
		for _, err := range failures {
			if err != nil {
				t.Fatal(err)
			}
		}
		if results[0].ConversationID != results[1].ConversationID {
			t.Fatalf("round %d: two conversations %d and %d", i, results[0].ConversationID, results[1].ConversationID)
		}
		if results[0].Seq+results[1].Seq != 3 {
			t.Fatalf("round %d: seqs %d and %d", i, results[0].Seq, results[1].Seq)
		}
		views, _, err := fx.svc.List(ctx, a, 0, "")
		if err != nil || len(views) != 1 || views[0].Conversation.MaxSeq != 2 {
			t.Fatalf("round %d: %+v, %v", i, views, err)
		}
	}
}
