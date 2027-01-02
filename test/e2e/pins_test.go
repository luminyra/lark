//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
)

// TestPinsAndSummaries pins over pier, lists pinned first with summaries
// over HTTP, and follows a pin to bob's other device by sync.
func TestPinsAndSummaries(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	var ids []int64
	for _, peer := range []string{"carol", "dave", "erin"} {
		var first chatv1.SendMessageResponse
		e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
			PeerId: peer, ClientMsgId: "m-" + peer, Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "hi " + peer,
			Mentions: []string{peer},
		}, &first)
		ids = append(ids, first.GetMessage().GetConversationId())
	}
	var boot chatv1.SyncResponse
	e.must("alice", "a2", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{}, &boot)

	var pinned chatv1.SetPinnedResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_SET_PINNED, &chatv1.SetPinnedRequest{ConversationId: ids[0], Pinned: true}, &pinned)
	if pinned.GetPinTime() == nil {
		t.Fatalf("pin %v", &pinned)
	}
	var again chatv1.SetPinnedResponse
	if status, problem := e.api("alice", http.MethodPost, fmt.Sprintf("/v1/conversations/%d:setPinned", ids[0]), &chatv1.SetPinnedRequest{Pinned: true}, &again); status != http.StatusOK || !again.GetPinTime().AsTime().Equal(pinned.GetPinTime().AsTime()) {
		t.Fatalf("pin again: %d %v %v", status, problem, &again)
	}

	// The pinned first, then by update; one page at a time.
	var got []int64
	token := ""
	for {
		var page chatv1.ListConversationsResponse
		path := "/v1/conversations?page_size=1&order=CONVERSATION_ORDER_PINNED_FIRST&include_summary=true"
		if token != "" {
			path += "&page_token=" + token
		}
		if status, problem := e.api("alice", http.MethodGet, path, nil, &page); status != http.StatusOK {
			t.Fatalf("list: %d %v", status, problem)
		}
		for _, c := range page.GetConversations() {
			if c.GetSummary().GetLastMessage().GetText() != "hi "+c.GetPeerId() {
				t.Fatalf("summary of %d: %v", c.GetConversationId(), c.GetSummary())
			}
			got = append(got, c.GetConversationId())
		}
		if token = page.GetNextPageToken(); token == "" {
			break
		}
		if !strings.HasPrefix(token, "p1.") {
			t.Fatalf("token %q", token)
		}
	}
	if fmt.Sprint(got) != fmt.Sprint([]int64{ids[0], ids[2], ids[1]}) {
		t.Fatalf("order %v, want %v", got, []int64{ids[0], ids[2], ids[1]})
	}
	// The default order and its tokens are as they were.
	var plain chatv1.ListConversationsResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_LIST_CONVERSATIONS, &chatv1.ListConversationsRequest{PageSize: 1}, &plain)
	if plain.GetConversations()[0].GetConversationId() != ids[2] || plain.GetConversations()[0].GetSummary() != nil || strings.HasPrefix(plain.GetNextPageToken(), "p1.") {
		t.Fatalf("plain %v", &plain)
	}
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_LIST_CONVERSATIONS, &chatv1.ListConversationsRequest{
		PageSize: 1, PageToken: plain.GetNextPageToken(), Order: chatv1.ConversationOrder_CONVERSATION_ORDER_PINNED_FIRST,
	}, nil); code(err) != "LARK_INVALID_ARGUMENT" {
		t.Fatalf("a token of the other order: %v", err)
	}

	// carol's summary counts alice's mention until she reads it.
	var hers chatv1.Conversation
	e.must("carol", "c1", chatv1.Command_COMMAND_GET_CONVERSATION, &chatv1.GetConversationRequest{ConversationId: ids[0], IncludeSummary: true}, &hers)
	if hers.GetSummary().GetUnreadMentionCount() != 1 || hers.GetSummary().GetFirstUnreadMentionSeq() != 1 || hers.GetMembership().GetPinTime() != nil {
		t.Fatalf("carol %v", &hers)
	}

	// alice's other device hears of the pin.
	var synced chatv1.SyncResponse
	e.must("alice", "a2", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{Cursor: boot.GetCursor()}, &synced)
	var pins int
	for _, c := range synced.GetChanges() {
		if c.GetType() == chatv1.ChangeType_CHANGE_TYPE_PINNED && c.GetPinned() && c.GetConversationId() == ids[0] {
			pins++
		}
	}
	if pins != 1 {
		t.Fatalf("synced %v", &synced)
	}
}
