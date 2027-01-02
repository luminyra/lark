//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"google.golang.org/protobuf/proto"
)

// TestMarkUnread marks a conversation unread over pier and HTTP, and
// follows the mark to bob's other device, his badge, and its end.
func TestMarkUnread(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	team := e.group("alice", "bob").GetConversationId()
	other := e.group("alice", "bob").GetConversationId()
	alice, second := e.connect("alice", "a1"), e.connect("bob", "b2")
	// noticed waits for the notice of a change, past those before it.
	noticed := func(want chatv1.ChangeType) {
		t.Helper()
		second.expect(func(f moorFrame) bool {
			var n chatv1.ChangeNotice
			return f.Kind == pushKind && f.Command == uint32(chatv1.Command_COMMAND_CHANGE_NOTICE) &&
				proto.Unmarshal(f.Payload, &n) == nil && n.GetType() == want && n.GetConversationId() == team
		})
	}
	e.ward.setTargets("bob", target("phone", "fcm", "tok", ""))
	m := e.send("alice", "a1", team, "m1", "tea?")
	if n := e.push.next(t).Notification; n.Badge == nil || *n.Badge != 1 {
		t.Errorf("badge %v", n.Badge)
	}
	e.must("bob", "b1", chatv1.Command_COMMAND_MARK_READ, &chatv1.MarkReadRequest{ConversationId: team}, &chatv1.MarkReadResponse{})
	push(alice, chatv1.Command_COMMAND_READ_RECEIPT, &chatv1.ReadReceipt{})
	noticed(chatv1.ChangeType_CHANGE_TYPE_READ)
	var boot chatv1.SyncResponse
	e.must("bob", "b2", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{}, &boot)

	e.must("bob", "b1", chatv1.Command_COMMAND_MARK_UNREAD, &chatv1.MarkUnreadRequest{ConversationId: team}, &chatv1.MarkUnreadResponse{})
	noticed(chatv1.ChangeType_CHANGE_TYPE_MARKED_UNREAD)
	path := fmt.Sprintf("/v1/conversations/%d", team)
	if status, problem := e.api("bob", http.MethodPost, path+":markUnread", &chatv1.MarkUnreadRequest{}, nil); status != http.StatusOK {
		t.Fatalf("again: %d %v", status, problem)
	}
	var c chatv1.Conversation
	if status, _ := e.api("bob", http.MethodGet, path, nil, &c); status != http.StatusOK || !c.GetMembership().GetMarkedUnread() || c.GetMembership().GetUnreadCount() != 0 || c.GetMembership().GetReadSeq() != m.GetSeq() {
		t.Fatalf("marked: %d %v", status, &c)
	}
	// A message elsewhere brings a badge of itself and the mark.
	e.send("alice", "a1", other, "m1", "hello")
	if n := e.push.next(t).Notification; n.Badge == nil || *n.Badge != 2 {
		t.Errorf("badge %v", n.Badge)
	}

	// Reading ends it, though the position stays where it was.
	var read chatv1.MarkReadResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_MARK_READ, &chatv1.MarkReadRequest{ConversationId: team}, &read)
	if read.GetReadSeq() != m.GetSeq() {
		t.Fatalf("read %v", &read)
	}
	noticed(chatv1.ChangeType_CHANGE_TYPE_READ)
	// alice heard neither of the mark nor of its end.
	alice.quiet(chatv1.Command_COMMAND_READ_RECEIPT, 200*time.Millisecond)
	var synced chatv1.SyncResponse
	e.must("bob", "b2", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{Cursor: boot.GetCursor()}, &synced)
	if got := synced.GetChanges(); len(got) != 2 || got[0].GetType() != chatv1.ChangeType_CHANGE_TYPE_MARKED_UNREAD ||
		got[1].GetType() != chatv1.ChangeType_CHANGE_TYPE_READ || got[1].GetReadSeq() != m.GetSeq() {
		t.Fatalf("synced %v", &synced)
	}
	e.must("bob", "b2", chatv1.Command_COMMAND_GET_CONVERSATION, &chatv1.GetConversationRequest{ConversationId: team}, &c)
	if c.GetMembership().GetMarkedUnread() {
		t.Error("still marked")
	}
}
