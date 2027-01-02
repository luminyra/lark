//go:build integration

package e2e

import (
	"slices"
	"testing"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
)

// TestEveryMethodOverPier runs the conversation and member methods over a
// pier connection, as clients that keep one open do.
func TestEveryMethodOverPier(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})

	var direct chatv1.Conversation
	e.must("alice", "a1", chatv1.Command_COMMAND_CREATE_DIRECT_CONVERSATION, &chatv1.CreateDirectConversationRequest{PeerId: "bob"}, &direct)
	if direct.GetType() != chatv1.ConversationType_CONVERSATION_TYPE_DIRECT {
		t.Fatalf("direct %v", &direct)
	}

	var g chatv1.Conversation
	e.must("alice", "a1", chatv1.Command_COMMAND_CREATE_GROUP, &chatv1.CreateGroupRequest{Name: "crew", MemberIds: []string{"bob"}}, &g)
	id := g.GetConversationId()
	if g.GetMemberCount() != 2 || g.GetOwnerId() != "alice" {
		t.Fatalf("group %v", &g)
	}
	name := "deck"
	var updated chatv1.Conversation
	e.must("alice", "a1", chatv1.Command_COMMAND_UPDATE_GROUP, &chatv1.UpdateGroupRequest{ConversationId: id, Name: &name}, &updated)
	if updated.GetName() != "deck" {
		t.Fatalf("updated %v", &updated)
	}
	var got chatv1.Conversation
	e.must("bob", "b1", chatv1.Command_COMMAND_GET_CONVERSATION, &chatv1.GetConversationRequest{ConversationId: id}, &got)
	if got.GetName() != "deck" {
		t.Fatalf("get %v", &got)
	}
	var list chatv1.ListConversationsResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_LIST_CONVERSATIONS, &chatv1.ListConversationsRequest{}, &list)
	if len(list.GetConversations()) != 2 {
		t.Fatalf("list %v", &list)
	}

	var added chatv1.AddMembersResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_ADD_MEMBERS, &chatv1.AddMembersRequest{ConversationId: id, UserIds: []string{"carol", "dave"}}, &added)
	if !slices.Equal(added.GetAddedIds(), []string{"carol", "dave"}) {
		t.Fatalf("added %v", added.GetAddedIds())
	}
	var members chatv1.ListMembersResponse
	e.must("carol", "c1", chatv1.Command_COMMAND_LIST_MEMBERS, &chatv1.ListMembersRequest{ConversationId: id}, &members)
	if len(members.GetMembers()) != 4 {
		t.Fatalf("members %v", &members)
	}
	e.must("alice", "a1", chatv1.Command_COMMAND_SET_MEMBER_ROLE, &chatv1.SetMemberRoleRequest{ConversationId: id, UserId: "bob", Role: chatv1.Role_ROLE_ADMIN}, &chatv1.SetMemberRoleResponse{})
	e.must("bob", "b1", chatv1.Command_COMMAND_REMOVE_MEMBER, &chatv1.RemoveMemberRequest{ConversationId: id, UserId: "dave"}, &chatv1.RemoveMemberResponse{})
	e.must("carol", "c1", chatv1.Command_COMMAND_SET_MUTED, &chatv1.SetMutedRequest{ConversationId: id, Muted: true}, &chatv1.SetMutedResponse{})
	e.must("carol", "c1", chatv1.Command_COMMAND_LEAVE_CONVERSATION, &chatv1.LeaveConversationRequest{ConversationId: id}, &chatv1.LeaveConversationResponse{})
	if err := e.call("carol", "c1", chatv1.Command_COMMAND_GET_CONVERSATION, &chatv1.GetConversationRequest{ConversationId: id}, nil); code(err) != "LARK_NOT_MEMBER" {
		t.Fatalf("carol reads after leaving: %v", err)
	}
	e.must("alice", "a1", chatv1.Command_COMMAND_TRANSFER_OWNERSHIP, &chatv1.TransferOwnershipRequest{ConversationId: id, UserId: "bob"}, &chatv1.TransferOwnershipResponse{})
	e.must("bob", "b1", chatv1.Command_COMMAND_GET_CONVERSATION, &chatv1.GetConversationRequest{ConversationId: id}, &got)
	if got.GetOwnerId() != "bob" {
		t.Fatalf("owner %v", &got)
	}
	// Uploads: presign over pier, then a download link for the key.
	var put chatv1.CreateUploadResponse
	e.must("alice", "a1", chatv1.Command_COMMAND_CREATE_UPLOAD, &chatv1.CreateUploadRequest{ConversationId: direct.GetConversationId(), Kind: chatv1.MessageKind_MESSAGE_KIND_FILE, ContentType: "application/pdf", Size: 3}, &put)
	if put.GetKey() == "" || put.GetUrl() == "" {
		t.Fatalf("upload %v", &put)
	}
	e.upload(&put, "application/pdf", "pdf")
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{
		ConversationId: direct.GetConversationId(), ClientMsgId: "pdf", Kind: chatv1.MessageKind_MESSAGE_KIND_FILE,
		Attachment: &chatv1.Attachment{Key: put.GetKey(), ContentType: "application/pdf", Size: 3, Name: "a.pdf"},
	}, &chatv1.SendMessageResponse{})
	var link chatv1.GetDownloadURLResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_GET_DOWNLOAD_URL, &chatv1.GetDownloadURLRequest{ConversationId: direct.GetConversationId(), Key: put.GetKey()}, &link)
	if link.GetUrl() == "" {
		t.Fatalf("download %v", &link)
	}
	e.must("alice", "a1", chatv1.Command_COMMAND_HIDE_CONVERSATION, &chatv1.HideConversationRequest{ConversationId: direct.GetConversationId()}, &chatv1.HideConversationResponse{})
	e.must("bob", "b1", chatv1.Command_COMMAND_DISBAND_GROUP, &chatv1.DisbandGroupRequest{ConversationId: id}, &chatv1.DisbandGroupResponse{})

}
