//go:build integration

package e2e

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	chatv1 "github.com/luminyra/lark/api/gen/go/lark/chat/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestSilenceOverEveryTransport silences a member over pier and the group
// over HTTP, and checks that pier and HTTP refuse the silenced alike.
func TestSilenceOverEveryTransport(t *testing.T) {
	t.Parallel()
	e := start(t, settings{})
	g := e.group("alice", "bob", "carol")
	id := g.GetConversationId()
	path := func(format string, args ...any) string {
		return fmt.Sprintf("/v1/conversations/%d", id) + fmt.Sprintf(format, args...)
	}
	send := func(client string) *chatv1.SendMessageRequest {
		return &chatv1.SendMessageRequest{ConversationId: id, ClientMsgId: client, Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "hi"}
	}

	// Neither until nor clear is a bad request.
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_SET_MEMBER_SILENCE, &chatv1.SetMemberSilenceRequest{ConversationId: id, UserId: "carol"}, nil); code(err) != "LARK_INVALID_ARGUMENT" {
		t.Fatalf("neither: %v", err)
	}
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_SET_MEMBER_SILENCE, &chatv1.SetMemberSilenceRequest{
		ConversationId: id, UserId: "carol", Until: timestamppb.New(time.Now().Add(time.Hour)),
	}, nil); code(err) != "LARK_FORBIDDEN" {
		t.Fatalf("a member silences: %v", err)
	}
	e.must("alice", "a1", chatv1.Command_COMMAND_SET_MEMBER_SILENCE, &chatv1.SetMemberSilenceRequest{
		ConversationId: id, UserId: "carol", Until: timestamppb.New(time.Now().Add(time.Hour)),
	}, &chatv1.SetMemberSilenceResponse{})
	if err := e.call("carol", "c1", chatv1.Command_COMMAND_SEND_MESSAGE, send("c1"), nil); code(err) != "LARK_MEMBER_SILENCED" {
		t.Fatalf("socket: %v", err)
	}
	if status, problem := e.api("carol", http.MethodPost, path("/messages"), send("c2"), nil); status != http.StatusForbidden || reason(problem) != "LARK_MEMBER_SILENCED" {
		t.Fatalf("http: %d %v", status, problem)
	}
	// The owner sees until when; bob, a member, does not.
	var members chatv1.ListMembersResponse
	e.api("alice", http.MethodGet, path("/members"), nil, &members)
	if i := slices.IndexFunc(members.GetMembers(), func(m *chatv1.Member) bool { return m.GetUserId() == "carol" }); members.GetMembers()[i].GetSilenceUntil() == nil {
		t.Fatalf("the owner sees %v", &members)
	}
	e.api("bob", http.MethodGet, path("/members"), nil, &members)
	if i := slices.IndexFunc(members.GetMembers(), func(m *chatv1.Member) bool { return m.GetUserId() == "carol" }); members.GetMembers()[i].GetSilenceUntil() != nil {
		t.Fatalf("a member sees %v", &members)
	}
	var mine chatv1.Conversation
	e.must("carol", "c1", chatv1.Command_COMMAND_GET_CONVERSATION, &chatv1.GetConversationRequest{ConversationId: id}, &mine)
	if mine.GetMembership().GetSilenceUntil() == nil {
		t.Fatalf("carol does not see her silence: %v", &mine)
	}
	if status, problem := e.api("alice", http.MethodPost, path("/members/carol:silence"), &chatv1.SetMemberSilenceRequest{Clear: true}, nil); status != http.StatusOK {
		t.Fatalf("clear: %d %v", status, problem)
	}
	e.must("carol", "c1", chatv1.Command_COMMAND_SEND_MESSAGE, send("c3"), &chatv1.SendMessageResponse{})

	// The whole group, over HTTP, then over pier.
	if status, problem := e.api("bob", http.MethodPost, path(":setSilence"), &chatv1.SetGroupSilenceRequest{SilenceAll: true}, nil); status != http.StatusForbidden {
		t.Fatalf("a member silences the group: %d %v", status, problem)
	}
	var silenced chatv1.Conversation
	if status, problem := e.api("alice", http.MethodPost, path(":setSilence"), &chatv1.SetGroupSilenceRequest{SilenceAll: true}, &silenced); status != http.StatusOK || !silenced.GetSilenceAll() {
		t.Fatalf("silence the group: %d %v %v", status, problem, &silenced)
	}
	if err := e.call("bob", "b1", chatv1.Command_COMMAND_SEND_MESSAGE, send("b1"), nil); code(err) != "LARK_GROUP_SILENCED" {
		t.Fatalf("a member of a silenced group: %v", err)
	}
	e.must("alice", "a1", chatv1.Command_COMMAND_SEND_MESSAGE, send("a1"), &chatv1.SendMessageResponse{})
	var page chatv1.PullMessagesResponse
	e.must("bob", "b1", chatv1.Command_COMMAND_PULL_MESSAGES, &chatv1.PullMessagesRequest{ConversationId: id, FromSeq: 1, Limit: 50}, &page)
	if !slices.ContainsFunc(page.GetMessages(), func(m *chatv1.Message) bool {
		return m.GetSystem().GetType() == chatv1.SystemEventType_SYSTEM_EVENT_TYPE_SILENCE_CHANGED && m.GetSystem().GetSilenceAll()
	}) {
		t.Fatalf("no system message in %v", &page)
	}
	var open chatv1.Conversation
	e.must("alice", "a1", chatv1.Command_COMMAND_SET_GROUP_SILENCE, &chatv1.SetGroupSilenceRequest{ConversationId: id}, &open)
	if open.GetSilenceAll() {
		t.Fatalf("still silenced: %v", &open)
	}
	e.must("bob", "b1", chatv1.Command_COMMAND_SEND_MESSAGE, send("b2"), &chatv1.SendMessageResponse{})
}

// TestAdminOnlyAdditions runs app-1 with group_additions = "admin": users
// cannot add members, AdminService can.
func TestAdminOnlyAdditions(t *testing.T) {
	t.Parallel()
	e := start(t, settings{app: `group_additions = "admin"`})
	if status, problem := e.api("alice", http.MethodPost, "/v1/conversations:group", &chatv1.CreateGroupRequest{Name: "Team", MemberIds: []string{"bob"}}, nil); status != http.StatusForbidden || reason(problem) != "LARK_FORBIDDEN" {
		t.Fatalf("create with members: %d %v", status, problem)
	}
	g := e.group("alice")
	id := g.GetConversationId()
	if err := e.call("alice", "a1", chatv1.Command_COMMAND_ADD_MEMBERS, &chatv1.AddMembersRequest{ConversationId: id, UserIds: []string{"bob"}}, nil); code(err) != "LARK_FORBIDDEN" {
		t.Fatalf("the owner adds: %v", err)
	}
	admin, ctx := e.admin(appID, "")
	added, err := admin.AddMembers(ctx, &chatv1.AdminServiceAddMembersRequest{ConversationId: id, UserIds: []string{"bob", "carol"}})
	if err != nil || !slices.Equal(added.GetAddedIds(), []string{"bob", "carol"}) {
		t.Fatalf("admin adds: %v, %v", added, err)
	}
	e.must("bob", "b1", chatv1.Command_COMMAND_SEND_MESSAGE, &chatv1.SendMessageRequest{ConversationId: id, ClientMsgId: "b1", Kind: chatv1.MessageKind_MESSAGE_KIND_TEXT, Text: "in"}, &chatv1.SendMessageResponse{})
	// Another app's key cannot reach the group.
	other, octx := e.admin("app-2", "")
	if _, err := other.AddMembers(octx, &chatv1.AdminServiceAddMembersRequest{ConversationId: id, UserIds: []string{"dave"}}); status.Code(err) != codes.NotFound {
		t.Fatalf("app-2 adds: %v", err)
	}
}
