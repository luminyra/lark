//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
)

// TestSearchOverEveryTransport searches over pier and both HTTP routes.
func TestSearchOverEveryTransport(t *testing.T) {
	t.Parallel()
	e := start(t, settings{extra: "\n[search]\nenabled = true\ninterval = \"100ms\"\n"})
	id := e.group("alice", "bob").GetConversationId()
	other := e.group("alice", "bob").GetConversationId()
	first := e.send("alice", "a1", id, "m1", "😀 明天讨论数据库迁移")
	second := e.send("bob", "b1", other, "m2", "数据库 is slow")

	var found chatv1.SearchMessagesResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_SEARCH_MESSAGES, &chatv1.SearchMessagesRequest{Query: "数据库", PageSize: 1}, &found)
	if len(found.GetHits()) != 1 || found.GetHits()[0].GetMessage().GetMessageId() != second.GetMessageId() || found.GetNextPageToken() == "" {
		t.Fatalf("pier: %v", &found)
	}
	var next chatv1.SearchMessagesResponse
	if status, problem := e.api("bob", http.MethodPost, "/v1/messages:search", &chatv1.SearchMessagesRequest{Query: "数据库", PageSize: 1, PageToken: found.GetNextPageToken()}, &next); status != http.StatusOK {
		t.Fatalf("http: %d %v", status, problem)
	}
	if len(next.GetHits()) != 1 || next.GetNextPageToken() != "" {
		t.Fatalf("http: %v", &next)
	}
	hit := next.GetHits()[0]
	if h := hit.GetHighlights(); hit.GetMessage().GetMessageId() != first.GetMessageId() || len(h) != 1 ||
		h[0].GetField() != chatv1.SearchField_SEARCH_FIELD_TEXT || h[0].GetStart() != 7 || h[0].GetEnd() != 10 {
		t.Fatalf("hit %v", hit)
	}
	var within chatv1.SearchMessagesResponse
	path := fmt.Sprintf("/v1/conversations/%d/messages:search", other)
	if status, _ := e.api("alice", http.MethodPost, path, &chatv1.SearchMessagesRequest{Query: "数据库"}, &within); status != http.StatusOK || len(within.GetHits()) != 1 {
		t.Fatalf("within: %d %v", status, &within)
	}
	if status, _ := e.api("alice", http.MethodPost, "/v1/messages:search", &chatv1.SearchMessagesRequest{Query: "…"}, nil); status != http.StatusBadRequest {
		t.Fatalf("no words: %d", status)
	}
	if strings.Contains(e.log.String(), "讨论") || strings.Contains(e.log.String(), "query\":\"数") {
		t.Error("the log has what was searched")
	}
}

func TestSearchLimits(t *testing.T) {
	t.Parallel()
	off := start(t, settings{})
	if err := off.call("bob", "b1", chatv1.Command_COMMAND_SEARCH_MESSAGES, &chatv1.SearchMessagesRequest{Query: "x"}, nil); code(err) != "LARK_SEARCH_UNAVAILABLE" {
		t.Fatalf("off: %v", err)
	}
	if status, _ := off.api("bob", http.MethodPost, "/v1/messages:search", &chatv1.SearchMessagesRequest{Query: "x"}, nil); status != http.StatusBadRequest {
		t.Fatalf("off over http: %d", status)
	}
	on := start(t, settings{limits: "search_rate = 2\nsearch_window = \"1h\"", extra: "\n[search]\nenabled = true\n"})
	for range 2 {
		on.must("bob", "b1", chatv1.Command_COMMAND_SEARCH_MESSAGES, &chatv1.SearchMessagesRequest{Query: "x"}, &chatv1.SearchMessagesResponse{})
	}
	if err := on.call("bob", "b2", chatv1.Command_COMMAND_SEARCH_MESSAGES, &chatv1.SearchMessagesRequest{Query: "x"}, nil); code(err) != "LARK_RATE_LIMITED" {
		t.Fatalf("over the limit: %v", err)
	}
	if status, _ := on.api("bob", http.MethodPost, "/v1/messages:search", &chatv1.SearchMessagesRequest{Query: "x"}, nil); status != http.StatusTooManyRequests {
		t.Fatalf("over the limit over http: %d", status)
	}
	// Another user has their own.
	on.must("alice", "a1", chatv1.Command_COMMAND_SEARCH_MESSAGES, &chatv1.SearchMessagesRequest{Query: "x"}, &chatv1.SearchMessagesResponse{})
}
