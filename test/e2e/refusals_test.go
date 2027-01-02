//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"github.com/luminyra/seal/pass"
	"google.golang.org/protobuf/proto"
)

// TestStrangersAreRefused calls every method as a user who is not a member,
// over both transports.
func TestStrangersAreRefused(t *testing.T) {
	t.Parallel()
	e := start(t, settings{extra: "\n[search]\nenabled = true\n\n[reactions]\nenabled = true\n"})
	g := e.group("alice", "bob")
	id := g.GetConversationId()
	p := func(format string, args ...any) string {
		return fmt.Sprintf("/v1/conversations/%d", id) + fmt.Sprintf(format, args...)
	}
	name := "x"
	for _, c := range []struct {
		method, path string
		body         proto.Message
	}{
		{http.MethodPost, p("/messages"), &chatv1.SendMessageRequest{ClientMsgId: "1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "x"}},
		{http.MethodGet, p("/messages"), nil},
		{http.MethodPost, p("/messages:search"), &chatv1.SearchMessagesRequest{Query: "x"}},
		{http.MethodPost, p(":markRead"), &chatv1.MarkReadRequest{}},
		{http.MethodPost, p(":markUnread"), &chatv1.MarkUnreadRequest{}},
		{http.MethodPost, p(":typing"), &chatv1.TypingRequest{}},
		{http.MethodPost, "/v1/sync", &chatv1.SyncRequest{Cursor: "x"}},
		{http.MethodPost, p("/messages/1:recall"), &chatv1.RecallMessageRequest{}},
		{http.MethodPost, p("/messages/1:edit"), &chatv1.EditMessageRequest{Text: "x"}},
		{http.MethodPost, p("/messages/1:addReaction"), &chatv1.AddReactionRequest{Emoji: "👍"}},
		{http.MethodPost, p("/messages/1:removeReaction"), &chatv1.RemoveReactionRequest{Emoji: "👍"}},
		{http.MethodGet, p("/messages/1/reactions"), nil},
		{http.MethodPost, "/v1/conversations:direct", &chatv1.CreateDirectConversationRequest{PeerId: "mallory"}},
		{http.MethodPost, "/v1/conversations:group", &chatv1.CreateGroupRequest{}},
		{http.MethodGet, p(""), nil},
		{http.MethodGet, "/v1/conversations?page_token=%25", nil},
		{http.MethodPost, p(":update"), &chatv1.UpdateGroupRequest{Name: &name}},
		{http.MethodPost, p(":disband"), &chatv1.DisbandGroupRequest{}},
		{http.MethodPost, p(":hide"), &chatv1.HideConversationRequest{}},
		{http.MethodPost, p(":unhide"), &chatv1.UnhideConversationRequest{}},
		{http.MethodPost, p(":setMuted"), &chatv1.SetMutedRequest{}},
		{http.MethodGet, p("/members"), nil},
		{http.MethodPost, p("/members"), &chatv1.AddMembersRequest{UserIds: []string{"x"}}},
		{http.MethodPost, p("/members/bob:remove"), &chatv1.RemoveMemberRequest{}},
		{http.MethodPost, p(":leave"), &chatv1.LeaveConversationRequest{}},
		{http.MethodPost, p("/members/bob:setRole"), &chatv1.SetMemberRoleRequest{Role: chatv1.Role_ROLE_ADMIN}},
		{http.MethodPost, p(":transferOwnership"), &chatv1.TransferOwnershipRequest{UserId: "bob"}},
		{http.MethodPost, p("/members/bob:silence"), &chatv1.SetMemberSilenceRequest{Clear: true}},
		{http.MethodPost, p(":setPinned"), &chatv1.SetPinnedRequest{Pinned: true}},
		{http.MethodGet, "/v1/conversations?order=CONVERSATION_ORDER_PINNED_FIRST&page_token=x", nil},
		{http.MethodPost, p(":clearHistory"), &chatv1.ClearHistoryRequest{ThroughSeq: 1}},
		{http.MethodPost, p(":setSilence"), &chatv1.SetGroupSilenceRequest{SilenceAll: true}},
		{http.MethodPost, p("/uploads"), &chatv1.CreateUploadRequest{Kind: chatv1.MessageKind_MESSAGE_KIND_IMAGE, ContentType: "image/png", Size: 1}},
		{http.MethodGet, p("/downloads?key=x"), nil},
	} {
		if status, _ := e.api("mallory", c.method, c.path, c.body, nil); status/100 != 4 {
			t.Errorf("%s %s: %d", c.method, c.path, status)
		}
	}
	for command, in := range map[chatv1.Command]proto.Message{
		chatv1.Command_COMMAND_SEND_MESSAGE:        &chatv1.SendMessageRequest{ConversationId: id, ClientMsgId: "1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "x"},
		chatv1.Command_COMMAND_MARK_READ:           &chatv1.MarkReadRequest{ConversationId: id},
		chatv1.Command_COMMAND_MARK_UNREAD:         &chatv1.MarkUnreadRequest{ConversationId: id},
		chatv1.Command_COMMAND_UNHIDE_CONVERSATION: &chatv1.UnhideConversationRequest{ConversationId: id},
		chatv1.Command_COMMAND_TYPING:              &chatv1.TypingRequest{ConversationId: id},
		chatv1.Command_COMMAND_SYNC:                &chatv1.SyncRequest{Cursor: "x"},
		chatv1.Command_COMMAND_PULL_MESSAGES:       &chatv1.PullMessagesRequest{ConversationId: id},
		chatv1.Command_COMMAND_SEARCH_MESSAGES:     &chatv1.SearchMessagesRequest{ConversationId: id, Query: "x"},
		chatv1.Command_COMMAND_ADD_REACTION:        &chatv1.AddReactionRequest{ConversationId: id, Seq: 1, Emoji: "👍"},
		chatv1.Command_COMMAND_REMOVE_REACTION:     &chatv1.RemoveReactionRequest{ConversationId: id, Seq: 1, Emoji: "👍"},
		chatv1.Command_COMMAND_LIST_REACTIONS:      &chatv1.ListReactionsRequest{ConversationId: id, Seq: 1},
		chatv1.Command_COMMAND_RECALL_MESSAGE:      &chatv1.RecallMessageRequest{ConversationId: id, Seq: 1},
		chatv1.Command_COMMAND_EDIT_MESSAGE:        &chatv1.EditMessageRequest{ConversationId: id, Seq: 1, Text: "x"},
		chatv1.Command_COMMAND_SET_MEMBER_SILENCE:  &chatv1.SetMemberSilenceRequest{ConversationId: id, UserId: "bob", Clear: true},
		chatv1.Command_COMMAND_SET_PINNED:          &chatv1.SetPinnedRequest{ConversationId: id, Pinned: true},
		chatv1.Command_COMMAND_CLEAR_HISTORY:       &chatv1.ClearHistoryRequest{ConversationId: id, ThroughSeq: 1},
		chatv1.Command_COMMAND_SET_GROUP_SILENCE:   &chatv1.SetGroupSilenceRequest{ConversationId: id, SilenceAll: true},
	} {
		if err := e.call("mallory", "m1", command, in, nil); code(err) == "" {
			t.Errorf("%v: %v", command, err)
		}
	}
}

// TestGatewayIdentity calls lark as quay forwards HTTP requests, with a
// signed identity and no token, and refuses identities nobody signed.
func TestGatewayIdentity(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	e.viaGateway = true
	g := e.group("alice", "bob")
	if g.GetMemberCount() != 2 {
		t.Fatalf("group %v", g)
	}

	// A signature with another secret is refused, and so is a socket
	// request whose identity is not signed.
	forger, err := pass.NewSigner(pass.SignerConfig{Secret: []byte(strings.Repeat("f", 32))})
	if err != nil {
		t.Fatal(err)
	}
	e.gateway = forger
	if status, _ := e.api("alice", http.MethodGet, "/v1/conversations", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("forged identity: %d", status)
	}
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_SYNC, &chatv1.SyncRequest{}, nil); code(err) != "LARK_UNAUTHENTICATED" {
		t.Fatalf("forged socket identity: %v", err)
	}
}
