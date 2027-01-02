//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
)

// TestClearHistoryOverEveryTransport clears bob's history over pier and
// HTTP and checks what he reads, syncs and is pushed after.
func TestClearHistoryOverEveryTransport(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	g := e.group("alice", "bob")
	id := g.GetConversationId()
	first := e.send("alice", "a1", id, "m1", "before")
	second := e.send("alice", "a1", id, "m2", "also before")
	bob := e.connect("bob", "b1")
	var boot chatv1.SyncResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{}, &boot)

	if err := e.call("bob", "b1", chatv1.Command_COMMAND_CLEAR_HISTORY, &chatv1.ClearHistoryRequest{ConversationId: id, ThroughSeq: 99}, nil); code(err) != "LARK_INVALID_ARGUMENT" {
		t.Fatalf("past the newest: %v", err)
	}
	var cleared chatv1.ClearHistoryResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_CLEAR_HISTORY, &chatv1.ClearHistoryRequest{ConversationId: id, ThroughSeq: first.GetSeq()}, &cleared)
	if cleared.GetClearedThrough() != first.GetSeq() || cleared.GetReadSeq() != first.GetSeq() || cleared.GetUnreadCount() != 1 {
		t.Fatalf("cleared %v", &cleared)
	}
	// An edit of what he cleared is pushed without its text.
	e.must("alice", "a1", chatv1.Command_COMMAND_EDIT_MESSAGE, &chatv1.EditMessageRequest{ConversationId: id, Seq: first.GetSeq(), Text: "secret"}, &chatv1.EditMessageResponse{})
	// Earlier messages may still be on their way to the new connection.
	edit := &chatv1.MessagePush{}
	for edit.GetMessage().GetKind() != chatv1.MessageKind_MESSAGE_KIND_EDIT {
		edit = push(bob, chatv1.Command_COMMAND_MESSAGE_PUSH, &chatv1.MessagePush{})
	}
	if edit.GetMessage().GetKind() != chatv1.MessageKind_MESSAGE_KIND_EDIT || edit.GetMessage().GetText() != "" || edit.GetMessage().GetTargetSeq() != first.GetSeq() {
		t.Fatalf("edit pushed %v", edit)
	}

	var res chatv1.ClearHistoryResponse
	path := fmt.Sprintf("/v1/conversations/%d:clearHistory", id)
	if status, problem := e.api("bob", http.MethodPost, path, &chatv1.ClearHistoryRequest{ThroughSeq: second.GetSeq()}, &res); status != http.StatusOK || res.GetClearedThrough() != second.GetSeq() {
		t.Fatalf("http: %d %v %v", status, problem, &res)
	}
	var page chatv1.PullMessagesResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: id, FromSeq: 1, Limit: 50}, &page)
	if slices.ContainsFunc(page.GetMessages(), func(m *chatv1.Message) bool { return m.GetSeq() <= second.GetSeq() || m.GetText() == "secret" }) {
		t.Fatalf("bob pulls %v", &page)
	}
	var conv chatv1.Conversation
	e.must("bob", "b1", chatv1.Command_COMMAND_GET_CONVERSATION, &chatv1.GetConversationRequest{ConversationId: id}, &conv)
	if conv.GetMembership().GetClearedThrough() != second.GetSeq() {
		t.Fatalf("bob's membership %v", conv.GetMembership())
	}
	var synced chatv1.SyncResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{Cursor: boot.GetCursor(), Limit: 100}, &synced)
	var clears []int64
	for _, c := range synced.GetChanges() {
		if c.GetType() == chatv1.ChangeType_CHANGE_TYPE_CLEARED {
			clears = append(clears, c.GetClearedThrough())
		}
	}
	if !slices.Equal(clears, []int64{first.GetSeq(), second.GetSeq()}) {
		t.Fatalf("synced clears %v in %v", clears, &synced)
	}
	// alice keeps her history.
	var hers chatv1.PullMessagesResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: id, FromSeq: 1, Limit: 50}, &hers)
	if !slices.ContainsFunc(hers.GetMessages(), func(m *chatv1.Message) bool { return m.GetSeq() == first.GetSeq() }) {
		t.Fatalf("alice pulls %v", &hers)
	}
}
