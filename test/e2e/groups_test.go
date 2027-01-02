//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
)

func reason(problem map[string]any) string {
	details, _ := problem["details"].([]any)
	for _, d := range details {
		if info, ok := d.(map[string]any); ok {
			if r, ok := info["reason"].(string); ok {
				return r
			}
		}
	}
	return fmt.Sprint(problem)
}

func TestGroups(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	g := e.group("alice", "bob", "carol")
	if g.GetType() != chatv1.ConversationType_CONVERSATION_TYPE_GROUP || g.GetMemberCount() != 3 || g.GetOwnerId() != "alice" ||
		g.GetMembership().GetRole() != chatv1.Role_ROLE_OWNER || g.GetMaxSeq() != 1 {
		t.Fatalf("group %v", g)
	}
	id := g.GetConversationId()
	path := func(format string, args ...any) string {
		return fmt.Sprintf("/v1/conversations/%d", id) + fmt.Sprintf(format, args...)
	}

	// Members are listed in the order they joined, a page at a time.
	var members chatv1.ListMembersResponse
	e.api("bob", http.MethodGet, path("/members?page_size=2"), nil, &members)
	if len(members.GetMembers()) != 2 || members.GetMembers()[0].GetUserId() != "alice" || members.GetNextPageToken() == "" {
		t.Fatalf("members %v", &members)
	}
	var rest chatv1.ListMembersResponse
	e.api("bob", http.MethodGet, path("/members?page_size=2&page_token=%s", members.GetNextPageToken()), nil, &rest)
	if len(rest.GetMembers()) != 1 || rest.GetNextPageToken() != "" {
		t.Fatalf("second page %v", &rest)
	}

	// Members may add members, up to groups.max_members, which is 6.
	var added chatv1.AddMembersResponse
	if status, problem := e.api("bob", http.MethodPost, path("/members"), &chatv1.AddMembersRequest{UserIds: []string{"dave", "carol", "erin"}}, &added); status != http.StatusOK {
		t.Fatalf("add: %d %v", status, problem)
	}
	if !slices.Equal(added.GetAddedIds(), []string{"dave", "erin"}) {
		t.Fatalf("added %v", added.GetAddedIds())
	}
	if status, problem := e.api("bob", http.MethodPost, path("/members"), &chatv1.AddMembersRequest{UserIds: []string{"f1", "f2"}}, nil); status != http.StatusBadRequest || reason(problem) != "LARK_GROUP_FULL" {
		t.Fatalf("over the limit: %d %v", status, problem)
	}

	// Roles: only the owner promotes; admins remove members, not admins.
	if status, problem := e.api("bob", http.MethodPost, path("/members/carol:setRole"), &chatv1.SetMemberRoleRequest{Role: chatv1.Role_ROLE_ADMIN}, nil); status != http.StatusForbidden {
		t.Fatalf("bob promotes: %d %v", status, problem)
	}
	if status, problem := e.api("alice", http.MethodPost, path("/members/bob:setRole"), &chatv1.SetMemberRoleRequest{Role: chatv1.Role_ROLE_ADMIN}, nil); status != http.StatusOK {
		t.Fatalf("alice promotes: %d %v", status, problem)
	}
	if status, problem := e.api("bob", http.MethodPost, path("/members/erin:remove"), &chatv1.RemoveMemberRequest{}, nil); status != http.StatusOK {
		t.Fatalf("bob removes erin: %d %v", status, problem)
	}
	if status, _ := e.api("erin", http.MethodGet, path(""), nil, nil); status != http.StatusForbidden {
		t.Fatalf("erin still reads: %d", status)
	}
	// A removed member can no longer send.
	err := e.call("erin", "e1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{ConversationId: id, ClientMsgId: "x", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "hi"}, nil)
	if code(err) != "LARK_NOT_MEMBER" {
		t.Fatalf("erin sends: %v", err)
	}

	// Name and picture.
	name := "Renamed"
	var updated chatv1.Conversation
	if status, problem := e.api("bob", http.MethodPost, path(":update"), &chatv1.UpdateGroupRequest{Name: &name}, &updated); status != http.StatusOK {
		t.Fatalf("update: %d %v", status, problem)
	}
	if updated.GetName() != "Renamed" {
		t.Fatalf("updated %v", &updated)
	}
	bad := "elsewhere/x"
	if status, _ := e.api("bob", http.MethodPost, path(":update"), &chatv1.UpdateGroupRequest{AvatarKey: &bad}, nil); status != http.StatusBadRequest {
		t.Fatalf("foreign avatar: %d", status)
	}

	// Mute and hide.
	if status, problem := e.api("carol", http.MethodPost, path(":setMuted"), &chatv1.SetMutedRequest{Muted: true}, nil); status != http.StatusOK {
		t.Fatalf("mute: %d %v", status, problem)
	}
	if status, problem := e.api("carol", http.MethodPost, path(":hide"), &chatv1.HideConversationRequest{}, nil); status != http.StatusOK {
		t.Fatalf("hide: %d %v", status, problem)
	}
	var list chatv1.ListConversationsResponse
	e.api("carol", http.MethodGet, "/v1/conversations", nil, &list)
	if len(list.GetConversations()) != 0 {
		t.Fatalf("hidden conversation listed: %v", &list)
	}
	// Carol takes it back from one device, and hides it again.
	e.must("carol", "c1", chatv1.Command_COMMAND_UNHIDE_CONVERSATION, &chatv1.UnhideConversationRequest{ConversationId: id}, &chatv1.UnhideConversationResponse{})
	e.api("carol", http.MethodGet, "/v1/conversations", nil, &list)
	if len(list.GetConversations()) != 1 {
		t.Fatalf("not listed again: %v", &list)
	}
	for _, method := range []string{":unhide", ":hide"} {
		if status, problem := e.api("carol", http.MethodPost, path("%s", method), &chatv1.HideConversationRequest{}, nil); status != http.StatusOK {
			t.Fatalf("%s: %d %v", method, status, problem)
		}
	}
	e.send("dave", "d1", id, "d-1", "anyone?")
	eventually(t, "unhidden", func() bool {
		var list chatv1.ListConversationsResponse
		e.api("carol", http.MethodGet, "/v1/conversations", nil, &list)
		return len(list.GetConversations()) == 1 && list.GetConversations()[0].GetMembership().GetMuted()
	})

	// Ownership moves; the old owner leaves; the last ones disband.
	if status, problem := e.api("alice", http.MethodPost, path(":transferOwnership"), &chatv1.TransferOwnershipRequest{UserId: "carol"}, nil); status != http.StatusOK {
		t.Fatalf("transfer: %d %v", status, problem)
	}
	if status, problem := e.api("alice", http.MethodPost, path(":leave"), &chatv1.LeaveConversationRequest{}, nil); status != http.StatusOK {
		t.Fatalf("leave: %d %v", status, problem)
	}
	var after chatv1.Conversation
	e.api("carol", http.MethodGet, path(""), nil, &after)
	if after.GetOwnerId() != "carol" || after.GetMemberCount() != 3 {
		t.Fatalf("after leaving %v", &after)
	}
	// The owner leaving hands the group to an admin.
	if status, problem := e.api("carol", http.MethodPost, path(":leave"), &chatv1.LeaveConversationRequest{}, nil); status != http.StatusOK {
		t.Fatalf("owner leaves: %d %v", status, problem)
	}
	e.api("bob", http.MethodGet, path(""), nil, &after)
	if after.GetOwnerId() != "bob" || after.GetMembership().GetRole() != chatv1.Role_ROLE_OWNER {
		t.Fatalf("successor %v", &after)
	}
	if status, _ := e.api("dave", http.MethodPost, path(":disband"), &chatv1.DisbandGroupRequest{}, nil); status != http.StatusForbidden {
		t.Fatalf("dave disbands: %d", status)
	}
	if status, problem := e.api("bob", http.MethodPost, path(":disband"), &chatv1.DisbandGroupRequest{}, nil); status != http.StatusOK {
		t.Fatalf("disband: %d %v", status, problem)
	}
	if status, _ := e.api("bob", http.MethodGet, path(""), nil, nil); status != http.StatusNotFound {
		t.Fatalf("disbanded group: %d", status)
	}

	// Direct conversations are not groups.
	var direct chatv1.Conversation
	e.api("alice", http.MethodPost, "/v1/conversations:direct", &chatv1.CreateDirectConversationRequest{PeerId: "bob"}, &direct)
	if status, problem := e.api("alice", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/members", direct.GetConversationId()), &chatv1.AddMembersRequest{UserIds: []string{"x"}}, nil); status/100 != 4 || reason(problem) == "" {
		t.Fatalf("add to direct: %d %v", status, problem)
	}
}

func TestMembershipChangesReachDevices(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	dave := e.connect("dave", "d1")
	g := e.group("alice", "bob")
	e.api("alice", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/members", g.GetConversationId()), &chatv1.AddMembersRequest{UserIds: []string{"dave"}}, nil)
	joined := push(dave, chatv1.Command_COMMAND_MESSAGE_PUSH, &chatv1.MessagePush{})
	if joined.GetMessage().GetSystem().GetType() != chatv1.SystemEventType_SYSTEM_EVENT_TYPE_JOINED {
		t.Fatalf("joined %v", joined)
	}
	notice := push(dave, chatv1.Command_COMMAND_CHANGE_NOTICE, &chatv1.ChangeNotice{})
	if notice.GetType() != chatv1.ChangeType_CHANGE_TYPE_JOINED || notice.GetConversationId() != g.GetConversationId() {
		t.Fatalf("notice %v", notice)
	}
	// The system message comes first: events reach devices in the order they were staged.
	// dave reads nothing from before he joined.
	var page chatv1.PullMessagesResponse
	e.must("dave", "d1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: g.GetConversationId(), FromSeq: 1}, &page)
	if len(page.GetMessages()) != 1 || page.GetMessages()[0].GetSeq() != 2 {
		t.Fatalf("dave's history %v", &page)
	}
	// Removed, he hears of it, but no more messages.
	if status, problem := e.api("alice", http.MethodPost, fmt.Sprintf("/v1/conversations/%d/members/dave:remove", g.GetConversationId()), &chatv1.RemoveMemberRequest{}, nil); status != http.StatusOK {
		t.Fatalf("remove: %d %v", status, problem)
	}
	removed := dave.expect(func(f moorFrame) bool { return isMessage(f, chatv1.SystemEventType_SYSTEM_EVENT_TYPE_REMOVED) })
	_ = removed
	m := e.send("alice", "a1", g.GetConversationId(), "after", "bye dave")
	dave.quiet(chatv1.Command_COMMAND_MESSAGE_PUSH, 300*time.Millisecond)
	_ = m
}

func TestLargeGroupsGetNotices(t *testing.T) {
	t.Parallel()
	e := start(t, settings{fullPushLimit: 2})
	bob := e.connect("bob", "b1")
	g := e.group("alice", "bob", "carol")
	m := e.send("alice", "a1", g.GetConversationId(), "m1", "hello all")
	notice := bob.expect(func(f moorFrame) bool {
		return f.Kind == pushKind && f.Command == uint32(chatv1.Command_COMMAND_CONVERSATION_NOTICE) && decodeNotice(t, f).GetMaxSeq() == m.GetSeq()
	})
	if n := decodeNotice(t, notice); n.GetSenderId() != "alice" || n.GetConversationId() != g.GetConversationId() {
		t.Fatalf("notice %v", n)
	}
	bob.quiet(chatv1.Command_COMMAND_MESSAGE_PUSH, 200*time.Millisecond)
	// No receipts or typing notices in large groups.
	e.must("bob", "b1", chatv1.Command_COMMAND_TYPING, &chatv1.TypingRequest{ConversationId: g.GetConversationId(), Typing: true}, &chatv1.TypingResponse{})
	e.must("carol", "c1", chatv1.Command_COMMAND_MARK_READ, &chatv1.MarkReadRequest{ConversationId: g.GetConversationId(), Seq: m.GetSeq()}, &chatv1.MarkReadResponse{})
	bob.quiet(chatv1.Command_COMMAND_READ_RECEIPT, 200*time.Millisecond)
}
